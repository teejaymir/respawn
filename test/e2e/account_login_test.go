//go:build e2e

package e2e

import (
	"strings"
	"testing"
)

// testLoginUserAgent prüft, dass die Kennung des Browsers den Login nie verhindert: Sie kommt vom Browser und
// kann lang, mehrbyteig oder kaputt sein. Gekürzt wird nach Zeichen, sonst bliebe ein halbes Zeichen übrig, das
// PostgreSQL ablehnt.
func (s *suite) testLoginUserAgent(t *testing.T) {
	credentials := formValues("email", "gast@example.org", "password", "neuespw123")
	storedUserAgent := func() string {
		return s.queryText(t, `SELECT s.user_agent FROM sessions s JOIN users u ON u.id=s.user_id
		                       WHERE u.email='gast@example.org' ORDER BY s.created_at DESC LIMIT 1`)
	}
	for _, testCase := range []struct{ name, userAgent, want string }{
		{"Umlaut an der Grenze von 255 Bytes", strings.Repeat("a", 254) + "ü" + "Ende", strings.Repeat("a", 254) + "ü"},
		{"nur Umlaute", strings.Repeat("ä", 300), strings.Repeat("ä", 255)},
		{"kaputtes UTF-8", "Browser \xff\xc3 1.0", "Browser  1.0"},
	} {
		s.check(t, "Login, Kennung des Browsers: "+testCase.name, "303",
			s.newClient(t).postWithHeader(t, "/login", credentials, "User-Agent", testCase.userAgent).code())
		s.check(t, "… gespeichert", testCase.want, storedUserAgent())
	}
}
