// Package scp is the SCP transfer manager. Uploads run the native scp
// client on a PTY in background goroutines (one transfer never blocks the
// UI or other sessions), reusing the authenticated control connection of
// the target session when available. Progress is parsed from scp's progress
// meter. Arguments are passed directly to exec (no shell), so paths with
// spaces and special characters are safe.
package scp

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ssh-manager/ssh-manager/internal/pty"
	"github.com/ssh-manager/ssh-manager/internal/session"
	"github.com/ssh-manager/ssh-manager/internal/sshconn"
)

// State of a transfer.
type State int

// Transfer states.
const (
	Queued State = iota
	Running
	Done
	Failed
	Cancelled
)

func (s State) String() string {
	return [...]string{"queued", "running", "done", "failed", "cancelled"}[s]
}

// Finished reports whether the transfer is over.
func (s State) Finished() bool { return s >= Done }

// Spec describes an upload.
type Spec struct {
	TabID       string
	Session     session.Session
	ControlPath string // live control socket of the target session ("" = authenticate)
	SFTP        bool   // use scp -s (SFTP protocol)
	Items       []string
	RemoteDir   string
	Prompts     sshconn.Handler // answers authentication prompts
}

// Info is a snapshot of a transfer for display.
type Info struct {
	ID          int
	Target      string
	RemoteDir   string
	Items       int
	State       State
	Current     string
	Total, Done int64
	Speed       float64 // bytes per second
	Err         string
	Started     time.Time
	Finished    time.Time
}

// Percent returns the completion percentage.
func (i Info) Percent() float64 {
	if i.Total <= 0 {
		if i.State == Done {
			return 100
		}
		return 0
	}
	p := float64(i.Done) / float64(i.Total) * 100
	if p > 100 {
		p = 100
	}
	return p
}

type transfer struct {
	spec Spec
	mu   sync.Mutex
	info Info

	cancelOnce sync.Once
	cancel     chan struct{}
}

// Manager runs transfers.
type Manager struct {
	broker   *sshconn.Server
	exe      string
	onUpdate func()

	mu     sync.Mutex
	list   []*transfer
	nextID int
}

// NewManager creates a manager. onUpdate is called (from background
// goroutines, rate limited) whenever progress changes.
func NewManager(broker *sshconn.Server, exe string, onUpdate func()) *Manager {
	return &Manager{broker: broker, exe: exe, onUpdate: onUpdate}
}

// Start queues and starts an upload.
func (m *Manager) Start(spec Spec) int {
	m.mu.Lock()
	m.nextID++
	t := &transfer{spec: spec, cancel: make(chan struct{})}
	t.info = Info{ID: m.nextID, Target: spec.Session.Name, RemoteDir: spec.RemoteDir, Items: len(spec.Items), State: Queued, Started: time.Now()}
	m.list = append(m.list, t)
	m.mu.Unlock()
	go m.run(t)
	return t.info.ID
}

// List returns snapshots of all transfers, newest last.
func (m *Manager) List() []Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Info, len(m.list))
	for i, t := range m.list {
		t.mu.Lock()
		out[i] = t.info
		t.mu.Unlock()
	}
	return out
}

// Active returns the number of unfinished transfers.
func (m *Manager) Active() int {
	n := 0
	for _, i := range m.List() {
		if !i.State.Finished() {
			n++
		}
	}
	return n
}

// Cancel stops a transfer.
func (m *Manager) Cancel(id int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.list {
		if t.info.ID == id {
			t.cancelOnce.Do(func() { close(t.cancel) })
		}
	}
}

// CancelAll stops all transfers (used on exit).
func (m *Manager) CancelAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.list {
		t.cancelOnce.Do(func() { close(t.cancel) })
	}
}

// ClearFinished removes finished transfers from the list.
func (m *Manager) ClearFinished() {
	m.mu.Lock()
	defer m.mu.Unlock()
	var keep []*transfer
	for _, t := range m.list {
		t.mu.Lock()
		fin := t.info.State.Finished()
		t.mu.Unlock()
		if !fin {
			keep = append(keep, t)
		}
	}
	m.list = keep
}

func (m *Manager) notify() {
	if m.onUpdate != nil {
		m.onUpdate()
	}
}

func (t *transfer) update(f func(*Info)) {
	t.mu.Lock()
	f(&t.info)
	t.mu.Unlock()
}

type fileSize struct {
	name string
	size int64
	used bool
}

// itemSizes walks a local path and returns its total size and the sizes of
// the regular files it contains.
func itemSizes(p string) (int64, []*fileSize, bool, error) {
	st, err := os.Stat(p)
	if err != nil {
		return 0, nil, false, err
	}
	if !st.IsDir() {
		return st.Size(), []*fileSize{{name: filepath.Base(p), size: st.Size()}}, false, nil
	}
	var total int64
	var files []*fileSize
	err = filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable entries are reported by scp itself
		}
		if d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				total += info.Size()
				files = append(files, &fileSize{name: d.Name(), size: info.Size()})
			}
		}
		return nil
	})
	return total, files, true, err
}

func (m *Manager) run(t *transfer) {
	var total int64
	type item struct {
		path  string
		size  int64
		files []*fileSize
		dir   bool
	}
	var items []item
	for _, p := range t.spec.Items {
		sz, files, dir, err := itemSizes(p)
		if err != nil {
			t.update(func(i *Info) { i.State, i.Err, i.Finished = Failed, err.Error(), time.Now() })
			m.notify()
			return
		}
		total += sz
		items = append(items, item{p, sz, files, dir})
	}
	t.update(func(i *Info) { i.Total, i.State = total, Running })
	m.notify()

	var base int64
	for _, it := range items {
		select {
		case <-t.cancel:
			t.update(func(i *Info) { i.State, i.Finished = Cancelled, time.Now() })
			m.notify()
			return
		default:
		}
		err := m.runOne(t, it.path, it.dir, it.files, base)
		if err != nil {
			select {
			case <-t.cancel:
				t.update(func(i *Info) { i.State, i.Finished = Cancelled, time.Now() })
			default:
				t.update(func(i *Info) { i.State, i.Err, i.Finished = Failed, err.Error(), time.Now() })
			}
			m.notify()
			return
		}
		base += it.size
		t.update(func(i *Info) { i.Done = base })
	}
	t.update(func(i *Info) {
		i.State, i.Finished, i.Done, i.Current = Done, time.Now(), total, ""
	})
	m.notify()
}

var meterRe = regexp.MustCompile(`^(.*?)\s+(\d{1,3})%\s+(\S+)\s+(\S+/s)\s*(.*)$`)

// Progress is one parsed progress meter line.
type Progress struct {
	File    string
	Percent int
}

// ParseMeter parses one line of scp's progress meter.
func ParseMeter(line string) (Progress, bool) {
	m := meterRe.FindStringSubmatch(strings.TrimRight(line, " "))
	if m == nil {
		return Progress{}, false
	}
	pct, _ := strconv.Atoi(m[2])
	if pct > 100 {
		pct = 100
	}
	return Progress{File: strings.TrimSpace(m[1]), Percent: pct}, true
}

func (m *Manager) runOne(t *transfer, path string, dir bool, files []*fileSize, base int64) error {
	scpPath, err := exec.LookPath("scp")
	if err != nil {
		return fmt.Errorf("scp not found")
	}
	args := sshconn.SCPArgs(&t.spec.Session, t.spec.ControlPath, t.spec.SFTP, dir, []string{path}, t.spec.RemoteDir)
	cmd := exec.Command(scpPath, args...)
	tok := m.broker.Register(t.spec.Prompts)
	defer m.broker.Unregister(tok)
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if k == "SSH_ASKPASS" || k == "SSH_ASKPASS_REQUIRE" || k == sshconn.EnvSocket || k == sshconn.EnvToken {
			continue
		}
		env = append(env, kv)
	}
	cmd.Env = append(env, m.broker.Env(m.exe, tok)...)
	// scp only shows its progress meter on a terminal.
	proc, err := pty.Start(cmd, 24, 400)
	if err != nil {
		return err
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-t.cancel:
			proc.Signal(syscall.SIGTERM)
			time.Sleep(500 * time.Millisecond)
			proc.Signal(syscall.SIGKILL)
		case <-done:
		}
	}()

	var lastErr string
	var curName string
	var curSize, doneInItem int64
	lastTime := time.Now()
	var lastBytes int64 = base
	var speed float64
	lastNotify := time.Time{}
	lookup := func(name string) int64 {
		for _, f := range files {
			if !f.used && f.name == name {
				f.used = true
				return f.size
			}
		}
		for _, f := range files {
			if strings.HasPrefix(f.name, strings.TrimSuffix(name, "…")) && !f.used {
				f.used = true
				return f.size
			}
		}
		return 0
	}
	handleLine := func(line string) {
		line = strings.TrimSpace(stripANSI(line))
		if line == "" {
			return
		}
		p, ok := ParseMeter(line)
		if !ok {
			lastErr = line
			return
		}
		if p.File != curName {
			doneInItem += curSize
			curName = p.File
			curSize = lookup(p.File)
		}
		cur := base + doneInItem + curSize*int64(p.Percent)/100
		now := time.Now()
		if dt := now.Sub(lastTime).Seconds(); dt >= 0.25 {
			inst := float64(cur-lastBytes) / dt
			if speed == 0 {
				speed = inst
			} else {
				speed = 0.6*speed + 0.4*inst
			}
			lastTime, lastBytes = now, cur
		}
		name := p.File
		t.update(func(i *Info) { i.Current, i.Done, i.Speed = name, cur, speed })
		if now.Sub(lastNotify) > 100*time.Millisecond {
			lastNotify = now
			m.notify()
		}
	}
	buf := make([]byte, 8192)
	var pending bytes.Buffer
	for {
		n, rerr := proc.Master.Read(buf)
		if n > 0 {
			pending.Write(buf[:n])
			for {
				data := pending.Bytes()
				idx := bytes.IndexAny(data, "\r\n")
				if idx < 0 {
					break
				}
				line := string(data[:idx])
				pending.Next(idx + 1)
				handleLine(line)
			}
		}
		if rerr != nil {
			break
		}
	}
	handleLine(pending.String())
	werr := proc.Wait()
	close(done)
	proc.Close()
	select {
	case <-t.cancel:
		return fmt.Errorf("cancelled")
	default:
	}
	if code := proc.ExitCode(); code != 0 {
		if lastErr != "" {
			return fmt.Errorf("%s", lastErr)
		}
		if werr != nil {
			return werr
		}
		return fmt.Errorf("scp exited with status %d", code)
	}
	return nil
}

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

func stripANSI(s string) string { return ansiRe.ReplaceAllString(s, "") }

// FormatBytes formats a byte count with binary units.
func FormatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit && exp < 5; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
