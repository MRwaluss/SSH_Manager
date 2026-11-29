// Command ssh-manager is a terminal (TUI) SSH session manager: saved
// sessions, tabs, split screen with up to four interactive terminals and
// SCP uploads, built on the native OpenSSH client.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/ssh-manager/ssh-manager/internal/app"
	"github.com/ssh-manager/ssh-manager/internal/config"
	"github.com/ssh-manager/ssh-manager/internal/sshconn"
)

// Version is set at build time with -ldflags "-X main.Version=...".
var Version = "dev"

const usage = `ssh-manager — terminal SSH session manager

Usage:
  ssh-manager            start the interface
  ssh-manager --version  print the version
  ssh-manager --paths    print configuration paths
  ssh-manager --help     show this help

Press Ctrl+Space inside the application for command mode, then ? for help.
`

func main() {
	// Helper modes used by OpenSSH (never by the user directly).
	if len(os.Args) == 3 && os.Args[1] == "__notify" {
		os.Exit(sshconn.RunNotify(os.Args[2]))
	}
	if sshconn.IsAskpassInvocation() {
		os.Exit(sshconn.RunAskpass(os.Args[1:]))
	}

	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--version", "-v", "version":
			fmt.Println("ssh-manager", Version)
			return
		case "--help", "-h", "help":
			fmt.Print(usage)
			return
		case "--paths":
			p := config.DefaultPaths()
			fmt.Println("config:  ", p.ConfigFile())
			fmt.Println("sessions:", p.SessionsFile())
			fmt.Println("state:   ", p.StateDir)
			fmt.Println("data:    ", p.DataDir)
			fmt.Println("runtime: ", p.RuntimeDir)
			return
		default:
			fmt.Fprintf(os.Stderr, "unknown argument %q\n\n%s", os.Args[1], usage)
			os.Exit(2)
		}
	}

	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ssh-manager: cannot determine executable path:", err)
		os.Exit(1)
	}
	if err := app.Run(app.Options{Paths: config.DefaultPaths(), Exe: exe}); err != nil {
		fmt.Fprintln(os.Stderr, "ssh-manager:", err)
		os.Exit(1)
	}
}
