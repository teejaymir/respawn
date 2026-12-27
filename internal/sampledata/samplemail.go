// Mail part of the sample data: the mail server points at Mailpit from compose.dev.yaml, which
// catches every mail and shows it at http://localhost:8025 – nothing ever leaves the machine.

package sampledata

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/mail"
)

// Values of the Mailpit service in compose.dev.yaml (SMTP only inside the compose network).
const (
	sampleMailHost        = "mailpit"
	sampleMailPort        = 1025
	sampleMailFromAddress = "respawn@respawn.test"
)

// saveMailSettings switches the mail server on with Mailpit: plain SMTP without login (Mailpit
// accepts everything). With make db + make run the app runs outside the compose network and
// cannot resolve "mailpit"; sending then fails with a warning – the settings stay editable
// under Admin → E-Mail.
func saveMailSettings(ctx context.Context, db *pgxpool.Pool) error {
	settings := mail.Settings{
		IsEnabled: true, Host: sampleMailHost, Port: sampleMailPort, Encryption: mail.EncryptionNone,
		FromAddress: sampleMailFromAddress, FromName: "Respawn",
	}
	// No password, so no secret box is needed and the stored ciphertext stays empty
	if err := mail.NewStore(db).Save(ctx, settings, nil, false); err != nil {
		return err
	}
	// Switching the mail server on moves the baseline of the notification core (as
	// mail.Service.Update does through its listener), so sample tournaments that already run
	// are not announced by mail afterwards
	_, err := db.Exec(ctx, `UPDATE notification_settings SET enabled_at = now() WHERE id = 1`)
	return err
}
