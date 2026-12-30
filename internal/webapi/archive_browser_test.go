package webapi

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

const browserRun = "20261012-123456"

func browserFixture(t *testing.T, headers []*tar.Header) (*Server, string, string) {
	t.Helper()
	root := t.TempDir()
	store := filepath.Join(root, "backups")
	run := filepath.Join(store, "2026-10-12", browserRun)
	if err := os.MkdirAll(run, 0700); err != nil {
		t.Fatal(err)
	}
	// No configured project: historical browsing must depend on the manifest.
	if err := os.WriteFile(filepath.Join(root, "backup.conf"), []byte("[global]\nbackup_dir="+store+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(run, "demo.tar.gz")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, h := range headers {
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			if _, err := tw.Write([]byte(strings.Repeat("x", int(h.Size)))); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	browserManifest(t, run, "demo.tar.gz")
	server, err := NewServer(root, fstest.MapFS{"index.html": {Data: []byte("ok")}}, Options{Context: context.Background()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	return server, run, archive
}
func browserManifest(t *testing.T, run, archive string) {
	t.Helper()
	data := fmt.Sprintf("[manifest]\nrun_id=%s\n[project:demo]\nname=Deleted project\narchive=%s\n", browserRun, archive)
	if err := os.WriteFile(filepath.Join(run, "manifest.conf"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}
func browseRequest(s *Server, route string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	s.Handler().ServeHTTP(response, httptest.NewRequest("GET", "http://localhost"+route, nil))
	return response
}
func browserURL(path string) string {
	return "/api/snapshots/" + browserRun + "/projects/demo/files?path=" + url.QueryEscape(path)
}

func TestSnapshotFilesListsImplicitDirectoriesAndNestedFiles(t *testing.T) {
	s, _, _ := browserFixture(t, []*tar.Header{
		{Name: "./docs/nested/readme.txt", Typeflag: tar.TypeReg, Mode: 0600, Size: 3},
		{Name: "z.txt", Typeflag: tar.TypeReg, Mode: 0600, Size: 2},
		{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "../../outside"},
	})
	response := browseRequest(s, browserURL(""))
	if response.Code != 200 {
		t.Fatalf("%d: %s", response.Code, response.Body)
	}
	var data struct {
		RunID, ProjectID, Path string
		Entries                []struct {
			Name, Path, Type, LinkTarget string
			SizeBytes                    int64
		}
		TotalFiles, TotalBytes int64
		Truncated              bool
	}
	if err := json.Unmarshal(response.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	if data.RunID != browserRun || data.ProjectID != "demo" || data.Path != "" || data.TotalFiles != 2 || data.TotalBytes != 5 || data.Truncated {
		t.Fatalf("bad response %#v", data)
	}
	if len(data.Entries) != 3 || data.Entries[0].Name != "docs" || data.Entries[0].Type != "directory" || data.Entries[1].LinkTarget != "../../outside" {
		t.Fatalf("entries %#v", data.Entries)
	}
	response = browseRequest(s, browserURL("docs/nested"))
	if response.Code != 200 {
		t.Fatal(response.Body)
	}
	json.Unmarshal(response.Body.Bytes(), &data)
	if len(data.Entries) != 1 || data.Entries[0].Path != "docs/nested/readme.txt" || data.Entries[0].SizeBytes != 3 {
		t.Fatalf("nested %#v", data)
	}
	for _, p := range []string{"link", "missing", "z.txt", "/etc", "../docs", "docs/../../outside", "docs\\nested"} {
		response = browseRequest(s, browserURL(p))
		if response.Code == 200 {
			t.Errorf("accepted path %q", p)
		}
	}
}
func TestSnapshotFilesRejectsUnknownIDsAndManifestEscapes(t *testing.T) {
	s, run, archive := browserFixture(t, []*tar.Header{{Name: "file", Typeflag: tar.TypeReg, Size: 1}})
	for _, route := range []string{"/api/snapshots/20261013-123456/projects/demo/files", "/api/snapshots/" + browserRun + "/projects/missing/files", "/api/snapshots/../projects/demo/files", "/api/snapshots/" + browserRun + "/projects/%2e%2e/files"} {
		response := browseRequest(s, route)
		if response.Code == 200 {
			t.Errorf("accepted %s", route)
		}
	}
	for _, name := range []string{"../demo.tar.gz", archive, "nested/../../demo.tar.gz"} {
		browserManifest(t, run, name)
		response := browseRequest(s, browserURL(""))
		if response.Code == 200 {
			t.Errorf("accepted manifest archive %q", name)
		}
	}
	browserManifest(t, run, "link/demo.tar.gz")
	if err := os.Symlink(filepath.Dir(archive), filepath.Join(run, "link")); err != nil {
		t.Fatal(err)
	}
	if response := browseRequest(s, browserURL("")); response.Code == 200 {
		t.Fatal("followed symlink archive parent")
	}
	browserManifest(t, run, "demo.tar.gz")
	date := filepath.Dir(run)
	renamed := date + "-real"
	if err := os.Rename(date, renamed); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(renamed, date); err != nil {
		t.Fatal(err)
	}
	if response := browseRequest(s, browserURL("")); response.Code == 200 {
		t.Fatal("followed symlink run parent")
	}
}
func TestSnapshotFilesRejectsCorruptAndUnsafeArchives(t *testing.T) {
	for _, name := range []string{"../escape", "/etc/passwd", "a/../../escape", "a\\escape"} {
		t.Run(name, func(t *testing.T) {
			s, _, _ := browserFixture(t, []*tar.Header{{Name: name, Typeflag: tar.TypeReg, Size: 1}})
			if r := browseRequest(s, browserURL("")); r.Code == 200 {
				t.Fatal("accepted unsafe archive")
			}
		})
	}
	for _, corruption := range []string{"bad-gzip", "truncated", "bad-crc"} {
		t.Run(corruption, func(t *testing.T) {
			s, _, archive := browserFixture(t, []*tar.Header{{Name: "safe", Typeflag: tar.TypeReg, Size: 1}})
			data, _ := os.ReadFile(archive)
			switch corruption {
			case "bad-gzip":
				data = []byte("broken")
			case "truncated":
				data = data[:len(data)-7]
			case "bad-crc":
				data[len(data)-8] ^= 255
			}
			if err := os.WriteFile(archive, data, 0600); err != nil {
				t.Fatal(err)
			}
			if r := browseRequest(s, browserURL("")); r.Code == 200 {
				t.Fatalf("corruption falsely succeeded: %s", r.Body)
			}
		})
	}
}

func TestSnapshotFilesPartialScanPreservesIncompleteIntegrityWarning(t *testing.T) {
	headers := make([]*tar.Header, 1022)
	for i := range headers {
		headers[i] = &tar.Header{Name: fmt.Sprintf("file-%04d", i), Typeflag: tar.TypeReg}
	}
	_, _, archive := browserFixture(t, headers)
	file, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	listing := ArchiveListing{Entries: []ArchiveEntry{}}
	if err := scanArchive(context.Background(), file, &listing, 1021, 1<<20); err != nil {
		t.Fatal(err)
	}
	if !listing.Truncated || len(listing.Entries) != 1000 || !strings.Contains(listing.Message, "未完成完整性校验") {
		t.Fatalf("partial archive falsely presented as fully checked: %#v", listing.Message)
	}
}
func TestSnapshotFilesBoundsIndexBytesAndResponse(t *testing.T) {
	headers := make([]*tar.Header, 1002)
	for i := range headers {
		headers[i] = &tar.Header{Name: fmt.Sprintf("file-%04d", i), Typeflag: tar.TypeReg, Size: 1}
	}
	s, _, archive := browserFixture(t, headers)
	r := browseRequest(s, browserURL(""))
	if r.Code != 200 {
		t.Fatal(r.Body)
	}
	var listing ArchiveListing
	if err := json.Unmarshal(r.Body.Bytes(), &listing); err != nil {
		t.Fatal(err)
	}
	if !listing.Truncated || len(listing.Entries) != 1000 || listing.TotalFiles != 1002 || listing.TotalBytes != 1002 {
		t.Fatalf("response cap lost totals: %#v", listing)
	}
	for _, limits := range []struct {
		entries int
		bytes   int64
	}{{3, 1 << 20}, {100000, 1024}} {
		file, err := os.Open(archive)
		if err != nil {
			t.Fatal(err)
		}
		listing = ArchiveListing{Entries: []ArchiveEntry{}}
		err = scanArchive(context.Background(), file, &listing, limits.entries, limits.bytes)
		file.Close()
		if err != nil || !listing.Truncated || listing.Message == "" {
			t.Fatalf("unmarked partial scan: %#v, %v", listing, err)
		}
	}
}
func TestSnapshotFilesRejectsArchiveSymlinkAncestorsAndDuplicates(t *testing.T) {
	for _, headers := range [][]*tar.Header{
		{{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "outside"}, {Name: "link/file", Typeflag: tar.TypeReg, Size: 1}},
		{{Name: "link/file", Typeflag: tar.TypeReg, Size: 1}, {Name: "link", Typeflag: tar.TypeSymlink, Linkname: "outside"}},
		{{Name: "duplicate", Typeflag: tar.TypeReg, Size: 1}, {Name: "duplicate", Typeflag: tar.TypeReg, Size: 1}},
	} {
		s, _, _ := browserFixture(t, headers)
		if r := browseRequest(s, browserURL("")); r.Code != 422 {
			t.Fatalf("unsafe archive: %d %s", r.Code, r.Body)
		}
	}
}
func TestSnapshotFilesHonorsCancellationAndDoesNotCacheReplacement(t *testing.T) {
	s, _, archive := browserFixture(t, []*tar.Header{{Name: "file", Typeflag: tar.TypeReg, Size: 1}})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	request := httptest.NewRequest("GET", "http://localhost"+browserURL(""), nil).WithContext(ctx)
	response := httptest.NewRecorder()
	s.Handler().ServeHTTP(response, request)
	if response.Code != 408 {
		t.Fatalf("cancelled request: %d %s", response.Code, response.Body)
	}
	if r := browseRequest(s, browserURL("")); r.Code != 200 {
		t.Fatal(r.Body)
	}
	if err := os.WriteFile(archive, []byte("replaced with broken archive"), 0600); err != nil {
		t.Fatal(err)
	}
	if r := browseRequest(s, browserURL("")); r.Code != 422 {
		t.Fatal("served a stale cached index")
	}
}

func TestSnapshotFilesRejectsTruncatedTarWithValidGzip(t *testing.T) {
	s, _, archive := browserFixture(t, []*tar.Header{{Name: "file", Typeflag: tar.TypeReg, Size: 1}})
	data, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	expanded, err := io.ReadAll(gz)
	if err != nil {
		t.Fatal(err)
	}
	gz.Close()
	// The payload and gzip CRC remain valid, but tar's two EOF records were lost.
	expanded = expanded[:len(expanded)-1024]
	var output bytes.Buffer
	writer := gzip.NewWriter(&output)
	if _, err := writer.Write(expanded); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archive, output.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if response := browseRequest(s, browserURL("")); response.Code != 422 {
		t.Fatalf("tar truncation accepted: %d %s", response.Code, response.Body)
	}
}

// sparseArchive generates a real PAX sparse member with one stored byte and
// a logical hole. archive/tar expands the hole in Reader.Read itself.
func sparseArchive(t *testing.T, logicalSize int64) []byte {
	t.Helper()
	var pax strings.Builder
	for _, item := range []string{"GNU.sparse.map=0,1\n", "GNU.sparse.size=" + fmt.Sprint(logicalSize) + "\n", "GNU.sparse.numblocks=1\n"} {
		size := len(item) + 2
		for {
			newSize := len(fmt.Sprint(size)) + 1 + len(item)
			if newSize == size {
				break
			}
			size = newSize
		}
		fmt.Fprintf(&pax, "%d %s", size, item)
	}
	var raw bytes.Buffer
	writer := tar.NewWriter(&raw)
	if err := writer.WriteHeader(&tar.Header{Name: "PaxHeaders/sparse", Typeflag: tar.TypeReg, Size: int64(pax.Len()), Mode: 0600, Format: tar.FormatUSTAR}); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte(pax.String())); err != nil {
		t.Fatal(err)
	}
	if err := writer.WriteHeader(&tar.Header{Name: "sparse", Typeflag: tar.TypeReg, Size: 1, Mode: 0600}); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	data := raw.Bytes()
	data[156] = tar.TypeXHeader
	for i := 148; i < 156; i++ {
		data[i] = ' '
	}
	var checksum int
	for _, b := range data[:512] {
		checksum += int(b)
	}
	copy(data[148:156], fmt.Sprintf("%06o\x00 ", checksum))
	var compressed bytes.Buffer
	gzipWriter := gzip.NewWriter(&compressed)
	if _, err := gzipWriter.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	return compressed.Bytes()
}
func TestSnapshotFilesSparseLogicalSizeCannotBypassBudgetOrDeadline(t *testing.T) {
	archive := sparseArchive(t, 64<<30)
	// Verify the fixture reaches the sparse reader rather than failing to parse.
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	h, err := tar.NewReader(gz).Next()
	gz.Close()
	if err != nil || h.Size != 64<<30 {
		t.Fatalf("invalid sparse fixture: %#v %v", h, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	listing := ArchiveListing{Entries: []ArchiveEntry{}}
	started := time.Now()
	err = scanArchive(ctx, bytes.NewReader(archive), &listing, 100000, 1<<20)
	elapsed := time.Since(started)
	if elapsed > 100*time.Millisecond {
		t.Fatalf("sparse hole drain bypassed deadline: %v", elapsed)
	}
	if err != nil || !listing.Truncated || listing.TotalBytes > 1<<20 {
		t.Fatalf("sparse logical budget bypassed: %v %#v", err, listing)
	}
}
func TestSnapshotFilesCountsHardlinksWithoutDuplicatingBytes(t *testing.T) {
	s, _, _ := browserFixture(t, []*tar.Header{{Name: "original", Typeflag: tar.TypeReg, Size: 3}, {Name: "other-name", Typeflag: tar.TypeLink, Linkname: "original"}})
	response := browseRequest(s, browserURL(""))
	if response.Code != 200 {
		t.Fatal(response.Body)
	}
	var listing ArchiveListing
	if err := json.Unmarshal(response.Body.Bytes(), &listing); err != nil {
		t.Fatal(err)
	}
	if listing.TotalFiles != 2 || listing.TotalBytes != 3 || len(listing.Entries) != 2 {
		t.Fatalf("incorrect hardlink totals: %#v", listing)
	}
}

func TestSnapshotFilesCancelsSparseBodyWithinLogicalBudget(t *testing.T) {
	archive := sparseArchive(t, 64<<30)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	listing := ArchiveListing{Entries: []ArchiveEntry{}}
	started := time.Now()
	err := scanArchive(ctx, bytes.NewReader(archive), &listing, 100000, 128<<30)
	elapsed := time.Since(started)
	if elapsed > 100*time.Millisecond {
		t.Fatalf("budgeted sparse body ignored cancellation: %v", elapsed)
	}
	if err != nil || !listing.Truncated {
		t.Fatalf("deadline result: %v %#v", err, listing)
	}
}
func TestSnapshotFilesScansSparseWithinBudget(t *testing.T) {
	archive := sparseArchive(t, 16<<10)
	listing := ArchiveListing{Entries: []ArchiveEntry{}}
	if err := scanArchive(context.Background(), bytes.NewReader(archive), &listing, 100000, 1<<20); err != nil {
		t.Fatal(err)
	}
	if listing.Truncated || listing.TotalFiles != 1 || listing.TotalBytes != 16<<10 || len(listing.Entries) != 1 || listing.Entries[0].SizeBytes != 16<<10 {
		t.Fatalf("small sparse file lost: %#v", listing)
	}
}
