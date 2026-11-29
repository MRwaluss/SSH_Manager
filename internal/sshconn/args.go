// Package sshconn is the SSH connection manager. Connections use the
// native OpenSSH client running on a PTY, so host key verification
// (known_hosts), ~/.ssh/config, agents and all authentication methods work
// exactly as in a normal terminal. Prompts that OpenSSH would show
// (passwords, passphrases, new host key confirmation) are routed through an
// SSH_ASKPASS helper back into the TUI.
package sshconn

import (
	"bytes"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/ssh-manager/ssh-manager/internal/session"
)

// Version is an OpenSSH version.
type Version struct {
	Major, Minor int
	Raw          string
}

// AtLeast reports whether v >= major.minor.
func (v Version) AtLeast(major, minor int) bool {
	return v.Major > major || (v.Major == major && v.Minor >= minor)
}

var (
	versionOnce sync.Once
	version     Version
	versionErr  error
	versionRe   = regexp.MustCompile(`OpenSSH_(\d+)\.(\d+)`)
)

// ParseVersion extracts the OpenSSH version from `ssh -V` output.
func ParseVersion(out string) (Version, error) {
	m := versionRe.FindStringSubmatch(out)
	if m == nil {
		return Version{}, fmt.Errorf("unrecognized ssh version %q", strings.TrimSpace(out))
	}
	maj, _ := strconv.Atoi(m[1])
	min, _ := strconv.Atoi(m[2])
	return Version{Major: maj, Minor: min, Raw: strings.TrimSpace(out)}, nil
}

// DetectVersion runs `ssh -V` once.
func DetectVersion() (Version, error) {
	versionOnce.Do(func() {
		path, err := exec.LookPath("ssh")
		if err != nil {
			versionErr = fmt.Errorf("OpenSSH client (ssh) not found in PATH")
			return
		}
		var out bytes.Buffer
		cmd := exec.Command(path, "-V")
		cmd.Stdout = &out
		cmd.Stderr = &out
		_ = cmd.Run()
		version, versionErr = ParseVersion(out.String())
	})
	return version, versionErr
}

// Options are runtime parameters for building ssh command lines.
type Options struct {
	ControlPath  string // per-connection control socket ("" = none)
	LocalCommand string // command run locally after authentication ("" = none)
	ServerAlive  int    // ServerAliveInterval seconds (0 = OpenSSH default)
	Hint         string // shown after the connection ends (e.g. how to reconnect)
}

// escapePercent escapes '%' for ssh options that perform token expansion.
func escapePercent(s string) string { return strings.ReplaceAll(s, "%", "%%") }

// authArgs returns the options implementing the session's auth method.
func authArgs(s *session.Session) []string {
	switch s.Auth {
	case session.AuthPassword:
		return []string{"-o", "PreferredAuthentications=password,keyboard-interactive", "-o", "PubkeyAuthentication=no"}
	case session.AuthKey, session.AuthKeyPassphrase:
		return []string{"-o", "IdentityFile=" + escapePercent(s.KeyPath), "-o", "IdentitiesOnly=yes",
			"-o", "PreferredAuthentications=publickey"}
	case session.AuthAgent:
		return []string{"-o", "PreferredAuthentications=publickey"}
	}
	return nil
}

func commonArgs(s *session.Session) []string {
	args := []string{"-o", "BatchMode=no"}
	if s.User != "" {
		args = append(args, "-o", "User="+s.User)
	}
	args = append(args, authArgs(s)...)
	return args
}

// SSHArgs returns the arguments (without argv[0]) for an interactive ssh
// session. Host key checking is left at the user's configuration (by
// default "ask"), so unknown keys are confirmed and changed keys rejected.
func SSHArgs(s *session.Session, o Options) []string {
	args := []string{"-t", "-p", strconv.Itoa(s.Port)}
	args = append(args, commonArgs(s)...)
	if o.ServerAlive > 0 {
		args = append(args, "-o", "ServerAliveInterval="+strconv.Itoa(o.ServerAlive), "-o", "ServerAliveCountMax=3")
	}
	if o.ControlPath != "" {
		args = append(args, "-o", "ControlMaster=yes", "-o", "ControlPersist=no",
			"-o", "ControlPath="+escapePercent(o.ControlPath))
	} else {
		args = append(args, "-o", "ControlMaster=no", "-o", "ControlPath=none")
	}
	if o.LocalCommand != "" {
		args = append(args, "-o", "PermitLocalCommand=yes", "-o", "LocalCommand="+escapePercent(o.LocalCommand))
	}
	// "--" ends option parsing; the host was validated not to start with '-'.
	args = append(args, "--", s.Host)
	return args
}

// SCPArgs returns arguments for uploading local paths to remoteDir. When
// controlPath names a live control socket of the session, the transfer
// reuses its authenticated connection. sftpMode selects the SFTP protocol
// (scp -s), in which remote paths are not interpreted by a remote shell;
// otherwise the remote path is shell-quoted for the legacy protocol.
func SCPArgs(s *session.Session, controlPath string, sftpMode bool, recursive bool, locals []string, remoteDir string) []string {
	args := []string{"-p", "-P", strconv.Itoa(s.Port)}
	if recursive {
		args = append(args, "-r")
	}
	if sftpMode {
		args = append(args, "-s")
	}
	args = append(args, commonArgs(s)...)
	if controlPath != "" {
		args = append(args, "-o", "ControlMaster=no", "-o", "ControlPath="+escapePercent(controlPath))
	} else {
		args = append(args, "-o", "ControlMaster=no", "-o", "ControlPath=none")
	}
	args = append(args, "--")
	for _, l := range locals {
		// A local path containing ':' before any '/' would be parsed as a
		// remote host; prefix relative paths with "./".
		if !strings.HasPrefix(l, "/") && !strings.HasPrefix(l, "./") {
			l = "./" + l
		}
		args = append(args, l)
	}
	host := s.Host
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		host = "[" + host + "]"
	}
	remote := remoteDir
	if remote == "" {
		remote = "."
	}
	if !sftpMode {
		remote = ShellQuoteRemote(remote)
	}
	args = append(args, host+":"+remote)
	return args
}

// ShellQuoteRemote quotes a path for a POSIX shell, keeping a leading "~/"
// unquoted so that it still expands to the remote home directory.
func ShellQuoteRemote(p string) string {
	if p == "~" {
		return p
	}
	if strings.HasPrefix(p, "~/") {
		return "~/" + ShellQuote(p[2:])
	}
	return ShellQuote(p)
}

// ShellQuote quotes s for a POSIX shell using single quotes.
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
