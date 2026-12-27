// Unit tests: validation of the editor and the content of the mail.

package circulars

import (
	"strings"
	"testing"

	"respawn/internal/mail"
)

func TestInputValidate(t *testing.T) {
	cases := []struct {
		name  string
		input Input
		field string // field with an error; empty = valid
	}{
		{"valid", Input{Subject: "Einlass ab 16 Uhr", Body: "Kommt vorbei."}, ""},
		{"subject at the limit", Input{Subject: strings.Repeat("ä", maxSubjectLength), Body: "x"}, ""},
		{"no subject", Input{Body: "x"}, "subject"},
		{"subject too long", Input{Subject: strings.Repeat("a", maxSubjectLength+1), Body: "x"}, "subject"},
		{"line feed", Input{Subject: "a\nBcc: x@example.org", Body: "x"}, "subject"},
		{"carriage return", Input{Subject: "a\rb", Body: "x"}, "subject"},
		{"tab", Input{Subject: "a\tb", Body: "x"}, "subject"},
		{"null byte", Input{Subject: "a\x00b", Body: "x"}, "subject"},
		{"unicode line separator", Input{Subject: "a\u2028b", Body: "x"}, "subject"},
		{"no body", Input{Subject: "a"}, "body"},
		{"body too long", Input{Subject: "a", Body: strings.Repeat("a", maxBodyLength+1)}, "body"},
		{"null byte in the body", Input{Subject: "a", Body: "a\x00b"}, "body"},
		{"broken UTF-8 in the body", Input{Subject: "a", Body: "a\xffb"}, "body"},
		{"line breaks and tabs in the body", Input{Subject: "a", Body: "a\n\tb"}, ""},
		{"body too complex", Input{Subject: "a", Body: strings.Repeat(">", 101)}, "body"}, // beyond the limits of internal/markdown
	}
	for _, testCase := range cases {
		fieldErrors := testCase.input.Validate()
		switch {
		case testCase.field == "" && len(fieldErrors) > 0:
			t.Errorf("%s: unexpected errors %v", testCase.name, fieldErrors)
		case testCase.field != "" && fieldErrors[testCase.field] == "":
			t.Errorf("%s: no error for %s: %v", testCase.name, testCase.field, fieldErrors)
		}
	}
}

func TestInputNormalize(t *testing.T) {
	input := Input{Subject: "  Betreff \n", Body: "\n Text \n"}
	input.Normalize()
	if input.Subject != "Betreff" || input.Body != "Text" {
		t.Errorf("not trimmed: %+v", input)
	}
}

// The mail shows user text escaped and links absolute – in both parts, with the real templates.
func TestMailContent(t *testing.T) {
	circular := CircularMail{Subject: "Plan <b>neu</b>", Body: "Der [Sitzplan](/events/1) <script>alert(1)</script>"}
	data := BuildMailData(circular, "https://lan.example.org")
	data.Reason = RecipientReason{Kind: "group", Name: "<i>Aufbau</i>"}
	data.NewsURL = "https://lan.example.org/news/5"
	data.IsTest = true

	message, err := (&mail.Service{}).Compose("somebody@example.org", MailTemplateName, data)
	if err != nil {
		t.Fatalf("composing: %v", err)
	}
	if !strings.HasPrefix(message.Subject, "[Test] Plan <b>neu</b>") {
		t.Errorf("subject: %q", message.Subject)
	}
	for _, expected := range []string{`href="https://lan.example.org/events/1"`, `href="https://lan.example.org/news/5"`,
		"Plan &lt;b&gt;neu&lt;/b&gt;", "&lt;i&gt;Aufbau&lt;/i&gt;"} {
		if !strings.Contains(message.HTML, expected) {
			t.Errorf("HTML part misses %q:\n%s", expected, message.HTML)
		}
	}
	for _, forbidden := range []string{"<script", "<i>Aufbau", "<b>neu"} {
		if strings.Contains(message.HTML, forbidden) {
			t.Errorf("HTML part contains %q", forbidden)
		}
	}
	for _, expected := range []string{"Sitzplan (https://lan.example.org/events/1)", "https://lan.example.org/news/5",
		"Gruppe „<i>Aufbau</i>“", "Testmail"} {
		if !strings.Contains(message.Text, expected) {
			t.Errorf("text part misses %q:\n%s", expected, message.Text)
		}
	}
}

// Without a reason, news link or test flag nothing extra appears.
func TestMailContentPlain(t *testing.T) {
	message, err := (&mail.Service{}).Compose("somebody@example.org", MailTemplateName,
		BuildMailData(CircularMail{Subject: "Hallo", Body: "Nur Text."}, "https://lan.example.org"))
	if err != nil {
		t.Fatalf("composing: %v", err)
	}
	for _, part := range []string{message.Text, message.HTML} {
		for _, unwanted := range []string{"Testmail", "Im Browser lesen", "Du bekommst diese Mail, weil"} {
			if strings.Contains(part, unwanted) {
				t.Errorf("unexpected %q:\n%s", unwanted, part)
			}
		}
	}
	if message.Subject != "Hallo" {
		t.Errorf("subject: %q", message.Subject)
	}
}
