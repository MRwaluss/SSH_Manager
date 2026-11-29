// Package config is the configuration manager. It resolves XDG Base
// Directory paths, loads and saves config.yaml (UI preferences and key
// bindings) and state.yaml (last used split layout), and provides atomic
// file writes with private permissions.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ssh-manager/ssh-manager/internal/input"
)

// AppName is used for directory names.
const AppName = "ssh-manager"

// Paths holds the XDG directories used by the application.
type Paths struct {
	ConfigDir  string // $XDG_CONFIG_HOME/ssh-manager
	StateDir   string // $XDG_STATE_HOME/ssh-manager
	DataDir    string // $XDG_DATA_HOME/ssh-manager
	RuntimeDir string // $XDG_RUNTIME_DIR/ssh-manager (sockets)
}

func xdg(env, fallback string) string {
	if v := os.Getenv(env); v != "" && filepath.IsAbs(v) {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = "/tmp"
	}
	return filepath.Join(home, fallback)
}

// DefaultPaths resolves the XDG directories.
func DefaultPaths() Paths {
	p := Paths{
		ConfigDir: filepath.Join(xdg("XDG_CONFIG_HOME", ".config"), AppName),
		StateDir:  filepath.Join(xdg("XDG_STATE_HOME", ".local/state"), AppName),
		DataDir:   filepath.Join(xdg("XDG_DATA_HOME", ".local/share"), AppName),
	}
	if rt := os.Getenv("XDG_RUNTIME_DIR"); rt != "" && filepath.IsAbs(rt) {
		p.RuntimeDir = filepath.Join(rt, AppName)
	} else {
		p.RuntimeDir = filepath.Join(os.TempDir(), fmt.Sprintf("%s-%d", AppName, os.Getuid()))
	}
	return p
}

// Ensure creates all directories with private permissions.
func (p Paths) Ensure() error {
	for _, d := range []string{p.ConfigDir, p.StateDir, p.DataDir, p.RuntimeDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	// The runtime directory holds sockets: make sure nobody else can enter
	// it, even if it already existed.
	st, err := os.Lstat(p.RuntimeDir)
	if err != nil {
		return err
	}
	if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s is not a directory", p.RuntimeDir)
	}
	if err := os.Chmod(p.RuntimeDir, 0o700); err != nil {
		return err
	}
	return nil
}

// ConfigFile returns the path of config.yaml.
func (p Paths) ConfigFile() string { return filepath.Join(p.ConfigDir, "config.yaml") }

// SessionsFile returns the path of sessions.yaml.
func (p Paths) SessionsFile() string { return filepath.Join(p.ConfigDir, "sessions.yaml") }

// StateFile returns the path of state.yaml.
func (p Paths) StateFile() string { return filepath.Join(p.StateDir, "state.yaml") }

// LogFile returns the path of the application log.
func (p Paths) LogFile() string { return filepath.Join(p.StateDir, "ssh-manager.log") }

// WriteFileAtomic writes data to path via a temporary file and rename, with
// mode 0600.
func WriteFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	ok := false
	defer func() {
		if !ok {
			os.Remove(tmp)
		}
	}()
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	ok = true
	return nil
}

// Action names for key bindings (command mode).
const (
	ActNewSession    = "new_session"
	ActNextTab       = "next_tab"
	ActPrevTab       = "prev_tab"
	ActSplit         = "split_screen"
	ActPaneLeft      = "pane_left"
	ActPaneRight     = "pane_right"
	ActPaneUp        = "pane_up"
	ActPaneDown      = "pane_down"
	ActMaximize      = "maximize_pane"
	ActUpload        = "scp_upload"
	ActClose         = "close_session"
	ActSidebar       = "toggle_sidebar"
	ActReconnect     = "reconnect"
	ActHelp          = "help"
	ActQuit          = "quit"
	ActTransfers     = "transfers"
	ActSidebarUp     = "sidebar_up"
	ActSidebarDown   = "sidebar_down"
	ActConnect       = "connect_selected"
	ActEdit          = "edit_session"
	ActDuplicate     = "duplicate_session"
	ActDelete        = "delete_session"
	ActDisconnect    = "disconnect"
	ActDuplicateTab  = "duplicate_tab"
	ActSidebarWider  = "sidebar_wider"
	ActSidebarNarrow = "sidebar_narrower"
	ActGrowWidth     = "pane_grow_width"
	ActShrinkWidth   = "pane_shrink_width"
	ActGrowHeight    = "pane_grow_height"
	ActShrinkHeight  = "pane_shrink_height"
	ActRemovePane    = "remove_pane"
	ActScrollUp      = "scroll_up"
	ActScrollDown    = "scroll_down"
	ActPaste         = "paste"
	ActCopy          = "copy_selection"
	ActRedraw        = "redraw"
	ActTerminalMode  = "terminal_mode"
)

// DefaultKeys returns the default command-mode key bindings. Several keys
// may be bound to one action by separating them with commas.
func DefaultKeys() map[string]string {
	return map[string]string{
		"prefix":         "ctrl+space",
		ActNewSession:    "n",
		ActNextTab:       "tab",
		ActPrevTab:       "shift+tab",
		ActSplit:         "s",
		ActPaneLeft:      "left",
		ActPaneRight:     "right",
		ActPaneUp:        "up",
		ActPaneDown:      "down",
		ActMaximize:      "m",
		ActUpload:        "u",
		ActClose:         "w",
		ActSidebar:       "b",
		ActReconnect:     "r",
		ActHelp:          "?,f1",
		ActQuit:          "q",
		ActTransfers:     "t",
		ActSidebarUp:     "k",
		ActSidebarDown:   "j",
		ActConnect:       "enter,c",
		ActEdit:          "e",
		ActDuplicate:     "d",
		ActDelete:        "delete",
		ActDisconnect:    "D",
		ActDuplicateTab:  "T",
		ActSidebarWider:  ">",
		ActSidebarNarrow: "<",
		ActGrowWidth:     "L",
		ActShrinkWidth:   "H",
		ActGrowHeight:    "J",
		ActShrinkHeight:  "K",
		ActRemovePane:    "X",
		ActScrollUp:      "pgup",
		ActScrollDown:    "pgdown",
		ActPaste:         "p",
		ActCopy:          "y",
		ActRedraw:        "ctrl+l",
		ActTerminalMode:  "esc,i",
	}
}

// Config holds user preferences.
type Config struct {
	SidebarVisible  bool
	SidebarWidth    int
	TrueColor       string // auto, true, false
	ScrollbackLines int
	ServerAlive     int // ServerAliveInterval in seconds, 0 disables
	Keys            map[string]string
}

// Default returns the default configuration.
func Default() *Config {
	return &Config{
		SidebarVisible:  true,
		SidebarWidth:    26,
		TrueColor:       "auto",
		ScrollbackLines: 10000,
		ServerAlive:     15,
		Keys:            DefaultKeys(),
	}
}

// Load reads config.yaml; a missing file yields the defaults.
func Load(path string) (*Config, error) {
	c := Default()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	m, err := ParseYAML(data)
	if err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if ui := m.Sub("ui"); ui != nil {
		c.SidebarVisible = ui.Bool("sidebar_visible", c.SidebarVisible)
		c.SidebarWidth = ui.Int("sidebar_width", c.SidebarWidth)
		c.TrueColor = ui.String("true_color", c.TrueColor)
	}
	if t := m.Sub("terminal"); t != nil {
		c.ScrollbackLines = t.Int("scrollback_lines", c.ScrollbackLines)
	}
	if s := m.Sub("ssh"); s != nil {
		c.ServerAlive = s.Int("server_alive_interval", c.ServerAlive)
	}
	if k := m.Sub("keys"); k != nil {
		for _, name := range k.Keys {
			if _, known := c.Keys[name]; !known {
				return c, fmt.Errorf("%s: unknown key binding action %q", path, name)
			}
			v := k.String(name, "")
			for _, spec := range strings.Split(v, ",") {
				if strings.TrimSpace(spec) != "" && input.NormalizeKeySpec(spec) == "" {
					return c, fmt.Errorf("%s: invalid key %q for %s", path, spec, name)
				}
			}
			c.Keys[name] = v
		}
	}
	if c.SidebarWidth < 12 {
		c.SidebarWidth = 12
	}
	if c.SidebarWidth > 80 {
		c.SidebarWidth = 80
	}
	if c.ScrollbackLines < 0 {
		c.ScrollbackLines = 0
	}
	if c.ScrollbackLines > 1000000 {
		c.ScrollbackLines = 1000000
	}
	return c, nil
}

// Save writes config.yaml.
func (c *Config) Save(path string) error {
	var w Writer
	w.Comment("ssh-manager configuration")
	w.Comment("Key bindings apply in command mode (press the prefix key first).")
	w.Begin("ui")
	w.Raw("sidebar_visible", c.SidebarVisible)
	w.Raw("sidebar_width", c.SidebarWidth)
	w.String("true_color", c.TrueColor)
	w.End()
	w.Begin("terminal")
	w.Raw("scrollback_lines", c.ScrollbackLines)
	w.End()
	w.Begin("ssh")
	w.Raw("server_alive_interval", c.ServerAlive)
	w.End()
	w.Begin("keys")
	names := make([]string, 0, len(c.Keys))
	for k := range c.Keys {
		names = append(names, k)
	}
	sort.Strings(names)
	// Keep the prefix first for readability.
	w.String("prefix", c.Keys["prefix"])
	for _, k := range names {
		if k != "prefix" {
			w.String(k, c.Keys[k])
		}
	}
	w.End()
	return WriteFileAtomic(path, w.Bytes())
}

// Keymap maps canonical key names to actions.
type Keymap struct {
	Prefix  string
	actions map[string]string
}

// BuildKeymap compiles the key bindings of c.
func (c *Config) BuildKeymap() Keymap {
	km := Keymap{actions: map[string]string{}}
	for action, specs := range c.Keys {
		for _, spec := range strings.Split(specs, ",") {
			k := input.NormalizeKeySpec(spec)
			if k == "" {
				continue
			}
			if action == "prefix" {
				if km.Prefix == "" {
					km.Prefix = k
				}
				continue
			}
			km.actions[k] = action
		}
	}
	if km.Prefix == "" {
		km.Prefix = "ctrl+space"
	}
	return km
}

// Action returns the action bound to the canonical key name.
func (k Keymap) Action(key string) string { return k.actions[key] }

// KeyFor returns the first key bound to action, for display.
func (c *Config) KeyFor(action string) string {
	v := c.Keys[action]
	first, _, _ := strings.Cut(v, ",")
	return strings.TrimSpace(first)
}

// LayoutState is the persisted split layout.
type LayoutState struct {
	Kind     string
	Sessions []string // saved session IDs assigned to panes
	RatioX   float64
	RatioY   float64
}

// State is persisted application state.
type State struct {
	Layout LayoutState
}

// LoadState reads state.yaml.
func LoadState(path string) State {
	var s State
	data, err := os.ReadFile(path)
	if err != nil {
		return s
	}
	m, err := ParseYAML(data)
	if err != nil {
		return s
	}
	if l := m.Sub("layout"); l != nil {
		s.Layout.Kind = l.String("kind", "")
		var rx, ry float64
		fmt.Sscanf(l.String("ratio_x", "0.5"), "%g", &rx)
		fmt.Sscanf(l.String("ratio_y", "0.5"), "%g", &ry)
		s.Layout.RatioX, s.Layout.RatioY = rx, ry
		for _, v := range l.List("sessions") {
			if str, ok := v.(string); ok {
				s.Layout.Sessions = append(s.Layout.Sessions, str)
			}
		}
	}
	return s
}

// SaveState writes state.yaml.
func SaveState(path string, s State) error {
	var w Writer
	w.Comment("ssh-manager state (managed automatically)")
	w.Begin("layout")
	w.String("kind", s.Layout.Kind)
	w.Raw("ratio_x", fmt.Sprintf("%.3f", s.Layout.RatioX))
	w.Raw("ratio_y", fmt.Sprintf("%.3f", s.Layout.RatioY))
	w.Begin("sessions")
	for _, id := range s.Layout.Sessions {
		w.ListString(id)
	}
	w.End()
	w.End()
	return WriteFileAtomic(path, w.Bytes())
}
