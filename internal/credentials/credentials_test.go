package credentials

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type fakeBackend struct {
	err  error
	data map[string]string
}

func (f *fakeBackend) Check() error { return f.err }
func (f *fakeBackend) Get(id string, k Kind) (string, bool, error) {
	v, ok := f.data[id+string(k)]
	return v, ok, nil
}
func (f *fakeBackend) Set(id, label string, k Kind, s string) error {
	f.data[id+string(k)] = s
	return nil
}
func (f *fakeBackend) Delete(id string, k Kind) error {
	delete(f.data, id+string(k))
	return nil
}

func TestManagerWithBackend(t *testing.T) {
	b := &fakeBackend{data: map[string]string{}}
	m := NewManager(b)
	if err := m.Store("s1", "label", Password, "pw"); err != nil {
		t.Fatal(err)
	}
	m2 := NewManager(b) // fresh memory: must come from backend
	if v, ok := m2.Lookup("s1", Password); !ok || v != "pw" {
		t.Fatalf("lookup %q %v", v, ok)
	}
	m2.DeleteAll("s1")
	if _, ok := m2.Lookup("s1", Password); ok {
		t.Fatal("not deleted")
	}
}

func TestManagerWithoutBackend(t *testing.T) {
	b := &fakeBackend{err: ErrUnavailable, data: map[string]string{}}
	m := NewManager(b)
	err := m.Store("s1", "label", Password, "pw")
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable, got %v", err)
	}
	if len(b.data) != 0 {
		t.Fatal("secret persisted although backend unavailable")
	}
	if v, ok := m.Lookup("s1", Password); !ok || v != "pw" {
		t.Fatal("memory cache not used")
	}
}

// TestSecretToolProtocol runs SecretTool against a fake secret-tool script
// to verify that secrets travel via stdin and never via arguments.
func TestSecretToolProtocol(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "store")
	argsLog := filepath.Join(dir, "args")
	script := `#!/bin/sh
echo "$@" >> "` + argsLog + `"
case "$1" in
  store) cat > "` + store + `" ;;
  lookup) if [ "$5" = "probe" ]; then exit 1; fi; [ -f "` + store + `" ] && cat "` + store + `" || exit 1 ;;
  clear) rm -f "` + store + `" ;;
esac
`
	tool := filepath.Join(dir, "secret-tool")
	if err := os.WriteFile(tool, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/dev/null")
	st := &SecretTool{Path: tool, Timeout: 5e9}
	if err := st.Check(); err != nil {
		t.Fatal(err)
	}
	if err := st.Set("id1", "lbl", Password, "s3cr3t with spaces"); err != nil {
		t.Fatal(err)
	}
	v, ok, err := st.Get("id1", Password)
	if err != nil || !ok || v != "s3cr3t with spaces" {
		t.Fatalf("get %q %v %v", v, ok, err)
	}
	args, _ := os.ReadFile(argsLog)
	if contains(string(args), "s3cr3t") {
		t.Fatal("secret leaked into arguments")
	}
	if err := st.Delete("id1", Password); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := st.Get("id1", Password); ok {
		t.Fatal("not deleted")
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
