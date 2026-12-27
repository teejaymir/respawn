// Linked accounts (table discord_links): one Discord account per Respawn account and vice
// versa. The store (store_links.go) keeps the rows, the service (service_linking.go) fires LinkChanged whenever a
// link appears, changes or disappears; internal/discordsync then transfers roles and nicknames. Also here: the
// state that ties the way back from Discord to the browser and the account.

package discord

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"respawn/internal/database"
	"respawn/web"
)

// ErrNotLinked: no such row in discord_links. It says something about Respawn's database and never about
// Discord – ErrNotFound is Discord's own 404 and must not become a "not found" page of Respawn.
var ErrNotLinked = fmt.Errorf("discord link: %w", database.ErrNotFound)

// ErrDiscordAccountTaken: the Discord account is already linked with another Respawn account.
var ErrDiscordAccountTaken = errors.New("discord: account already linked with another user")

// maxLinkNameLength is the longest username and display name stored (column limits).
const maxLinkNameLength = 64

// Link is the Discord account linked with a Respawn account. Username and DisplayName are
// what Discord reported when linking – inputs, shown only through html/template.
type Link struct {
	UserID                   int64
	DiscordUserID            string
	Username                 string
	DisplayName              string // Discord's global name; may be empty
	IsGuildMember            bool   // on the Discord server as far as Respawn knows
	HasBlockedDirectMessages bool   // Discord refused a direct message (error 50007)
	LinkedAt                 time.Time
}

// NotificationRecipient is a linked account as the messages of internal/notifications need
// it: where to send a direct message and whether Discord can deliver one at all. Whether the
// member wants it is a notification preference (internal/notifications), not part of the link.
type NotificationRecipient struct {
	UserID                   int64
	DiscordUserID            string
	DirectMessageChannelID   string // "" = not opened yet
	IsAccountActive          bool   // the Respawn account is not locked
	IsGuildMember            bool   // on the Discord server as far as Respawn knows
	HasBlockedDirectMessages bool   // the last direct message was refused (error 50007)
}

// ShownName is the name to show: the display name, else the username.
func (link Link) ShownName() string {
	if link.DisplayName != "" {
		return link.DisplayName
	}
	return link.Username
}

// LinkChange describes a link that appeared, changed or disappeared. An empty
// PreviousDiscordUserID means there was no link before, an empty CurrentDiscordUserID that
// there is none now. Relinking to another Discord account sets both: the previous account
// loses what Respawn gave it, the current one gets it.
type LinkChange struct {
	UserID                int64
	PreviousDiscordUserID string
	CurrentDiscordUserID  string
}

// linkNames shortens the names from Discord to what the database keeps.
func linkNames(discordUser User) (username, displayName string) {
	return web.TruncateRunes(discordUser.Username, maxLinkNameLength), web.TruncateRunes(discordUser.GlobalName, maxLinkNameLength)
}

// ---------- State of the OAuth2 flow ----------

// stateRandomBytes is the length of the random state before encoding.
const stateRandomBytes = 32

// newStateCookieValue creates the random state (32 bytes from crypto/rand, base64url) and
// the cookie value "<userID>.<state>" that ties it to the account starting the flow.
func newStateCookieValue(userID int64) (cookieValue, state string, err error) {
	randomBytes := make([]byte, stateRandomBytes)
	if _, err := rand.Read(randomBytes); err != nil {
		return "", "", err
	}
	state = base64.RawURLEncoding.EncodeToString(randomBytes)
	return strconv.FormatInt(userID, 10) + "." + state, state, nil
}

// isValidState reports whether the state Discord sent back belongs to the cookie and the
// cookie to the logged-in account. The state is compared in constant time; an empty state
// never matches.
func isValidState(cookieValue string, userID int64, returnedState string) bool {
	cookieUserID, cookieState, hasSeparator := strings.Cut(cookieValue, ".")
	if !hasSeparator || cookieState == "" || returnedState == "" || cookieUserID != strconv.FormatInt(userID, 10) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(cookieState), []byte(returnedState)) == 1
}
