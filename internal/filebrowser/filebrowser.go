// Package filebrowser is the local file browser model used by the SCP
// upload dialog and the SSH key picker: directory listing, navigation,
// cursor movement and multi-selection of files and directories.
package filebrowser

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Entry is a directory entry.
type Entry struct {
	Name   string
	Path   string
	IsDir  bool
	IsLink bool
	Size   int64
	Parent bool // the ".." entry
}

// Browser is the state of a file browser.
type Browser struct {
	Dir        string
	Entries    []Entry
	Cursor     int
	Offset     int // first visible entry
	Selected   map[string]bool
	ShowHidden bool
	Multi      bool // allow multiple selection
	DirsOK     bool // directories can be selected
	Err        error
}

// New creates a browser at dir.
func New(dir string, multi, dirsOK bool) *Browser {
	b := &Browser{Selected: map[string]bool{}, Multi: multi, DirsOK: dirsOK}
	if dir == "" {
		dir, _ = os.UserHomeDir()
	}
	b.Load(dir)
	return b
}

// Load lists dir. On error the previous listing is kept and Err is set.
func (b *Browser) Load(dir string) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		b.Err = err
		return
	}
	des, err := os.ReadDir(abs)
	if err != nil {
		b.Err = err
		return
	}
	b.Err = nil
	var entries []Entry
	if abs != "/" {
		entries = append(entries, Entry{Name: "..", Path: filepath.Dir(abs), IsDir: true, Parent: true})
	}
	var dirs, files []Entry
	for _, de := range des {
		name := de.Name()
		if !b.ShowHidden && strings.HasPrefix(name, ".") {
			continue
		}
		p := filepath.Join(abs, name)
		e := Entry{Name: name, Path: p}
		if de.Type()&os.ModeSymlink != 0 {
			e.IsLink = true
			if st, err := os.Stat(p); err == nil {
				e.IsDir = st.IsDir()
				e.Size = st.Size()
			}
		} else if de.IsDir() {
			e.IsDir = true
		} else if info, err := de.Info(); err == nil {
			e.Size = info.Size()
		}
		if e.IsDir {
			dirs = append(dirs, e)
		} else {
			files = append(files, e)
		}
	}
	less := func(s []Entry) func(i, j int) bool {
		return func(i, j int) bool { return strings.ToLower(s[i].Name) < strings.ToLower(s[j].Name) }
	}
	sort.Slice(dirs, less(dirs))
	sort.Slice(files, less(files))
	entries = append(entries, dirs...)
	entries = append(entries, files...)
	prev := b.Dir
	b.Dir = abs
	b.Entries = entries
	b.Cursor, b.Offset = 0, 0
	// When going up, put the cursor on the directory we came from.
	if prev != "" && filepath.Dir(prev) == abs {
		for i, e := range entries {
			if e.Path == prev {
				b.Cursor = i
			}
		}
	}
}

// Reload re-reads the current directory keeping the cursor.
func (b *Browser) Reload() {
	cur := b.Cursor
	b.Load(b.Dir)
	if cur < len(b.Entries) {
		b.Cursor = cur
	}
}

// Current returns the entry under the cursor.
func (b *Browser) Current() (Entry, bool) {
	if b.Cursor < 0 || b.Cursor >= len(b.Entries) {
		return Entry{}, false
	}
	return b.Entries[b.Cursor], true
}

// Move moves the cursor by d entries.
func (b *Browser) Move(d int) {
	b.Cursor += d
	if b.Cursor >= len(b.Entries) {
		b.Cursor = len(b.Entries) - 1
	}
	if b.Cursor < 0 {
		b.Cursor = 0
	}
}

// Scroll adjusts Offset so the cursor is visible in a list of height h.
func (b *Browser) Scroll(h int) {
	if h <= 0 {
		return
	}
	if b.Cursor < b.Offset {
		b.Offset = b.Cursor
	}
	if b.Cursor >= b.Offset+h {
		b.Offset = b.Cursor - h + 1
	}
	if b.Offset < 0 {
		b.Offset = 0
	}
}

// Enter opens the directory under the cursor. It returns false if the entry
// is not a directory.
func (b *Browser) Enter() bool {
	e, ok := b.Current()
	if !ok || !e.IsDir {
		return false
	}
	b.Load(e.Path)
	return true
}

// Up goes to the parent directory.
func (b *Browser) Up() {
	if b.Dir != "/" {
		b.Load(filepath.Dir(b.Dir))
	}
}

// Toggle selects or deselects the entry under the cursor.
func (b *Browser) Toggle() {
	e, ok := b.Current()
	if !ok || e.Parent || (e.IsDir && !b.DirsOK) {
		return
	}
	if b.Selected[e.Path] {
		delete(b.Selected, e.Path)
		return
	}
	if !b.Multi {
		b.Selected = map[string]bool{}
	}
	b.Selected[e.Path] = true
}

// SelectAll selects every file (and directory if allowed) in the current
// directory, or clears the selection if everything is already selected.
func (b *Browser) SelectAll() {
	if !b.Multi {
		return
	}
	all := true
	for _, e := range b.Entries {
		if !e.Parent && (!e.IsDir || b.DirsOK) && !b.Selected[e.Path] {
			all = false
		}
	}
	for _, e := range b.Entries {
		if e.Parent || (e.IsDir && !b.DirsOK) {
			continue
		}
		if all {
			delete(b.Selected, e.Path)
		} else {
			b.Selected[e.Path] = true
		}
	}
}

// SelectedPaths returns the selection sorted. Paths nested inside another
// selected directory are dropped (they would be uploaded twice).
func (b *Browser) SelectedPaths() []string {
	var out []string
	for p := range b.Selected {
		out = append(out, p)
	}
	sort.Strings(out)
	var res []string
	for _, p := range out {
		nested := false
		for _, q := range out {
			if q != p && strings.HasPrefix(p, q+string(filepath.Separator)) {
				nested = true
				break
			}
		}
		if !nested {
			res = append(res, p)
		}
	}
	return res
}

// ToggleHidden shows or hides dot files.
func (b *Browser) ToggleHidden() {
	b.ShowHidden = !b.ShowHidden
	b.Reload()
}
