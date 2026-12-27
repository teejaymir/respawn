// The content of a circular mail: what the templates web/templates/mail/circular_mail.txt|.html
// get. The text is Markdown; for the mail it becomes HTML and readable plain text, with every
// link and image made absolute from the public address (Admin → Darstellung).

package circulars

import (
	"html/template"

	"respawn/internal/markdown"
)

// MailTemplateName is the mail template of circular mails (web/templates/mail/circular_mail.*).
const MailTemplateName = "circular_mail"

// RecipientReason says why somebody gets a circular mail; the mail names it below the text.
type RecipientReason struct {
	Kind string // kind of the recipient source; empty = nothing to say (test mail)
	Name string // name of the event, group or role
}

// MailData is the data of the mail templates (.Data).
type MailData struct {
	Subject  string
	BodyHTML template.HTML // the Markdown rendered by goldmark without raw HTML – never input
	BodyText string
	NewsURL  string // absolute address of the news the mail was made from; empty = no link
	Reason   RecipientReason
	IsTest   bool // a test mail to the author
}

// BuildMailData builds the mail content of a circular mail. publicURL is Respawn's checked
// public address; relative links and images are resolved against it, never against the host of
// a request.
func BuildMailData(circular CircularMail, publicURL string) MailData {
	return MailData{
		Subject:  circular.Subject,
		BodyHTML: markdown.RenderMail(circular.Body, publicURL),
		BodyText: markdown.MailText(circular.Body, publicURL),
	}
}
