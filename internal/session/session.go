// Package session is the session manager: the model of saved SSH
// connections, their validation and persistence in sessions.yaml. Secrets
// are never stored here; see package credentials.
package session

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/ssh-manager/ssh-manager/internal/config"
)

// AuthMethod is how a session authenticates.
type AuthMethod string

// Authentication methods.
const (
	AuthPassword      AuthMethod = "password"
	AuthKey           AuthMethod = "key"
	AuthAgent         AuthMethod = "agent"
	AuthKeyPassphrase AuthMethod = "key_passphrase"
)

// AuthMethods lists methods in display order.
var AuthMethods = []AuthMethod{AuthPassword, AuthKey, AuthAgent, AuthKeyPassphrase}

// Label returns a human readable name.
func (a AuthMethod) Label() string {
	switch a {
	case AuthPassword:
		return "Password"
	case AuthKey:
		return "Private key"
	case AuthAgent:
		return "SSH agent"
	case AuthKeyPassphrase:
		return "Key + passphrase"
	}
	return string(a)
}

// Session is a saved SSH connection.
type Session struct {
	ID               string
	Name             string
	Host             string
	Port             int
	User             string
	Auth             AuthMethod
	KeyPath          string
	RememberPassword bool
}

// NewID returns a random session identifier.
func NewID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// Validate checks the session fields. Host and user names are restricted so
// that they can never be interpreted as command line options or contain
// whitespace or control characters.
func (s *Session) Validate() error {
	if strings.TrimSpace(s.Name) == "" {
		return errors.New("session name is required")
	}
	if len(s.Name) > 128 {
		return errors.New("session name is too long")
	}
	if err := ValidateHost(s.Host); err != nil {
		return err
	}
	if s.Port < 1 || s.Port > 65535 {
		return errors.New("port must be between 1 and 65535")
	}
	if err := ValidateUser(s.User); err != nil {
		return err
	}
	switch s.Auth {
	case AuthPassword, AuthAgent:
	case AuthKey, AuthKeyPassphrase:
		if strings.TrimSpace(s.KeyPath) == "" {
			return errors.New("private key path is required for key authentication")
		}
		if hasControl(s.KeyPath) {
			return errors.New("key path contains control characters")
		}
	default:
		return fmt.Errorf("unknown authentication method %q", s.Auth)
	}
	return nil
}

func hasControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// ValidateHost checks a host name or IP address.
func ValidateHost(h string) error {
	if h == "" {
		return errors.New("hostname is required")
	}
	if len(h) > 253 {
		return errors.New("hostname is too long")
	}
	if strings.HasPrefix(h, "-") {
		return errors.New("hostname must not start with '-'")
	}
	for _, r := range h {
		ok := r == '.' || r == '-' || r == '_' || r == ':' || r == '%' || r == '[' || r == ']' ||
			(r < 0x80 && (unicode.IsLetter(r) || unicode.IsDigit(r)))
		if !ok {
			return fmt.Errorf("hostname contains invalid character %q", r)
		}
	}
	return nil
}

// ValidateUser checks a user name (may be empty: ssh uses the local user
// or ~/.ssh/config).
func ValidateUser(u string) error {
	if u == "" {
		return nil
	}
	if len(u) > 64 {
		return errors.New("username is too long")
	}
	if strings.HasPrefix(u, "-") {
		return errors.New("username must not start with '-'")
	}
	for _, r := range u {
		if unicode.IsSpace(r) || unicode.IsControl(r) || r == '@' || r == ':' || r == '/' {
			return fmt.Errorf("username contains invalid character %q", r)
		}
	}
	return nil
}

// Endpoint returns "user@host" for display.
func (s *Session) Endpoint() string {
	if s.User != "" {
		return s.User + "@" + s.Host
	}
	return s.Host
}

// Store holds saved sessions and persists them.
type Store struct {
	mu       sync.Mutex
	path     string
	sessions []*Session
}

// NewStore creates a store backed by path.
func NewStore(path string) *Store { return &Store{path: path} }

// Load reads sessions.yaml. A missing file yields an empty list.
func (st *Store) Load() error {
	st.mu.Lock()
	defer st.mu.Unlock()
	data, err := os.ReadFile(st.path)
	if errors.Is(err, os.ErrNotExist) {
		st.sessions = nil
		return nil
	}
	if err != nil {
		return err
	}
	m, err := config.ParseYAML(data)
	if err != nil {
		return fmt.Errorf("%s: %w", st.path, err)
	}
	var out []*Session
	for i, it := range m.List("sessions") {
		sm, ok := it.(*config.Map)
		if !ok {
			return fmt.Errorf("%s: session %d is not a mapping", st.path, i+1)
		}
		s := &Session{
			ID:               sm.String("id", ""),
			Name:             sm.String("name", ""),
			Host:             sm.String("host", ""),
			Port:             sm.Int("port", 22),
			User:             sm.String("user", ""),
			Auth:             AuthMethod(sm.String("auth", string(AuthAgent))),
			KeyPath:          sm.String("key_path", ""),
			RememberPassword: sm.Bool("remember_password", false),
		}
		if s.ID == "" {
			s.ID = NewID()
		}
		if err := s.Validate(); err != nil {
			return fmt.Errorf("%s: session %q: %w", st.path, s.Name, err)
		}
		out = append(out, s)
	}
	st.sessions = out
	return nil
}

// Save writes sessions.yaml atomically.
func (st *Store) Save() error {
	st.mu.Lock()
	defer st.mu.Unlock()
	var w config.Writer
	w.Comment("ssh-manager saved sessions. Passwords are stored in the system keyring, never here.")
	w.Begin("sessions")
	for _, s := range st.sessions {
		w.Item()
		w.String("id", s.ID)
		w.String("name", s.Name)
		w.String("host", s.Host)
		w.Raw("port", strconv.Itoa(s.Port))
		w.String("user", s.User)
		w.String("auth", string(s.Auth))
		w.String("key_path", s.KeyPath)
		w.Raw("remember_password", s.RememberPassword)
		w.End()
	}
	w.End()
	return config.WriteFileAtomic(st.path, w.Bytes())
}

// All returns a copy of the session list.
func (st *Store) All() []*Session {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := make([]*Session, len(st.sessions))
	for i, s := range st.sessions {
		c := *s
		out[i] = &c
	}
	return out
}

// Get returns a copy of the session with the given ID.
func (st *Store) Get(id string) (*Session, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, s := range st.sessions {
		if s.ID == id {
			c := *s
			return &c, true
		}
	}
	return nil, false
}

// Put adds or replaces a session (by ID) and saves the store.
func (st *Store) Put(s *Session) error {
	if err := s.Validate(); err != nil {
		return err
	}
	c := *s
	st.mu.Lock()
	replaced := false
	for i, old := range st.sessions {
		if old.ID == s.ID {
			st.sessions[i] = &c
			replaced = true
			break
		}
	}
	if !replaced {
		st.sessions = append(st.sessions, &c)
	}
	st.mu.Unlock()
	return st.Save()
}

// Delete removes a session and saves the store.
func (st *Store) Delete(id string) error {
	st.mu.Lock()
	for i, s := range st.sessions {
		if s.ID == id {
			st.sessions = append(st.sessions[:i], st.sessions[i+1:]...)
			break
		}
	}
	st.mu.Unlock()
	return st.Save()
}

// Duplicate copies a session under a new ID and name, inserting it after
// the original.
func (st *Store) Duplicate(id string) (*Session, error) {
	st.mu.Lock()
	var dup *Session
	for i, s := range st.sessions {
		if s.ID == id {
			c := *s
			c.ID = NewID()
			c.Name = s.Name + " (copy)"
			c.RememberPassword = false
			st.sessions = append(st.sessions[:i+1], append([]*Session{&c}, st.sessions[i+1:]...)...)
			dup = &c
			break
		}
	}
	st.mu.Unlock()
	if dup == nil {
		return nil, errors.New("session not found")
	}
	cp := *dup
	return &cp, st.Save()
}
