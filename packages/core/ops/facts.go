// Package ops is the gate between an outside agent and the servers: what it
// may read, redaction of what it gets back, and (later) the checks and
// approvals in front of every change. See docs/SPEC.md §4.5.1 and §5.3.
package ops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/bubbleptr/vpsgogo/packages/core/provisioning"
	"github.com/bubbleptr/vpsgogo/packages/core/sshx"
)

// Facts describe a server as it is now.
type Facts struct {
	OS            string      `json:"os"` // PRETTY_NAME
	OSID          string      `json:"osId"`
	OSVersion     string      `json:"osVersion"`
	Arch          string      `json:"arch"`
	Kernel        string      `json:"kernel"`
	UptimeSeconds int64       `json:"uptimeSeconds"`
	MemTotal      uint64      `json:"memTotal"` // bytes
	MemAvailable  uint64      `json:"memAvailable"`
	SwapTotal     uint64      `json:"swapTotal"`
	Disks         []Disk      `json:"disks"`
	Listening     []Socket    `json:"listening"`
	Services      []string    `json:"services"` // running systemd services
	Containers    []Container `json:"containers"`
	Firewall      Firewall    `json:"firewall"`
}

// Disk is one mounted filesystem, in bytes.
type Disk struct {
	Mount string `json:"mount"`
	Size  uint64 `json:"size"`
	Used  uint64 `json:"used"`
}

// Socket is a listening TCP socket or a bound UDP one.
type Socket struct {
	Proto   string `json:"proto"`
	Address string `json:"address"`
	Port    int    `json:"port"`
	Process string `json:"process,omitempty"`
}

// Container is a running Docker container. Labels, commands and
// environment are left out: they often hold secrets.
type Container struct {
	Name   string `json:"name"`
	Image  string `json:"image"`
	State  string `json:"state"`
	Status string `json:"status"`
	Ports  string `json:"ports,omitempty"`
}

// Firewall is what ufw reports.
type Firewall struct {
	Active bool     `json:"active"`
	Rules  []string `json:"rules,omitempty"`
}

// FactsScript is the one command CollectFacts runs, as gogo. It is fixed:
// nothing an agent sends goes into it. A section whose command fails stays
// empty; @@end shows the output is whole.
const FactsScript = `export LC_ALL=C
echo '@@os'; cat /etc/os-release
echo '@@arch'; uname -m
echo '@@kernel'; uname -r
echo '@@uptime'; cat /proc/uptime
echo '@@mem'; grep -E '^(MemTotal|MemAvailable|SwapTotal|SwapFree):' /proc/meminfo
echo '@@disk'; df -P -B1 -x tmpfs -x devtmpfs -x overlay -x squashfs -x efivarfs
echo '@@listen'; sudo -n ss -Hlntup
echo '@@services'; systemctl list-units --type=service --state=running --no-legend --plain --no-pager
echo '@@containers'; if command -v docker >/dev/null 2>&1; then sudo -n docker ps --no-trunc --format '{{json .}}'; fi
echo '@@firewall'; sudo -n ufw status 2>/dev/null
echo '@@end'
`

// Execer runs a command on a server.
type Execer interface {
	Exec(ctx context.Context, cmd string) (sshx.ExecResult, error)
}

// CollectFacts runs FactsScript on the server and parses its output.
func CollectFacts(ctx context.Context, s Execer) (Facts, error) {
	res, err := s.Exec(ctx, FactsScript)
	if err != nil {
		return Facts{}, err
	}
	return ParseFacts(res.Stdout)
}

// ParseFacts reads FactsScript's output.
func ParseFacts(out string) (Facts, error) {
	sections := map[string][]string{}
	var cur string
	ended := false
	for _, line := range strings.Split(out, "\n") {
		if name, ok := strings.CutPrefix(line, "@@"); ok && !strings.ContainsAny(name, " \t") {
			if name == "end" {
				ended = true
				break
			}
			cur = name
			continue
		}
		if cur != "" && strings.TrimSpace(line) != "" {
			sections[cur] = append(sections[cur], line)
		}
	}
	if !ended {
		return Facts{}, errors.New("ops: the facts output is incomplete")
	}

	var f Facts
	osr := provisioning.ParseOSRelease(strings.Join(sections["os"], "\n"))
	f.OS, f.OSID, f.OSVersion = osr.Pretty, osr.ID, osr.VersionID
	f.Arch = first(sections["arch"])
	f.Kernel = first(sections["kernel"])
	if up := strings.Fields(first(sections["uptime"])); len(up) > 0 {
		if s, err := strconv.ParseFloat(up[0], 64); err == nil {
			f.UptimeSeconds = int64(s)
		}
	}
	for _, line := range sections["mem"] {
		k, v, _ := strings.Cut(line, ":")
		kb, _ := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64)
		switch k {
		case "MemTotal":
			f.MemTotal = kb * 1024
		case "MemAvailable":
			f.MemAvailable = kb * 1024
		case "SwapTotal":
			f.SwapTotal = kb * 1024
		}
	}
	f.Disks = parseDisks(sections["disk"])
	f.Listening = parseSockets(sections["listen"])
	for _, line := range sections["services"] {
		if fs := strings.Fields(line); len(fs) > 0 {
			f.Services = append(f.Services, fs[0])
		}
	}
	for _, line := range sections["containers"] {
		var c struct{ Names, Image, State, Status, Ports string }
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			return Facts{}, fmt.Errorf("ops: docker ps: %w", err)
		}
		f.Containers = append(f.Containers, Container{Name: c.Names, Image: c.Image, State: c.State, Status: c.Status, Ports: c.Ports})
	}
	f.Firewall = parseUFW(sections["firewall"])
	return f, nil
}

func first(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return strings.TrimSpace(lines[0])
}

// parseDisks reads `df -P -B1`: Filesystem, size, used, available,
// capacity, mount point (which may hold spaces).
func parseDisks(lines []string) []Disk {
	var disks []Disk
	for _, line := range lines {
		fs := strings.Fields(line)
		if len(fs) < 6 || fs[0] == "Filesystem" {
			continue
		}
		size, err1 := strconv.ParseUint(fs[1], 10, 64)
		used, err2 := strconv.ParseUint(fs[2], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		disks = append(disks, Disk{Mount: strings.Join(fs[5:], " "), Size: size, Used: used})
	}
	return disks
}

// parseSockets reads `ss -Hlntup`: netid, state, recv-q, send-q, local
// address:port, peer, process.
func parseSockets(lines []string) []Socket {
	var socks []Socket
	for _, line := range lines {
		fs := strings.Fields(line)
		if len(fs) < 5 {
			continue
		}
		i := strings.LastIndexByte(fs[4], ':')
		if i < 0 {
			continue
		}
		port, err := strconv.Atoi(fs[4][i+1:])
		if err != nil {
			continue
		}
		addr := strings.Trim(fs[4][:i], "[]")
		addr, _, _ = strings.Cut(addr, "%") // 127.0.0.53%lo
		s := Socket{Proto: fs[0], Address: addr, Port: port}
		if len(fs) > 6 {
			if _, rest, ok := strings.Cut(fs[6], `(("`); ok {
				s.Process, _, _ = strings.Cut(rest, `"`)
			}
		}
		socks = append(socks, s)
	}
	return socks
}

// parseUFW reads `ufw status`: the status line, then a header and one rule
// a line, its columns padded with spaces.
func parseUFW(lines []string) Firewall {
	var fw Firewall
	for _, line := range lines {
		fs := strings.Fields(line)
		switch {
		case len(fs) >= 2 && fs[0] == "Status:":
			fw.Active = fs[1] == "active"
		case len(fs) == 0, fs[0] == "To", strings.HasPrefix(fs[0], "--"):
		default:
			fw.Rules = append(fw.Rules, strings.Join(fs, " "))
		}
	}
	return fw
}
