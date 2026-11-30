// Package fleet keeps the user's servers: where they are, which host key is
// pinned and which user VPSGoGo logs in as. Private keys live in the vault,
// never in the database. See docs/SPEC.md §3.
package fleet

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/bubbleptr/vpsgogo/packages/core/vault"
)

// ErrNotFound is returned for a server ID that is not in the fleet.
var ErrNotFound = errors.New("fleet: server not found")

// OpsUser is the user VPSGoGo creates on a server and logs in as once it
// is provisioned.
const OpsUser = "gogo"

// Server is one VPS.
type Server struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Host      string    `json:"host"`
	Port      int       `json:"port"`
	User      string    `json:"user"`      // the login user until provisioning switches to gogo
	HostKeyFP string    `json:"hostKeyFp"` // empty until the user confirms it
	Provider  string    `json:"provider"`
	CreatedAt time.Time `json:"createdAt"`
	// Imported servers were registered by the user's agent (docs/SPEC.md
	// §4.1.1): VPSGoGo may install monitoring on them but never hardens them.
	Imported bool `json:"imported"`
}

// Registration is an existing server the user's agent found and the user
// confirmed. Registering it stores a record and sends nothing to the server.
type Registration struct {
	NewServer
	// User is who installing monitoring logs in as: root, or a user with
	// password-less sudo. Empty means root.
	User string `json:"user"`
}

var loginUserRE = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

// NewServer is what the user enters to add a server.
type NewServer struct {
	Name     string `json:"name"`
	Host     string `json:"host"`
	Port     int    `json:"port"` // 0 means 22
	Provider string `json:"provider"`
}

func (n NewServer) normalize() (NewServer, error) {
	n.Host = strings.TrimSpace(n.Host)
	n.Name = strings.TrimSpace(n.Name)
	n.Provider = strings.TrimSpace(n.Provider)
	if n.Host == "" {
		return n, errors.New("fleet: host is required")
	}
	if ip := net.ParseIP(n.Host); ip != nil {
		n.Host = ip.String() // one spelling per address: 2001:db8::1
	} else if !isHostname(n.Host) {
		return n, fmt.Errorf("fleet: %q is not an IP address or host name", n.Host)
	}
	if n.Port == 0 {
		n.Port = 22
	}
	if n.Port < 1 || n.Port > 65535 {
		return n, fmt.Errorf("fleet: port %d is out of range", n.Port)
	}
	if n.Name == "" {
		n.Name = n.Host
	}
	return n, nil
}

// sameHost compares IP addresses by value, whatever their spelling, and
// host names ignoring case.
func sameHost(a, b string) bool {
	if ia, ib := net.ParseIP(a), net.ParseIP(b); ia != nil && ib != nil {
		return ia.Equal(ib)
	}
	return strings.EqualFold(a, b)
}

func isHostname(h string) bool {
	if len(h) > 253 {
		return false
	}
	for _, label := range strings.Split(h, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}

// Repository stores servers.
type Repository interface {
	Insert(ctx context.Context, s Server) error
	Get(ctx context.Context, id string) (Server, error)
	List(ctx context.Context) ([]Server, error)
	Delete(ctx context.Context, id string) error
	UpdateUser(ctx context.Context, id, user string) error
	UpdateHostKey(ctx context.Context, id, fingerprint string) error
}

// Service is the fleet's use cases.
type Service struct {
	repo  Repository
	vault vault.Vault
	now   func() time.Time
	// register makes Register's duplicate check and insert one step:
	// agents may register from several sessions at once.
	register sync.Mutex
}

func NewService(repo Repository, v vault.Vault) *Service {
	return &Service{repo: repo, vault: v, now: time.Now}
}

// Add stores a server whose host key fingerprint the user has confirmed.
func (s *Service) Add(ctx context.Context, n NewServer, fingerprint string) (Server, error) {
	n, err := n.normalize()
	if err != nil {
		return Server{}, err
	}
	if fingerprint == "" {
		return Server{}, errors.New("fleet: the host key fingerprint must be confirmed first")
	}
	srv := Server{
		ID:        newID(),
		Name:      n.Name,
		Host:      n.Host,
		Port:      n.Port,
		User:      "root",
		HostKeyFP: fingerprint,
		Provider:  n.Provider,
		CreatedAt: s.now().UTC().Truncate(time.Millisecond),
	}
	if err := s.repo.Insert(ctx, srv); err != nil {
		return Server{}, err
	}
	return srv, nil
}

// Register stores an imported server without its host key, which the user
// confirms when installing monitoring. It refuses an address and port that
// is already in the fleet, and a name or address that a lookup by name, ID
// or address would confuse with another server.
func (s *Service) Register(ctx context.Context, r Registration) (Server, error) {
	n, err := r.normalize()
	if err != nil {
		return Server{}, err
	}
	user := strings.TrimSpace(r.User)
	switch {
	case user == "":
		return Server{}, errors.New("fleet: give the user you log in to this server as: root, or a user with password-less sudo. Installing monitoring logs in as it. Ask the user or read it from where they keep their servers; don't guess")
	case user == OpsUser:
		return Server{}, fmt.Errorf("fleet: %s is the user VPSGoGo creates; give the user you log in as", OpsUser)
	case !loginUserRE.MatchString(user):
		return Server{}, fmt.Errorf("fleet: %q is not a Linux user name", user)
	}
	s.register.Lock()
	defer s.register.Unlock()
	all, err := s.repo.List(ctx)
	if err != nil {
		return Server{}, err
	}
	for _, o := range all {
		switch {
		case sameHost(o.Host, n.Host) && o.Port == n.Port:
			return Server{}, fmt.Errorf("fleet: %s:%d is already in VPSGoGo as %s", n.Host, n.Port, o.Name)
		case strings.EqualFold(o.Name, n.Name), strings.EqualFold(o.Host, n.Name), o.ID == n.Name:
			return Server{}, fmt.Errorf("fleet: the name %s is taken by server %s (%s); choose another", n.Name, o.Name, o.ID)
		case strings.EqualFold(o.Name, n.Host):
			return Server{}, fmt.Errorf("fleet: the address %s is the name of server %s; rename one of them", n.Host, o.Name)
		}
	}
	srv := Server{
		ID:        newID(),
		Name:      n.Name,
		Host:      n.Host,
		Port:      n.Port,
		User:      user,
		Provider:  n.Provider,
		CreatedAt: s.now().UTC().Truncate(time.Millisecond),
		Imported:  true,
	}
	if err := s.repo.Insert(ctx, srv); err != nil {
		return Server{}, err
	}
	return srv, nil
}

func (s *Service) Get(ctx context.Context, id string) (Server, error) { return s.repo.Get(ctx, id) }

func (s *Service) List(ctx context.Context) ([]Server, error) { return s.repo.List(ctx) }

// SetUser records the login user, which provisioning switches from root to gogo.
func (s *Service) SetUser(ctx context.Context, id, user string) error {
	return s.repo.UpdateUser(ctx, id, user)
}

// PinHostKey stores the host key fingerprint the user confirmed for an
// imported server. A pinned key is never replaced: a different one means the
// server was reinstalled or someone is in the middle.
func (s *Service) PinHostKey(ctx context.Context, id, fingerprint string) error {
	if fingerprint == "" {
		return errors.New("fleet: no fingerprint to pin")
	}
	srv, err := s.repo.Get(ctx, id)
	switch {
	case err != nil:
		return err
	case srv.HostKeyFP == fingerprint:
		return nil
	case srv.HostKeyFP != "":
		return fmt.Errorf("fleet: %s's host key is now %s, not the %s you confirmed before", srv.Name, fingerprint, srv.HostKeyFP)
	}
	return s.repo.UpdateHostKey(ctx, id, fingerprint)
}

// Delete removes the server and its private key.
func (s *Service) Delete(ctx context.Context, id string) error {
	if err := s.vault.Delete(privateKeyRef(id)); err != nil {
		return err
	}
	return s.repo.Delete(ctx, id)
}

// SetPrivateKey keeps the server's SSH private key in the vault.
func (s *Service) SetPrivateKey(id string, privatePEM []byte) error {
	return s.vault.Set(privateKeyRef(id), privatePEM)
}

// PrivateKey returns the server's SSH private key.
func (s *Service) PrivateKey(id string) ([]byte, error) { return s.vault.Get(privateKeyRef(id)) }

func privateKeyRef(id string) string { return "server/" + id + "/ssh-key" }

func newID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}
