// One function per card: plain numbers and states in, a Card with its texts out. They read nothing
// from a service, so the unit tests cover every state without a database (sources.go reads the numbers).

package overview

import (
	"strconv"
	"strings"
	"time"

	"respawn/internal/activity"
	"respawn/internal/discord/gateway"
	"respawn/internal/messages"
	"respawn/internal/security"
	"respawn/web"
)

// Addresses of the pages behind the cards.
const (
	securityPageURL = "/admin/security"
	discordPageURL  = "/admin/settings/discord"
	pushPageURL     = "/admin/settings/push"
	mailPageURL     = "/admin/settings/mail"
	paypalPageURL   = "/admin/settings/paypal"
	keycloakPageURL = "/admin/settings/keycloak"
	usersPageURL    = "/admin/users"
)

// ---------- Helpers ----------

// number turns a count into the text of a row.
func number(count int) string {
	return strconv.Itoa(count)
}

// onOrOff returns "an" or "aus".
func onOrOff(isOn bool) string {
	if isOn {
		return messages.Text("overview.value_on")
	}
	return messages.Text("overview.value_off")
}

// queueRows are the two rows of a connection that delivers messages: waiting now, dropped within 24 hours.
func queueRows(queue queueFigures) []Row {
	return []Row{
		{Label: messages.Text("overview.row_queue_waiting"), Value: number(queue.Waiting)},
		{Label: messages.Text("overview.row_queue_dropped"), Value: number(queue.Dropped)},
	}
}

// lastErrorRow is the row "Letzter Fehler": when the last failure happened, or "keiner". Only the
// time, not the text: the text is on the page of the connection.
func lastErrorRow(hasError bool, occurredAt time.Time, location *time.Location) Row {
	value := messages.Text("overview.value_none")
	if hasError {
		value = web.FormatDateTime(occurredAt, location)
	}
	return Row{Label: messages.Text("overview.row_last_error"), Value: value}
}

// offCard is the card of a connection that is switched off (or not set up): no numbers, but a hint, so that
// the tile is not empty.
func offCard(title, linkURL string) Card {
	return Card{Title: title, State: StateOff, StateLabel: messages.Text("overview.state_off"), LinkURL: linkURL,
		Hint: messages.Text("overview.hint_off")}
}

// unreadableSecretCard is the card of a connection whose stored secret cannot be read any more; it
// replaces the numbers (and comes before "off" and "on"), because without the secret the connection does
// not work – and a connection that works without a password (mail) must not look healthy then.
func unreadableSecretCard(title, linkURL string) Card {
	return Card{Title: title, State: StateError, StateLabel: messages.Text("overview.state_secret_unreadable"),
		LinkURL: linkURL, HasUnreadableSecret: true}
}

// ---------- Sicherheit ----------

// buildSecurityCard: green without an active block, yellow with one. Published credentials come before it, because they stay until
// somebody acts, while a block runs out: red if a visitor could use them, otherwise yellow. Red as well, and before everything that is
// only yellow: visitors arrive from a trusted address, so blocks may not stop anybody. The active blocks are still in their row.
// An address that all visitors share comes last: it makes blocks worse, but the block is what somebody has to deal with now.
func buildSecurityCard(figures security.OverviewFigures, knownCredentials security.KnownCredentials, sharedAddress security.SharedAddress) Card {
	card := Card{Title: messages.Text("overview.title_security"), LinkURL: securityPageURL, State: StateOK,
		StateLabel: messages.Text("overview.state_security_quiet"),
		Rows: []Row{
			{Label: messages.Text("overview.row_active_blocks"), Value: number(figures.ActiveBlocks)},
			{Label: messages.Text("overview.row_blocks"), Value: number(figures.Blocks)},
			{Label: messages.Text("overview.row_bot_rejections"), Value: number(figures.BotRejections)},
			{Label: messages.Text("overview.row_csp_violations"), Value: number(figures.CSPViolations)},
		}}
	switch {
	case knownCredentials.IsUsableFromOutside():
		card.State, card.StateLabel = StateError, messages.Text("overview.state_known_credentials")
	case sharedAddress.Cause == security.CauseTrustedProxy:
		card.State, card.StateLabel = StateError, messages.Text("overview.state_trusted_proxy")
	case knownCredentials.IsAny():
		card.State, card.StateLabel = StateWarning, messages.Text("overview.state_known_credentials")
	case figures.ActiveBlocks > 0:
		card.State, card.StateLabel = StateWarning, messages.Text("overview.state_security_blocks")
	case sharedAddress.NeedsAction():
		card.State, card.StateLabel = StateWarning, messages.Text("overview.state_shared_address")
	}
	return card
}

// ---------- Gerade aktiv ----------

// buildActivityCard shows the two numbers of the tracker; the hint says that they are an approximation.
func buildActivityCard(counts activity.Counts, window time.Duration) Card {
	return Card{Title: messages.Text("overview.title_activity"),
		Rows: []Row{
			{Label: messages.Text("overview.row_members"), Value: number(counts.Members)},
			{Label: messages.Text("overview.row_guests"), Value: number(counts.Guests)},
		},
		Hint: messages.TextWith("overview.hint_activity", int(window/time.Minute))}
}

// ---------- Discord ----------

// discordFigures is what the card of the Discord connection needs.
type discordFigures struct {
	IsEnabled          bool
	IsSecretUnreadable bool
	// GatewayState is the state of the bot's session (gateway.State…, "" = no session is running yet); ConnectedSince
	// the start of a connected session; HasFatalClose: the session was stopped by a close code Discord
	// does not allow to retry (wrong token, missing intent).
	GatewayState   string
	ConnectedSince time.Time
	HasFatalClose  bool
	HasLastSync    bool
	LastSync       syncSummary
	Queue          queueFigures
}

// syncSummary is the result of the last synchronisation run, for Discord and Keycloak.
type syncSummary struct {
	FinishedAt   time.Time
	ProblemCount int
	IsFailed     bool
}

// queueFigures are the counters of the notification queue of a channel.
type queueFigures struct {
	Waiting int
	Dropped int
}

// buildDiscordCard: off, or error for a fatal close, an unreadable secret or a failed run, yellow
// while connecting, green when connected and the last run went well.
func buildDiscordCard(figures discordFigures, location *time.Location) Card {
	title := messages.Text("overview.title_discord")
	switch {
	case figures.IsSecretUnreadable:
		return unreadableSecretCard(title, discordPageURL)
	case !figures.IsEnabled:
		return offCard(title, discordPageURL)
	}
	card := Card{Title: title, LinkURL: discordPageURL}
	botValue := ""
	switch {
	case figures.GatewayState == gateway.StateConnected:
		card.State, card.StateLabel = StateOK, messages.Text("overview.state_discord_connected")
		botValue = messages.TextWith("overview.value_since", web.FormatDateTime(figures.ConnectedSince, location))
	case figures.GatewayState == gateway.StateStopped && figures.HasFatalClose:
		card.State, card.StateLabel = StateError, messages.Text("overview.state_discord_stopped")
		botValue = messages.Text("overview.value_discord_stopped")
	default:
		card.State, card.StateLabel = StateWarning, messages.Text("overview.state_discord_connecting")
		botValue = messages.Text("overview.value_discord_connecting")
	}
	card.Rows = append([]Row{
		{Label: messages.Text("overview.row_discord_bot"), Value: botValue},
		syncRow(figures.HasLastSync, figures.LastSync, location),
	}, queueRows(figures.Queue)...)
	if figures.HasLastSync && figures.LastSync.IsFailed && card.State == StateOK {
		card.State, card.StateLabel = StateWarning, messages.Text("overview.state_sync_failed")
	}
	return card
}

// syncRow is the row "Letzter Abgleich" of Discord and Keycloak.
func syncRow(hasRun bool, run syncSummary, location *time.Location) Row {
	row := Row{Label: messages.Text("overview.row_last_sync"), Value: messages.Text("overview.value_no_sync_yet")}
	switch {
	case !hasRun:
	case run.ProblemCount > 0:
		row.Value = messages.TextWith("overview.value_sync_problems",
			map[string]any{"Moment": web.FormatDateTime(run.FinishedAt, location), "ProblemCount": run.ProblemCount})
	default:
		row.Value = messages.TextWith("overview.value_sync_ok", web.FormatDateTime(run.FinishedAt, location))
	}
	return row
}

// ---------- Web-Push ----------

// pushFigures is what the card of Web-Push needs.
type pushFigures struct {
	IsEnabled          bool
	IsSecretUnreadable bool
	DeviceCount        int
	HasLastError       bool
	LastErrorAt        time.Time
	Queue              queueFigures
}

// buildPushCard: off, error with a failure of the last sending or an unreadable key, otherwise green.
func buildPushCard(figures pushFigures, location *time.Location) Card {
	title := messages.Text("overview.title_push")
	switch {
	case figures.IsSecretUnreadable:
		return unreadableSecretCard(title, pushPageURL)
	case !figures.IsEnabled:
		return offCard(title, pushPageURL)
	}
	card := Card{Title: title, LinkURL: pushPageURL, State: StateOK, StateLabel: messages.Text("overview.state_ready")}
	card.Rows = append([]Row{{Label: messages.Text("overview.row_devices"), Value: number(figures.DeviceCount)}}, queueRows(figures.Queue)...)
	card.Rows = append(card.Rows, lastErrorRow(figures.HasLastError, figures.LastErrorAt, location))
	if figures.HasLastError {
		card.State, card.StateLabel = StateError, messages.Text("overview.state_sending_failed")
	}
	return card
}

// ---------- E-Mail ----------

// mailFigures is what the card of the mail server needs.
type mailFigures struct {
	IsEnabled          bool
	IsSecretUnreadable bool
	HasLastError       bool
	LastErrorAt        time.Time
	Queue              queueFigures
}

// buildMailCard: off, error with a failure of the last sending or an unreadable password, otherwise green.
func buildMailCard(figures mailFigures, location *time.Location) Card {
	title := messages.Text("overview.title_mail")
	switch {
	case figures.IsSecretUnreadable:
		return unreadableSecretCard(title, mailPageURL)
	case !figures.IsEnabled:
		return offCard(title, mailPageURL)
	}
	card := Card{Title: title, LinkURL: mailPageURL, State: StateOK, StateLabel: messages.Text("overview.state_mail_on"),
		Rows: queueRows(figures.Queue)}
	card.Rows = append(card.Rows, lastErrorRow(figures.HasLastError, figures.LastErrorAt, location))
	if figures.HasLastError {
		card.State, card.StateLabel = StateError, messages.Text("overview.state_sending_failed")
	}
	return card
}

// ---------- PayPal ----------

// paypalFigures is what the card of PayPal needs.
type paypalFigures struct {
	IsReady            bool
	IsSandbox          bool
	IsSecretUnreadable bool
	HasLastError       bool
	LastErrorAt        time.Time
}

// buildPayPalCard: off, error with a failed call or an unreadable secret, otherwise green; the
// state label names the mode, because "Sandbox" on the live system would be a mistake.
func buildPayPalCard(figures paypalFigures, location *time.Location) Card {
	title := messages.Text("overview.title_paypal")
	switch {
	case figures.IsSecretUnreadable:
		return unreadableSecretCard(title, paypalPageURL)
	case !figures.IsReady:
		return offCard(title, paypalPageURL)
	}
	card := Card{Title: title, LinkURL: paypalPageURL, State: StateOK}
	modeValue := messages.Text("overview.value_mode_live")
	card.StateLabel = messages.Text("overview.state_paypal_live")
	if figures.IsSandbox {
		modeValue = messages.Text("overview.value_mode_sandbox")
		card.StateLabel = messages.Text("overview.state_paypal_sandbox")
	}
	card.Rows = []Row{
		{Label: messages.Text("overview.row_mode"), Value: modeValue},
		lastErrorRow(figures.HasLastError, figures.LastErrorAt, location),
	}
	if figures.HasLastError {
		card.State, card.StateLabel = StateError, messages.Text("overview.state_sending_failed")
	}
	return card
}

// ---------- Keycloak ----------

// keycloakFigures is what the card of Keycloak needs.
type keycloakFigures struct {
	IsEnabled          bool
	IsSecretUnreadable bool
	IsAccountSyncOn    bool
	HasLastSync        bool
	LastSync           syncSummary
}

// buildKeycloakCard: off, error with an unreadable secret or a failed run, warning after a run with problems (an account
// Keycloak refuses to change, or a right the client lacks, which then affects every account), otherwise green.
func buildKeycloakCard(figures keycloakFigures, location *time.Location) Card {
	title := messages.Text("overview.title_keycloak")
	switch {
	case figures.IsSecretUnreadable:
		return unreadableSecretCard(title, keycloakPageURL)
	case !figures.IsEnabled:
		return offCard(title, keycloakPageURL)
	}
	card := Card{Title: title, LinkURL: keycloakPageURL, State: StateOK, StateLabel: messages.Text("overview.state_keycloak_on"),
		Rows: []Row{
			{Label: messages.Text("overview.row_account_control"), Value: onOrOff(figures.IsAccountSyncOn)},
			syncRow(figures.HasLastSync, figures.LastSync, location),
		}}
	if figures.HasLastSync && figures.LastSync.IsFailed {
		card.State, card.StateLabel = StateError, messages.Text("overview.state_sync_failed")
	} else if figures.HasLastSync && figures.LastSync.ProblemCount > 0 {
		card.State, card.StateLabel = StateWarning, messages.Text("overview.state_sync_problems")
	}
	return card
}

// ---------- Nutzer ----------

// buildUsersCard shows three counters of the accounts; none of them is good or bad by itself.
func buildUsersCard(createdRecently, unconfirmedEmail, deactivated int) Card {
	return Card{Title: messages.Text("overview.title_users"), LinkURL: usersPageURL,
		Rows: []Row{
			{Label: messages.Text("overview.row_created_recently"), Value: number(createdRecently)},
			{Label: messages.Text("overview.row_unconfirmed_email"), Value: number(unconfirmedEmail)},
			{Label: messages.Text("overview.row_deactivated"), Value: number(deactivated)},
		}}
}

// ---------- System ----------

// systemFigures is what the card "System" shows.
type systemFigures struct {
	Version   string
	StartedAt time.Time
	// ThemeName is the chosen theme ("" = the built-in look); IsThemeMissing: it is not in THEME_DIR (any more)
	ThemeName      string
	IsThemeMissing bool
	// UnreadableSecretTitles are the connections (of the cards the viewer sees) with an unreadable secret
	UnreadableSecretTitles []string
}

// buildSystemCard shows version, start and theme; a warning for an unreadable secret or a theme that is gone.
func buildSystemCard(figures systemFigures, location *time.Location) Card {
	themeValue := messages.Text("overview.value_theme_builtin")
	switch {
	case figures.ThemeName != "" && figures.IsThemeMissing:
		themeValue = messages.TextWith("overview.value_theme_missing", figures.ThemeName)
	case figures.ThemeName != "":
		themeValue = messages.TextWith("overview.value_theme_active", figures.ThemeName)
	}
	card := Card{Title: messages.Text("overview.title_system"),
		Rows: []Row{
			{Label: messages.Text("overview.row_version"), Value: figures.Version},
			{Label: messages.Text("overview.row_started"), Value: web.FormatDateTime(figures.StartedAt, location)},
			{Label: messages.Text("overview.row_theme"), Value: themeValue},
		}}
	if len(figures.UnreadableSecretTitles) > 0 {
		card.Rows = append(card.Rows, Row{Label: messages.Text("overview.row_secrets"),
			Value: messages.TextWith("overview.value_secrets_unreadable", strings.Join(figures.UnreadableSecretTitles, ", "))})
	}
	if len(figures.UnreadableSecretTitles) > 0 || figures.IsThemeMissing {
		card.State, card.StateLabel = StateWarning, messages.Text("overview.state_attention")
	}
	return card
}
