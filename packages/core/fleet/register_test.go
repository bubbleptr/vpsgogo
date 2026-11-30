package fleet

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/plugins/sqlite"
)

func TestRegisterKeepsARecordWithoutAHostKey(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService(t)
	s, err := svc.Register(ctx, Registration{NewServer: NewServer{Host: "203.0.113.7", Provider: "Vultr"}, User: "root"})
	if err != nil {
		t.Fatal(err)
	}
	if !s.Imported || s.HostKeyFP != "" || s.User != "root" || s.Port != 22 || s.Name != "203.0.113.7" {
		t.Fatalf("got %+v", s)
	}
	got, err := svc.Get(ctx, s.ID)
	if err != nil || got != s {
		t.Fatalf("Get = %+v, %v; want %+v", got, err, s)
	}
	added, _ := svc.Add(ctx, NewServer{Host: "203.0.113.8"}, fp)
	if added.Imported {
		t.Error("a server added in the app counts as imported")
	}
}

func TestRegisterLoginUser(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		user string
		ok   bool
	}{
		{"ubuntu", true},
		{"deploy_1", true},
		{"root", true},
		{"", false}, // no guessing: installing monitoring logs in as it
		{"  ", false},
		{"gogo", false}, // the user VPSGoGo creates
		{"Root", false},
		{"a b", false},
		{"-x", false},
		{"x;rm", false},
	} {
		svc, _ := newService(t)
		s, err := svc.Register(ctx, Registration{NewServer: NewServer{Host: "203.0.113.7"}, User: c.user})
		if (err == nil) != c.ok {
			t.Errorf("user %q: err = %v, want ok=%v", c.user, err, c.ok)
		}
		if c.ok && s.User != c.user {
			t.Errorf("user %q stored as %q", c.user, s.User)
		}
	}
}

func TestRegisterRefusesWhatLookupsWouldConfuse(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService(t)
	tokyo, err := svc.Add(ctx, NewServer{Name: "tokyo", Host: "203.0.113.7"}, fp)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		in   NewServer
		says string
	}{
		{"same address and port", NewServer{Name: "other", Host: "203.0.113.7"}, "already"},
		{"same name", NewServer{Name: "Tokyo", Host: "203.0.113.9"}, "tokyo"},
		{"name is another's address", NewServer{Name: "203.0.113.7", Host: "203.0.113.9", Port: 2222}, "203.0.113.7"},
		{"name is another's ID", NewServer{Name: tokyo.ID, Host: "203.0.113.9"}, tokyo.ID},
		{"address is another's name", NewServer{Host: "tokyo"}, "tokyo"},
	} {
		if _, err := svc.Register(ctx, Registration{NewServer: c.in, User: "root"}); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: err = %v, want one naming %q", c.name, err, c.says)
		}
	}
	if _, err := svc.Register(ctx, Registration{NewServer: NewServer{Name: "tokyo-2", Host: "203.0.113.7", Port: 2222}, User: "root"}); err != nil {
		t.Errorf("same address on another port: %v", err)
	}
	if list, _ := svc.List(ctx); len(list) != 2 {
		t.Errorf("%d servers, want 2", len(list))
	}
}

func TestOpenSQLiteAddsImportedToAnOldDatabase(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "fleet.db")
	db, err := sqlite.Open(ctx, path, sqlite.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Execute(ctx, schema); err != nil { // as M5 left it
		t.Fatal(err)
	}
	if _, err := db.Execute(ctx, `INSERT INTO servers (id, name, host, port, user, host_key_fp, provider, created_at) VALUES ('a', 'a', '203.0.113.7', 22, 'gogo', ?, '', 0)`, fp); err != nil {
		t.Fatal(err)
	}
	db.Close()

	for range 2 { // and again, once the column is there
		repo, err := OpenSQLite(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		s, err := repo.Get(ctx, "a")
		repo.Close()
		if err != nil || s.Imported || s.User != "gogo" {
			t.Fatalf("%+v %v", s, err)
		}
	}
}

func TestRegisterAtOnceKeepsOne(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService(t)
	var wg sync.WaitGroup
	var ok atomic.Int32
	for i := range 8 {
		wg.Go(func() {
			if _, err := svc.Register(ctx, Registration{NewServer: NewServer{Name: fmt.Sprintf("s%d", i), Host: "203.0.113.7"}, User: "root"}); err == nil {
				ok.Add(1)
			}
		})
	}
	wg.Wait()
	if list, _ := svc.List(ctx); ok.Load() != 1 || len(list) != 1 {
		t.Fatalf("%d registrations succeeded, %d servers stored", ok.Load(), len(list))
	}
}

func TestRegisterComparesIPAddressesNotSpellings(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService(t)
	// Stored before addresses were normalized, in a long spelling.
	if err := svc.repo.Insert(ctx, Server{ID: "old", Name: "old", Host: "2001:0db8::0001", Port: 22, User: "root"}); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"2001:db8::1", "2001:0DB8:0:0:0:0:0:1"} {
		if _, err := svc.Register(ctx, Registration{NewServer: NewServer{Name: "new", Host: h}, User: "root"}); err == nil {
			t.Errorf("registered %s again", h)
		}
	}
	s, err := svc.Register(ctx, Registration{NewServer: NewServer{Host: "2001:0db8::0002"}, User: "root"})
	if err != nil || s.Host != "2001:db8::2" {
		t.Fatalf("%+v %v: want the address stored in its short form", s, err)
	}
}

func TestPinHostKeyOnlyOnce(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService(t)
	s, _ := svc.Register(ctx, Registration{NewServer: NewServer{Host: "203.0.113.7"}, User: "root"})
	if err := svc.PinHostKey(ctx, s.ID, fp); err != nil {
		t.Fatal(err)
	}
	if err := svc.PinHostKey(ctx, s.ID, fp); err != nil {
		t.Fatalf("the same key again: %v", err)
	}
	if err := svc.PinHostKey(ctx, s.ID, "SHA256:other"); err == nil {
		t.Fatal("replaced a pinned host key")
	}
	if err := svc.PinHostKey(ctx, s.ID, ""); err == nil {
		t.Fatal("pinned nothing")
	}
	if got, _ := svc.Get(ctx, s.ID); got.HostKeyFP != fp {
		t.Fatalf("pinned %q", got.HostKeyFP)
	}
	if err := svc.PinHostKey(ctx, "nope", fp); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing server: %v", err)
	}
}
