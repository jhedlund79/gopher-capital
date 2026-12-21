package logging

import (
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRotateDir(t *testing.T) {
	dir := t.TempDir()
	big := filepath.Join(dir, "server.log")
	small := filepath.Join(dir, "server.err.log")
	other := filepath.Join(dir, "notes.txt")
	for _, p := range []string{small, other} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for round := 1; round <= 3; round++ {
		if err := os.WriteFile(big, []byte(strings.Repeat("line\n", 100*round)), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := RotateDir(dir, 100, 2)
		if err != nil || len(got) != 1 || got[0] != "server.log" {
			t.Fatalf("round %d: %v %v", round, got, err)
		}
	}
	if st, _ := os.Stat(big); st.Size() != 0 {
		t.Fatalf("not truncated: %d", st.Size())
	}
	if _, err := os.Stat(big + ".3.gz"); !os.IsNotExist(err) {
		t.Fatal("keep=2 must drop .3.gz")
	}
	f, err := os.Open(big + ".1.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(zr)
	if len(b) != 5*300 { // newest archive holds round 3
		t.Fatalf("archive %d bytes", len(b))
	}
	if st, _ := os.Stat(small); st.Size() != 1 {
		t.Fatal("small log touched")
	}
	if got, _ := RotateDir(filepath.Join(dir, "missing"), 100, 2); got != nil {
		t.Fatal("missing dir")
	}
}
