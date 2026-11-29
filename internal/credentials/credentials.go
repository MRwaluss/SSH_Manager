// Package credentials is the credential storage: secrets (passwords and key
// passphrases) are kept in the system keyring through the freedesktop
// Secret Service API (libsecret's secret-tool), never in configuration
// files or logs. When no keyring is available nothing is persisted.
package credentials

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Kind is the type of a stored secret.
type Kind string

// Secret kinds.
const (
	Password   Kind = "password"
	Passphrase Kind = "passphrase"
)

// ErrUnavailable is returned when no secure storage is available.
var ErrUnavailable = errors.New("secure credential storage (Secret Service) is not available")

// Backend is a persistent secret store.
type Backend interface {
	// Check reports whether the backend can be used.
	Check() error
	Get(sessionID string, kind Kind) (string, bool, error)
	Set(sessionID, label string, kind Kind, secret string) error
	Delete(sessionID string, kind Kind) error
}

// SecretTool implements Backend with the secret-tool command line client
// of libsecret. Secrets are passed through pipes, never on the command line
// or in the environment.
type SecretTool struct {
	Path    string
	Timeout time.Duration

	once     sync.Once
	checkErr error
}

// NewSecretTool locates secret-tool in PATH.
func NewSecretTool() *SecretTool {
	p, _ := exec.LookPath("secret-tool")
	return &SecretTool{Path: p, Timeout: 60 * time.Second}
}

const appAttr = "ssh-manager"

func (s *SecretTool) run(stdin string, args ...string) (string, string, error) {
	if s.Path == "" {
		return "", "", ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.Path, args...)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	if ctx.Err() != nil {
		return "", "", fmt.Errorf("secret-tool timed out")
	}
	return out.String(), strings.TrimSpace(errb.String()), err
}

// Check probes the Secret Service once.
func (s *SecretTool) Check() error {
	s.once.Do(func() {
		if s.Path == "" {
			s.checkErr = fmt.Errorf("%w: secret-tool not found (install libsecret-tools and a keyring such as gnome-keyring or KeePassXC)", ErrUnavailable)
			return
		}
		if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
			if _, err := os.Stat(fmt.Sprintf("/run/user/%d/bus", os.Getuid())); err != nil {
				s.checkErr = fmt.Errorf("%w: no D-Bus session bus", ErrUnavailable)
				return
			}
		}
		// Look up a secret that never exists: exit status 1 with no error
		// output means the service answered.
		_, stderr, err := s.run("", "lookup", "application", appAttr, "probe", "probe")
		if err != nil && stderr != "" {
			s.checkErr = fmt.Errorf("%w: %s", ErrUnavailable, firstLine(stderr))
			return
		}
		var ee *exec.ExitError
		if err != nil && !errors.As(err, &ee) {
			s.checkErr = fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
	})
	return s.checkErr
}

func firstLine(s string) string {
	l, _, _ := strings.Cut(s, "\n")
	return l
}

// Get looks up a secret.
func (s *SecretTool) Get(sessionID string, kind Kind) (string, bool, error) {
	if err := s.Check(); err != nil {
		return "", false, err
	}
	out, stderr, err := s.run("", "lookup", "application", appAttr, "session", sessionID, "kind", string(kind))
	if err != nil {
		if stderr != "" {
			return "", false, errors.New(firstLine(stderr))
		}
		return "", false, nil // not found
	}
	return out, true, nil
}

// Set stores a secret.
func (s *SecretTool) Set(sessionID, label string, kind Kind, secret string) error {
	if err := s.Check(); err != nil {
		return err
	}
	_, stderr, err := s.run(secret, "store", "--label="+label,
		"application", appAttr, "session", sessionID, "kind", string(kind))
	if err != nil {
		if stderr != "" {
			return errors.New(firstLine(stderr))
		}
		return err
	}
	return nil
}

// Delete removes a secret (missing secrets are not an error).
func (s *SecretTool) Delete(sessionID string, kind Kind) error {
	if err := s.Check(); err != nil {
		return err
	}
	_, stderr, err := s.run("", "clear", "application", appAttr, "session", sessionID, "kind", string(kind))
	if err != nil && stderr != "" {
		return errors.New(firstLine(stderr))
	}
	return nil
}

// Manager combines the persistent backend with an in-memory cache used for
// secrets the user entered during this run but chose not to (or could not)
// persist. The memory cache is never written anywhere.
type Manager struct {
	backend Backend
	mu      sync.Mutex
	mem     map[string]string
}

// NewManager creates a manager on top of backend.
func NewManager(b Backend) *Manager {
	return &Manager{backend: b, mem: map[string]string{}}
}

func memKey(id string, k Kind) string { return id + "\x00" + string(k) }

// Available reports whether persistent storage can be used.
func (m *Manager) Available() error { return m.backend.Check() }

// Lookup returns a secret from memory or the keyring.
func (m *Manager) Lookup(id string, k Kind) (string, bool) {
	m.mu.Lock()
	v, ok := m.mem[memKey(id, k)]
	m.mu.Unlock()
	if ok {
		return v, true
	}
	if m.backend.Check() != nil {
		return "", false
	}
	v, ok, err := m.backend.Get(id, k)
	if err != nil || !ok {
		return "", false
	}
	return v, true
}

// Remember keeps a secret in memory for this run only.
func (m *Manager) Remember(id string, k Kind, secret string) {
	m.mu.Lock()
	m.mem[memKey(id, k)] = secret
	m.mu.Unlock()
}

// Forget drops a secret from memory.
func (m *Manager) Forget(id string, k Kind) {
	m.mu.Lock()
	delete(m.mem, memKey(id, k))
	m.mu.Unlock()
}

// Store persists a secret in the keyring (and memory). It returns
// ErrUnavailable (wrapped) if no keyring can be used; in that case the
// secret is only kept in memory.
func (m *Manager) Store(id, label string, k Kind, secret string) error {
	m.Remember(id, k, secret)
	if err := m.backend.Check(); err != nil {
		return err
	}
	return m.backend.Set(id, label, k, secret)
}

// Delete removes a secret from memory and the keyring.
func (m *Manager) Delete(id string, k Kind) error {
	m.Forget(id, k)
	if m.backend.Check() != nil {
		return nil
	}
	return m.backend.Delete(id, k)
}

// DeleteAll removes all secrets of a session.
func (m *Manager) DeleteAll(id string) error {
	var errs []error
	for _, k := range []Kind{Password, Passphrase} {
		if err := m.Delete(id, k); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
