package store

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tls")
	f := NewFiles(dir)
	if b, err := f.Read("a.pem"); b != nil || err != nil {
		t.Fatalf("missing file = %q, %v", b, err)
	}
	if err := f.Remove("a.pem"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"one", "two"} {
		if err := f.Write("a.pem", []byte(want)); err != nil {
			t.Fatal(err)
		}
		if b, err := f.Read("a.pem"); string(b) != want || err != nil {
			t.Fatalf("Read = %q, %v, want %q", b, err, want)
		}
	}
	list, err := os.ReadDir(dir)
	if err != nil || len(list) != 1 {
		t.Fatalf("left %v, %v", list, err)
	}
	if st, err := os.Stat(filepath.Join(dir, "a.pem")); err != nil || (runtime.GOOS != "windows" && st.Mode().Perm() != 0o600) {
		t.Fatalf("mode %v, %v", st.Mode(), err)
	}
	if err := f.Remove("a.pem"); err != nil {
		t.Fatal(err)
	}
	if b, _ := f.Read("a.pem"); b != nil {
		t.Fatal("still there")
	}
}

func TestFilesErrors(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := NewFiles(filepath.Join(dir, "file")).Write("a", nil); err == nil {
		t.Error("wrote below a file")
	}
	if err := os.MkdirAll(filepath.Join(dir, "d", "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	f := NewFiles(dir)
	if _, err := f.Read("d"); err == nil {
		t.Error("read a directory")
	}
	if err := f.Write("d", []byte("x")); err == nil {
		t.Error("replaced a directory")
	}
	if err := f.Remove("d"); err == nil {
		t.Error("removed a full directory")
	}
}
