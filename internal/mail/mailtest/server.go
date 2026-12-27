// Package mailtest is a fake SMTP server for the tests of internal/mail and the integration
// tests (test/e2e) – the counterpart of discordtest for mail. It listens on 127.0.0.1 on a
// random port and speaks enough SMTP for Respawn's client: EHLO/HELO, optionally STARTTLS
// (with a self-signed certificate generated in memory) and AUTH PLAIN, MAIL, RCPT, DATA,
// RSET, NOOP and QUIT. Every accepted mail is recorded with its envelope and raw data;
// Message offers helpers to read headers and the text and HTML parts. Failures can be
// switched on for tests: rejecting recipients (permanently or temporarily), rejecting the login or closing the
// connection at a chosen command.
//
// Tests only – it never relays anything and accepts any sender.
package mailtest

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"io"
	"math/big"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"strings"
	"sync"
	"time"
)

// Options select what the server offers. The zero value is plain SMTP without login.
type Options struct {
	// ShouldOfferStartTLS: EHLO announces STARTTLS and the server upgrades on request.
	ShouldOfferStartTLS bool
	// IsImplicitTLS: TLS from the first byte (like port 465); every connection starts with
	// the handshake.
	IsImplicitTLS bool
	// Username and Password: when Username is set, EHLO announces AUTH PLAIN, the login must
	// match, and MAIL is refused without it.
	Username string
	Password string
}

// Server is the fake SMTP server. All methods are safe for concurrent use.
type Server struct {
	listener    net.Listener
	options     Options
	tlsConfig   *tls.Config
	certificate *x509.Certificate

	mutex    sync.Mutex
	messages []Message
	// failures switched on by the test (see the Fail… methods)
	rejectedRecipients map[string]bool
	// deferredRecipients answer RCPT TO with 450 (temporary failure)
	deferredRecipients map[string]bool
	shouldRejectLogin  bool
	closeAtCommand     string        // upper-case command at which the connection is dropped
	hangAtCommand      string        // upper-case command after which the server stops answering
	hangReached        chan struct{} // closed at the first hang, then nil (see HangAtCommand)

	waitGroup sync.WaitGroup
	closed    chan struct{}
	closeOnce sync.Once
}

// Message is one accepted mail.
type Message struct {
	From       string   // MAIL FROM
	Recipients []string // RCPT TO
	Data       string   // raw message as received (dot-stuffing removed, CRLF line endings)
	// IsTLS: the mail travelled over an encrypted connection; Username: the login used ("" = none).
	IsTLS    bool
	Username string
	// EHLOName is the name the client introduced itself with.
	EHLOName string
}

// NewServer starts the fake on a random port of 127.0.0.1. Close stops it.
func NewServer(options Options) (*Server, error) {
	certificate, tlsCertificate, err := newSelfSignedCertificate()
	if err != nil {
		return nil, err
	}
	tlsConfig := &tls.Config{Certificates: []tls.Certificate{tlsCertificate}, MinVersion: tls.VersionTLS12}
	var listener net.Listener
	if options.IsImplicitTLS {
		listener, err = tls.Listen("tcp", "127.0.0.1:0", tlsConfig)
	} else {
		listener, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		return nil, err
	}
	server := &Server{
		listener: listener, options: options, tlsConfig: tlsConfig, certificate: certificate,
		rejectedRecipients: map[string]bool{}, deferredRecipients: map[string]bool{}, closed: make(chan struct{}),
	}
	server.waitGroup.Add(1)
	go server.acceptConnections()
	return server, nil
}

// Close stops the server and waits for open connections to end. Calling it again does
// nothing (tests stop the fake on purpose and close it again with defer).
func (server *Server) Close() {
	server.closeOnce.Do(func() {
		close(server.closed)
		server.listener.Close()
		server.waitGroup.Wait()
	})
}

// Host is the address the server listens on ("127.0.0.1").
func (server *Server) Host() string {
	return server.listener.Addr().(*net.TCPAddr).IP.String()
}

// Port is the port the server listens on.
func (server *Server) Port() int {
	return server.listener.Addr().(*net.TCPAddr).Port
}

// CertificatePool contains the self-signed certificate, so a client can trust the fake.
// The certificate is valid for 127.0.0.1 and localhost.
func (server *Server) CertificatePool() *x509.CertPool {
	pool := x509.NewCertPool()
	pool.AddCert(server.certificate)
	return pool
}

// Messages returns a copy of all accepted mails in order.
func (server *Server) Messages() []Message {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	return append([]Message(nil), server.messages...)
}

// MessagesTo returns the accepted mails with recipient among their RCPT TO.
func (server *Server) MessagesTo(recipient string) []Message {
	var matching []Message
	for _, message := range server.Messages() {
		for _, messageRecipient := range message.Recipients {
			if strings.EqualFold(messageRecipient, recipient) {
				matching = append(matching, message)
				break
			}
		}
	}
	return matching
}

// Reset forgets all accepted mails and switches every failure off.
func (server *Server) Reset() {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.messages = nil
	server.rejectedRecipients = map[string]bool{}
	server.deferredRecipients = map[string]bool{}
	server.shouldRejectLogin = false
	server.closeAtCommand = ""
	server.hangAtCommand = ""
}

// FailRecipient makes RCPT TO for recipient fail with 550.
func (server *Server) FailRecipient(recipient string) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.rejectedRecipients[strings.ToLower(recipient)] = true
}

// DeferRecipient makes RCPT TO for recipient fail with 450 – a temporary failure, as a
// mailbox that is busy or greylisting answers. AcceptRecipient switches it off again.
func (server *Server) DeferRecipient(recipient string) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.deferredRecipients[strings.ToLower(recipient)] = true
}

// AcceptRecipient lifts FailRecipient and DeferRecipient for recipient.
func (server *Server) AcceptRecipient(recipient string) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	delete(server.rejectedRecipients, strings.ToLower(recipient))
	delete(server.deferredRecipients, strings.ToLower(recipient))
}

// FailLogin makes every AUTH fail with 535, even with the right password.
func (server *Server) FailLogin() {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.shouldRejectLogin = true
}

// CloseAtCommand makes the server drop the connection without an answer when the client
// sends command (e.g. "DATA", "MAIL"); "" switches it off.
func (server *Server) CloseAtCommand(command string) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.closeAtCommand = strings.ToUpper(command)
}

// HangAtCommand makes the server stop answering when the client sends command (e.g. "MAIL"),
// keeping the connection open until Close – like a mail server that hangs; "" switches it off.
// The client must give up through its own time limit, or the test aborts it: reached is closed as soon as the
// command has arrived, so everything before it is answered and read by then.
func (server *Server) HangAtCommand(command string) (reached <-chan struct{}) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.hangAtCommand = strings.ToUpper(command)
	server.hangReached = make(chan struct{})
	return server.hangReached
}

// ---------- Connections ----------

// acceptConnections serves every connection in its own goroutine until Close.
func (server *Server) acceptConnections() {
	defer server.waitGroup.Done()
	for {
		conn, err := server.listener.Accept()
		if err != nil {
			return
		}
		server.waitGroup.Add(1)
		connectionDone := make(chan struct{})
		go func() {
			defer server.waitGroup.Done()
			defer conn.Close()
			defer close(connectionDone)
			server.serveConnection(conn)
		}()
		// Close must not wait for a client that keeps its connection open: closing the
		// connection ends the blocked read
		go func() {
			select {
			case <-server.closed:
				conn.Close()
			case <-connectionDone:
			}
		}()
	}
}

// session is the state of one SMTP conversation.
type session struct {
	conn     net.Conn
	reader   *bufio.Reader
	writer   *bufio.Writer
	isTLS    bool
	ehloName string
	username string // after a successful AUTH
	from     string
	hasFrom  bool
	to       []string
}

// serveConnection runs one conversation: greeting, then one command per line.
func (server *Server) serveConnection(conn net.Conn) {
	_ = conn.SetDeadline(time.Now().Add(time.Minute))
	_, isTLS := conn.(*tls.Conn)
	current := &session{conn: conn, reader: bufio.NewReader(conn), writer: bufio.NewWriter(conn), isTLS: isTLS}
	current.reply("220 mailtest ESMTP ready")
	for {
		select {
		case <-server.closed:
			return
		default:
		}
		line, err := current.reader.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		command, argument, _ := strings.Cut(line, " ")
		command = strings.ToUpper(command)

		server.mutex.Lock()
		shouldClose := server.closeAtCommand != "" && server.closeAtCommand == command
		shouldHang := server.hangAtCommand != "" && server.hangAtCommand == command
		if shouldHang && server.hangReached != nil {
			close(server.hangReached)
			server.hangReached = nil
		}
		server.mutex.Unlock()
		if shouldClose {
			return
		}
		if shouldHang {
			<-server.closed
			return
		}
		if !server.handleCommand(current, command, argument) {
			return
		}
	}
}

// handleCommand answers one command; false ends the connection.
func (server *Server) handleCommand(current *session, command, argument string) bool {
	switch command {
	case "EHLO":
		current.ehloName = argument
		current.resetTransaction()
		lines := []string{"250-mailtest greets " + argument, "250-8BITMIME"}
		if server.options.ShouldOfferStartTLS && !current.isTLS {
			lines = append(lines, "250-STARTTLS")
		}
		if server.options.Username != "" {
			lines = append(lines, "250-AUTH PLAIN")
		}
		lines = append(lines, "250 SMTPUTF8")
		current.reply(strings.Join(lines, "\r\n"))
	case "HELO":
		current.ehloName = argument
		current.resetTransaction()
		current.reply("250 mailtest")
	case "STARTTLS":
		if !server.options.ShouldOfferStartTLS || current.isTLS {
			current.reply("502 5.5.1 STARTTLS not offered")
			return true
		}
		current.reply("220 2.0.0 ready to start TLS")
		tlsConn := tls.Server(current.conn, server.tlsConfig)
		if err := tlsConn.Handshake(); err != nil {
			return false
		}
		// A new conversation starts after the upgrade (RFC 3207): forget EHLO and transaction
		current.conn, current.isTLS = tlsConn, true
		current.reader, current.writer = bufio.NewReader(tlsConn), bufio.NewWriter(tlsConn)
		current.ehloName = ""
		current.resetTransaction()
	case "AUTH":
		server.handleAuth(current, argument)
	case "MAIL":
		if server.options.Username != "" && current.username == "" {
			current.reply("530 5.7.0 authentication required")
			return true
		}
		address, isValid := parsePathArgument(argument, "FROM:")
		if !isValid {
			current.reply("501 5.5.4 syntax: MAIL FROM:<address>")
			return true
		}
		current.resetTransaction()
		current.from, current.hasFrom = address, true
		current.reply("250 2.1.0 ok")
	case "RCPT":
		if !current.hasFrom {
			current.reply("503 5.5.1 MAIL first")
			return true
		}
		address, isValid := parsePathArgument(argument, "TO:")
		if !isValid || address == "" {
			current.reply("501 5.5.4 syntax: RCPT TO:<address>")
			return true
		}
		server.mutex.Lock()
		isRejected := server.rejectedRecipients[strings.ToLower(address)]
		isDeferred := server.deferredRecipients[strings.ToLower(address)]
		server.mutex.Unlock()
		if isRejected {
			current.reply("550 5.1.1 mailbox unavailable")
			return true
		}
		if isDeferred {
			current.reply("450 4.2.0 mailbox busy, try again later")
			return true
		}
		current.to = append(current.to, address)
		current.reply("250 2.1.5 ok")
	case "DATA":
		if !current.hasFrom || len(current.to) == 0 {
			current.reply("503 5.5.1 RCPT first")
			return true
		}
		current.reply("354 end data with <CR><LF>.<CR><LF>")
		data, err := readData(current.reader)
		if err != nil {
			return false
		}
		server.mutex.Lock()
		server.messages = append(server.messages, Message{
			From: current.from, Recipients: append([]string(nil), current.to...), Data: data,
			IsTLS: current.isTLS, Username: current.username, EHLOName: current.ehloName,
		})
		server.mutex.Unlock()
		current.resetTransaction()
		current.reply("250 2.0.0 queued")
	case "RSET":
		current.resetTransaction()
		current.reply("250 2.0.0 ok")
	case "NOOP":
		current.reply("250 2.0.0 ok")
	case "QUIT":
		current.reply("221 2.0.0 bye")
		return false
	default:
		current.reply("502 5.5.2 command not implemented")
	}
	return true
}

// handleAuth checks AUTH PLAIN, with the initial response on the same line or after a 334.
func (server *Server) handleAuth(current *session, argument string) {
	mechanism, initialResponse, _ := strings.Cut(argument, " ")
	if server.options.Username == "" || !strings.EqualFold(mechanism, "PLAIN") {
		current.reply("504 5.5.4 mechanism not supported")
		return
	}
	if initialResponse == "" {
		current.reply("334 ")
		line, err := current.reader.ReadString('\n')
		if err != nil {
			return
		}
		initialResponse = strings.TrimRight(line, "\r\n")
	}
	decoded, err := base64.StdEncoding.DecodeString(initialResponse)
	if err != nil {
		current.reply("501 5.5.2 invalid base64")
		return
	}
	parts := strings.Split(string(decoded), "\x00")
	server.mutex.Lock()
	shouldReject := server.shouldRejectLogin
	server.mutex.Unlock()
	if len(parts) != 3 || shouldReject || parts[1] != server.options.Username || parts[2] != server.options.Password {
		current.reply("535 5.7.8 authentication credentials invalid")
		return
	}
	current.username = parts[1]
	current.reply("235 2.7.0 authentication successful")
}

// reply writes one answer (lines already joined with CRLF) and flushes.
func (current *session) reply(text string) {
	current.writer.WriteString(text + "\r\n")
	current.writer.Flush()
}

// resetTransaction forgets sender and recipients.
func (current *session) resetTransaction() {
	current.from, current.hasFrom, current.to = "", false, nil
}

// parsePathArgument reads "FROM:<address> [parameters]" or "TO:<address>" and returns the
// address ("" for the null sender <>).
func parsePathArgument(argument, prefix string) (string, bool) {
	if len(argument) < len(prefix) || !strings.EqualFold(argument[:len(prefix)], prefix) {
		return "", false
	}
	path := strings.TrimSpace(argument[len(prefix):])
	path, _, _ = strings.Cut(path, " ")
	if !strings.HasPrefix(path, "<") || !strings.HasSuffix(path, ">") {
		return "", false
	}
	return path[1 : len(path)-1], true
}

// readData reads the message after DATA up to the line with a single dot and removes the
// dot-stuffing (a leading ".." becomes ".").
func readData(reader *bufio.Reader) (string, error) {
	var data strings.Builder
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return "", err
		}
		if line == ".\r\n" || line == ".\n" {
			return data.String(), nil
		}
		if strings.HasPrefix(line, "..") {
			line = line[1:]
		}
		data.WriteString(line)
	}
}

// newSelfSignedCertificate creates an ECDSA certificate for 127.0.0.1 and localhost, valid
// for a day – generated anew for every server, never written to disk.
func newSelfSignedCertificate() (*x509.Certificate, tls.Certificate, error) {
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, tls.Certificate{}, err
	}
	serialNumber, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	if err != nil {
		return nil, tls.Certificate{}, err
	}
	template := &x509.Certificate{
		SerialNumber: serialNumber,
		Subject:      pkix.Name{CommonName: "mailtest"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:     []string{"localhost"},
	}
	certificateBytes, err := x509.CreateCertificate(rand.Reader, template, template, &privateKey.PublicKey, privateKey)
	if err != nil {
		return nil, tls.Certificate{}, err
	}
	certificate, err := x509.ParseCertificate(certificateBytes)
	if err != nil {
		return nil, tls.Certificate{}, err
	}
	return certificate, tls.Certificate{Certificate: [][]byte{certificateBytes}, PrivateKey: privateKey, Leaf: certificate}, nil
}

// ---------- Reading messages ----------

// Header returns the decoded value of the header name (RFC 2047 encoded words decoded), ""
// if it is missing or the message cannot be parsed.
func (message Message) Header(name string) string {
	parsed, err := mail.ReadMessage(strings.NewReader(message.Data))
	if err != nil {
		return ""
	}
	value := parsed.Header.Get(name)
	decoded, err := new(mime.WordDecoder).DecodeHeader(value)
	if err != nil {
		return value
	}
	return decoded
}

// RawHeader returns the header name exactly as received (still encoded, folding removed).
func (message Message) RawHeader(name string) string {
	parsed, err := mail.ReadMessage(strings.NewReader(message.Data))
	if err != nil {
		return ""
	}
	return parsed.Header.Get(name)
}

// Part is one decoded part of a multipart message.
type Part struct {
	ContentType string // full Content-Type header, e.g. "text/plain; charset=utf-8"
	Body        string // decoded (quoted-printable and base64 undone)
}

// Parts returns the decoded parts of a multipart message in order; a message that is not
// multipart is returned as one part.
func (message Message) Parts() ([]Part, error) {
	parsed, err := mail.ReadMessage(strings.NewReader(message.Data))
	if err != nil {
		return nil, err
	}
	mediaType, parameters, err := mime.ParseMediaType(parsed.Header.Get("Content-Type"))
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(mediaType, "multipart/") {
		body, err := decodeBody(parsed.Body, parsed.Header.Get("Content-Transfer-Encoding"))
		if err != nil {
			return nil, err
		}
		return []Part{{ContentType: parsed.Header.Get("Content-Type"), Body: body}}, nil
	}
	reader := multipart.NewReader(parsed.Body, parameters["boundary"])
	var parts []Part
	for {
		part, err := reader.NextRawPart()
		if errors.Is(err, io.EOF) {
			return parts, nil
		}
		if err != nil {
			return nil, err
		}
		body, err := decodeBody(part, part.Header.Get("Content-Transfer-Encoding"))
		if err != nil {
			return nil, err
		}
		parts = append(parts, Part{ContentType: part.Header.Get("Content-Type"), Body: body})
	}
}

// Text returns the decoded text/plain part ("" if there is none).
func (message Message) Text() string {
	return message.partWithType("text/plain")
}

// HTML returns the decoded text/html part ("" if there is none).
func (message Message) HTML() string {
	return message.partWithType("text/html")
}

// partWithType returns the body of the first part whose media type is mediaType.
func (message Message) partWithType(mediaType string) string {
	parts, err := message.Parts()
	if err != nil {
		return ""
	}
	for _, part := range parts {
		if partType, _, err := mime.ParseMediaType(part.ContentType); err == nil && partType == mediaType {
			return part.Body
		}
	}
	return ""
}

// decodeBody undoes the transfer encoding (quoted-printable, base64; anything else as is).
func decodeBody(body io.Reader, transferEncoding string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(transferEncoding)) {
	case "quoted-printable":
		body = quotedprintable.NewReader(body)
	case "base64":
		body = base64.NewDecoder(base64.StdEncoding, body)
	}
	decoded, err := io.ReadAll(body)
	return string(decoded), err
}
