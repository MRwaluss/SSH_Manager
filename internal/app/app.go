// Package app is the application core: it owns all UI state, runs the
// single-threaded event loop (input, connection events, transfers, timers)
// and draws the interface. Background goroutines never touch UI state
// directly; they send events to the loop.
package app

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ssh-manager/ssh-manager/internal/config"
	"github.com/ssh-manager/ssh-manager/internal/credentials"
	"github.com/ssh-manager/ssh-manager/internal/input"
	"github.com/ssh-manager/ssh-manager/internal/layout"
	"github.com/ssh-manager/ssh-manager/internal/scp"
	"github.com/ssh-manager/ssh-manager/internal/session"
	"github.com/ssh-manager/ssh-manager/internal/sshconn"
	"github.com/ssh-manager/ssh-manager/internal/tabs"
	"github.com/ssh-manager/ssh-manager/internal/tui"
)

// Options configure the application.
type Options struct {
	Paths config.Paths
	Exe   string // path of our own executable (askpass helper)
}

type msgKind int

const (
	msgInfo msgKind = iota
	msgWarn
	msgError
)

type statusMsg struct {
	text    string
	kind    msgKind
	expires time.Time
}

// Background events delivered to the loop.
type (
	evStatus struct {
		tabID string
		st    sshconn.Status
		msg   string
	}
	evPrompt struct {
		tabID   string
		session session.Session
		kind    sshconn.PromptKind
		prompt  string
		retry   bool
		reply   chan promptReply
		origin  string // "connection" or "transfer"
	}
	evNotice struct {
		text string
		kind msgKind
	}
	evTransfer struct{}
)

type promptReply struct {
	answer string
	ok     bool
}

// screen is the output side of the host terminal (an interface so that the
// application can be tested without a real terminal).
type screen interface {
	Render(c *tui.Canvas, cur tui.Cursor)
	Invalidate()
	WriteRaw(b []byte)
	Size() (w, h int)
}

// App is the application.
type App struct {
	opts   Options
	cfg    *config.Config
	km     config.Keymap
	state  config.State
	store  *session.Store
	creds  *credentials.Manager
	broker *sshconn.Server
	sshVer sshconn.Version
	xfer   *scp.Manager
	logger *log.Logger

	host   screen
	canvas *tui.Canvas
	W, H   int

	tabs      tabs.Manager
	lay       *layout.Manager
	nextTabID int

	modals  []modal
	cmdMode bool

	sidebarSel    int
	sidebarScroll int

	status statusMsg

	rawIn   chan []byte
	inbuf   []byte
	events  chan any
	wake    chan struct{}
	quit    bool
	dirty   bool
	lastDrw time.Time

	geo   geometry
	drag  dragState
	sel   selection
	clip  string
	click clickTracker

	hostMouseAny bool

	// guarded by promptMu: per-tab count of prompts answered from stored
	// secrets during the current connection attempt.
	promptMu     sync.Mutex
	autoAnswered map[string]map[sshconn.PromptKind]int
}

// Run starts the application and blocks until it exits.
func Run(opts Options) error {
	a, cleanup, err := newApp(opts)
	if err != nil {
		return err
	}
	defer cleanup()
	trueColor := tui.DetectTrueColor()
	switch strings.ToLower(a.cfg.TrueColor) {
	case "true", "yes", "on":
		trueColor = true
	case "false", "no", "off":
		trueColor = false
	}
	host, err := tui.OpenHost(trueColor)
	if err != nil {
		return err
	}
	restored := false
	restore := func() {
		if !restored {
			restored = true
			host.Close()
		}
	}
	defer restore()
	defer func() {
		if r := recover(); r != nil {
			restore()
			a.shutdown()
			panic(r)
		}
	}()
	a.attach(host)
	go a.readInput(host.Input())
	a.loop()
	a.shutdown()
	return nil
}

// newApp loads configuration and starts the background services. The
// returned cleanup function releases them.
func newApp(opts Options) (*App, func(), error) {
	if err := opts.Paths.Ensure(); err != nil {
		return nil, nil, fmt.Errorf("creating directories: %w", err)
	}
	var closers []func()
	cleanup := func() {
		for i := len(closers) - 1; i >= 0; i-- {
			closers[i]()
		}
	}
	logf, err := os.OpenFile(opts.Paths.LogFile(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	var logw io.Writer = io.Discard
	if err == nil {
		closers = append(closers, func() { logf.Close() })
		logw = logf
	}
	a := &App{
		opts:         opts,
		logger:       log.New(logw, "", log.LstdFlags),
		lay:          layout.New(),
		events:       make(chan any, 256),
		wake:         make(chan struct{}, 1),
		rawIn:        make(chan []byte, 64),
		autoAnswered: map[string]map[sshconn.PromptKind]int{},
	}
	cfg, cfgErr := config.Load(opts.Paths.ConfigFile())
	a.cfg = cfg
	a.km = cfg.BuildKeymap()
	if cfgErr == nil {
		if _, err := os.Stat(opts.Paths.ConfigFile()); errors.Is(err, os.ErrNotExist) {
			cfg.Save(opts.Paths.ConfigFile()) // write defaults for discoverability
		}
	}
	a.state = config.LoadState(opts.Paths.StateFile())
	a.store = session.NewStore(opts.Paths.SessionsFile())
	storeErr := a.store.Load()
	a.creds = credentials.NewManager(credentials.NewSecretTool())

	ver, verErr := sshconn.DetectVersion()
	if verErr != nil {
		cleanup()
		return nil, nil, verErr
	}
	if !ver.AtLeast(8, 4) {
		cleanup()
		return nil, nil, fmt.Errorf("OpenSSH 8.4 or newer is required (found %s)", ver.Raw)
	}
	a.sshVer = ver
	a.broker, err = sshconn.NewServer(opts.Paths.RuntimeDir)
	if err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("askpass broker: %w", err)
	}
	closers = append(closers, a.broker.Close)
	a.xfer = scp.NewManager(a.broker, opts.Exe, func() { a.post(evTransfer{}) })
	a.cmdMode = true
	if cfgErr != nil {
		a.notify("Config: "+cfgErr.Error()+" (using defaults)", msgError)
	}
	if storeErr != nil {
		a.notify("Sessions: "+storeErr.Error(), msgError)
	}
	a.logger.Printf("started, %s", ver.Raw)
	return a, cleanup, nil
}

// attach connects the application to its output screen.
func (a *App) attach(s screen) {
	a.host = s
	a.W, a.H = s.Size()
	a.canvas = tui.NewCanvas(a.W, a.H)
}

func (a *App) readInput(in *os.File) {
	buf := make([]byte, 64*1024)
	for {
		n, err := in.Read(buf)
		if n > 0 {
			a.rawIn <- append([]byte(nil), buf[:n]...)
		}
		if err != nil {
			close(a.rawIn)
			return
		}
	}
}

// post delivers an event to the loop without blocking forever.
func (a *App) post(ev any) {
	select {
	case a.events <- ev:
	case <-time.After(5 * time.Second):
	}
}

func (a *App) poke() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

const frameInterval = 16 * time.Millisecond

func (a *App) loop() {
	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	term := make(chan os.Signal, 1)
	signal.Notify(term, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT)
	defer signal.Stop(winch)
	defer signal.Stop(term)

	escTimer := time.NewTimer(time.Hour)
	escTimer.Stop()
	frameTimer := time.NewTimer(time.Hour)
	frameTimer.Stop()
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()

	a.dirty = true
	a.render()
	for !a.quit {
		select {
		case b, ok := <-a.rawIn:
			if !ok {
				a.quit = true
				break
			}
			a.inbuf = append(a.inbuf, b...)
			a.processInput(false)
			if len(a.inbuf) > 0 {
				escTimer.Reset(30 * time.Millisecond)
			}
		case <-escTimer.C:
			a.processInput(true)
		case <-a.wake:
			a.dirty = true
		case ev := <-a.events:
			a.handleEvent(ev)
		case <-winch:
			a.W, a.H = a.host.Size()
			a.canvas = tui.NewCanvas(a.W, a.H)
			a.host.Invalidate()
			a.dirty = true
		case <-term:
			a.quit = true
		case <-tick.C:
			if a.status.text != "" && time.Now().After(a.status.expires) {
				a.status = statusMsg{}
				a.dirty = true
			}
			if a.xfer.Active() > 0 {
				a.dirty = true
			}
		case <-frameTimer.C:
		}
		if a.dirty && !a.quit {
			if since := time.Since(a.lastDrw); since >= frameInterval {
				a.render()
			} else {
				frameTimer.Reset(frameInterval - since)
			}
		}
	}
}

func (a *App) processInput(final bool) {
	evs, n := input.Parse(a.inbuf, final)
	a.inbuf = a.inbuf[n:]
	if final && len(a.inbuf) > 0 && len(a.inbuf) < 1<<20 && n == 0 {
		// An unterminated bracketed paste: keep waiting.
		return
	}
	for _, ev := range evs {
		switch e := ev.(type) {
		case input.KeyEvent:
			a.handleKey(e)
		case input.MouseEvent:
			a.handleMouse(e)
		case input.PasteEvent:
			a.handlePaste(e.Text)
		}
		a.dirty = true
	}
}

func (a *App) render() {
	a.draw()
	a.lastDrw = time.Now()
	a.dirty = false
}

func (a *App) handleEvent(ev any) {
	a.dirty = true
	switch e := ev.(type) {
	case evStatus:
		a.onStatus(e)
	case evPrompt:
		a.openPrompt(e)
	case evNotice:
		a.notify(e.text, e.kind)
	case evTransfer:
	}
}

func (a *App) notify(text string, kind msgKind) {
	d := 6 * time.Second
	if kind == msgError {
		d = 12 * time.Second
		a.logger.Printf("error: %s", text)
	}
	a.status = statusMsg{text: text, kind: kind, expires: time.Now().Add(d)}
	a.dirty = true
}

// ---- modals ----

type modal interface {
	draw(a *App, c *tui.Canvas)
	key(a *App, k input.KeyEvent)
	mouse(a *App, m input.MouseEvent)
	paste(a *App, text string)
}

func (a *App) pushModal(m modal) {
	a.modals = append(a.modals, m)
	a.drag = dragState{}
	a.dirty = true
}

func (a *App) closeModal(m modal) {
	for i, x := range a.modals {
		if x == m {
			a.modals = append(a.modals[:i], a.modals[i+1:]...)
			break
		}
	}
	a.dirty = true
}

func (a *App) topModal() modal {
	if len(a.modals) == 0 {
		return nil
	}
	return a.modals[len(a.modals)-1]
}

// ---- shutdown ----

func (a *App) shutdown() {
	a.saveState()
	a.saveConfig()
	a.xfer.CancelAll()
	for _, t := range a.tabs.All() {
		if t.Conn != nil {
			t.Conn.Stop()
		}
	}
	for _, t := range a.tabs.All() {
		if t.Conn != nil {
			t.Conn.WaitStopped(2 * time.Second)
		}
	}
	a.logger.Printf("exit")
}

func (a *App) saveConfig() {
	if err := a.cfg.Save(a.opts.Paths.ConfigFile()); err != nil {
		a.logger.Printf("saving config: %v", err)
	}
}

func (a *App) saveState() {
	ls := config.LayoutState{Kind: string(a.lay.Kind), RatioX: a.lay.RatioX, RatioY: a.lay.RatioY}
	for _, id := range a.lay.Panes {
		sid := ""
		if t := a.tabs.ByID(id); t != nil {
			sid = t.Session.ID
		}
		ls.Sessions = append(ls.Sessions, sid)
	}
	a.state.Layout = ls
	if err := config.SaveState(a.opts.Paths.StateFile(), a.state); err != nil {
		a.logger.Printf("saving state: %v", err)
	}
}
