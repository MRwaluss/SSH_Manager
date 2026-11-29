package scp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ssh-manager/ssh-manager/internal/session"
	"github.com/ssh-manager/ssh-manager/internal/sshconn"
)

type noPrompts struct{}

func (noPrompts) Ask(sshconn.PromptKind, string) (string, bool) { return "", false }
func (noPrompts) Event(string)                                  {}

func TestParseMeter(t *testing.T) {
	p, ok := ParseMeter("my file.bin                                   45%   23MB  11.5MB/s   00:02 ETA")
	if !ok || p.File != "my file.bin" || p.Percent != 45 {
		t.Fatalf("%+v %v", p, ok)
	}
	if _, ok := ParseMeter("scp: /x: Permission denied"); ok {
		t.Fatal("error line parsed as progress")
	}
}

func setup(t *testing.T, script string) (*Manager, string, func() []Info) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	os.Mkdir(bin, 0o755)
	if err := os.WriteFile(filepath.Join(bin, "scp"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	broker, err := sshconn.NewServer(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(broker.Close)
	m := NewManager(broker, "/bin/false", nil)
	return m, dir, m.List
}

func waitFinished(t *testing.T, list func() []Info) Info {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		l := list()
		if len(l) == 1 && l[0].State.Finished() {
			return l[0]
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("transfer did not finish")
	return Info{}
}

func TestUploadProgressAndArgs(t *testing.T) {
	script := `#!/bin/sh
for a in "$@"; do printf '%s\n' "$a"; done > "$ARGS_OUT"
printf 'a b.txt      50%%  1KB  1.0KB/s   00:01 ETA\r'
sleep 0.2
printf 'a b.txt     100%%  2KB  1.0KB/s   00:02    \n'
exit 0
`
	m, dir, list := setup(t, script)
	argsOut := filepath.Join(dir, "args")
	t.Setenv("ARGS_OUT", argsOut)
	local := filepath.Join(dir, "a b.txt")
	os.WriteFile(local, make([]byte, 2048), 0o644)
	s := session.Session{Name: "srv", Host: "h", Port: 2200, User: "u", Auth: session.AuthAgent}
	m.Start(Spec{Session: s, SFTP: true, Items: []string{local}, RemoteDir: "/tmp/dest dir; rm -rf ~", Prompts: noPrompts{}})
	info := waitFinished(t, list)
	if info.State != Done || info.Done != 2048 || info.Total != 2048 || info.Percent() != 100 {
		t.Fatalf("info %+v", info)
	}
	data, _ := os.ReadFile(argsOut)
	args := strings.Split(strings.TrimSpace(string(data)), "\n")
	if args[len(args)-1] != "h:/tmp/dest dir; rm -rf ~" || args[len(args)-2] != local {
		t.Fatalf("args %q", args)
	}
}

func TestUploadFailure(t *testing.T) {
	m, dir, list := setup(t, "#!/bin/sh\necho 'scp: /root/x: Permission denied'\nexit 1\n")
	local := filepath.Join(dir, "f")
	os.WriteFile(local, []byte("x"), 0o644)
	m.Start(Spec{Session: session.Session{Name: "s", Host: "h", Port: 22, Auth: session.AuthAgent}, Items: []string{local}, Prompts: noPrompts{}})
	info := waitFinished(t, list)
	if info.State != Failed || !strings.Contains(info.Err, "Permission denied") {
		t.Fatalf("info %+v", info)
	}
}

func TestUploadCancel(t *testing.T) {
	m, dir, list := setup(t, "#!/bin/sh\nsleep 30\n")
	local := filepath.Join(dir, "f")
	os.WriteFile(local, []byte("x"), 0o644)
	id := m.Start(Spec{Session: session.Session{Name: "s", Host: "h", Port: 22, Auth: session.AuthAgent}, Items: []string{local}, Prompts: noPrompts{}})
	time.Sleep(200 * time.Millisecond)
	m.Cancel(id)
	info := waitFinished(t, list)
	if info.State != Cancelled {
		t.Fatalf("info %+v", info)
	}
}

func TestFormatBytes(t *testing.T) {
	if FormatBytes(512) != "512 B" || FormatBytes(1536) != "1.5 KiB" || FormatBytes(5*1024*1024) != "5.0 MiB" {
		t.Fatal(FormatBytes(1536))
	}
}
