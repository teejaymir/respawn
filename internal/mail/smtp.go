// The SMTP client: one connection per mail, standard library only (net/smtp, crypto/tls).
//
// Encryption:
//   - none: plain SMTP;
//   - starttls: plain connect, then STARTTLS – if the server does not offer it, nothing is
//     sent (ErrStartTLSUnsupported), the client never falls back to plain text;
//   - tls: TLS from the first byte (implicit TLS).
//
// Authentication (AUTH PLAIN) only happens when a user name is set. The password is only
// sent over TLS – or over a plain connection when the host is the own machine (localhost,
// 127.0.0.1, ::1) or the administrator chose the encryption "none" explicitly (a relay in a
// trusted network). STARTTLS and TLS always have TLS before AUTH, so they never send the
// password in plain text.

package mail

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/smtp"
	"net/textproto"
	"os"
	"strconv"
	"time"
)

// Time limits of a delivery.
const (
	// dialTimeout limits connecting (including DNS and, with implicit TLS, the handshake).
	dialTimeout = 10 * time.Second
	// conversationTimeout limits the whole conversation with the server; a shorter deadline
	// of the context wins.
	conversationTimeout = 30 * time.Second
)

// transport is what a delivery needs besides the settings. Tests replace rootCAs with the
// certificate of the fake server; nil means the system's certificate pool.
type transport struct {
	ehloName string
	rootCAs  *x509.CertPool
}

// envelope is the SMTP envelope of one delivery: MAIL FROM and RCPT TO.
type envelope struct {
	From string
	To   string
}

// deliver sends one raw message over a new connection: connect, open the session, transmit. Every error wraps
// one of the Err… sentinels of this package. The context cancels the connection at any point.
func deliver(ctx context.Context, settings Settings, transport transport, mailEnvelope envelope, rawMessage []byte) error {
	// 1. Deadline: the earlier of the context's and conversationTimeout
	deadline := time.Now().Add(conversationTimeout)
	if contextDeadline, hasDeadline := ctx.Deadline(); hasDeadline && contextDeadline.Before(deadline) {
		deadline = contextDeadline
	}

	// 2. Connect
	tlsConfig := &tls.Config{ServerName: settings.Host, RootCAs: transport.rootCAs, MinVersion: tls.VersionTLS12}
	conn, err := connect(ctx, settings, tlsConfig)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := conn.SetDeadline(deadline); err != nil {
		return fmt.Errorf("%w: %w", ErrDelivery, err)
	}
	// Cancelling the context closes the connection, which ends every blocked read or write
	stopWatching := context.AfterFunc(ctx, func() { conn.Close() })
	defer stopWatching()

	// 3. The conversation
	client, err := smtp.NewClient(conn, settings.Host) // reads the greeting
	if err != nil {
		return classifyConversationError(ctx, ErrDelivery, err)
	}
	defer client.Close()
	if err := openSession(ctx, client, settings, transport.ehloName, tlsConfig); err != nil {
		return err
	}
	return transmit(ctx, client, mailEnvelope, rawMessage)
}

// connect opens the connection to the mail server within dialTimeout; with implicit TLS that includes the
// handshake.
func connect(ctx context.Context, settings Settings, tlsConfig *tls.Config) (net.Conn, error) {
	dialContext, cancelDial := context.WithTimeout(ctx, dialTimeout)
	defer cancelDial()
	address := net.JoinHostPort(settings.Host, strconv.Itoa(settings.Port))
	dialer := &net.Dialer{}
	var conn net.Conn
	var err error
	if settings.Encryption == EncryptionTLS {
		conn, err = (&tls.Dialer{NetDialer: dialer, Config: tlsConfig}).DialContext(dialContext, "tcp", address)
	} else {
		conn, err = dialer.DialContext(dialContext, "tcp", address)
	}
	if err != nil {
		return nil, classifyDialError(err)
	}
	return conn, nil
}

// openSession introduces the client (EHLO), upgrades to TLS when STARTTLS is chosen and logs in when a user name
// is set. Afterwards the server accepts mails.
func openSession(ctx context.Context, client *smtp.Client, settings Settings, ehloName string, tlsConfig *tls.Config) error {
	// 1. EHLO
	if err := client.Hello(ehloName); err != nil {
		return classifyConversationError(ctx, ErrDelivery, err)
	}

	// 2. STARTTLS when chosen – never continue without it
	if settings.Encryption == EncryptionStartTLS {
		if hasStartTLS, _ := client.Extension("STARTTLS"); !hasStartTLS {
			return ErrStartTLSUnsupported
		}
		if err := client.StartTLS(tlsConfig); err != nil {
			return classifyConversationError(ctx, ErrTLS, err)
		}
	}

	// 3. AUTH PLAIN only with a user name
	if settings.Username == "" {
		return nil
	}
	if hasAuth, _ := client.Extension("AUTH"); !hasAuth {
		return fmt.Errorf("%w: server does not offer AUTH", ErrAuthentication)
	}
	auth := &plainAuth{
		username: settings.Username, password: settings.Password, host: settings.Host,
		allowsPlainConnection: settings.Encryption == EncryptionNone,
	}
	if err := client.Auth(auth); err != nil {
		return classifyConversationError(ctx, ErrAuthentication, err)
	}
	return nil
}

// transmit hands one mail over in an open session: envelope, data, QUIT.
func transmit(ctx context.Context, client *smtp.Client, mailEnvelope envelope, rawMessage []byte) error {
	// 1. Envelope
	if err := client.Mail(mailEnvelope.From); err != nil {
		return classifyConversationError(ctx, ErrRecipientRejected, err)
	}
	if err := client.Rcpt(mailEnvelope.To); err != nil {
		return classifyConversationError(ctx, ErrRecipientRejected, err)
	}

	// 2. Data
	dataWriter, err := client.Data()
	if err != nil {
		return classifyConversationError(ctx, ErrDelivery, err)
	}
	if _, err := dataWriter.Write(rawMessage); err != nil {
		return classifyConversationError(ctx, ErrDelivery, err)
	}
	if err := dataWriter.Close(); err != nil {
		return classifyConversationError(ctx, ErrDelivery, err)
	}

	// 3. QUIT; the mail is accepted already, a failing QUIT does not matter
	_ = client.Quit()
	return nil
}

// classifyDialError wraps a failure while connecting: a failed TLS handshake (implicit TLS)
// as ErrTLS, a timeout as ErrTimeout, everything else as ErrConnection.
func classifyDialError(err error) error {
	var certificateError *tls.CertificateVerificationError
	var recordHeaderError tls.RecordHeaderError
	var alertError tls.AlertError
	var hostnameError x509.HostnameError
	var authorityError x509.UnknownAuthorityError
	switch {
	case errors.As(err, &certificateError), errors.As(err, &recordHeaderError), errors.As(err, &alertError),
		errors.As(err, &hostnameError), errors.As(err, &authorityError):
		return fmt.Errorf("%w: %w", ErrTLS, err)
	case isTimeout(err):
		return fmt.Errorf("%w: %w", ErrTimeout, err)
	}
	return fmt.Errorf("%w: %w", ErrConnection, err)
}

// classifyConversationError wraps a failure during the conversation: a timeout (deadline or
// cancelled context) as ErrTimeout, otherwise as the given sentinel. The server's answer
// (e.g. "535 5.7.8 authentication failed") stays part of the message for the log and the
// admin page.
func classifyConversationError(ctx context.Context, sentinel error, err error) error {
	if isTimeout(err) || ctx.Err() != nil {
		return fmt.Errorf("%w: %w", ErrTimeout, err)
	}
	var protocolError *textproto.Error
	if errors.As(err, &protocolError) {
		// Wrapped (not only formatted), so IsPermanentFailure can read the reply code
		return fmt.Errorf("%w: server answered %w", sentinel, protocolError)
	}
	if errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: server closed the connection", sentinel)
	}
	return fmt.Errorf("%w: %w", sentinel, err)
}

// IsPermanentFailure reports whether a failed delivery will fail the same way when tried again:
// the message itself was refused (ErrInvalidMessage), or the server answered MAIL, RCPT or DATA
// with a 5xx reply (recipient unknown, message rejected). Everything else – 4xx replies
// (mailbox busy, greylisting), connection and TLS problems, timeouts, a refused login (the
// administrator can fix it) – is temporary and worth another attempt later.
func IsPermanentFailure(err error) bool {
	if errors.Is(err, ErrInvalidMessage) {
		return true
	}
	if !errors.Is(err, ErrRecipientRejected) && !errors.Is(err, ErrDelivery) {
		return false
	}
	var protocolError *textproto.Error
	return errors.As(err, &protocolError) && protocolError.Code >= 500 && protocolError.Code < 600
}

// isTimeout reports whether err is a deadline or a network timeout.
func isTimeout(err error) bool {
	var netError net.Error
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) ||
		(errors.As(err, &netError) && netError.Timeout())
}

// ---------- AUTH PLAIN ----------

// plainAuth is AUTH PLAIN (RFC 4616) with the rule from the file comment. net/smtp's own
// PlainAuth only allows plain connections to localhost; this one also allows them when the
// administrator chose the encryption "none" explicitly.
type plainAuth struct {
	username, password, host string
	allowsPlainConnection    bool
}

// errPlainConnection: the password would travel in plain text and no exception applies.
var errPlainConnection = errors.New("refusing to send the password over an unencrypted connection")

// Start checks that the connection is encrypted (or an exception applies) and returns the
// initial response "\0user\0password".
func (auth *plainAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS && !auth.allowsPlainConnection && !isLoopbackHost(server.Name) {
		return "", nil, errPlainConnection
	}
	if server.Name != auth.host {
		return "", nil, errors.New("wrong host name")
	}
	return "PLAIN", []byte("\x00" + auth.username + "\x00" + auth.password), nil
}

// Next answers further challenges – AUTH PLAIN has none.
func (auth *plainAuth) Next(_ []byte, hasMore bool) ([]byte, error) {
	if hasMore {
		return nil, errors.New("unexpected server challenge")
	}
	return nil, nil
}

// isLoopbackHost reports whether host is the own machine.
func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
