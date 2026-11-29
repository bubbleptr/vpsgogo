package audit

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/bubbleptr/vpsgogo/packages/core/fleet"
	"github.com/bubbleptr/vpsgogo/packages/core/renewal"
	"github.com/bubbleptr/vpsgogo/packages/core/renewal/store"
)

var t0 = time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)

// stores runs each contract test against both implementations.
func stores(t *testing.T, test func(t *testing.T, log Log)) {
	t.Run("memory", func(t *testing.T) { test(t, NewMemory()) })
	t.Run("sqlite", func(t *testing.T) {
		db, err := OpenSQLite(context.Background(), filepath.Join(t.TempDir(), "vpsgogo.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		test(t, db)
	})
}

func mustAppend(t *testing.T, log Log, e Entry) Entry {
	t.Helper()
	got, err := log.Append(context.Background(), e)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func ids(es []Entry) []int64 {
	out := make([]int64, len(es))
	for i, e := range es {
		out[i] = e.ID
	}
	return out
}

func TestAppendAssignsIncreasingIDs(t *testing.T) {
	stores(t, func(t *testing.T, log Log) {
		a := mustAppend(t, log, Entry{ID: 99, Time: t0, Tool: "list_servers"})
		b := mustAppend(t, log, Entry{ID: 1, Time: t0, Tool: "list_servers"})
		if a.ID <= 0 || b.ID <= a.ID {
			t.Errorf("IDs %d then %d", a.ID, b.ID)
		}
	})
}

func TestAppendRejectsIncompleteEntries(t *testing.T) {
	stores(t, func(t *testing.T, log Log) {
		ctx := context.Background()
		if _, err := log.Append(ctx, Entry{Time: t0}); err == nil {
			t.Error("appended an entry with no tool")
		}
		if _, err := log.Append(ctx, Entry{Tool: "list_servers"}); err == nil {
			t.Error("appended an entry with no time")
		}
		all, err := log.List(ctx, Query{})
		if err != nil || len(all) != 0 {
			t.Errorf("after rejected appends: %+v %v", all, err)
		}
	})
}

func TestListIsNewestFirst(t *testing.T) {
	stores(t, func(t *testing.T, log Log) {
		late := mustAppend(t, log, Entry{Time: t0.Add(time.Minute), Tool: "a"})
		early := mustAppend(t, log, Entry{Time: t0, Tool: "b"})
		// Two calls in the same millisecond keep the order they were logged in.
		same := mustAppend(t, log, Entry{Time: t0.Add(time.Minute), Tool: "c"})
		got, err := log.List(context.Background(), Query{})
		if err != nil {
			t.Fatal(err)
		}
		want := []int64{same.ID, late.ID, early.ID}
		if fmt.Sprint(ids(got)) != fmt.Sprint(want) {
			t.Errorf("order %v, want %v", ids(got), want)
		}
	})
}

func TestListFilters(t *testing.T) {
	stores(t, func(t *testing.T, log Log) {
		ctx := context.Background()
		a1 := mustAppend(t, log, Entry{Time: t0, ServerID: "a", Tool: "x"})
		mustAppend(t, log, Entry{Time: t0.Add(time.Second), ServerID: "b", Tool: "x"})
		a2 := mustAppend(t, log, Entry{Time: t0.Add(2 * time.Second), ServerID: "a", Tool: "x"})
		none := mustAppend(t, log, Entry{Time: t0.Add(3 * time.Second), Tool: "list_servers"})

		got, err := log.List(ctx, Query{ServerID: "a"})
		if err != nil || fmt.Sprint(ids(got)) != fmt.Sprint([]int64{a2.ID, a1.ID}) {
			t.Errorf("ServerID a: %v %v", ids(got), err)
		}
		// Since is inclusive.
		got, err = log.List(ctx, Query{ServerID: "a", Since: t0.Add(2 * time.Second)})
		if err != nil || fmt.Sprint(ids(got)) != fmt.Sprint([]int64{a2.ID}) {
			t.Errorf("Since: %v %v", ids(got), err)
		}
		got, err = log.List(ctx, Query{Since: t0.Add(time.Hour)})
		if err != nil || got == nil || len(got) != 0 {
			t.Errorf("nothing since: %#v %v", got, err)
		}
		got, err = log.List(ctx, Query{Limit: 2})
		if err != nil || fmt.Sprint(ids(got)) != fmt.Sprint([]int64{none.ID, a2.ID}) {
			t.Errorf("Limit 2: %v %v", ids(got), err)
		}
	})
}

func TestListLimitDefaultAndCap(t *testing.T) {
	stores(t, func(t *testing.T, log Log) {
		ctx := context.Background()
		for i := range 1001 {
			mustAppend(t, log, Entry{Time: t0.Add(time.Duration(i) * time.Second), Tool: "x"})
		}
		for _, c := range []struct{ limit, want int }{{0, 100}, {-1, 100}, {1000, 1000}, {5000, 1000}} {
			got, err := log.List(ctx, Query{Limit: c.limit})
			if err != nil || len(got) != c.want {
				t.Errorf("Limit %d: %d entries, %v; want %d", c.limit, len(got), err, c.want)
			}
		}
	})
}

func TestAppendNormalisesTime(t *testing.T) {
	stores(t, func(t *testing.T, log Log) {
		local := time.FixedZone("UTC+8", 8*3600)
		in := time.Date(2026, 11, 29, 18, 0, 0, 123_456_789, local)
		got := mustAppend(t, log, Entry{Time: in, Tool: "x"})
		want := time.Date(2026, 11, 29, 10, 0, 0, 123_000_000, time.UTC)
		if got.Time != want {
			t.Errorf("Append returned %v, want %v", got.Time, want)
		}
		all, err := log.List(context.Background(), Query{})
		if err != nil || len(all) != 1 || all[0] != got {
			t.Errorf("List %+v %v, want %+v", all, err, got)
		}
	})
}

func TestSQLiteKeepsEveryFieldAcrossReopening(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "vpsgogo.db")
	db, err := OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	in := Entry{
		Time:     time.Date(2026, 11, 29, 10, 0, 0, 987_000_000, time.UTC),
		ServerID: "s1",
		Server:   "tokyo",
		Tool:     "server_facts",
		Args:     `{"server":"tokyo"}`,
		Client:   "claude-code",
		Decision: "read-only",
		Error:    "ssh: handshake failed",
		Bytes:    4096,
	}
	first, err := db.Append(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()

	db, err = OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	all, err := db.List(ctx, Query{})
	if err != nil || len(all) != 1 {
		t.Fatalf("List: %+v %v", all, err)
	}
	in.ID = first.ID
	if all[0] != in {
		t.Errorf("after reopening: %+v, want %+v", all[0], in)
	}
	second, err := db.Append(ctx, Entry{Time: t0, Tool: "x"})
	if err != nil || second.ID <= first.ID {
		t.Errorf("ID after reopening: %d (first %d) %v", second.ID, first.ID, err)
	}
}

func TestSQLiteSharesTheFileWithFleetAndRenewal(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "vpsgogo.db")
	servers, err := fleet.OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer servers.Close()
	plans, err := store.OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer plans.Close()
	log, err := OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()

	if err := servers.Insert(ctx, fleet.Server{ID: "s1", Name: "vps", Host: "203.0.113.1", Port: 22, User: "root", HostKeyFP: "SHA256:x"}); err != nil {
		t.Fatal(err)
	}
	if err := plans.Put(ctx, renewal.Subscription{ServerID: "s1", ExpiresAt: renewal.DateOf(t0), Cycle: renewal.Monthly}); err != nil {
		t.Fatal(err)
	}
	mustAppend(t, log, Entry{Time: t0, ServerID: "s1", Server: "vps", Tool: "server_status"})

	if _, err := servers.Get(ctx, "s1"); err != nil {
		t.Errorf("fleet: %v", err)
	}
	if _, err := plans.Get(ctx, "s1"); err != nil {
		t.Errorf("renewal: %v", err)
	}
	if got, err := log.List(ctx, Query{ServerID: "s1"}); err != nil || len(got) != 1 {
		t.Errorf("audit: %+v %v", got, err)
	}
}

func TestMemoryConcurrentAppends(t *testing.T) {
	log := NewMemory()
	ctx := context.Background()
	const n = 50
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			if _, err := log.Append(ctx, Entry{Time: t0, Tool: "x"}); err != nil {
				t.Error(err)
			}
			if _, err := log.List(ctx, Query{}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	all, err := log.List(ctx, Query{})
	if err != nil || len(all) != n {
		t.Fatalf("%d entries, %v", len(all), err)
	}
	seen := map[int64]bool{}
	for _, e := range all {
		if seen[e.ID] {
			t.Errorf("ID %d assigned twice", e.ID)
		}
		seen[e.ID] = true
	}
}
