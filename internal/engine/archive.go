package engine

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

type archiveInfo struct {
	headers []*tar.Header
	members map[string]*tar.Header
	size    int64
}

func memberName(raw string) (string, error) {
	if raw == "" || strings.HasPrefix(raw, "/") || strings.ContainsAny(raw, "\\\x00\r\n") {
		return "", fmt.Errorf("unsafe tar path %q", raw)
	}
	for _, part := range strings.Split(raw, "/") {
		if part == ".." {
			return "", fmt.Errorf("tar member traverses parent: %q", raw)
		}
	}
	name := path.Clean(raw)
	if name == ".." || strings.HasPrefix(name, "../") {
		return "", fmt.Errorf("unsafe tar path")
	}
	return name, nil
}
func regularType(h *tar.Header) bool {
	return h.Typeflag == tar.TypeReg || h.Typeflag == tar.TypeRegA || h.Typeflag == tar.TypeGNUSparse
}

// inspectArchive checks the complete gzip stream and validates paths before any restore hook or target write.
func inspectArchive(file string, safe bool, meta *archiveInfo) error {
	f, e := os.Open(file)
	if e != nil {
		return e
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil {
		return e
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("archive is not a regular file")
	}
	z, e := gzip.NewReader(f)
	if e != nil {
		return e
	}
	defer z.Close()
	tr := tar.NewReader(z)
	a := &archiveInfo{members: map[string]*tar.Header{}}
	for {
		h, e := tr.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return e
		}
		if len(a.headers) >= 1000000 {
			return fmt.Errorf("too many archive members")
		}
		copyHeader := *h
		h = &copyHeader
		if safe {
			name, e := memberName(h.Name)
			if e != nil {
				return e
			}
			h.Name = name
			if name == "." && h.Typeflag != tar.TypeDir {
				return fmt.Errorf("archive root is not a directory")
			}
			if old, ok := a.members[name]; ok && !(h.Typeflag == tar.TypeDir && old.Typeflag == tar.TypeDir) {
				return fmt.Errorf("duplicate tar member %q", name)
			}
			if !regularType(h) && h.Typeflag != tar.TypeDir && h.Typeflag != tar.TypeSymlink && h.Typeflag != tar.TypeLink {
				return fmt.Errorf("unsupported tar member type for %q", name)
			}
			if h.Size < 0 || h.Size > math.MaxInt64-a.size {
				return fmt.Errorf("invalid expanded archive size")
			}
			if regularType(h) {
				a.size += h.Size
			}
			a.members[name] = h
		}
		a.headers = append(a.headers, h)
		if _, e := io.Copy(io.Discard, tr); e != nil {
			return e
		}
	}
	// tar EOF can precede gzip EOF; drain to force gzip CRC/length verification.
	if _, e := io.Copy(io.Discard, z); e != nil {
		return e
	}
	if safe {
		for name, h := range a.members {
			for parent := path.Dir(name); parent != "." && parent != "/"; parent = path.Dir(parent) {
				if ancestor := a.members[parent]; ancestor != nil && ancestor.Typeflag != tar.TypeDir {
					return fmt.Errorf("tar member %q traverses non-directory %q", name, parent)
				}
			}
			if h.Typeflag == tar.TypeLink {
				target, e := memberName(h.Linkname)
				if e != nil {
					return e
				}
				th := a.members[target]
				if th == nil || !regularType(th) {
					return fmt.Errorf("hardlink %q has no safe regular target", name)
				}
				h.Linkname = target
			}
			if h.Typeflag == tar.TypeSymlink {
				if e := safeSymlink(name, h.Linkname, a.members); e != nil {
					return e
				}
			}
		}
	}
	if meta != nil {
		*meta = *a
	}
	return nil
}

// Resolve links component by component. Cleaning a/../x first would miss escapes when a itself is a link.
func safeSymlink(name, target string, members map[string]*tar.Header) error {
	if target == "" || strings.HasPrefix(target, "/") || strings.ContainsAny(target, "\\\x00\r\n") {
		return fmt.Errorf("unsafe symlink %q -> %q", name, target)
	}
	var resolved []string
	if dir := path.Dir(name); dir != "." {
		resolved = strings.Split(dir, "/")
	}
	pending := strings.Split(target, "/")
	hops := 0
	for len(pending) > 0 {
		part := pending[0]
		pending = pending[1:]
		switch part {
		case "", ".":
			continue
		case "..":
			if len(resolved) == 0 {
				return fmt.Errorf("symlink %q escapes restore directory", name)
			}
			resolved = resolved[:len(resolved)-1]
			continue
		}
		candidate := strings.Join(append(append([]string(nil), resolved...), part), "/")
		if h := members[candidate]; h != nil && h.Typeflag == tar.TypeSymlink {
			hops++
			if hops > 40 {
				return fmt.Errorf("symlink cycle in %q", name)
			}
			if h.Linkname == "" || strings.HasPrefix(h.Linkname, "/") || strings.ContainsAny(h.Linkname, "\\\x00\r\n") {
				return fmt.Errorf("unsafe symlink chain")
			}
			pending = append(strings.Split(h.Linkname, "/"), pending...)
			continue
		}
		resolved = append(resolved, part)
	}
	return nil
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.r.Read(p)
}
func extractArchive(ctx context.Context, file, dest string, a *archiveInfo) error {
	f, e := os.Open(file)
	if e != nil {
		return e
	}
	defer f.Close()
	z, e := gzip.NewReader(contextReader{ctx, f})
	if e != nil {
		return e
	}
	defer z.Close()
	tr := tar.NewReader(z)
	var dirs []*tar.Header
	for {
		if e := ctx.Err(); e != nil {
			return e
		}
		h, e := tr.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return e
		}
		name, e := memberName(h.Name)
		if e != nil {
			return e
		}
		validated := a.members[name]
		if validated == nil {
			return fmt.Errorf("archive changed after validation")
		}
		p := filepath.Join(dest, filepath.FromSlash(name))
		switch {
		case h.Typeflag == tar.TypeDir:
			if e := os.MkdirAll(p, 0700); e != nil {
				return e
			}
			dirs = append(dirs, validated)
		case regularType(h):
			if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
				return e
			}
			w, e := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if e != nil {
				return e
			}
			_, e = io.Copy(w, contextReader{ctx, tr})
			if e == nil {
				e = w.Sync()
			}
			ce := w.Close()
			if e == nil {
				e = ce
			}
			if e != nil {
				return e
			}
			if e := applyMetadata(p, h, false); e != nil {
				return e
			}
		case h.Typeflag == tar.TypeSymlink || h.Typeflag == tar.TypeLink: // Created after regular members, with validated targets.
		default:
			return fmt.Errorf("unsupported archive member")
		}
	}
	if _, e := io.Copy(io.Discard, z); e != nil {
		return e
	}
	for _, h := range a.headers {
		if h.Typeflag != tar.TypeLink {
			continue
		}
		p := filepath.Join(dest, filepath.FromSlash(h.Name))
		if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
			return e
		}
		if e := os.Link(filepath.Join(dest, filepath.FromSlash(h.Linkname)), p); e != nil {
			return e
		}
	}
	for _, h := range a.headers {
		if h.Typeflag != tar.TypeSymlink {
			continue
		}
		p := filepath.Join(dest, filepath.FromSlash(h.Name))
		if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
			return e
		}
		if e := os.Symlink(h.Linkname, p); e != nil {
			return e
		}
		if e := applyMetadata(p, h, true); e != nil {
			return e
		}
	}
	// Parent timestamps and directory modes are restored after children have been created.
	for i := len(dirs) - 1; i >= 0; i-- {
		if e := applyMetadata(filepath.Join(dest, filepath.FromSlash(dirs[i].Name)), dirs[i], false); e != nil {
			return e
		}
	}
	return ctx.Err()
}
func applyMetadata(p string, h *tar.Header, symlink bool) error {
	if os.Geteuid() == 0 {
		var e error
		if symlink {
			e = os.Lchown(p, h.Uid, h.Gid)
		} else {
			e = os.Chown(p, h.Uid, h.Gid)
		}
		if e != nil {
			return e
		}
	}
	if symlink {
		return nil
	}
	mode := os.FileMode(h.Mode) & 0777
	if h.Mode&04000 != 0 {
		mode |= os.ModeSetuid
	}
	if h.Mode&02000 != 0 {
		mode |= os.ModeSetgid
	}
	if h.Mode&01000 != 0 {
		mode |= os.ModeSticky
	}
	if e := os.Chmod(p, mode); e != nil {
		return e
	}
	mtime := h.ModTime
	if mtime.IsZero() {
		mtime = time.Now()
	}
	return os.Chtimes(p, mtime, mtime)
}

// normalizeArchiveLinks makes internal absolute symlinks portable without following
// them into archived data. Excluded destinations remain excluded and can be dangling.
func normalizeArchiveLinks(ctx context.Context, file, source string) (count int, result error) {
	f, e := os.Open(file)
	if e != nil {
		return 0, e
	}
	defer f.Close()
	z, e := gzip.NewReader(contextReader{ctx, f})
	if e != nil {
		return 0, e
	}
	defer z.Close()
	gzipHeader := z.Header
	tr := tar.NewReader(z)
	targets := map[string]string{}
	for {
		h, e := tr.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return 0, e
		}
		if h.Typeflag != tar.TypeSymlink || !filepath.IsAbs(h.Linkname) {
			continue
		}
		relative, e := internalRelativeLink(source, h.Name, h.Linkname)
		if e != nil {
			return 0, e
		}
		targets[h.Name] = relative
		count++
	}
	if _, e := io.Copy(io.Discard, z); e != nil {
		return 0, e
	}
	if count == 0 {
		return 0, nil
	}
	if e := z.Close(); e != nil {
		return 0, e
	}
	if _, e := f.Seek(0, io.SeekStart); e != nil {
		return 0, e
	}
	z, e = gzip.NewReader(contextReader{ctx, f})
	if e != nil {
		return 0, e
	}
	defer z.Close()
	tr = tar.NewReader(z)
	rewritten, e := os.CreateTemp(filepath.Dir(file), ".normalized-*.partial")
	if e != nil {
		return 0, e
	}
	defer os.Remove(rewritten.Name())
	defer rewritten.Close()
	zw := gzip.NewWriter(rewritten)
	zw.Header = gzipHeader
	tw := tar.NewWriter(zw)
	for {
		h, e := tr.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return 0, e
		}
		header := *h
		if relative, ok := targets[h.Name]; ok && h.Typeflag == tar.TypeSymlink {
			header.Linkname = relative
			if header.PAXRecords != nil {
				records := make(map[string]string, len(header.PAXRecords))
				for k, v := range header.PAXRecords {
					if k != "linkpath" {
						records[k] = v
					}
				}
				header.PAXRecords = records
			}
		}
		// Go's tar reader expands GNU sparse data; writing regular contents preserves
		// its bytes when a user has enabled GNU sparse output through TAR_OPTIONS.
		if header.Typeflag == tar.TypeGNUSparse {
			header.Typeflag = tar.TypeReg
			header.Format = tar.FormatPAX
			records := map[string]string{}
			for k, v := range header.PAXRecords {
				if !strings.HasPrefix(k, "GNU.sparse.") {
					records[k] = v
				}
			}
			header.PAXRecords = records
		}
		if e := tw.WriteHeader(&header); e != nil {
			return 0, e
		}
		if _, e := io.Copy(tw, contextReader{ctx, tr}); e != nil {
			return 0, e
		}
	}
	if _, e := io.Copy(io.Discard, z); e != nil {
		return 0, e
	}
	if e := tw.Close(); e != nil {
		return 0, e
	}
	if e := zw.Close(); e != nil {
		return 0, e
	}
	if e := rewritten.Sync(); e != nil {
		return 0, e
	}
	if e := rewritten.Close(); e != nil {
		return 0, e
	}
	if e := ctx.Err(); e != nil {
		return 0, e
	}
	if e := os.Rename(rewritten.Name(), file); e != nil {
		return 0, e
	}
	return count, nil
}

func internalRelativeLink(source, member, target string) (string, error) {
	name, e := memberName(member)
	if e != nil {
		return "", e
	}
	if strings.ContainsAny(target, "\\\x00\r\n") {
		return "", fmt.Errorf("unsafe symlink %q -> %q", name, target)
	}
	for _, part := range strings.Split(filepath.ToSlash(target), "/") {
		if part == ".." {
			return "", fmt.Errorf("symlink %q contains parent traversal", name)
		}
	}
	source = filepath.Clean(source)
	realSource, e := resolvedFuturePath(source)
	if e != nil {
		return "", e
	}
	realTarget, e := resolvedFuturePath(target)
	if e != nil {
		return "", fmt.Errorf("resolve symlink %q: %w", name, e)
	}
	if !within(realTarget, realSource) {
		return "", fmt.Errorf("symlink %q points outside the project source", name)
	}
	// Keep the original internal path (including excluded release folders). For
	// an outside alias resolving inward, map its physical destination into source.
	relativeTarget := ""
	if within(filepath.Clean(target), source) {
		relativeTarget, e = filepath.Rel(source, filepath.Clean(target))
	} else {
		relativeTarget, e = filepath.Rel(realSource, realTarget)
	}
	if e != nil {
		return "", e
	}
	relative, e := filepath.Rel(filepath.FromSlash(path.Dir(name)), relativeTarget)
	if e != nil {
		return "", e
	}
	return filepath.ToSlash(relative), nil
}
