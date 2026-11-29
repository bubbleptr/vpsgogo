// Package plan shows a renewal plan the same way on every page: how many
// days it has left, in words and in the color of its urgency.
package plan

import (
	"fmt"
	"strings"
	"time"

	"github.com/bubbleptr/vpsgogo/apps/desktop/shared/theme"
	"github.com/bubbleptr/vpsgogo/packages/core/renewal"
	"github.com/egoist/mygo/ui"
)

// Left says how long s has left on today, as "12 days left" or
// "Expired 3 days ago".
func Left(s renewal.Subscription, today renewal.Date) string {
	switch n := s.DaysLeft(today); {
	case n == 0:
		return "Expires today"
	case n == 1:
		return "1 day left"
	case n > 1:
		return fmt.Sprintf("%d days left", n)
	case n == -1:
		return "Expired yesterday"
	default:
		return fmt.Sprintf("Expired %d days ago", -n)
	}
}

// Summary describes s without its days left, as
// "Expires 2026-12-15 · monthly · 5.99 USD".
func Summary(s renewal.Subscription) string {
	parts := []string{"Expires " + s.ExpiresAt.String(), string(s.Cycle)}
	if s.Price != "" {
		parts = append(parts, strings.TrimSpace(s.Price+" "+s.Currency))
	}
	return strings.Join(parts, " · ")
}

// Badge shows Left, as a status label when it is time to renew or too
// late, which say so in words, so the warning does not rest on color.
func Badge(c *ui.Context, s renewal.Subscription, today renewal.Date) ui.Element {
	switch s.Urgency(today) {
	case renewal.Overdue:
		return theme.Label(c, theme.Bad, Left(s, today))
	case renewal.Soon:
		return theme.Label(c, theme.Warn, Left(s, today)+" · renew soon")
	}
	return ui.Text(c, Left(s, today)).FontWeight(600)
}

// Amounts lists sums per currency, as "48 EUR · 5.99 USD"; "" for none.
func Amounts(as []renewal.Amount) string {
	parts := make([]string, len(as))
	for i, a := range as {
		parts[i] = strings.TrimSpace(a.Total + " " + a.Currency)
	}
	return strings.Join(parts, " · ")
}

// Month is the first and last day of today's month.
func Month(today renewal.Date) (from, to renewal.Date) {
	return renewal.Date{Year: today.Year, Month: today.Month, Day: 1},
		renewal.DateOf(time.Date(today.Year, today.Month+1, 0, 0, 0, 0, 0, time.UTC))
}
