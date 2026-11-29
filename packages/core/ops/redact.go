package ops

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

// Redacted replaces every secret Redact finds.
const Redacted = "[REDACTED]"

// minSecret is the shortest known secret Redact replaces: shorter ones
// would blank out ordinary words.
const minSecret = 6

var (
	// A private key block, or what is left of one cut short. It stops at a
	// double quote so that a JSON string around it stays whole.
	privateKey = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----(?:[^"]*?-----END [A-Z0-9 ]*PRIVATE KEY-----|[^"]*)`)
	// NAME_KEY=, NAME_TOKEN=, NAME_SECRET=, password= and the like, with =
	// or :. The value is a quoted string (possibly JSON-escaped quotes) or
	// a bare word.
	assignment = regexp.MustCompile(`(?i)(\b[a-z0-9_]*(?:_key|_token|_secret|password|passwd)\b)(\s*[=:]\s*)(\\?"[^"\\]*\\?"|'[^']*'|[^\s"'\\,;&]+)`)
)

// Redactor removes secrets from text before it leaves the app: known
// secret values, private key blocks and NAME_KEY=value style assignments
// (docs/SPEC.md §5.1).
type Redactor struct {
	known []string // longest first, each also in its JSON-escaped form
}

// NewRedactor returns a Redactor for the given known secrets, such as
// channel tokens. Empty and very short values are ignored.
func NewRedactor(secrets ...string) *Redactor {
	r := &Redactor{}
	for _, s := range secrets {
		if len(s) < minSecret {
			continue
		}
		r.known = append(r.known, s)
		if b, _ := json.Marshal(s); string(b[1:len(b)-1]) != s {
			r.known = append(r.known, string(b[1:len(b)-1]))
		}
	}
	slices.SortFunc(r.known, func(a, b string) int { return len(b) - len(a) })
	return r
}

// Redact returns s with its secrets replaced by Redacted. When s is JSON,
// the result is JSON too.
func (r *Redactor) Redact(s string) string {
	for _, k := range r.known {
		s = strings.ReplaceAll(s, k, Redacted)
	}
	s = privateKey.ReplaceAllString(s, Redacted)
	return assignment.ReplaceAllStringFunc(s, func(m string) string {
		sub := assignment.FindStringSubmatch(m)
		name, sep, val := sub[1], sub[2], sub[3]
		switch {
		case strings.HasPrefix(val, `\"`):
			return name + sep + `\"` + Redacted + `\"`
		case strings.HasPrefix(val, `"`), strings.HasPrefix(val, `'`):
			return name + sep + val[:1] + Redacted + val[:1]
		}
		return name + sep + Redacted
	})
}
