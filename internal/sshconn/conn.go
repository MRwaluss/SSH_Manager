package sshconn

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ssh-manager/ssh-manager/internal/pty"
	"github.com/ssh-manager/ssh-manager/internal/session"
)

// Status is the state of a connection.
type Status int

// Connection states.
const (
	StatusDisconnected Status = iota
	StatusConnecting
	StatusConnected
	StatusError
)

func (s Status) String() string {
	switch s {
	case StatusConnecting:
		return "connecting"
	case StatusConnected:
		return "connected"
	case StatusError:
		return "error"
	}
	return "disconnected"
}

// Events receives connection notifications. Callbacks are invoked from
// background goroutines and must not block.
type Events interface {
	StatusChanged(c *Conn, st Status, msg string)
	Output(c *Conn) // new output was written to the sink
	Prompt(c *Conn, kind PromptKind, prompt string) (string, bool)
}

// Conn is one interactive SSH connection running on a PTY.
type Conn struct {
	ID      string
	Session session.Session

	sink   io.Writer // terminal emulator
	events Events
	broker *Server
	exe    string
	opts   Options

	mu        sync.Mutex
	status    Status
	msg       string
	proc      *pty.Process
	token     string
	userStop  bool
	everUp    bool
	writeCh   chan []byte
	stopWrite chan struct{}
	rows      int
	cols      int
}

// NewConn prepares a connection. sink receives all output.
func NewConn(id string, s session.Session, sink io.Writer, ev Events, broker *Server, exe string, opts Options) *Conn {
	return &Conn{ID: id, Session: s, sink: sink, events: ev, broker: broker, exe: exe, opts: opts}
}

// Status returns the current state and message.
func (c *Conn) Status() (Status, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status, c.msg
}

// ControlPath returns the control socket path if the master connection is
// up, or "".
func (c *Conn) ControlPath() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.status != StatusConnected || c.opts.ControlPath == "" {
		return ""
	}
	if st, err := os.Stat(c.opts.ControlPath); err != nil || st.Mode()&os.ModeSocket == 0 {
		return ""
	}
	return c.opts.ControlPath
}

func (c *Conn) setStatus(st Status, msg string) {
	c.mu.Lock()
	if c.status == st && c.msg == msg {
		c.mu.Unlock()
		return
	}
	c.status, c.msg = st, msg
	if st == StatusConnected {
		c.everUp = true
	}
	c.mu.Unlock()
	c.events.StatusChanged(c, st, msg)
}

// handler adapts the askpass broker to this connection.
type handler struct{ c *Conn }

func (h handler) Ask(kind PromptKind, prompt string) (string, bool) {
	return h.c.events.Prompt(h.c, kind, prompt)
}

func (h handler) Event(name string) {
	if name == "connected" {
		h.c.setStatus(StatusConnected, "")
	}
}

// Start launches ssh. It is an error to start a running connection.
func (c *Conn) Start(rows, cols int) error {
	c.mu.Lock()
	if c.proc != nil {
		c.mu.Unlock()
		return errors.New("already running")
	}
	c.userStop = false
	c.everUp = false
	c.rows, c.cols = rows, cols
	c.mu.Unlock()

	sshPath, err := exec.LookPath("ssh")
	if err != nil {
		c.setStatus(StatusError, "ssh not found")
		return err
	}
	if c.opts.ControlPath != "" {
		os.Remove(c.opts.ControlPath) // stale socket from a crashed run
	}
	tok := c.broker.Register(handler{c})
	opts := c.opts
	opts.LocalCommand = ShellQuote(c.exe) + " __notify connected"
	cmd := exec.Command(sshPath, SSHArgs(&c.Session, opts)...)
	cmd.Env = childEnv(c.broker.Env(c.exe, tok))
	c.setStatus(StatusConnecting, "")
	if c.Session.Auth == session.AuthAgent && os.Getenv("SSH_AUTH_SOCK") == "" {
		fmt.Fprintf(c.sink, "\r\n\x1b[33mWarning: SSH_AUTH_SOCK is not set; agent authentication will likely fail.\x1b[0m\r\n")
	}
	proc, err := pty.Start(cmd, rows, cols)
	if err != nil {
		c.broker.Unregister(tok)
		c.setStatus(StatusError, err.Error())
		return err
	}
	c.mu.Lock()
	c.proc = proc
	c.token = tok
	c.writeCh = make(chan []byte, 256)
	c.stopWrite = make(chan struct{})
	wch, stop := c.writeCh, c.stopWrite
	c.mu.Unlock()

	go c.readLoop(proc)
	go c.writeLoop(proc, wch, stop)
	go c.watchControlSocket(proc)
	go c.wait(proc, tok, stop)
	return nil
}

// childEnv builds the environment for ssh: the user's environment without
// inherited askpass settings, plus terminal type and our askpass hooks.
func childEnv(extra []string) []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "SSH_ASKPASS", "SSH_ASKPASS_REQUIRE", EnvSocket, EnvToken, "TERM", "COLORTERM":
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "TERM=xterm-256color", "COLORTERM=truecolor")
	return append(env, extra...)
}

func (c *Conn) readLoop(p *pty.Process) {
	buf := make([]byte, 64*1024)
	for {
		n, err := p.Master.Read(buf)
		if n > 0 {
			c.sink.Write(buf[:n])
			c.events.Output(c)
		}
		if err != nil {
			return
		}
	}
}

func (c *Conn) writeLoop(p *pty.Process, ch chan []byte, stop chan struct{}) {
	for {
		select {
		case b := <-ch:
			for len(b) > 0 {
				n, err := p.Master.Write(b)
				if err != nil {
					return
				}
				b = b[n:]
			}
		case <-stop:
			return
		}
	}
}

// watchControlSocket is a fallback for detecting a successful login when
// LocalCommand is not executed (e.g. disabled by a Match block).
func (c *Conn) watchControlSocket(p *pty.Process) {
	if c.opts.ControlPath == "" {
		return
	}
	t := time.NewTicker(300 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-p.Done():
			return
		case <-t.C:
			if st, err := os.Stat(c.opts.ControlPath); err == nil && st.Mode()&os.ModeSocket != 0 {
				if s, _ := c.Status(); s == StatusConnecting {
					c.setStatus(StatusConnected, "")
				}
				return
			}
		}
	}
}

func (c *Conn) wait(p *pty.Process, tok string, stop chan struct{}) {
	err := p.Wait()
	// Give the reader a moment to drain the final output.
	time.Sleep(50 * time.Millisecond)
	p.Close()
	close(stop)
	c.broker.Unregister(tok)
	code := p.ExitCode()
	c.mu.Lock()
	userStop := c.userStop
	everUp := c.everUp
	c.mu.Unlock()
	var st Status
	var msg string
	switch {
	case userStop:
		st, msg = StatusDisconnected, "disconnected"
	case code == 255:
		st = StatusError
		if everUp {
			msg = "connection lost"
		} else {
			msg = "connection failed"
		}
	case err != nil && code < 0:
		st, msg = StatusError, err.Error()
	default:
		st, msg = StatusDisconnected, fmt.Sprintf("session ended (exit %d)", code)
	}
	color := "90"
	if st == StatusError {
		color = "31"
	}
	hint := ""
	if c.opts.Hint != "" {
		hint = " — " + c.opts.Hint
	}
	fmt.Fprintf(c.sink, "\r\n\x1b[0;%sm[ssh-manager] %s%s\x1b[0m\r\n", color, msg, hint)
	if c.opts.ControlPath != "" {
		os.Remove(c.opts.ControlPath)
	}
	// Publish the final state and mark the process gone atomically, so that
	// Running() == false implies Status() is final.
	c.mu.Lock()
	c.status, c.msg = st, msg
	c.proc = nil
	c.mu.Unlock()
	c.events.Output(c)
	c.events.StatusChanged(c, st, msg)
}

// PID returns the process ID of the running ssh client, or 0.
func (c *Conn) PID() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.proc == nil || c.proc.Cmd.Process == nil {
		return 0
	}
	return c.proc.Cmd.Process.Pid
}

// Running reports whether ssh is running.
func (c *Conn) Running() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.proc != nil
}

// Write sends input to the remote side. It never blocks the caller; input
// is dropped if the connection is not running.
func (c *Conn) Write(b []byte) {
	c.mu.Lock()
	ch := c.writeCh
	running := c.proc != nil
	c.mu.Unlock()
	if !running || len(b) == 0 {
		return
	}
	cp := append([]byte(nil), b...)
	select {
	case ch <- cp:
	default:
		// The remote side is not reading; drop rather than freeze the UI.
	}
}

// Resize changes the PTY window size.
func (c *Conn) Resize(rows, cols int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if rows == c.rows && cols == c.cols {
		return
	}
	c.rows, c.cols = rows, cols
	if c.proc != nil {
		c.proc.Resize(rows, cols)
	}
}

// Stop terminates the connection.
func (c *Conn) Stop() {
	c.mu.Lock()
	p := c.proc
	c.userStop = true
	c.mu.Unlock()
	if p != nil {
		p.Signal(syscall.SIGHUP)
		p.Close()
	}
}

// WaitStopped waits up to d for the process to exit.
func (c *Conn) WaitStopped(d time.Duration) {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if !c.Running() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}
