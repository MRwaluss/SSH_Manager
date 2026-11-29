package pty

import (
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestStartResizeAndExit(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-c", "stty size; read x; stty size; echo got:$x; exit 7")
	p, err := Start(cmd, 24, 80)
	if err != nil {
		t.Fatal(err)
	}
	out := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(p.Master)
		out <- string(b)
	}()
	time.Sleep(200 * time.Millisecond)
	if err := p.Resize(30, 100); err != nil {
		t.Fatal(err)
	}
	p.Master.Write([]byte("hello\n"))
	select {
	case <-p.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("child did not exit")
	}
	if p.ExitCode() != 7 {
		t.Fatalf("exit code %d", p.ExitCode())
	}
	p.Close()
	s := <-out
	for _, want := range []string{"24 80", "30 100", "got:hello"} {
		if !strings.Contains(s, want) {
			t.Errorf("output %q missing %q", s, want)
		}
	}
}

func TestCloseKillsChild(t *testing.T) {
	p, err := Start(exec.Command("/bin/sh", "-c", "trap '' HUP TERM; sleep 60"), 10, 10)
	if err != nil {
		t.Fatal(err)
	}
	go io.Copy(io.Discard, p.Master)
	time.Sleep(100 * time.Millisecond)
	p.Close()
	select {
	case <-p.Done():
	case <-time.After(6 * time.Second):
		t.Fatal("child survived Close")
	}
}
