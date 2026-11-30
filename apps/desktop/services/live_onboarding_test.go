package services

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/bubbleptr/vpsgogo/packages/core/vault"
)

func onboarded(t *testing.T, l *Live) bool {
	t.Helper()
	ok, err := l.Onboarded(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestFinishOnboardingOutlivesSavesAndRestarts(t *testing.T) {
	ctx := context.Background()
	dir, v := t.TempDir(), vault.NewMemory()
	l := openLive(t, dir, v, noDial(t))
	if onboarded(t, l) {
		t.Fatal("a new install counts as onboarded")
	}
	if err := l.FinishOnboarding(ctx); err != nil {
		t.Fatal(err)
	}
	if err := l.SaveSettings(ctx, Settings{RemindHour: 8}); err != nil {
		t.Fatal(err)
	}
	if !onboarded(t, l) {
		t.Fatal("saving the settings undid finishing onboarding")
	}
	l.Close()
	if !onboarded(t, openLive(t, dir, v, noDial(t))) {
		t.Fatal("not onboarded after a restart")
	}
	if s, _ := openLive(t, dir, v, noDial(t)).Settings(ctx); s.RemindHour != 8 {
		t.Errorf("finishing onboarding changed the remind hour to %d", s.RemindHour)
	}
}

func TestAnUpgradeWithServersCountsAsOnboarded(t *testing.T) {
	dir := t.TempDir()
	// settings.json as M5 left it, and a server.
	if err := os.WriteFile(filepath.Join(dir, settingsFile), []byte(`{"remindHour": 9}`), 0o600); err != nil {
		t.Fatal(err)
	}
	l := openLive(t, dir, vault.NewMemory(), noDial(t))
	if onboarded(t, l) {
		t.Fatal("onboarded without servers")
	}
	addServer(t, l, "tokyo")
	if !onboarded(t, l) {
		t.Fatal("an install with servers shows the first-run wizard")
	}
}

// Quitting the wizard after the agent imported servers, then removing
// them all, does not bring the wizard back.
func TestOnboardedByServersStays(t *testing.T) {
	l := openLive(t, t.TempDir(), vault.NewMemory(), noDial(t))
	srv := addServer(t, l, "tokyo")
	if !onboarded(t, l) {
		t.Fatal("not onboarded with a server")
	}
	if err := l.RemoveServer(context.Background(), srv.ID); err != nil {
		t.Fatal(err)
	}
	if !onboarded(t, l) {
		t.Fatal("removing the last server brought the wizard back")
	}
}
