package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestYAMLRoundTrip(t *testing.T) {
	doc := `# comment
ui:
  sidebar_visible: false   # trailing comment
  sidebar_width: 30
  name: "quoted # not comment \"x\" ą"
  single: 'it''s'
sessions:
  - id: "a"
    port: 22
  - id: b
    port: 2222
list:
  - "one"
  - two
-empty:
`
	m, err := ParseYAML([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	ui := m.Sub("ui")
	if ui.Bool("sidebar_visible", true) != false || ui.Int("sidebar_width", 0) != 30 {
		t.Fatalf("ui: %+v", ui.Values)
	}
	if got := ui.String("name", ""); got != `quoted # not comment "x" ą` {
		t.Fatalf("name %q", got)
	}
	if got := ui.String("single", ""); got != "it's" {
		t.Fatalf("single %q", got)
	}
	ss := m.List("sessions")
	if len(ss) != 2 || ss[1].(*Map).Int("port", 0) != 2222 || ss[0].(*Map).String("id", "") != "a" {
		t.Fatalf("sessions %+v", ss)
	}
	l := m.List("list")
	if len(l) != 2 || l[0] != "one" || l[1] != "two" {
		t.Fatalf("list %+v", l)
	}
}

func TestYAMLErrors(t *testing.T) {
	for _, bad := range []string{"a: \"unterminated\n", "a: 1\n   b: 2\n", "just text\n"} {
		if _, err := ParseYAML([]byte(bad)); err == nil {
			t.Errorf("expected error for %q", bad)
		}
	}
}

func TestQuoteRoundTrip(t *testing.T) {
	for _, s := range []string{"", "plain", "with \"quotes\"", "back\\slash", "new\nline", "zażółć", "#hash", "x: y", "\x01ctl"} {
		var w Writer
		w.String("k", s)
		m, err := ParseYAML(w.Bytes())
		if err != nil {
			t.Fatalf("%q: %v", s, err)
		}
		if got := m.String("k", "?"); got != s {
			t.Fatalf("round trip %q -> %q", s, got)
		}
	}
}

func TestConfigSaveLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	c := Default()
	c.SidebarWidth = 40
	c.Keys["prefix"] = "ctrl+a"
	if err := c.Save(path); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(path)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
	c2, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c2.SidebarWidth != 40 || c2.Keys["prefix"] != "ctrl+a" {
		t.Fatalf("loaded %+v", c2)
	}
	km := c2.BuildKeymap()
	if km.Prefix != "ctrl+a" || km.Action("N") != "" || km.Action("n") != ActNewSession || km.Action("shift+tab") != ActPrevTab {
		t.Fatalf("keymap %+v", km)
	}
	if km.Action("?") != ActHelp || km.Action("f1") != ActHelp {
		t.Fatalf("multi binding")
	}
}

func TestInvalidKeyRejected(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	os.WriteFile(path, []byte("keys:\n  help: \"hyper+x\"\n"), 0o600)
	if _, err := Load(path); err == nil {
		t.Fatal("expected error")
	}
}

func TestState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.yaml")
	s := State{Layout: LayoutState{Kind: "grid4", Sessions: []string{"a", "", "c"}, RatioX: 0.4, RatioY: 0.6}}
	if err := SaveState(path, s); err != nil {
		t.Fatal(err)
	}
	got := LoadState(path)
	if got.Layout.Kind != "grid4" || len(got.Layout.Sessions) != 3 || got.Layout.Sessions[2] != "c" || got.Layout.RatioX != 0.4 {
		t.Fatalf("state %+v", got)
	}
}
