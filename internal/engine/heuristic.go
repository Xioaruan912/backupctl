package engine

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"backupmanager/internal/config"
)

type candidate struct {
	rel                                             string
	size                                            int64
	count, media, compressed, temp, source, configs int
	max, sum                                        int64
	protected                                       bool
	score                                           int
}

func inExt(ext, list string) bool { return strings.Contains(" "+list+" ", " "+ext+" ") }
func sensitive(name string) bool {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
	return name == ".env" || strings.HasPrefix(name, ".env.") || inExt(ext, "db sqlite sqlite3 sql dump bson key pem p12 pfx")
}
func scanHeuristics(ctx context.Context, d *config.Document, p config.Project, root, run string, free int64, known bool, l *logWriter) []string {
	src := p.Get("source")
	info, e := os.Lstat(src)
	if e != nil || !info.IsDir() {
		return nil
	}
	st, _ := info.Sys().(*syscall.Stat_t)
	depth := intValue(d, "heuristic_scan_depth", 2)
	if depth < 1 {
		depth = 1
	}
	if depth > 2 {
		depth = 2
	}
	candidates := map[string]*candidate{}
	var total int64
	e = filepath.WalkDir(src, func(path string, de fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil {
			return walkErr
		}
		if path == src {
			return nil
		}
		s, e := de.Info()
		if e != nil {
			return e
		}
		if stat, ok := s.Sys().(*syscall.Stat_t); ok && st != nil && stat.Dev != st.Dev {
			if de.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, e := filepath.Rel(src, path)
		if e != nil {
			return e
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		n := len(parts)
		if !de.IsDir() {
			n--
		}
		if n > depth {
			n = depth
		}
		for i := 1; i <= n; i++ {
			key := strings.Join(parts[:i], "/")
			if candidates[key] == nil {
				candidates[key] = &candidate{rel: key}
			}
			c := candidates[key]
			if s.Mode().IsRegular() {
				c.size += s.Size()
				if sensitive(de.Name()) {
					c.protected = true
				}
				if c.count < 200 {
					c.count++
					c.sum += s.Size()
					if s.Size() > c.max {
						c.max = s.Size()
					}
					ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(de.Name())), ".")
					switch {
					case inExt(ext, "mp4 mkv webm mov avi ts m4v mpg mpeg mp3 flac wav aac ogg jpg jpeg png webp gif bmp"):
						c.media++
					case inExt(ext, "zip rar 7z gz xz bz2 iso tgz"):
						c.compressed++
					case inExt(ext, "tmp part cache download crdownload partial"):
						c.temp++
					case inExt(ext, "py js ts tsx jsx go rs c cpp h hpp java rb php sh bash lua"):
						c.source++
					case inExt(ext, "yaml yml json toml conf ini env"):
						c.configs++
					}
				}
			}
		}
		if s.Mode().IsRegular() {
			total += s.Size()
		}
		return nil
	})
	if e != nil {
		l.log("WARN", p.ID, "heuristic scan skipped: %v", e)
		return nil
	}
	list := make([]*candidate, 0, len(candidates))
	for _, c := range candidates {
		for _, protect := range lines(p.Protect) {
			if c.rel == protect || strings.HasPrefix(c.rel, protect+"/") || strings.HasPrefix(protect, c.rel+"/") {
				c.protected = true
			}
		}
		c.score = scoreCandidate(c, total)
		list = append(list, c)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].score != list[j].score {
			return list[i].score > list[j].score
		}
		return list[i].rel < list[j].rel
	})
	statePath := filepath.Join(root, "state", "heuristics.conf")
	state := map[string]string{}
	if ini, e := readINI(statePath); e == nil {
		state = ini[""]
	}
	threshold := intValue(d, "heuristic_auto_exclude_score", 85)
	estimated := total * 70 / 100
	var auto []string
	now := time.Now().Format(time.RFC3339)
	for _, c := range list {
		key := "entry." + p.ID + "." + strings.ReplaceAll(c.rel, " ", "_")
		status := "OBSERVED"
		count, _ := strconv.Atoi(state[key+".auto_exclude_count"])
		already := false
		for _, ex := range append(lines(p.Exclude), auto...) {
			if c.rel == ex || strings.HasPrefix(c.rel, ex+"/") {
				already = true
			}
		}
		if c.protected {
			status = "PROTECTED"
		} else if c.score >= threshold {
			if d.Global["heuristic_mode"] == "manual" {
				status = "SUGGEST"
			} else if known && estimated > free && !already && c.size*70/100 >= estimated-free {
				auto = append(auto, c.rel)
				estimated -= c.size * 70 / 100
				count++
				status = "AUTO_EXCLUDED"
				l.log("WARN", p.ID, "automatically excluding %s, score=%d, due to remote capacity pressure", c.rel, c.score)
			}
		}
		if state[key+".first_seen"] == "" {
			state[key+".first_seen"] = now
		}
		state[key+".last_seen"] = now
		state[key+".size_bytes"] = fmt.Sprint(c.size)
		state[key+".score"] = fmt.Sprint(c.score)
		state[key+".auto_exclude_count"] = fmt.Sprint(count)
		state[key+".status"] = status
	}
	keys := make([]string, 0, len(state))
	for k := range state {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, key := range keys {
		fmt.Fprintf(&b, "%s=%s\n", key, scalar(state[key]))
	}
	if e := atomicWrite(statePath, []byte(b.String())); e != nil {
		l.log("WARN", p.ID, "could not persist heuristic metadata: %v", e)
	}
	return auto
}
func scoreCandidate(c *candidate, total int64) int {
	score := 0
	switch {
	case c.size > 10<<30:
		score += 25
	case c.size > 5<<30:
		score += 20
	case c.size > 3<<30:
		score += 15
	case c.size > 1<<30:
		score += 10
	case c.size > 500<<20:
		score += 5
	}
	pct := int64(0)
	if total > 0 {
		pct = c.size * 100 / total
	}
	switch {
	case pct > 90:
		score += 25
	case pct > 75:
		score += 20
	case pct > 60:
		score += 10
	case pct > 40:
		score += 5
	}
	for _, token := range strings.FieldsFunc(strings.ToLower(c.rel), func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') }) {
		if inExt(token, "download downloads dl cache tmp temp runtime output outputs session sessions") {
			score += 15
			break
		}
	}
	if c.count > 0 {
		if c.media*100/c.count > 90 {
			score += 25
		} else if c.media*100/c.count > 70 {
			score += 10
		}
		if c.sum/int64(c.count) > 100<<20 {
			score += 10
		}
		if c.max > 1<<30 {
			score += 5
		}
		if c.compressed*100/c.count > 80 {
			score += 15
		}
		if c.temp*100/c.count > 50 {
			score += 10
		}
		if c.source*100/c.count > 30 {
			score -= 20
		}
		if c.configs*100/c.count > 30 {
			score -= 15
		}
	}
	if score < 0 {
		score = 0
	}
	if score > 100 {
		score = 100
	}
	return score
}
