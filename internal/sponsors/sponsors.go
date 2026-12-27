// Package sponsors manages the sponsors of the LAN party in the management area
// (Verwaltung → Sponsoren, permission sponsors.manage).
//
//   - Sponsor: name, info text (Markdown), logo from the media library, website,
//     address, contact person, email, phone, internal notes, level, active/inactive
//   - Level: sponsorship level ("Hauptsponsor", "Gold" …) with order;
//     a sponsor has at most one
//
// Logo and images in the info text are reported to the media library (internal/media).
//
// Publicly the active sponsors appear in the sidebar of the public pages (layout block
// site_sidebar), in the order of their levels. Only name, website and logo reach the templates
// (web.PublicSponsor); contact details, info text and internal notes never do. The list lives
// in memory and the service reloads it after every change. Data model and validation of the
// inputs here, use cases in service.go, database access in store*.go, HTTP in admin*.go.
package sponsors

import (
	"errors"
	"fmt"
	"html/template"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"respawn/internal/auth"
	"respawn/internal/database"
	"respawn/internal/markdown"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/internal/textcheck"
	"respawn/web"
)

// PermManage allows managing sponsors and sponsorship levels.
var PermManage = auth.Define("sponsors.manage", messages.Text("sponsors.permission_group"), messages.Text("sponsors.permission_manage_label"),
	messages.Text("sponsors.permission_manage_description"))

// ErrNotFound: the sponsor does not exist (anymore).
var ErrNotFound = fmt.Errorf("sponsor: %w", database.ErrNotFound)

// ErrChanged: somebody has saved the sponsor since the form was loaded.
var ErrChanged = fmt.Errorf("sponsor: %w", database.ErrChanged)

// ErrNameTaken: another sponsor already has this name (case-insensitive).
var ErrNameTaken = errors.New("name already taken")

// ErrLevelNotFound: the chosen level does not exist (anymore).
var ErrLevelNotFound = fmt.Errorf("sponsorship level: %w", database.ErrNotFound)

// ErrLevelNameTaken: another level already has this name (case-insensitive).
var ErrLevelNameTaken = errors.New("level name already taken")

// mediaUsageSource is the name under which sponsors report their images to the
// media library (usage record, auto tag "sponsors", deletion protection).
var mediaUsageSource = media.DefineUsageSource("sponsors", PermManage)

// Limits of the inputs in characters (like the checks in migration 0013_sponsors).
const (
	maxNameLength          = 100
	maxInfoLength          = 20000
	maxAddressPartLength   = 100 // street, postal code, city each
	maxContactPersonLength = 100
	maxPhoneLength         = 40
	maxInternalNotesLength = 2000
	maxLevelNameLength     = 60
	maxLevelPosition       = 999
)

// phonePattern: digits, spaces and + - / ( ) – at least one digit is
// additionally checked by Validate.
var phonePattern = regexp.MustCompile(`^[0-9 +\-/()]+$`)

// Filters for the list.
const (
	StatusActive   = "active"
	StatusInactive = "inactive"
	StatusAll      = "all"
)

// Level is a sponsorship level.
type Level struct {
	ID       int64  `db:"id"`
	Name     string `db:"name"`
	Position int    `db:"position"` // smaller = further up
}

// LevelSummary is a level with the number of its sponsors (level management).
type LevelSummary struct {
	Level
	SponsorCount int
}

// LevelInput holds the details of a level from the form.
type LevelInput struct {
	Name     string
	Position *int // nil = missing or not a whole number
}

// Validate returns error messages per form field (name, position); empty means valid.
func (input LevelInput) Validate() map[string]string {
	fieldErrors := map[string]string{}
	switch nameLength := utf8.RuneCountInString(input.Name); {
	case nameLength == 0:
		fieldErrors["name"] = messages.Text("sponsors.name_required")
	case nameLength > maxLevelNameLength:
		fieldErrors["name"] = messages.TextWith("sponsors.too_long", maxLevelNameLength)
	case !textcheck.IsLine(input.Name):
		fieldErrors["name"] = messages.Text("common.invalid_characters")
	}
	if input.Position == nil || *input.Position < 0 || *input.Position > maxLevelPosition {
		fieldErrors["position"] = messages.TextWith("sponsors.level_position_invalid", maxLevelPosition)
	}
	return fieldErrors
}

// Sponsor is a (current or former) sponsor. LevelName and
// LevelPosition come in via join (empty or nil without a level).
type Sponsor struct {
	ID            int64     `db:"id"`
	Name          string    `db:"name"`
	Info          string    `db:"info"` // Markdown
	Street        string    `db:"street"`
	PostalCode    string    `db:"postal_code"`
	City          string    `db:"city"`
	Email         string    `db:"email"`
	ContactPerson string    `db:"contact_person"`
	Phone         string    `db:"phone"`
	WebsiteURL    string    `db:"website_url"`
	InternalNotes string    `db:"internal_notes"`
	LogoMediaID   string    `db:"logo_media_id"` // empty = no logo
	LevelID       *int64    `db:"level_id"`
	LevelName     string    `db:"level_name"`
	IsActive      bool      `db:"is_active"`
	CreatedAt     time.Time `db:"created_at"`
	UpdatedAt     time.Time `db:"updated_at"`
}

// LogoThumbnailURL returns the preview image of the logo or "" without logo.
func (sponsor Sponsor) LogoThumbnailURL() string {
	if sponsor.LogoMediaID == "" {
		return ""
	}
	return media.ThumbnailURL(sponsor.LogoMediaID)
}

// LogoURL returns the web view of the logo or "" without logo.
func (sponsor Sponsor) LogoURL() string {
	if sponsor.LogoMediaID == "" {
		return ""
	}
	return media.URL(sponsor.LogoMediaID)
}

// HasAddress reports whether at least one part of the address is given.
func (sponsor Sponsor) HasAddress() bool {
	return sponsor.Street != "" || sponsor.PostalCode != "" || sponsor.City != ""
}

// HasContact reports whether the contact card has anything to show.
func (sponsor Sponsor) HasContact() bool {
	return sponsor.HasAddress() || sponsor.ContactPerson != "" || sponsor.Email != "" || sponsor.Phone != ""
}

// PhoneLink returns the phone number for a tel: link – only "+" and
// digits, since spaces, brackets etc. are not understood by every phone.
// Type template.URL, because html/template would otherwise discard the scheme
// tel: as unsafe ("#ZgotmplZ"); harmless, since only "+" and digits remain.
func (sponsor Sponsor) PhoneLink() template.URL {
	return template.URL("tel:" + strings.Map(func(character rune) rune {
		if character == '+' || (character >= '0' && character <= '9') {
			return character
		}
		return -1
	}, sponsor.Phone))
}

// MediaIDs returns all images of the sponsor: logo and images in the info text –
// for one shared entry in the usage record of the media library.
func (sponsor Sponsor) MediaIDs() []string {
	mediaIDs := media.IDsInMarkdown(sponsor.Info)
	if sponsor.LogoMediaID != "" {
		mediaIDs = append(mediaIDs, sponsor.LogoMediaID)
	}
	return mediaIDs
}

// SponsorInput holds the details of a sponsor submitted by the form
// (without logo – that is set on the page of the sponsor).
type SponsorInput struct {
	Name          string
	LevelID       *int64 // nil = no level
	IsActive      bool
	WebsiteURL    string
	Info          string
	Street        string
	PostalCode    string
	City          string
	ContactPerson string
	Email         string
	Phone         string
	InternalNotes string
}

// Normalize removes spaces at the start and end of all text details.
func (input *SponsorInput) Normalize() {
	for _, field := range []*string{&input.Name, &input.WebsiteURL, &input.Info, &input.Street, &input.PostalCode,
		&input.City, &input.ContactPerson, &input.Email, &input.Phone, &input.InternalNotes} {
		*field = strings.TrimSpace(*field)
	}
}

// Validate returns error messages per form field; empty means valid.
// Only the name is required; email and postal code are checked by the same helpers as in the profile.
func (input SponsorInput) Validate() map[string]string {
	fieldErrors := map[string]string{}
	checkLength := func(field, value string, maxLength int) {
		if utf8.RuneCountInString(value) > maxLength {
			fieldErrors[field] = messages.TextWith("sponsors.too_long", maxLength)
		}
	}

	// 1. Name (required) and lengths
	if input.Name == "" {
		fieldErrors["name"] = messages.Text("sponsors.name_required")
	}
	checkLength("name", input.Name, maxNameLength)
	checkLength("info", input.Info, maxInfoLength)
	if fieldErrors["info"] == "" && markdown.CheckLimits(input.Info) != nil {
		fieldErrors["info"] = messages.Text("common.text_too_complex")
	}
	checkLength("street", input.Street, maxAddressPartLength)
	checkLength("postal_code", input.PostalCode, maxAddressPartLength)
	checkLength("city", input.City, maxAddressPartLength)
	checkLength("contact_person", input.ContactPerson, maxContactPersonLength)
	checkLength("internal_notes", input.InternalNotes, maxInternalNotesLength)

	// 2. Formats of the optional details (only if filled in)
	if input.PostalCode != "" && fieldErrors["postal_code"] == "" && !auth.IsValidPostalCode(input.PostalCode) {
		fieldErrors["postal_code"] = messages.Text("common.postal_code_invalid")
	}
	if input.Email != "" {
		if err := auth.ValidateEmail(input.Email); err != nil {
			fieldErrors["email"] = err.Error()
		}
	}
	if input.Phone != "" {
		switch {
		case utf8.RuneCountInString(input.Phone) > maxPhoneLength:
			fieldErrors["phone"] = messages.TextWith("sponsors.too_long", maxPhoneLength)
		case !phonePattern.MatchString(input.Phone) || !strings.ContainsAny(input.Phone, "0123456789"):
			fieldErrors["phone"] = messages.Text("sponsors.phone_invalid")
		}
	}
	if input.WebsiteURL != "" && !web.IsValidWebsiteURL(input.WebsiteURL) {
		fieldErrors["website_url"] = messages.Text("common.website_url_invalid")
	}

	// 3. Characters the database refuses
	for field, value := range map[string]string{"name": input.Name, "street": input.Street, "postal_code": input.PostalCode, "city": input.City,
		"contact_person": input.ContactPerson, "email": input.Email, "phone": input.Phone, "website_url": input.WebsiteURL} {
		if fieldErrors[field] == "" && !textcheck.IsLine(value) {
			fieldErrors[field] = messages.Text("common.invalid_characters")
		}
	}
	for field, value := range map[string]string{"info": input.Info, "internal_notes": input.InternalNotes} {
		if fieldErrors[field] == "" && !textcheck.IsStorable(value) {
			fieldErrors[field] = messages.Text("common.invalid_characters")
		}
	}
	return fieldErrors
}
