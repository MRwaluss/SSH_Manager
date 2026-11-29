// Package pty implements the PTY manager: allocation of Unix pseudo
// terminals through /dev/ptmx, starting child processes on them and
// propagating window size changes. It only depends on the standard library.
package pty

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"unsafe"
)

// Winsize mirrors struct winsize from <termios.h>.
type Winsize struct {
	Rows uint16
	Cols uint16
	X    uint16
	Y    uint16
}

func ioctl(fd, req, arg uintptr) error {
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, arg)
	if e != 0 {
		return e
	}
	return nil
}

// Open allocates a new master/slave pseudo terminal pair.
func Open() (master *os.File, slave *os.File, err error) {
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("open /dev/ptmx: %w", err)
	}
	var unlock int32
	if err := ioctl(m.Fd(), syscall.TIOCSPTLCK, uintptr(unsafe.Pointer(&unlock))); err != nil {
		m.Close()
		return nil, nil, fmt.Errorf("unlockpt: %w", err)
	}
	var n uint32
	if err := ioctl(m.Fd(), syscall.TIOCGPTN, uintptr(unsafe.Pointer(&n))); err != nil {
		m.Close()
		return nil, nil, fmt.Errorf("ptsname: %w", err)
	}
	name := "/dev/pts/" + strconv.Itoa(int(n))
	s, err := os.OpenFile(name, os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		m.Close()
		return nil, nil, fmt.Errorf("open %s: %w", name, err)
	}
	return m, s, nil
}

// SetSize sets the window size of the terminal referred to by f.
func SetSize(f *os.File, rows, cols int) error {
	if rows < 1 {
		rows = 1
	}
	if cols < 1 {
		cols = 1
	}
	ws := Winsize{Rows: uint16(rows), Cols: uint16(cols)}
	return ioctl(f.Fd(), syscall.TIOCSWINSZ, uintptr(unsafe.Pointer(&ws)))
}

// GetSize returns the window size of the terminal referred to by fd.
func GetSize(fd uintptr) (rows, cols int, err error) {
	var ws Winsize
	if err := ioctl(fd, syscall.TIOCGWINSZ, uintptr(unsafe.Pointer(&ws))); err != nil {
		return 0, 0, err
	}
	return int(ws.Rows), int(ws.Cols), nil
}

// Process is a child process attached to a PTY.
type Process struct {
	Master *os.File
	Cmd    *exec.Cmd

	waitOnce sync.Once
	waitErr  error
	done     chan struct{}
	closeMu  sync.Mutex
	closed   bool
}

// Start runs cmd with the slave side of a new PTY as its controlling
// terminal (stdin, stdout and stderr), in a new session.
func Start(cmd *exec.Cmd, rows, cols int) (*Process, error) {
	m, s, err := Open()
	if err != nil {
		return nil, err
	}
	if err := SetSize(m, rows, cols); err != nil {
		m.Close()
		s.Close()
		return nil, err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = s, s, s
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setsid = true
	cmd.SysProcAttr.Setctty = true
	cmd.SysProcAttr.Ctty = 0
	if err := cmd.Start(); err != nil {
		m.Close()
		s.Close()
		return nil, err
	}
	// The child owns its copy of the slave now.
	s.Close()
	p := &Process{Master: m, Cmd: cmd, done: make(chan struct{})}
	go func() {
		p.waitOnce.Do(func() { p.waitErr = cmd.Wait() })
		close(p.done)
	}()
	return p, nil
}

// Resize propagates a new window size to the child (SIGWINCH is delivered by
// the kernel).
func (p *Process) Resize(rows, cols int) error {
	p.closeMu.Lock()
	defer p.closeMu.Unlock()
	if p.closed {
		return errors.New("pty closed")
	}
	return SetSize(p.Master, rows, cols)
}

// Done is closed when the child has exited.
func (p *Process) Done() <-chan struct{} { return p.done }

// Wait waits for the child to exit and returns its exit error.
func (p *Process) Wait() error {
	<-p.done
	return p.waitErr
}

// ExitCode returns the exit status, or -1 if it is not known. Only valid
// after Done is closed.
func (p *Process) ExitCode() int {
	if p.Cmd.ProcessState == nil {
		return -1
	}
	return p.Cmd.ProcessState.ExitCode()
}

// Signal sends sig to the child's whole process group.
func (p *Process) Signal(sig syscall.Signal) {
	if p.Cmd.Process == nil {
		return
	}
	// The child is a session (and process group) leader.
	_ = syscall.Kill(-p.Cmd.Process.Pid, sig)
}

// Close terminates the child (SIGHUP, then SIGKILL if it lingers) and
// releases the master side of the PTY.
func (p *Process) Close() {
	p.closeMu.Lock()
	if p.closed {
		p.closeMu.Unlock()
		return
	}
	p.closed = true
	p.closeMu.Unlock()
	select {
	case <-p.done:
	default:
		p.Signal(syscall.SIGHUP)
		p.Signal(syscall.SIGTERM)
		go func() {
			select {
			case <-p.done:
			case <-afterSeconds(3):
				p.Signal(syscall.SIGKILL)
			}
		}()
	}
	p.Master.Close()
}
