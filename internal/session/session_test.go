package session

import (
	"path/filepath"
	"testing"
)

func TestValidate(t *testing.T) {
	ok := Session{Name: "x", Host: "example.com", Port: 22, User: "root", Auth: AuthAgent}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := []Session{
		{Name: "", Host: "h", Port: 22, Auth: AuthAgent},
		{Name: "x", Host: "-oProxyCommand=evil", Port: 22, Auth: AuthAgent},
		{Name: "x", Host: "a b", Port: 22, Auth: AuthAgent},
		{Name: "x", Host: "h", Port: 0, Auth: AuthAgent},
		{Name: "x", Host: "h", Port: 22, User: "-l", Auth: AuthAgent},
		{Name: "x", Host: "h", Port: 22, User: "a b", Auth: AuthAgent},
		{Name: "x", Host: "h", Port: 22, Auth: AuthKey},
		{Name: "x", Host: "h", Port: 22, Auth: "magic"},
	}
	for i, s := range bad {
		if err := s.Validate(); err == nil {
			t.Errorf("%d: expected error for %+v", i, s)
		}
	}
	ipv6 := Session{Name: "v6", Host: "fe80::1%eth0", Port: 22, Auth: AuthPassword}
	if err := ipv6.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestStorePersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.yaml")
	st := NewStore(path)
	if err := st.Load(); err != nil {
		t.Fatal(err)
	}
	s := &Session{ID: NewID(), Name: `Prod "eu" #1`, Host: "10.0.0.1", Port: 2222, User: "admin",
		Auth: AuthKeyPassphrase, KeyPath: "/home/u/.ssh/id ed25519", RememberPassword: true}
	if err := st.Put(s); err != nil {
		t.Fatal(err)
	}
	dup, err := st.Duplicate(s.ID)
	if err != nil {
		t.Fatal(err)
	}
	st2 := NewStore(path)
	if err := st2.Load(); err != nil {
		t.Fatal(err)
	}
	all := st2.All()
	if len(all) != 2 {
		t.Fatalf("got %d sessions", len(all))
	}
	if *all[0] != *s {
		t.Fatalf("round trip:\n%+v\n%+v", all[0], s)
	}
	if all[1].ID != dup.ID || all[1].Name != s.Name+" (copy)" {
		t.Fatalf("dup %+v", all[1])
	}
	if err := st2.Delete(s.ID); err != nil {
		t.Fatal(err)
	}
	st3 := NewStore(path)
	st3.Load()
	if len(st3.All()) != 1 {
		t.Fatal("delete not persisted")
	}
}
