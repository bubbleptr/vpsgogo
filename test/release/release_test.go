//go:build release

// Package release checks what `mygo build -platform darwin/universal`
// wrote to apps/desktop/build (docs/SPEC.md §8, M8): the disk image, an
// app that carries gogo-agent for both VPS architectures, and an update
// archive signed with the key in mygo.json. It shows a build signed with
// the wrong key fails here; refusing a bad update when installing is
// mygo's updater, which this does not run.
package release

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

const desktop = "../../apps/desktop"

var out = filepath.Join(desktop, "build", "darwin-universal")

type config struct {
	Version string
	Updates struct {
		PublicKey string `json:"publicKey"`
	}
}

type manifest struct {
	Version   string
	URL       string
	Size      int64
	Signature string
}

func readConfig(t *testing.T) config {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(desktop, "mygo.json"))
	if err != nil {
		t.Fatal(err)
	}
	var c config
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

// verify is mygo's check: an Ed25519 signature of the archive's SHA-256.
func verify(pub ed25519.PublicKey, archive []byte, signature string) bool {
	sum := sha256.Sum256(archive)
	sig, err := base64.StdEncoding.DecodeString(signature)
	return err == nil && ed25519.Verify(pub, sum[:], sig)
}

func TestDiskImageAndApp(t *testing.T) {
	c := readConfig(t)
	if dmgs, _ := filepath.Glob(filepath.Join(out, "*-"+c.Version+".dmg")); len(dmgs) != 1 {
		t.Fatalf("disk images for %s: %v", c.Version, dmgs)
	}
	app := filepath.Join(out, "VPSGoGo.app")
	if b, err := exec.Command("codesign", "--verify", "--deep", "--strict", app).CombinedOutput(); err != nil {
		t.Fatalf("codesign --verify: %v\n%s", err, b)
	}
	exe, err := os.ReadFile(filepath.Join(app, "Contents", "MacOS", "VPSGoGo"))
	if err != nil {
		t.Fatal(err)
	}
	for _, arch := range []string{"amd64", "arm64"} {
		agent, err := os.ReadFile(filepath.Join(desktop, "embed", "agent", "gogo-agent-linux-"+arch))
		if err != nil {
			t.Fatal(err)
		}
		mid := agent[len(agent)/2 : len(agent)/2+4096]
		if !bytes.Contains(exe, mid) {
			t.Errorf("the app does not carry gogo-agent for linux/%s", arch)
		}
	}
}

func TestUpdateIsSignedWithTheAppsKey(t *testing.T) {
	c := readConfig(t)
	pub, err := base64.StdEncoding.DecodeString(c.Updates.PublicKey)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		t.Fatalf("mygo.json's public key: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(out, "update-darwin-universal.json"))
	if err != nil {
		t.Fatalf("no update manifest; was the build given MYGO_UPDATER_PRIVATE_KEY? %v", err)
	}
	var m manifest
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m.Version != c.Version {
		t.Errorf("manifest version %s, app %s", m.Version, c.Version)
	}
	archive, err := os.ReadFile(filepath.Join(out, filepath.Base(m.URL)))
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(archive)) != m.Size {
		t.Errorf("archive is %d bytes, manifest says %d", len(archive), m.Size)
	}
	if !verify(ed25519.PublicKey(pub), archive, m.Signature) {
		t.Fatal("the update archive is not signed with mygo.json's key")
	}

	tampered := bytes.Clone(archive)
	tampered[len(tampered)/2] ^= 0xff
	if verify(ed25519.PublicKey(pub), tampered, m.Signature) {
		t.Error("a changed archive passes the signature check")
	}
	other, _, _ := ed25519.GenerateKey(nil)
	if verify(other, archive, m.Signature) {
		t.Error("the signature passes with another key")
	}
}
