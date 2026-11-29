package ops

import (
	"encoding/json"
	"strings"
	"testing"
)

const pem = "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAABG5vbmU=\n-----END OPENSSH PRIVATE KEY-----"

func TestRedactText(t *testing.T) {
	r := NewRedactor("123456:telegram-bot-token", "s3cr3t-webhook")
	cases := []struct{ name, in, want string }{
		{"known secret", "token 123456:telegram-bot-token sent", "token [REDACTED] sent"},
		{"two known secrets", "s3cr3t-webhook and 123456:telegram-bot-token", "[REDACTED] and [REDACTED]"},
		{"private key", "key:\n" + pem + "\ndone", "key:\n[REDACTED]\ndone"},
		{"private key cut short", "key:\n-----BEGIN RSA PRIVATE KEY-----\nMIIE", "key:\n[REDACTED]"},
		{"_KEY=", "API_KEY=abc123 next", "API_KEY=[REDACTED] next"},
		{"_TOKEN=", "export GITHUB_TOKEN=ghp_x;", "export GITHUB_TOKEN=[REDACTED];"},
		{"_SECRET:", "client_secret: abc", "client_secret: [REDACTED]"},
		{"password=", "mysql password=hunter2 -h db", "mysql password=[REDACTED] -h db"},
		{"PASSWORD quoted", `ADMIN_PASSWORD="two words"`, `ADMIN_PASSWORD="[REDACTED]"`},
		{"password in a URL query", "https://x/?user=a&password=pw&x=1", "https://x/?user=a&password=[REDACTED]&x=1"},
		{"public key stays", "-----BEGIN PUBLIC KEY-----", "-----BEGIN PUBLIC KEY-----"},
		{"keys and tokens as words stay", "KEY_PATH=/etc/x keyboard=us", "KEY_PATH=/etc/x keyboard=us"},
	}
	for _, c := range cases {
		if got := r.Redact(c.in); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

// Tool results go out as JSON. Redacting the JSON text must leave valid
// JSON and catch secrets whose JSON form is escaped.
func TestRedactJSON(t *testing.T) {
	r := NewRedactor(`pa"ss\word`)
	v := map[string]any{
		"stdout": "DB_PASSWORD=hunter2\n" + pem + "\n",
		"env":    []string{`SECRET="x"`, `pa"ss\word`},
		"plain":  "nothing here",
	}
	b, _ := json.Marshal(v)
	out := r.Redact(string(b))
	var back map[string]any
	if err := json.Unmarshal([]byte(out), &back); err != nil {
		t.Fatalf("not JSON any more: %v\n%s", err, out)
	}
	for _, leak := range []string{"hunter2", "b3BlbnNzaC1rZXk", `pa\"ss\\word`, "ss\\\\word"} {
		if strings.Contains(out, leak) {
			t.Errorf("%q leaks in %s", leak, out)
		}
	}
	if back["plain"] != "nothing here" {
		t.Errorf("plain changed: %v", back["plain"])
	}
}

func TestRedactorIgnoresShortSecrets(t *testing.T) {
	// A one-letter "secret" would blank out every a in the output.
	r := NewRedactor("", "a", "ab")
	if got := r.Redact("a cat and a bat"); got != "a cat and a bat" {
		t.Errorf("got %q", got)
	}
}
