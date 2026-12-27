// Building the raw message: headers (UTF-8 encoded where needed) and a multipart/alternative
// body with a plain-text and an HTML part, both quoted-printable.

package mail

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	netmail "net/mail"
	"net/textproto"
	"strings"
	"time"
)

// Message is one mail to one recipient. Subject, Text and HTML come from Service.Compose (templates in
// web/templates/mail/).
type Message struct {
	To      string // plain address (local@domain), no display name
	Subject string
	Text    string // text/plain part
	HTML    string // text/html part; produced by html/template, so already escaped
}

// sender describes the From and Reply-To headers, taken from the settings.
type sender struct {
	Address        string
	Name           string
	ReplyToAddress string
}

// buildMessage returns the raw message (headers + body, CRLF line endings) ready for the
// DATA command. Every header value is checked for line breaks first, and every address for
// its syntax: a value from the outside can never add a header of its own (header
// injection) – such a message is refused with ErrInvalidMessage.
func buildMessage(message Message, from sender, sentAt time.Time) ([]byte, error) {
	// 1. Check everything that ends up in a header
	if !IsValidAddress(message.To) {
		return nil, fmt.Errorf("%w: recipient address", ErrInvalidMessage)
	}
	if !IsValidAddress(from.Address) {
		return nil, fmt.Errorf("%w: sender address", ErrInvalidMessage)
	}
	if from.ReplyToAddress != "" && !IsValidAddress(from.ReplyToAddress) {
		return nil, fmt.Errorf("%w: reply-to address", ErrInvalidMessage)
	}
	if hasLineBreak(message.Subject) || hasLineBreak(from.Name) {
		return nil, fmt.Errorf("%w: line break in a header", ErrInvalidMessage)
	}
	if strings.TrimSpace(message.Subject) == "" {
		return nil, fmt.Errorf("%w: empty subject", ErrInvalidMessage)
	}
	messageID, err := newMessageID(from.Address)
	if err != nil {
		return nil, err
	}

	// 2. Headers. net/mail.Address.String encodes a display name with non-ASCII characters
	//    as RFC 2047 encoded word and quotes special characters.
	var buffer bytes.Buffer
	writeHeader := func(name, value string) {
		buffer.WriteString(name + ": " + value + "\r\n")
	}
	writeHeader("From", (&netmail.Address{Name: from.Name, Address: from.Address}).String())
	writeHeader("To", "<"+message.To+">")
	if from.ReplyToAddress != "" {
		writeHeader("Reply-To", "<"+from.ReplyToAddress+">")
	}
	writeHeader("Subject", encodeSubject(message.Subject))
	writeHeader("Date", sentAt.Format(time.RFC1123Z))
	writeHeader("Message-ID", messageID)
	writeHeader("MIME-Version", "1.0")
	// Auto-Submitted (RFC 3834) keeps vacation responders from answering automatic mails
	writeHeader("Auto-Submitted", "auto-generated")

	// 3. Body: multipart/alternative, the preferred (HTML) part last as RFC 2046 asks
	var body bytes.Buffer
	parts := multipart.NewWriter(&body)
	writeHeader("Content-Type", mime.FormatMediaType("multipart/alternative", map[string]string{"boundary": parts.Boundary()}))
	buffer.WriteString("\r\n")
	if err := writeQuotedPrintablePart(parts, "text/plain; charset=utf-8", message.Text); err != nil {
		return nil, err
	}
	if err := writeQuotedPrintablePart(parts, "text/html; charset=utf-8", message.HTML); err != nil {
		return nil, err
	}
	if err := parts.Close(); err != nil {
		return nil, err
	}
	buffer.Write(body.Bytes())
	return buffer.Bytes(), nil
}

// writeQuotedPrintablePart adds one part. Quoted-printable keeps every line below 76
// characters and every byte 7-bit, so umlauts and long HTML lines survive any mail server.
func writeQuotedPrintablePart(parts *multipart.Writer, contentType, content string) error {
	partHeader := textproto.MIMEHeader{}
	partHeader.Set("Content-Type", contentType)
	partHeader.Set("Content-Transfer-Encoding", "quoted-printable")
	partWriter, err := parts.CreatePart(partHeader)
	if err != nil {
		return err
	}
	encoder := quotedprintable.NewWriter(partWriter)
	if _, err := encoder.Write([]byte(normalizeLineEndings(content))); err != nil {
		return err
	}
	return encoder.Close()
}

// normalizeLineEndings turns every line ending into CRLF, as SMTP requires.
func normalizeLineEndings(content string) string {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.ReplaceAll(content, "\r", "\n")
	return strings.ReplaceAll(content, "\n", "\r\n")
}

// encodeSubject returns the subject for the header: plain ASCII stays readable, anything
// else becomes RFC 2047 encoded words (Q encoding, UTF-8). Go splits long subjects into
// several encoded words separated by spaces; those spaces become folding points (CRLF +
// space), so no header line exceeds the 998 characters SMTP allows.
func encodeSubject(subject string) string {
	encoded := mime.QEncoding.Encode("utf-8", subject)
	if encoded == subject { // plain printable ASCII: nothing to encode
		return foldPlainSubject(subject)
	}
	return strings.ReplaceAll(encoded, "?= =?", "?=\r\n =?")
}

// maxSubjectLineLength is the longest line foldPlainSubject writes – well below the 998
// characters SMTP allows, with room for "Subject: ".
const maxSubjectLineLength = 900

// foldPlainSubject folds a long ASCII subject at spaces so that no line gets longer than
// maxSubjectLineLength characters. A single word longer than that is cut into pieces (folding
// adds a space at the cut) – otherwise the line would exceed the limit and servers could refuse
// or cut the mail.
func foldPlainSubject(subject string) string {
	var folded strings.Builder
	lineLength := 0
	for index, word := range strings.Split(subject, " ") {
		for isFirstPiece := true; isFirstPiece || word != ""; isFirstPiece = false {
			piece := word[:min(len(word), maxSubjectLineLength)]
			word = word[len(piece):]
			if index > 0 || !isFirstPiece {
				if lineLength+1+len(piece) > maxSubjectLineLength {
					folded.WriteString("\r\n")
					lineLength = 0
				}
				folded.WriteString(" ")
				lineLength++
			}
			folded.WriteString(piece)
			lineLength += len(piece)
		}
	}
	return folded.String()
}

// newMessageID returns a random Message-ID with the domain of the sender address, e.g.
// <3f2a…@respawn.test>. 16 random bytes make it unique without any counter.
func newMessageID(fromAddress string) (string, error) {
	randomBytes := make([]byte, 16)
	if _, err := rand.Read(randomBytes); err != nil {
		return "", err
	}
	domain := "localhost"
	if _, addressDomain, hasAt := strings.Cut(fromAddress, "@"); hasAt && addressDomain != "" {
		domain = addressDomain
	}
	return "<" + hex.EncodeToString(randomBytes) + "@" + domain + ">", nil
}
