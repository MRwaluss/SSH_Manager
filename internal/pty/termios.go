package pty

import (
	"syscall"
	"time"
	"unsafe"
)

func afterSeconds(n int) <-chan time.Time { return time.After(time.Duration(n) * time.Second) }

// State is a saved terminal mode.
type State struct {
	t syscall.Termios
}

// GetState returns the current termios settings of fd.
func GetState(fd uintptr) (*State, error) {
	var t syscall.Termios
	if err := ioctl(fd, syscall.TCGETS, uintptr(unsafe.Pointer(&t))); err != nil {
		return nil, err
	}
	return &State{t: t}, nil
}

// Restore applies a previously saved state.
func Restore(fd uintptr, s *State) error {
	if s == nil {
		return nil
	}
	t := s.t
	return ioctl(fd, syscall.TCSETS, uintptr(unsafe.Pointer(&t)))
}

// MakeRaw puts fd into raw mode (cfmakeraw semantics) and returns the
// previous state.
func MakeRaw(fd uintptr) (*State, error) {
	old, err := GetState(fd)
	if err != nil {
		return nil, err
	}
	t := old.t
	t.Iflag &^= syscall.IGNBRK | syscall.BRKINT | syscall.PARMRK | syscall.ISTRIP | syscall.INLCR | syscall.IGNCR | syscall.ICRNL | syscall.IXON
	t.Oflag &^= syscall.OPOST
	t.Lflag &^= syscall.ECHO | syscall.ECHONL | syscall.ICANON | syscall.ISIG | syscall.IEXTEN
	t.Cflag &^= syscall.CSIZE | syscall.PARENB
	t.Cflag |= syscall.CS8
	t.Cc[syscall.VMIN] = 1
	t.Cc[syscall.VTIME] = 0
	if err := ioctl(fd, syscall.TCSETS, uintptr(unsafe.Pointer(&t))); err != nil {
		return nil, err
	}
	return old, nil
}

// IsTerminal reports whether fd refers to a terminal.
func IsTerminal(fd uintptr) bool {
	_, err := GetState(fd)
	return err == nil
}
