package mail

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"net/smtp"
	"slices"
	"strings"
	"testing"
	"time"

	"respawn/internal/mail/mailtest"
)

// ---------- Settings ----------

// validInput is a complete form that passes Validate.
func validInput() SettingsInput {
	return SettingsInput{IsEnabled: true, Host: "smtp.example.org", Port: "587", Encryption: EncryptionStartTLS,
		FromAddress: "respawn@example.org", FromName: "Respawn"}
}

// TestValidate checks the field errors of the settings form.
func TestValidate(t *testing.T) {
	cases := []struct {
		name      string
		change    func(*SettingsInput)
		hasStored bool
		wantField string // "" = valid
	}{
		{"valid", func(*SettingsInput) {}, false, ""},
		{"ip address", func(input *SettingsInput) { input.Host = "192.168.1.10" }, false, ""},
		{"empty port means default", func(input *SettingsInput) { input.Port = "" }, false, ""},
		{"host required when enabled", func(input *SettingsInput) { input.Host = "" }, false, "host"},
		{"host empty when disabled", func(input *SettingsInput) { input.Host = ""; input.IsEnabled = false }, false, ""},
		{"host with port", func(input *SettingsInput) { input.Host = "smtp.example.org:25" }, false, "host"},
		{"host with line break", func(input *SettingsInput) { input.Host = "smtp\r\nRCPT TO:<x@y>" }, false, "host"},
		{"host too long", func(input *SettingsInput) { input.Host = strings.Repeat("a", 254) }, false, "host"},
		{"port zero", func(input *SettingsInput) { input.Port = "0" }, false, "port"},
		{"port too big", func(input *SettingsInput) { input.Port = "65536" }, false, "port"},
		{"port not a number", func(input *SettingsInput) { input.Port = "abc" }, false, "port"},
		{"unknown encryption", func(input *SettingsInput) { input.Encryption = "ssl3" }, false, "encryption"},
		{"username without password", func(input *SettingsInput) { input.Username = "user" }, false, "password"},
		{"username with stored password", func(input *SettingsInput) { input.Username = "user" }, true, ""},
		{"username, stored password removed", func(input *SettingsInput) {
			input.Username, input.ShouldRemovePassword = "user", true
		}, true, "password"},
		{"username with line break", func(input *SettingsInput) { input.Username = "a\nb"; input.Password = "x" }, false, "username"},
		{"password too long", func(input *SettingsInput) { input.Password = strings.Repeat("p", 501) }, false, "password"},
		{"from address required", func(input *SettingsInput) { input.FromAddress = "" }, false, "from_address"},
		{"from address invalid", func(input *SettingsInput) { input.FromAddress = "kein-at" }, false, "from_address"},
		{"from address with name", func(input *SettingsInput) { input.FromAddress = "Respawn <a@b.de>" }, false, "from_address"},
		{"from address with line break", func(input *SettingsInput) { input.FromAddress = "a@b.de\r\nBcc: c@d.de" }, false, "from_address"},
		{"from name with line break", func(input *SettingsInput) { input.FromName = "Respawn\r\nBcc: x@y.de" }, false, "from_name"},
		{"from name too long", func(input *SettingsInput) { input.FromName = strings.Repeat("n", 101) }, false, "from_name"},
		{"reply-to invalid", func(input *SettingsInput) { input.ReplyToAddress = "nope" }, false, "reply_to_address"},
		{"reply-to valid", func(input *SettingsInput) { input.ReplyToAddress = "orga@example.org" }, false, ""},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			input := validInput()
			testCase.change(&input)
			input.Normalize()
			fieldErrors := input.Validate(testCase.hasStored)
			if testCase.wantField == "" {
				if len(fieldErrors) > 0 {
					t.Fatalf("expected no errors, got %v", fieldErrors)
				}
				return
			}
			if _, hasError := fieldErrors[testCase.wantField]; !hasError || len(fieldErrors) != 1 {
				t.Fatalf("expected exactly an error for %q, got %v", testCase.wantField, fieldErrors)
			}
		})
	}
}

// ---------- Message builder ----------

// testSender is the sender of the builder tests.
var testSender = sender{Address: "respawn@lan.example.org", Name: "Respawn LAN", ReplyToAddress: "orga@lan.example.org"}

// buildTestMessage builds a message and parses it with the fake's helpers.
func buildTestMessage(t *testing.T, message Message, from sender) mailtest.Message {
	t.Helper()
	rawMessage, err := buildMessage(message, from, time.Date(2026, 11, 13, 18, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("buildMessage: %v", err)
	}
	for _, line := range strings.Split(string(rawMessage), "\r\n") {
		if len(line) > 998 {
			t.Fatalf("line longer than 998 characters: %d", len(line))
		}
		if strings.Contains(line, "\n") || strings.Contains(line, "\r") {
			t.Fatalf("bare line break in %q", line)
		}
	}
	return mailtest.Message{Data: string(rawMessage)}
}

// TestBuildMessage checks headers, encoding and both parts.
func TestBuildMessage(t *testing.T) {
	built := buildTestMessage(t, Message{
		To: "gast@example.org", Subject: "Turnier „Größte Halle“ startet",
		Text: "Hallo Jürgen,\nes geht los.\n", HTML: "<p>Hallo J&uuml;rgen, es geht los.</p>",
	}, testSender)

	checks := map[string]string{
		"From":           `"Respawn LAN" <respawn@lan.example.org>`,
		"To":             "<gast@example.org>",
		"Reply-To":       "<orga@lan.example.org>",
		"Subject":        "Turnier „Größte Halle“ startet",
		"Date":           "Fri, 13 Nov 2026 18:00:00 +0000",
		"MIME-Version":   "1.0",
		"Auto-Submitted": "auto-generated",
	}
	for name, want := range checks {
		if got := built.Header(name); got != want {
			t.Errorf("header %s: want %q, got %q", name, want, got)
		}
	}
	if raw := built.RawHeader("Subject"); !strings.HasPrefix(raw, "=?utf-8?q?") {
		t.Errorf("subject not RFC 2047 encoded: %q", raw)
	}
	if messageID := built.Header("Message-ID"); !strings.HasPrefix(messageID, "<") || !strings.HasSuffix(messageID, "@lan.example.org>") {
		t.Errorf("message-id: %q", messageID)
	}
	if !strings.HasPrefix(built.Header("Content-Type"), "multipart/alternative; boundary=") {
		t.Errorf("content-type: %q", built.Header("Content-Type"))
	}
	parts, err := built.Parts()
	if err != nil || len(parts) != 2 {
		t.Fatalf("parts: %v, %d", err, len(parts))
	}
	if parts[0].ContentType != "text/plain; charset=utf-8" || parts[1].ContentType != "text/html; charset=utf-8" {
		t.Errorf("part types: %q, %q", parts[0].ContentType, parts[1].ContentType)
	}
	if parts[0].Body != "Hallo Jürgen,\r\nes geht los.\r\n" {
		t.Errorf("text part: %q", parts[0].Body)
	}
	if built.HTML() != "<p>Hallo J&uuml;rgen, es geht los.</p>" {
		t.Errorf("html part: %q", built.HTML())
	}
	if !strings.Contains(built.Data, "Content-Transfer-Encoding: quoted-printable") || strings.Contains(built.Data, "ü") {
		t.Error("parts are not quoted-printable (raw umlaut in the data)")
	}
}

// TestBuildMessageWithoutOptionalHeaders: no Reply-To without an address, plain From
// without a name, ASCII subject unencoded, long subjects folded.
func TestBuildMessageWithoutOptionalHeaders(t *testing.T) {
	longSubject := strings.Repeat("Langer Betreff ", 80)
	built := buildTestMessage(t, Message{To: "a@example.org", Subject: longSubject, Text: "x", HTML: "<p>x</p>"},
		sender{Address: "respawn@example.org"})
	if built.Header("Reply-To") != "" {
		t.Errorf("unexpected reply-to %q", built.Header("Reply-To"))
	}
	if got := built.Header("From"); got != "<respawn@example.org>" {
		t.Errorf("from: %q", got)
	}
	if got := built.Header("Subject"); got != strings.TrimSpace(longSubject) && got != longSubject {
		t.Errorf("long subject changed: %q", got)
	}

	umlautSubject := strings.Repeat("Größe ", 60)
	built = buildTestMessage(t, Message{To: "a@example.org", Subject: umlautSubject, Text: "x", HTML: "x"}, testSender)
	if got := built.Header("Subject"); got != umlautSubject {
		t.Errorf("long encoded subject: %q", got)
	}
}

// TestBuildMessageRefusesInjection: line breaks in header values and malformed addresses are
// refused before anything is sent.
func TestBuildMessageRefusesInjection(t *testing.T) {
	base := Message{To: "gast@example.org", Subject: "Hallo", Text: "x", HTML: "x"}
	cases := map[string]struct {
		message Message
		from    sender
	}{
		"subject CRLF":        {Message{To: base.To, Subject: "Hallo\r\nBcc: boese@example.org", Text: "x"}, testSender},
		"subject LF":          {Message{To: base.To, Subject: "Hallo\nBcc: boese@example.org", Text: "x"}, testSender},
		"empty subject":       {Message{To: base.To, Subject: " ", Text: "x"}, testSender},
		"recipient CRLF":      {Message{To: "gast@example.org\r\nBcc: boese@example.org", Subject: "x"}, testSender},
		"recipient with name": {Message{To: "Gast <gast@example.org>", Subject: "x"}, testSender},
		"two recipients":      {Message{To: "a@example.org, b@example.org", Subject: "x"}, testSender},
		"from name CRLF":      {base, sender{Address: "a@example.org", Name: "Respawn\r\nBcc: boese@example.org"}},
		"from address":        {base, sender{Address: "a@example.org>\r\nBcc: <b@example.org"}},
		"reply-to":            {base, sender{Address: "a@example.org", ReplyToAddress: "x\r\ny"}},
	}
	for name, testCase := range cases {
		if _, err := buildMessage(testCase.message, testCase.from, time.Now()); !errors.Is(err, ErrInvalidMessage) {
			t.Errorf("%s: want ErrInvalidMessage, got %v", name, err)
		}
	}
}

// TestBuildMessageDotStuffingSafe: a line with a single dot in the text does not end the
// message early (quoted-printable and the DATA writer take care of it) – checked end to end.
func TestBuildMessageDotStuffingSafe(t *testing.T) {
	fake := startFake(t, mailtest.Options{})
	settings := fakeSettings(fake, EncryptionNone)
	message := Message{To: "gast@example.org", Subject: "Punkt", Text: "vorher\n.\nnachher", HTML: "<p>.</p>"}
	sendThroughFake(t, settings, fake, message)
	received := fake.Messages()
	if len(received) != 1 || received[0].Text() != "vorher\r\n.\r\nnachher" {
		t.Fatalf("text after transport: %#v", received)
	}
}

// ---------- SMTP client against the fake ----------

// startFake starts a fake server that is closed after the test.
func startFake(t *testing.T, options mailtest.Options) *mailtest.Server {
	t.Helper()
	fake, err := mailtest.NewServer(options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fake.Close)
	return fake
}

// fakeSettings are settings pointing at the fake.
func fakeSettings(fake *mailtest.Server, encryption string) Settings {
	return Settings{IsEnabled: true, Host: fake.Host(), Port: fake.Port(), Encryption: encryption,
		FromAddress: "respawn@respawn.test", FromName: "Respawn"}
}

// sendThroughFake builds message and delivers it to the fake, failing the test on an error.
func sendThroughFake(t *testing.T, settings Settings, fake *mailtest.Server, message Message) {
	t.Helper()
	if err := sendWith(settings, fake, message); err != nil {
		t.Fatalf("deliver: %v", err)
	}
}

// sendWith delivers message with settings, trusting the fake's certificate.
func sendWith(settings Settings, fake *mailtest.Server, message Message) error {
	service := &Service{now: time.Now, rootCAs: fake.CertificatePool(),
		site: Site{PublicURL: func() string { return "https://lan.example.org/" }}}
	return service.deliver(context.Background(), settings, message)
}

// testMessage is a simple message to the fake.
var testMessage = Message{To: "gast@example.org", Subject: "Test", Text: "Hallo", HTML: "<p>Hallo</p>"}

// TestDeliverPlain: plain SMTP, envelope and EHLO name from the public address.
func TestDeliverPlain(t *testing.T) {
	fake := startFake(t, mailtest.Options{})
	sendThroughFake(t, fakeSettings(fake, EncryptionNone), fake, testMessage)
	received := fake.Messages()
	if len(received) != 1 {
		t.Fatalf("want 1 message, got %d", len(received))
	}
	got := received[0]
	if got.From != "respawn@respawn.test" || strings.Join(got.Recipients, ",") != "gast@example.org" ||
		got.IsTLS || got.EHLOName != "lan.example.org" {
		t.Errorf("unexpected envelope: %+v", got)
	}
	if got.Header("Subject") != "Test" || got.Text() != "Hallo" || got.HTML() != "<p>Hallo</p>" {
		t.Errorf("unexpected content: %q / %q / %q", got.Header("Subject"), got.Text(), got.HTML())
	}
}

// TestDeliverStartTLS: the upgrade happens and the mail travels encrypted.
func TestDeliverStartTLS(t *testing.T) {
	fake := startFake(t, mailtest.Options{ShouldOfferStartTLS: true})
	sendThroughFake(t, fakeSettings(fake, EncryptionStartTLS), fake, testMessage)
	if received := fake.Messages(); len(received) != 1 || !received[0].IsTLS {
		t.Fatalf("want one encrypted message, got %+v", received)
	}
}

// TestDeliverStartTLSRequired: without STARTTLS on the server nothing is sent.
func TestDeliverStartTLSRequired(t *testing.T) {
	fake := startFake(t, mailtest.Options{})
	err := sendWith(fakeSettings(fake, EncryptionStartTLS), fake, testMessage)
	if !errors.Is(err, ErrStartTLSUnsupported) {
		t.Fatalf("want ErrStartTLSUnsupported, got %v", err)
	}
	if len(fake.Messages()) != 0 {
		t.Fatal("message sent without STARTTLS")
	}
}

// TestDeliverImplicitTLS: TLS from the start.
func TestDeliverImplicitTLS(t *testing.T) {
	fake := startFake(t, mailtest.Options{IsImplicitTLS: true})
	sendThroughFake(t, fakeSettings(fake, EncryptionTLS), fake, testMessage)
	if received := fake.Messages(); len(received) != 1 || !received[0].IsTLS {
		t.Fatalf("want one encrypted message, got %+v", received)
	}
}

// TestDeliverUntrustedCertificate: a certificate the client does not trust is ErrTLS.
func TestDeliverUntrustedCertificate(t *testing.T) {
	fake := startFake(t, mailtest.Options{IsImplicitTLS: true})
	service := &Service{now: time.Now} // system pool: the fake's certificate is unknown
	err := service.deliver(context.Background(), fakeSettings(fake, EncryptionTLS), testMessage)
	if !errors.Is(err, ErrTLS) {
		t.Fatalf("want ErrTLS, got %v", err)
	}
}

// TestDeliverAuth: AUTH PLAIN over STARTTLS with the right and the wrong password.
func TestDeliverAuth(t *testing.T) {
	fake := startFake(t, mailtest.Options{ShouldOfferStartTLS: true, Username: "respawn", Password: "geheim"})
	settings := fakeSettings(fake, EncryptionStartTLS)
	settings.Username, settings.Password = "respawn", "geheim"
	sendThroughFake(t, settings, fake, testMessage)
	if received := fake.Messages(); len(received) != 1 || received[0].Username != "respawn" {
		t.Fatalf("want one authenticated message, got %+v", received)
	}

	settings.Password = "falsch"
	err := sendWith(settings, fake, testMessage)
	if !errors.Is(err, ErrAuthentication) || strings.Contains(err.Error(), "falsch") {
		t.Fatalf("want ErrAuthentication without the password, got %v", err)
	}

	// The server refuses every login (account locked): also ErrAuthentication
	settings.Password = "geheim"
	fake.FailLogin()
	if err := sendWith(settings, fake, testMessage); !errors.Is(err, ErrAuthentication) {
		t.Fatalf("want ErrAuthentication for a refused login, got %v", err)
	}
	fake.Reset()

	// Without a user name the client does not log in and the server refuses MAIL
	settings.Username, settings.Password = "", ""
	if err := sendWith(settings, fake, testMessage); !errors.Is(err, ErrRecipientRejected) {
		t.Fatalf("want ErrRecipientRejected without login, got %v", err)
	}
}

// TestDeliverAuthOverPlainConnection: encryption "none" chosen explicitly allows AUTH over a
// plain connection; the plain-text check itself refuses it for remote hosts otherwise.
func TestDeliverAuthOverPlainConnection(t *testing.T) {
	fake := startFake(t, mailtest.Options{Username: "respawn", Password: "geheim"})
	settings := fakeSettings(fake, EncryptionNone)
	settings.Username, settings.Password = "respawn", "geheim"
	sendThroughFake(t, settings, fake, testMessage)

	auth := &plainAuth{username: "u", password: "p", host: "smtp.example.org"}
	if _, _, err := auth.Start(&smtp.ServerInfo{Name: "smtp.example.org"}); !errors.Is(err, errPlainConnection) {
		t.Fatalf("want errPlainConnection for a remote plain connection, got %v", err)
	}
	if _, _, err := auth.Start(&smtp.ServerInfo{Name: "smtp.example.org", TLS: true}); err != nil {
		t.Fatalf("TLS connection refused: %v", err)
	}
	loopback := &plainAuth{username: "u", password: "p", host: "127.0.0.1"}
	if _, _, err := loopback.Start(&smtp.ServerInfo{Name: "127.0.0.1"}); err != nil {
		t.Fatalf("loopback refused: %v", err)
	}
}

// TestDeliverFailures: rejected recipient, dropped connection, nobody listening, cancelled context.
func TestDeliverFailures(t *testing.T) {
	fake := startFake(t, mailtest.Options{})
	settings := fakeSettings(fake, EncryptionNone)

	fake.FailRecipient("gast@example.org")
	if err := sendWith(settings, fake, testMessage); !errors.Is(err, ErrRecipientRejected) || !strings.Contains(err.Error(), "550") {
		t.Errorf("want ErrRecipientRejected with 550, got %v", err)
	} else if !IsPermanentFailure(err) {
		t.Errorf("550 must be permanent: %v", err)
	}
	fake.Reset()

	fake.DeferRecipient("gast@example.org")
	if err := sendWith(settings, fake, testMessage); !errors.Is(err, ErrRecipientRejected) || IsPermanentFailure(err) {
		t.Errorf("want a temporary ErrRecipientRejected for 450, got %v", err)
	}
	fake.AcceptRecipient("gast@example.org")
	if err := sendWith(settings, fake, testMessage); err != nil {
		t.Errorf("accepted again: %v", err)
	}
	fake.Reset()

	fake.CloseAtCommand("DATA")
	if err := sendWith(settings, fake, testMessage); !errors.Is(err, ErrDelivery) || IsPermanentFailure(err) {
		t.Errorf("want a temporary ErrDelivery for a dropped connection, got %v", err)
	}
	fake.Reset()
	if len(fake.Messages()) != 0 {
		t.Error("message recorded despite failures")
	}

	unreachable := settings
	unreachable.Port = 1 // nobody listens on port 1 of 127.0.0.1
	if err := sendWith(unreachable, fake, testMessage); !errors.Is(err, ErrConnection) || IsPermanentFailure(err) {
		t.Errorf("want a temporary ErrConnection, got %v", err)
	}
	if !IsPermanentFailure(fmt.Errorf("%w: header", ErrInvalidMessage)) {
		t.Error("an invalid message must be permanent")
	}

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	service := &Service{now: time.Now}
	if err := service.deliver(cancelled, settings, testMessage); err == nil {
		t.Error("cancelled context: want an error")
	}
}

// TestDeliverHangingServer: a server that stops answering ends in ErrTimeout at the deadline
// of the context – the caller (the notification queue) decides how long it waits.
func TestDeliverHangingServer(t *testing.T) {
	fake := startFake(t, mailtest.Options{})
	fake.HangAtCommand("MAIL")
	service := &Service{now: time.Now, site: Site{PublicURL: func() string { return "https://lan.example.org/" }}}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	startedAt := time.Now()
	err := service.deliver(ctx, fakeSettings(fake, EncryptionNone), testMessage)
	if !errors.Is(err, ErrTimeout) || IsPermanentFailure(err) {
		t.Errorf("want a temporary ErrTimeout, got %v", err)
	}
	if elapsed := time.Since(startedAt); elapsed > 5*time.Second {
		t.Errorf("gave up after %v, want the deadline of the context", elapsed)
	}
	if len(fake.Messages()) != 0 {
		t.Error("message recorded although the server hung")
	}
}

// TestSendRequiresEnabled: send refuses while the mail server is off or incomplete.
func TestSendRequiresEnabled(t *testing.T) {
	service := &Service{now: time.Now, settings: Settings{Host: "127.0.0.1", Port: 25, FromAddress: "a@b.de"}}
	if err := service.send(context.Background(), testMessage); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("want ErrNotConfigured, got %v", err)
	}
	if service.IsEnabled() || service.RequiresRegistrationConfirmation() {
		t.Fatal("disabled service reports enabled")
	}
	var nilService *Service
	if nilService.IsEnabled() || nilService.RequiresRegistrationConfirmation() {
		t.Fatal("nil service reports enabled")
	}
}

// ---------- Templates ----------

// TestCheckTemplates parses every mail template.
func TestCheckTemplates(t *testing.T) {
	if err := CheckTemplates(); err != nil {
		t.Fatal(err)
	}
	if _, err := loadMailTemplate("../layout"); err == nil {
		t.Fatal("template name with a path accepted")
	}
}

// TestComposeTestMail renders the test mail with and without public address.
func TestComposeTestMail(t *testing.T) {
	service := &Service{site: Site{
		Title:     func() string { return "LAN <Party>" },
		PublicURL: func() string { return "https://lan.example.org/" },
	}}
	message, err := service.Compose("gast@example.org", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	if message.To != "gast@example.org" || message.Subject != "Testmail von LAN <Party>" {
		t.Errorf("unexpected message: %+v", message)
	}
	if !strings.Contains(message.Text, "https://lan.example.org/account#notifications") || !strings.Contains(message.Text, "LAN <Party>") {
		t.Errorf("text part: %q", message.Text)
	}
	if !strings.Contains(message.HTML, `href="https://lan.example.org/account#notifications"`) ||
		!strings.Contains(message.HTML, "LAN &lt;Party&gt;") || strings.Contains(message.HTML, "<Party>") {
		t.Errorf("html part: %q", message.HTML)
	}

	withoutAddress := &Service{site: Site{PublicURL: func() string { return "javascript:alert(1)" }}}
	message, err = withoutAddress.Compose("gast@example.org", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(message.HTML, "href=") || strings.Contains(message.Text, "http") || !strings.Contains(message.Subject, "Respawn") {
		t.Errorf("mail without public address: %+v", message)
	}
	if withoutAddress.ehloName() != "localhost" {
		t.Errorf("ehlo name without public address: %q", withoutAddress.ehloName())
	}
}

// TestKeepsStoredPassword checks that the stored SMTP password survives only while host (ignoring
// case), port and encryption stay the same.
func TestKeepsStoredPassword(t *testing.T) {
	current := Settings{Host: "smtp.example.org", Port: 587, Encryption: EncryptionStartTLS, Username: "respawn", Password: "secret"}
	cases := []struct {
		name       string
		host       string
		port       string
		encryption string
		want       bool
	}{
		{"same server", "smtp.example.org", "587", EncryptionStartTLS, true},
		{"same host, other case", "SMTP.Example.org", "587", EncryptionStartTLS, true},
		{"other host", "smtp.evil.example", "587", EncryptionStartTLS, false},
		{"host removed", "", "587", EncryptionStartTLS, false},
		{"other port", "smtp.example.org", "2525", EncryptionStartTLS, false},
		{"unreadable port", "smtp.example.org", "abc", EncryptionStartTLS, false},
		{"encryption switched off", "smtp.example.org", "587", EncryptionNone, false},
		{"other encryption", "smtp.example.org", "587", EncryptionTLS, false},
	}
	for _, testCase := range cases {
		input := SettingsInput{Host: testCase.host, Port: testCase.port, Encryption: testCase.encryption, Username: "other"}
		if got := keepsStoredPassword(current, input); got != testCase.want {
			t.Errorf("%s: keepsStoredPassword = %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

// TestChangedFields checks the names for the log line: only what differs, in the order of the form,
// and the password as a name without its value.
func TestChangedFields(t *testing.T) {
	before := Settings{IsEnabled: true, Host: "smtp.example.org", Port: 587, Encryption: EncryptionStartTLS,
		Username: "respawn", Password: "old-secret", FromAddress: "lan@example.org", FromName: "Respawn"}
	cases := []struct {
		name   string
		change func(settings *Settings)
		want   []string
	}{
		{"nothing", func(*Settings) {}, nil},
		{"only the password", func(settings *Settings) { settings.Password = "new-secret" }, []string{"password"}},
		{"server moved, password dropped", func(settings *Settings) {
			settings.Host, settings.Port, settings.Password = "mail.example.org", 465, ""
		}, []string{"host", "port", "password"}},
		{"everything", func(settings *Settings) {
			*settings = Settings{ReplyToAddress: "orga@example.org", RequiresRegistrationConfirmation: true}
		}, []string{"is_enabled", "host", "port", "encryption", "username", "password", "from_address", "from_name",
			"reply_to_address", "requires_registration_confirmation"}},
	}
	for _, testCase := range cases {
		after := before
		testCase.change(&after)
		if got := changedFields(before, after); !slices.Equal(got, testCase.want) {
			t.Errorf("%s: changedFields = %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

// ---------- Host and subject ----------

// TestIsValidHost checks the host field: IP addresses and well-formed names pass; ports,
// spaces, empty or overlong labels and hyphens at the edge of a label are refused.
func TestIsValidHost(t *testing.T) {
	cases := []struct {
		host string
		want bool
	}{
		{"smtp.example.org", true},
		{"smtp.example.org.", true}, // trailing dot of a fully qualified name
		{"mail-1.Example.ORG", true},
		{"localhost", true},
		{"127.0.0.1", true},
		{"::1", true},
		{"2001:db8::25", true},
		{strings.Repeat("a", 63) + ".example.org", true},
		{strings.Repeat("a", 64) + ".example.org", false},
		{"", false},
		{".", false},
		{"smtp..example.org", false},
		{".example.org", false},
		{"-smtp.example.org", false},
		{"smtp-.example.org", false},
		{"smtp.example.org:587", false},
		{"[::1]", false},
		{"smtp example.org", false},
		{"smtp.example.org\r\nRCPT TO:<x@y.de>", false},
		{"smtp.example.org/path", false},
		{"smtp_relay.example.org", false},
		{"mail.exämple.org", false},
	}
	for _, testCase := range cases {
		if got := isValidHost(testCase.host); got != testCase.want {
			t.Errorf("isValidHost(%q) = %v, want %v", testCase.host, got, testCase.want)
		}
	}
}

// TestLongSubjectsFold checks that a long subject never gives a header line over 998
// characters and that every continuation line starts with a space (folding), for plain ASCII
// with words, one overlong word and umlauts (encoded words).
func TestLongSubjectsFold(t *testing.T) {
	subjects := map[string]string{
		"ascii words":   strings.TrimSpace(strings.Repeat("Turnier ", 143)), // 1000 characters
		"one long word": strings.Repeat("x", 2500),
		"umlauts":       strings.Repeat("ä", 300),
		"mixed":         strings.Repeat("Größe ", 200),
	}
	for name, subject := range subjects {
		encoded := encodeSubject(subject)
		lines := strings.Split(encoded, "\r\n")
		for index, line := range lines {
			if len("Subject: ")+len(line) > 998 {
				t.Errorf("%s: line %d has %d characters", name, index, len(line))
			}
			if index > 0 && !strings.HasPrefix(line, " ") {
				t.Errorf("%s: continuation line %d does not start with a space", name, index)
			}
		}
		if len(lines) < 2 {
			t.Errorf("%s: a subject this long must be folded", name)
		}
		// Unfolded and decoded, the subject must come back (the overlong word gains spaces at its cuts)
		decoded, err := new(mime.WordDecoder).DecodeHeader(strings.ReplaceAll(encoded, "\r\n", ""))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if name == "one long word" {
			decoded = strings.ReplaceAll(decoded, " ", "")
		}
		if decoded != subject {
			t.Errorf("%s: decodes to a different subject (%d vs %d characters)", name, len(decoded), len(subject))
		}
	}
}
