package sshconn

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ssh-manager/ssh-manager/internal/session"
)

// TestMain lets the test binary act as the askpass/notify helper, exactly
// like the real executable does.
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "__notify" {
		os.Exit(RunNotify(os.Args[2]))
	}
	if IsAskpassInvocation() && os.Getenv("SSHM_TEST_HELPER") == "1" {
		os.Exit(RunAskpass(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func TestParseVersion(t *testing.T) {
	v, err := ParseVersion("OpenSSH_8.9p1 Ubuntu-3ubuntu0.18, OpenSSL 3.0.2 15 Mar 2022")
	if err != nil || v.Major != 8 || v.Minor != 9 || !v.AtLeast(8, 7) || v.AtLeast(9, 0) {
		t.Fatalf("%+v %v", v, err)
	}
	if _, err := ParseVersion("garbage"); err == nil {
		t.Fatal("expected error")
	}
}

func TestSSHArgs(t *testing.T) {
	s := &session.Session{Host: "example.com", Port: 2222, User: "root", Auth: session.AuthKey, KeyPath: "/k/id 50%"}
	got := SSHArgs(s, Options{ControlPath: "/run/cm-1", LocalCommand: "'/usr/bin/x' __notify connected", ServerAlive: 15})
	want := []string{"-t", "-p", "2222", "-o", "BatchMode=no", "-o", "User=root",
		"-o", "IdentityFile=/k/id 50%%", "-o", "IdentitiesOnly=yes", "-o", "PreferredAuthentications=publickey",
		"-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=3",
		"-o", "ControlMaster=yes", "-o", "ControlPersist=no", "-o", "ControlPath=/run/cm-1",
		"-o", "PermitLocalCommand=yes", "-o", "LocalCommand='/usr/bin/x' __notify connected",
		"--", "example.com"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got\n%q\nwant\n%q", got, want)
	}
	for _, a := range got {
		if strings.Contains(a, "StrictHostKeyChecking") || strings.Contains(a, "UserKnownHostsFile") {
			t.Fatal("host key checking must not be altered")
		}
	}
}

func TestSCPArgs(t *testing.T) {
	s := &session.Session{Host: "fe80::1", Port: 22, User: "u", Auth: session.AuthPassword}
	got := SCPArgs(s, "", false, true, []string{"/tmp/a b", "rel:file"}, "dir with 'quote'")
	last := got[len(got)-1]
	if last != `[fe80::1]:'dir with '\''quote'\'''` {
		t.Fatalf("remote %q", last)
	}
	if got[len(got)-2] != "./rel:file" || got[len(got)-3] != "/tmp/a b" || got[len(got)-4] != "--" {
		t.Fatalf("args %q", got)
	}
	got = SCPArgs(s, "/cm", true, false, []string{"/x"}, "~/dir $(rm)")
	if got[len(got)-1] != "[fe80::1]:~/dir $(rm)" {
		t.Fatalf("sftp mode must pass the path verbatim: %q", got[len(got)-1])
	}
	if ShellQuoteRemote("~/a b") != "~/'a b'" {
		t.Fatal("tilde quoting")
	}
}

func TestClassifyPrompt(t *testing.T) {
	cases := []struct {
		p, hint string
		want    PromptKind
	}{
		{"root@host's password: ", "", PromptPassword},
		{"Enter passphrase for key '/home/u/.ssh/id_ed25519': ", "", PromptPassphrase},
		{"The authenticity of host 'x' can't be established.\nAre you sure you want to continue connecting (yes/no/[fingerprint])? ", "confirm", PromptHostKey},
		{"Verification code: ", "", PromptSecret},
		{"Allow use of key?", "confirm", PromptConfirm},
		{"Confirm user presence", "none", PromptInfo},
	}
	for _, c := range cases {
		if got := ClassifyPrompt(c.p, c.hint); got != c.want {
			t.Errorf("%q: got %v want %v", c.p, got, c.want)
		}
	}
}

type recEvents struct {
	mu       sync.Mutex
	statuses []Status
	prompts  []PromptKind
	answer   string
}

func (r *recEvents) StatusChanged(c *Conn, st Status, msg string) {
	r.mu.Lock()
	r.statuses = append(r.statuses, st)
	r.mu.Unlock()
}
func (r *recEvents) Output(c *Conn) {}
func (r *recEvents) Prompt(c *Conn, k PromptKind, p string) (string, bool) {
	r.mu.Lock()
	r.prompts = append(r.prompts, k)
	r.mu.Unlock()
	return r.answer, true
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// TestConnWithFakeSSH runs the whole pipeline (PTY, askpass broker, notify
// via LocalCommand, exit status) against a fake ssh executable.
func TestConnWithFakeSSH(t *testing.T) {
	dir := t.TempDir()
	fake := `#!/bin/sh
# Emulate OpenSSH: ask for the password via SSH_ASKPASS, then run LocalCommand.
pw=$("$SSH_ASKPASS" "test@host's password:")
echo "got password: $pw"
for a in "$@"; do
  case "$a" in LocalCommand=*) lc="${a#LocalCommand=}";; esac
done
sh -c "$lc"
echo "TERM=$TERM"
stty size
read line
echo "remote received: $line"
exit 3
`
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("SSHM_TEST_HELPER", "1")
	broker, err := NewServer(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer broker.Close()
	exe, _ := os.Executable()
	ev := &recEvents{answer: "hunter2"}
	out := &syncBuf{}
	s := session.Session{ID: "1", Name: "t", Host: "host", Port: 22, User: "test", Auth: session.AuthPassword}
	c := NewConn("tab1", s, out, ev, broker, exe, Options{})
	if err := c.Start(24, 100); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(out.String(), "24 100") && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if st, _ := c.Status(); st != StatusConnected {
		t.Fatalf("status %v, output %q", st, out.String())
	}
	c.Write([]byte("hello\r"))
	for c.Running() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	o := out.String()
	for _, want := range []string{"got password: hunter2", "TERM=xterm-256color", "remote received: hello", "session ended (exit 3)"} {
		if !strings.Contains(o, want) {
			t.Errorf("output missing %q:\n%s", want, o)
		}
	}
	if st, _ := c.Status(); st != StatusDisconnected {
		t.Errorf("final status %v", st)
	}
	ev.mu.Lock()
	defer ev.mu.Unlock()
	if len(ev.prompts) != 1 || ev.prompts[0] != PromptPassword {
		t.Errorf("prompts %v", ev.prompts)
	}
	if !reflect.DeepEqual(ev.statuses, []Status{StatusConnecting, StatusConnected, StatusDisconnected}) {
		t.Errorf("statuses %v", ev.statuses)
	}
}
