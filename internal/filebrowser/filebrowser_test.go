package filebrowser

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestBrowser(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "Dir b", "sub"), 0o755)
	os.WriteFile(filepath.Join(root, "a file.txt"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(root, ".hidden"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(root, "Dir b", "inner"), []byte("xyz"), 0o644)

	b := New(root, true, true)
	names := func() []string {
		var n []string
		for _, e := range b.Entries {
			n = append(n, e.Name)
		}
		return n
	}
	if got := names(); !reflect.DeepEqual(got, []string{"..", "Dir b", "a file.txt"}) {
		t.Fatalf("entries %v", got)
	}
	b.ToggleHidden()
	if len(b.Entries) != 4 {
		t.Fatalf("hidden not shown: %v", names())
	}
	b.ToggleHidden()
	b.Move(1)
	b.Toggle() // select "Dir b"
	if !b.Enter() || filepath.Base(b.Dir) != "Dir b" {
		t.Fatalf("enter: %s", b.Dir)
	}
	b.Move(10)
	b.Toggle() // select inner (nested in selected dir)
	b.Up()
	if b.Cursor != 1 {
		t.Fatalf("cursor should return to Dir b, got %d", b.Cursor)
	}
	b.Move(1)
	b.Toggle() // select "a file.txt"
	got := b.SelectedPaths()
	want := []string{filepath.Join(root, "Dir b"), filepath.Join(root, "a file.txt")}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("selected %v want %v", got, want)
	}
	single := New(root, false, false)
	single.Move(1)
	single.Toggle()
	if len(single.Selected) != 0 {
		t.Fatal("directories must not be selectable")
	}
}
