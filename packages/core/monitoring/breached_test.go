package monitoring

import (
	"testing"
	"time"
)

func TestBreached(t *testing.T) {
	r := DefaultRules()
	t0 := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	at := func(min int, cpu float64, memPct, diskPct uint64) Sample {
		return Sample{Time: t0.Add(time.Duration(min) * time.Minute), CPU: cpu, MemUsed: memPct, MemTotal: 100,
			Disks: []Disk{{Mount: "/", Used: diskPct, Total: 100}}}
	}
	for name, tc := range map[string]struct {
		samples []Sample
		want    bool
	}{
		"none":                  {nil, false},
		"calm":                  {[]Sample{at(0, 20, 40, 50)}, false},
		"memory":                {[]Sample{at(0, 20, 95, 50)}, true},
		"disk":                  {[]Sample{at(0, 20, 40, 90)}, true},
		"a CPU spike":           {[]Sample{at(0, 20, 40, 50), at(1, 99, 40, 50)}, false},
		"CPU high for 5m":       {[]Sample{at(0, 95, 40, 50), at(3, 97, 40, 50), at(5, 96, 40, 50)}, true},
		"CPU high, then calm":   {[]Sample{at(0, 95, 40, 50), at(5, 96, 40, 50), at(6, 30, 40, 50)}, false},
		"memory recovered":      {[]Sample{at(0, 20, 95, 50), at(1, 20, 40, 50)}, false},
		"no totals, no verdict": {[]Sample{{Time: t0, Disks: []Disk{{Mount: "/"}}}}, false},
	} {
		if got := Breached(tc.samples, r); got != tc.want {
			t.Errorf("%s: Breached = %v, want %v", name, got, tc.want)
		}
		if got := Active(tc.samples, r); (len(got) > 0) != tc.want {
			t.Errorf("%s: Active = %q, Breached = %v", name, got, tc.want)
		}
	}
}

func TestActiveNamesEachAlert(t *testing.T) {
	t0 := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	s := Sample{Time: t0, CPU: 10, MemUsed: 95, MemTotal: 100,
		Disks: []Disk{{Mount: "/", Used: 90, Total: 100}, {Mount: "/data", Used: 10, Total: 100}}}
	got := Active([]Sample{s}, DefaultRules())
	want := []string{"Disk / 90%", "Memory 95%"}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("Active = %q, want %q", got, want)
	}
}
