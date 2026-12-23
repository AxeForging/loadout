package bundle

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tarOf writes a small archive; every size in these tests is a few bytes.
func tarOf(t *testing.T, headers ...tar.Header) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, h := range headers {
		h.Mode = 0o644
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg && h.Size < 100 {
			_, _ = tw.Write(bytes.Repeat([]byte("x"), int(h.Size)))
		}
	}
	_ = tw.Flush() // an entry that claims more than it holds stays cut short
	gz.Close()
	p := filepath.Join(t.TempDir(), "b.tar.gz")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func file(name string, size int64) tar.Header {
	return tar.Header{Name: name, Size: size, Typeflag: tar.TypeReg}
}

func unpackedBytes(t *testing.T, dir string) (n int64) {
	t.Helper()
	_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			info, _ := d.Info()
			n += info.Size()
		}
		return nil
	})
	return n
}

func TestUntarGz_StopsAtItsLimits(t *testing.T) {
	limit := unpackLimits{bytes: 10, entries: 3}
	dir := tar.Header{Name: "d", Typeflag: tar.TypeDir}
	for name, tc := range map[string]struct {
		entries []tar.Header
		want    string // "" = accepted
	}{
		"exactly the size":        {[]tar.Header{file("a", 4), file("b", 6)}, ""},
		"exactly the count":       {[]tar.Header{file("a", 1), dir, file("b", 1)}, ""},
		"one file too big":        {[]tar.Header{file("a", 11)}, "more than"},
		"one byte over in total":  {[]tar.Header{file("a", 5), file("b", 6)}, "more than"},
		"same file over and over": {[]tar.Header{file("a", 5), file("a", 5), file("a", 5)}, "more than"},
		"too many files":          {[]tar.Header{file("a", 0), file("b", 0), file("c", 0), file("d", 0)}, "more than 3"},
		"too many folders":        {[]tar.Header{dir, dir, dir, dir}, "more than 3"},
	} {
		t.Run(name, func(t *testing.T) {
			out := t.TempDir()
			err := untarGz(tarOf(t, tc.entries...), out, limit)
			if tc.want == "" && err != nil {
				t.Errorf("want it accepted: %v", err)
			}
			if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
			if n := unpackedBytes(t, out); n > limit.bytes {
				t.Errorf("wrote %d bytes, the limit is %d", n, limit.bytes)
			}
		})
	}
}

// The real limits, through the real entry point. The header only claims the
// size: the archive is a few bytes and nothing is ever unpacked.
func TestPlanImport_RefusesAnArchiveThatClaimsTooMuch(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	_, err := PlanImport(testStore(t, "mine"), tarOf(t, file("big", bundleLimits.bytes+1)))
	if err == nil || !strings.Contains(err.Error(), "unpacks to more than 256 MB") {
		t.Errorf("err = %v", err)
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Errorf("temp folders left behind: %v", left)
	}
}

// A sparse file is all size and no data on disk.
func TestPlanImport_RefusesAHugeFlatFileUnread(t *testing.T) {
	p := filepath.Join(t.TempDir(), "b.yaml")
	if err := os.WriteFile(p, []byte("apiVersion: x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkFlatSize(p, 14); err != nil {
		t.Errorf("exactly the limit is fine: %v", err)
	}
	if err := checkFlatSize(p, 13); err == nil || !strings.Contains(err.Error(), "more than") {
		t.Errorf("err = %v", err)
	}
}
