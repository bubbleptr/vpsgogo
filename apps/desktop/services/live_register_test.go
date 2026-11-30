package services

import (
	"context"
	"errors"
	"testing"

	"github.com/bubbleptr/vpsgogo/packages/core/fleet"
	"github.com/bubbleptr/vpsgogo/packages/core/provisioning"
	"github.com/bubbleptr/vpsgogo/packages/core/renewal"
	"github.com/bubbleptr/vpsgogo/packages/core/sshx"
	"github.com/bubbleptr/vpsgogo/packages/core/vault"
)

func TestRegisterStoresTheServerAndItsPlanAndTellsTheApp(t *testing.T) {
	ctx := context.Background()
	l := openLive(t, t.TempDir(), vault.NewMemory(), noDial(t))
	changes := 0
	l.OnChange(func() { changes++ })

	plan := monthlyPlan("new")
	s, err := l.Register(ctx, fleet.Registration{NewServer: fleet.NewServer{Name: "osaka", Host: "198.51.100.4"}, User: "ubuntu"}, &plan)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Imported || s.User != "ubuntu" || changes != 1 {
		t.Fatalf("%+v, %d changes", s, changes)
	}
	plans, _ := l.Plans(ctx)
	if len(plans) != 1 || plans[0].ServerID != s.ID {
		t.Errorf("plans %+v", plans)
	}

	// A refused registration stores no plan and changes nothing.
	if _, err := l.Register(ctx, fleet.Registration{NewServer: fleet.NewServer{Name: "dup", Host: "198.51.100.4"}}, &plan); err == nil {
		t.Fatal("registered the same address twice")
	}
	bad := renewal.Subscription{ServerID: "new", Cycle: renewal.Monthly}
	if _, err := l.Register(ctx, fleet.Registration{NewServer: fleet.NewServer{Host: "198.51.100.5"}}, &bad); err == nil {
		t.Fatal("registered with a plan that has no expiry date")
	}
	servers, _ := l.Servers(ctx)
	if plans, _ := l.Plans(ctx); len(servers) != 1 || len(plans) != 1 || changes != 1 {
		t.Errorf("%d servers, %d plans, %d changes", len(servers), len(plans), changes)
	}

	if err := l.RemoveServer(ctx, s.ID); err != nil {
		t.Fatalf("removing a server that never had a key: %v", err)
	}
}

func TestInstallMonitoringNeedsTheSSHAgent(t *testing.T) {
	ctx := context.Background()
	l := openLive(t, t.TempDir(), vault.NewMemory(), noDial(t))
	l.sshAuthSock = ""
	s, err := l.Register(ctx, fleet.Registration{NewServer: fleet.NewServer{Host: "198.51.100.4"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = l.InstallMonitoring(ctx, s.ID, "SHA256:confirmed", func(provisioning.StepResult) {})
	if !errors.Is(err, sshx.ErrNoAgent) {
		t.Fatalf("err = %v, want ErrNoAgent", err)
	}
	// The user did confirm the key; it stays pinned for the retry.
	if got, _ := l.fleet.Get(ctx, s.ID); got.HostKeyFP != "SHA256:confirmed" {
		t.Errorf("pinned %q", got.HostKeyFP)
	}
	if err := l.InstallMonitoring(ctx, s.ID, "SHA256:other", func(provisioning.StepResult) {}); err == nil || errors.Is(err, sshx.ErrNoAgent) {
		t.Errorf("a different host key: err = %v", err)
	}
}
