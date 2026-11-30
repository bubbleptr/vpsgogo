package services

import (
	"context"
	"errors"

	"github.com/bubbleptr/vpsgogo/packages/core/fleet"
	"github.com/bubbleptr/vpsgogo/packages/core/renewal"
)

// OnChange sets f, which is called after the user's agent changed the
// fleet (docs/SPEC.md §4.1.1) so the app reloads it. Set it before
// StartMCP; f is called from the MCP server's goroutines.
func (l *Live) OnChange(f func()) { l.onChange = f }

// Register stores an imported server, and plan with it when not nil. A
// plan that would not be stored keeps the server from being stored too.
func (l *Live) Register(ctx context.Context, r fleet.Registration, plan *renewal.Subscription) (fleet.Server, error) {
	if plan != nil {
		p := *plan
		p.ServerID = "new" // checked before there is an ID
		if err := p.Validate(); err != nil {
			return fleet.Server{}, err
		}
	}
	s, err := l.fleet.Register(ctx, r)
	if err != nil {
		return fleet.Server{}, err
	}
	if plan != nil {
		p := *plan
		p.ServerID = s.ID
		if err := l.plans.Put(ctx, p); err != nil {
			return fleet.Server{}, errors.Join(err, l.fleet.Delete(ctx, s.ID))
		}
	}
	if l.onChange != nil {
		l.onChange()
	}
	return s, nil
}
