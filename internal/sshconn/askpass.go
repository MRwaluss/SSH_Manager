package sshconn

import (
	"bufio"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Environment variables used between the application and its helpers.
const (
	EnvSocket = "SSHM_ASKPASS_SOCK"
	EnvToken  = "SSHM_ASKPASS_TOKEN"
)

// PromptKind classifies an askpass prompt.
type PromptKind int

// Prompt kinds.
const (
	PromptSecret     PromptKind = iota // generic hidden input (keyboard-interactive)
	PromptPassword                     // "user@host's password:"
	PromptPassphrase                   // "Enter passphrase for key ...:"
	PromptHostKey                      // "Are you sure you want to continue connecting (yes/no/[fingerprint])?"
	PromptConfirm                      // other yes/no confirmations (SSH_ASKPASS_PROMPT=confirm)
	PromptInfo                         // informational message (SSH_ASKPASS_PROMPT=none)
)

// ClassifyPrompt determines the prompt kind from the text and the
// SSH_ASKPASS_PROMPT hint provided by OpenSSH.
func ClassifyPrompt(prompt, hint string) PromptKind {
	lp := strings.ToLower(prompt)
	switch {
	case strings.Contains(lp, "continue connecting") || strings.Contains(lp, "(yes/no"):
		return PromptHostKey
	case hint == "none":
		return PromptInfo
	case hint == "confirm":
		return PromptConfirm
	case strings.Contains(lp, "passphrase"):
		return PromptPassphrase
	case strings.Contains(lp, "password"):
		return PromptPassword
	}
	return PromptSecret
}

// Request is sent by the askpass helper.
type Request struct {
	Token  string `json:"token"`
	Type   string `json:"type"` // "askpass" or "event"
	Prompt string `json:"prompt,omitempty"`
	Hint   string `json:"hint,omitempty"`
	Event  string `json:"event,omitempty"`
}

// Response is returned to the helper.
type Response struct {
	OK     bool   `json:"ok"`
	Answer string `json:"answer,omitempty"`
}

// Handler answers prompts for one registered client.
type Handler interface {
	// Ask is called for a prompt; it may block until the user answers. It
	// returns the answer and false if the user cancelled.
	Ask(kind PromptKind, prompt string) (string, bool)
	// Event receives notifications such as "connected".
	Event(name string)
}

// Server is the askpass broker: a Unix socket in a private directory that
// helper processes connect to. Each ssh/scp process gets its own random
// token which identifies its handler.
type Server struct {
	path string
	ln   net.Listener

	mu       sync.Mutex
	handlers map[string]Handler
	closed   bool
}

// NewServer listens on a socket inside dir (which must be private).
func NewServer(dir string) (*Server, error) {
	path := filepath.Join(dir, fmt.Sprintf("askpass-%d.sock", os.Getpid()))
	os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return nil, err
	}
	s := &Server{path: path, ln: ln, handlers: map[string]Handler{}}
	go s.serve()
	return s, nil
}

// Path returns the socket path.
func (s *Server) Path() string { return s.path }

// Register adds a handler and returns its token.
func (s *Server) Register(h Handler) string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	tok := hex.EncodeToString(b)
	s.mu.Lock()
	s.handlers[tok] = h
	s.mu.Unlock()
	return tok
}

// Unregister removes a handler.
func (s *Server) Unregister(tok string) {
	s.mu.Lock()
	delete(s.handlers, tok)
	s.mu.Unlock()
}

// Env returns the environment variables for an ssh/scp child.
func (s *Server) Env(exe, token string) []string {
	return []string{
		"SSH_ASKPASS=" + exe,
		"SSH_ASKPASS_REQUIRE=force",
		EnvSocket + "=" + s.path,
		EnvToken + "=" + token,
	}
}

// Close stops the server and removes the socket.
func (s *Server) Close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.ln.Close()
	os.Remove(s.path)
}

func (s *Server) lookup(tok string) Handler {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, h := range s.handlers {
		if subtle.ConstantTimeCompare([]byte(k), []byte(tok)) == 1 {
			return h
		}
	}
	return nil
}

func (s *Server) serve() {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handle(c)
	}
}

func (s *Server) handle(c net.Conn) {
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	r := bufio.NewReader(c)
	line, err := r.ReadBytes('\n')
	if err != nil {
		return
	}
	var req Request
	if err := json.Unmarshal(line, &req); err != nil {
		return
	}
	c.SetReadDeadline(time.Time{})
	h := s.lookup(req.Token)
	resp := Response{}
	if h != nil {
		switch req.Type {
		case "event":
			h.Event(req.Event)
			resp.OK = true
		case "askpass":
			ans, ok := h.Ask(ClassifyPrompt(req.Prompt, req.Hint), req.Prompt)
			resp.OK, resp.Answer = ok, ans
		}
	}
	data, _ := json.Marshal(resp)
	c.Write(append(data, '\n'))
}

func call(req Request) (Response, error) {
	sock := os.Getenv(EnvSocket)
	req.Token = os.Getenv(EnvToken)
	if sock == "" || req.Token == "" {
		return Response{}, errors.New("not running under ssh-manager")
	}
	c, err := net.Dial("unix", sock)
	if err != nil {
		return Response{}, err
	}
	defer c.Close()
	data, _ := json.Marshal(req)
	if _, err := c.Write(append(data, '\n')); err != nil {
		return Response{}, err
	}
	line, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil {
		return Response{}, err
	}
	var resp Response
	if err := json.Unmarshal(line, &resp); err != nil {
		return Response{}, err
	}
	return resp, nil
}

// IsAskpassInvocation reports whether the process was started by OpenSSH
// as SSH_ASKPASS helper.
func IsAskpassInvocation() bool {
	return os.Getenv(EnvSocket) != "" && os.Getenv(EnvToken) != "" && os.Getenv("SSH_ASKPASS_REQUIRE") != ""
}

// RunAskpass implements the askpass helper: it forwards the prompt to the
// application and prints the answer on stdout. It returns the exit code.
func RunAskpass(args []string) int {
	prompt := strings.Join(args, " ")
	resp, err := call(Request{Type: "askpass", Prompt: prompt, Hint: os.Getenv("SSH_ASKPASS_PROMPT")})
	if err != nil {
		fmt.Fprintln(os.Stderr, "ssh-manager askpass:", err)
		return 1
	}
	if !resp.OK {
		return 1
	}
	fmt.Fprintln(os.Stdout, resp.Answer)
	return 0
}

// RunNotify sends an event (e.g. "connected", used as LocalCommand).
func RunNotify(event string) int {
	if _, err := call(Request{Type: "event", Event: event}); err != nil {
		return 1
	}
	return 0
}
