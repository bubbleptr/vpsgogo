package ops

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/bubbleptr/vpsgogo/packages/core/sshx"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The fixtures are the script's real output on the lima Debian 12 VM, with
// and without Docker running a container.
func TestParseFactsDebian(t *testing.T) {
	f, err := ParseFacts(fixture(t, "facts-debian12.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if f.OS != "Debian GNU/Linux 12 (bookworm)" || f.OSID != "debian" || f.OSVersion != "12" {
		t.Errorf("os: %q %q %q", f.OS, f.OSID, f.OSVersion)
	}
	if f.Arch != "aarch64" || f.Kernel != "6.1.0-49-cloud-arm64" || f.UptimeSeconds != 70 {
		t.Errorf("arch %q kernel %q uptime %d", f.Arch, f.Kernel, f.UptimeSeconds)
	}
	if f.MemTotal != 2032916*1024 || f.MemAvailable != 1842152*1024 || f.SwapTotal != 0 {
		t.Errorf("memory: %+v", f)
	}
	root := slices.IndexFunc(f.Disks, func(d Disk) bool { return d.Mount == "/" })
	if root < 0 || f.Disks[root].Size != 10356146176 || f.Disks[root].Used != 1020588032 {
		t.Errorf("disks: %+v", f.Disks)
	}
	ssh := Socket{Proto: "tcp", Address: "0.0.0.0", Port: 22, Process: "sshd"}
	if !slices.Contains(f.Listening, ssh) {
		t.Errorf("sshd on 0.0.0.0:22 missing from %+v", f.Listening)
	}
	if !slices.Contains(f.Listening, Socket{Proto: "tcp", Address: "::", Port: 22, Process: "sshd"}) {
		t.Errorf("sshd on [::]:22 missing")
	}
	if !slices.Contains(f.Listening, Socket{Proto: "tcp", Address: "127.0.0.53", Port: 53, Process: "systemd-resolve"}) {
		t.Errorf("the zone suffix of 127.0.0.53%%lo is not dropped: %+v", f.Listening)
	}
	if !slices.Contains(f.Services, "ssh.service") || len(f.Services) != 12 {
		t.Errorf("services: %v", f.Services)
	}
	if len(f.Containers) != 0 {
		t.Errorf("containers without Docker: %+v", f.Containers)
	}
	if !f.Firewall.Active || !slices.Equal(f.Firewall.Rules, []string{"22/tcp ALLOW Anywhere", "22/tcp (v6) ALLOW Anywhere (v6)"}) {
		t.Errorf("firewall: %+v", f.Firewall)
	}
}

func TestParseFactsDocker(t *testing.T) {
	f, err := ParseFacts(fixture(t, "facts-debian12-docker.txt"))
	if err != nil {
		t.Fatal(err)
	}
	want := []Container{{Name: "kuma", Image: "nginx:alpine", State: "running", Status: "Up 3 seconds", Ports: "127.0.0.1:3001->80/tcp"}}
	if !slices.Equal(f.Containers, want) {
		t.Errorf("containers: %+v", f.Containers)
	}
	if !slices.Contains(f.Listening, Socket{Proto: "tcp", Address: "127.0.0.1", Port: 3001, Process: "docker-proxy"}) {
		t.Errorf("docker-proxy missing: %+v", f.Listening)
	}
}

func TestParseFactsIncomplete(t *testing.T) {
	// Output cut short (the connection dropped) must not pass for facts.
	if _, err := ParseFacts("@@os\nID=debian\n@@arch\naarch64\n"); err == nil {
		t.Error("output without @@end parsed")
	}
	// A section that fails to run (ufw missing, no sudo) leaves it empty.
	f, err := ParseFacts("@@os\nID=debian\n@@firewall\n@@end\n")
	if err != nil || f.Firewall.Active || f.Firewall.Rules != nil {
		t.Errorf("%+v %v", f.Firewall, err)
	}
}

type recorder struct {
	cmds []string
	res  sshx.ExecResult
	err  error
}

func (r *recorder) Exec(_ context.Context, cmd string) (sshx.ExecResult, error) {
	r.cmds = append(r.cmds, cmd)
	return r.res, r.err
}

func TestCollectFactsRunsOnlyTheFixedScript(t *testing.T) {
	r := &recorder{res: sshx.ExecResult{Stdout: fixture(t, "facts-debian12.txt")}}
	f, err := CollectFacts(context.Background(), r)
	if err != nil || f.OSID != "debian" {
		t.Fatalf("%+v %v", f, err)
	}
	if len(r.cmds) != 1 || r.cmds[0] != FactsScript {
		t.Errorf("ran %q", r.cmds)
	}

	r = &recorder{err: errors.New("connection reset")}
	if _, err := CollectFacts(context.Background(), r); err == nil {
		t.Error("an SSH error passed")
	}
}
