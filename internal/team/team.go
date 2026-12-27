// Package team presents the team of the LAN party: publicly under /team and
// internally under Admin → Team (with contact details).
//
// Who belongs to the team is not maintained here, but results from the
// roles (internal/auth): every role can have the property "Team", and
// every active user with at least one such role is a team member.
// Only the details for the team page are maintained here – motto, photo and
// order (table team_profiles) as well as a shared team photo with
// caption (site_settings). All photos are in the media library and
// are kept there with the auto tag "team".
//
// Layers: use cases in service.go, SQL in store.go, HTTP in public.go and admin*.go.
//
// Photos are included via their media ID without knowing the kind of image:
// favicons have only one file, but the media library serves it
// for every variant (web view, thumbnail).
package team

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"respawn/internal/auth"
	"respawn/internal/database"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/internal/textcheck"
	"respawn/web"
)

// PermManage allows team management including the internal overview with contact details.
var PermManage = auth.Define("team.manage", messages.Text("team.permission_group"),
	messages.Text("team.permission_manage"), messages.Text("team.permission_manage_description"))

// ErrNotFound: user does not exist or does not (any more) belong to the team.
var ErrNotFound = fmt.Errorf("team member: %w", database.ErrNotFound)

// mediaUsageSource is the name under which team photos are reported to the
// media library (usage record, auto tag "team", deletion protection).
var mediaUsageSource = media.DefineUsageSource("team", PermManage)

// groupPhotoSourceID is the source ID under which the team photo reports its usage
// to the media library. Individual photos use the user ID (from 1), so there is
// no overlap.
const groupPhotoSourceID = 0

// Length limits in characters.
const (
	maxMottoLength   = 120 // the motto may wrap onto several lines under the name
	maxCaptionLength = 120 // caption of the team photo
)

// RoleBadge is a role as shown as a colored badge
// (matches the template "role_badge").
type RoleBadge struct {
	Name  string
	Color string
}

// Member is a team member with their details for the team page.
type Member struct {
	UserID       int64
	Nickname     string      // how the member appears on the team page
	FullName     string      // first and last name, only for the internal overview
	Email        string      // only for the internal overview
	LastLoginAt  *time.Time  // only for the internal overview
	Roles        []RoleBadge // all roles of the user (internal overview)
	Motto        string      // free motto, e.g. "Ping or die"
	PhotoMediaID string      // empty = no photo
}

// PhotoURL returns the address of the photo (thumbnail, 480 px – enough for the
// cards) or "", if none is set.
func (member Member) PhotoURL() string {
	if member.PhotoMediaID == "" {
		return ""
	}
	return media.ThumbnailURL(member.PhotoMediaID)
}

// FormerMember is somebody who no longer belongs to the team (no team role anymore, or a locked account) but
// still has a photo. The photo keeps its image in the media library from being deleted, so the administration
// can still remove it – that is all, hence no contact details and roles here.
type FormerMember struct {
	UserID       int64
	Nickname     string
	PhotoMediaID string
}

// PhotoURL returns the address of the photo (thumbnail).
func (member FormerMember) PhotoURL() string { return media.ThumbnailURL(member.PhotoMediaID) }

// Initials returns up to two initial letters of the nickname – placeholder,
// as long as no photo is set ("Max Mustermann" → "MM", "Teeja" → "T").
func (member Member) Initials() string {
	var initials []rune
	for _, word := range strings.Fields(member.Nickname) {
		firstCharacter, _ := utf8.DecodeRuneInString(word)
		if unicode.IsLetter(firstCharacter) || unicode.IsDigit(firstCharacter) {
			initials = append(initials, unicode.ToUpper(firstCharacter))
		}
		if len(initials) == 2 {
			break
		}
	}
	if len(initials) == 0 {
		return "?"
	}
	return string(initials)
}

// GroupPhoto is the shared team photo above the cards on /team.
type GroupPhoto struct {
	MediaID string // empty = no team photo
	Caption string // caption (optional)
}

// URL returns the web view (up to 1920 px wide – the photo fills the full
// content width) or "", if none is set.
func (groupPhoto GroupPhoto) URL() string {
	if groupPhoto.MediaID == "" {
		return ""
	}
	return media.URL(groupPhoto.MediaID)
}

// NormalizeMotto cleans up the motto (whitespace) and checks length and characters. Errors
// have a message for the user (*web.UserError).
func NormalizeMotto(motto string) (string, error) {
	motto = strings.Join(strings.Fields(motto), " ")
	if utf8.RuneCountInString(motto) > maxMottoLength {
		return "", &web.UserError{Message: messages.Text("team.motto_too_long")}
	}
	if !textcheck.IsLine(motto) {
		return "", &web.UserError{Message: messages.Text("common.invalid_characters")}
	}
	return motto, nil
}

// NormalizeCaption cleans up the caption of the team photo and checks length
// and characters. Errors have a message for the user (*web.UserError).
func NormalizeCaption(caption string) (string, error) {
	caption = strings.Join(strings.Fields(caption), " ")
	if utf8.RuneCountInString(caption) > maxCaptionLength {
		return "", &web.UserError{Message: messages.Text("team.caption_too_long")}
	}
	if !textcheck.IsLine(caption) {
		return "", &web.UserError{Message: messages.Text("common.invalid_characters")}
	}
	return caption, nil
}
