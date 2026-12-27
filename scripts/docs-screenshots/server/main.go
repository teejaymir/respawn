// Program server is only for the docs screenshots (scripts/docs-screenshots.sh): it starts
// Respawn like cmd/server, but against a fake Discord (internal/discord/discordtest) instead
// of the real one, so the pages under Admin → Discord and the Discord section of Mein Konto
// can be photographed with content – without a bot token and without internet. A fake SMTP
// server (internal/mail/mailtest) catches the mails: the script points Admin → E-Mail at it and
// reads a confirmation link from the received mails (see DOCS_MAIL_DIR below). A fake PayPal
// (internal/paypal/paypaltest) takes the payments of entry fees: the script sets up Admin → PayPal
// with its credentials and pays through the real flow (checkout page and return route).
//
// The production server always talks to https://discord.com and PayPal (config.DiscordBaseURL
// and config.PayPalBaseURL are deliberately not read from the environment); this program sets
// the fields itself after config.Load. Everything else – database, sample data, routes – is exactly the app of
// cmd/server. Background tasks: only the Discord gateway (so the checklist shows the bot as
// online) and the copier of received mails; no tickers, so the message queue the script fills
// stays as it is. Start and shutdown run through app.Serve like in cmd/server.
//
// The fake is prepared with fixed IDs that scripts/docs-screenshots.sh uses as well (role
// mapping, linked accounts) – change them in both places. Names and contents are English on
// purpose: German text only lives in web/templates (scripts/check-language).
//
// Usage (environment as for cmd/server): go build -o app ./scripts/docs-screenshots/server
//
// It lives as a normal package main (like ../compress), so gofmt, go vet and make lint check it.
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
	_ "time/tzdata" // like cmd/server: the time zone database is embedded

	"respawn/internal/app"
	"respawn/internal/config"
	"respawn/internal/discord"
	"respawn/internal/discord/discordtest"
	"respawn/internal/mail/mailtest"
	"respawn/internal/paypal/paypaltest"
)

// IDs on the fake Discord (snowflakes, 18 digits). The script maps roles and links accounts
// with the same values.
const (
	guildID               = "900000000000000001" // also the ID of @everyone
	guildOwnerID          = "900000000000000099" // a person, not the bot
	botRoleID             = "900000000000000010"
	moderatorRoleID       = "900000000000000011" // above the bot, with Administrator
	lanOrgaRoleID         = "900000000000000012"
	playerRoleID          = "900000000000000013"
	newsChannelID         = "900000000000000020"
	generalChannelID      = "900000000000000021"
	firstMemberID         = "900000000000000031"
	secondMemberID        = "900000000000000032"
	thirdMemberID         = "900000000000000033"
	guildMembersIntentBit = uint64(1) << 15 // GATEWAY_GUILD_MEMBERS_LIMITED
)

// redirectURI is the callback the docs app (127.0.0.1:18090) would register in the
// developer portal – the checklist then reports it as entered.
const redirectURI = "http://127.0.0.1:18090/account/discord/callback"

// main sets up logging and ends with exit code 1 if run fails.
func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("docs server stopped", "err", err)
		os.Exit(1)
	}
}

// run starts the fake Discord, the app pointing at it, the gateway and the HTTP server, and
// blocks until SIGINT/SIGTERM (the script stops it by PID).
func run(log *slog.Logger) error {
	// 1. Configuration exactly like cmd/server
	appConfig, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stopListening := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopListening()
	// Background tasks (mail copier, gateway); app.Serve stops them, the deferred Stop covers an
	// error before that
	tasks := app.NewBackgroundTasks()
	defer tasks.Stop(time.Second)

	// 2. Fake Discord with application, guild, roles, channels and members
	fakeDiscord := discordtest.NewServer()
	defer fakeDiscord.Close()
	prepareFakeDiscord(fakeDiscord)
	appConfig.DiscordBaseURL = fakeDiscord.URL()
	appConfig.DiscordCDNBaseURL = fakeDiscord.CDNURL()

	// 2b. Fake SMTP server: its address goes to DOCS_MAIL_DIR/address (host:port), every
	// received mail to DOCS_MAIL_DIR/<number>.eml (raw, readable only by the owner, because a
	// confirmation mail carries a token)
	fakeSMTP, err := mailtest.NewServer(mailtest.Options{})
	if err != nil {
		return err
	}
	defer fakeSMTP.Close()
	if mailDir := os.Getenv("DOCS_MAIL_DIR"); mailDir != "" {
		address := fakeSMTP.Host() + ":" + strconv.Itoa(fakeSMTP.Port())
		if err := os.WriteFile(filepath.Join(mailDir, "address"), []byte(address), 0o600); err != nil {
			return err
		}
		tasks.Go(func(ctx context.Context) { writeReceivedMails(ctx, fakeSMTP, mailDir, log) })
	}

	// 2c. Fake PayPal: API and checkout page; the script uses paypaltest.ClientID and
	// paypaltest.ClientSecret under Admin → PayPal
	fakePayPal := paypaltest.NewServer()
	defer fakePayPal.Close()
	appConfig.PayPalBaseURL = fakePayPal.URL()

	// 2d. Web-Push: nothing is ever sent from the docs server (no notification ticker runs), but the
	// script adds a device for the participant, and the check of the endpoint allows only a push
	// service of the list – this setting lets it use an address on 127.0.0.1 instead
	appConfig.WebPushTestHosts = []string{"127.0.0.1"}

	// 3. The app itself (database, migrations, sample data, routes)
	application, err := app.New(ctx, appConfig, log)
	if err != nil {
		return err
	}
	defer application.Close()

	// 4. Gateway: connects as soon as the script has switched the connection on
	tasks.Go(func(ctx context.Context) { application.RunDiscordGateway(ctx, log) })

	// 5. HTTP until the stop signal, then the same orderly shutdown as cmd/server
	httpServer := &http.Server{Addr: appConfig.ListenAddress, Handler: application.Handler, ReadHeaderTimeout: 10 * time.Second}
	log.Info("docs server started", "addr", appConfig.ListenAddress, "discord", appConfig.DiscordBaseURL,
		"paypal", appConfig.PayPalBaseURL)
	return app.Serve(ctx, httpServer, tasks, log)
}

// prepareFakeDiscord sets up what a finished setup in the developer portal and on the server
// looks like: the members intent switched on, the redirect address entered, the bot on one
// server with all required permissions and its role above "LAN Orga" and "Player", but below
// "Moderator" (with Administrator) – so step 6 shows both warnings.
func prepareFakeDiscord(fakeDiscord *discordtest.Server) {
	application := fakeDiscord.Application()
	application.Name = "RespawnLAN"
	application.Flags = guildMembersIntentBit
	application.RedirectURIs = []string{redirectURI}
	fakeDiscord.SetApplication(application)

	everyonePermissions := uint64(discord.PermissionViewChannel | discord.PermissionSendMessages)
	fakeDiscord.AddGuild(discordtest.Guild{
		ID: guildID, Name: "LAN Party Respawn", OwnerID: guildOwnerID,
		// The server card of the sidebar: icon and banner come from the fake CDN, the counts
		// are what Discord would report
		IconHash: "0123456789abcdef0123456789abcdef", BannerHash: "fedcba9876543210fedcba9876543210",
		MemberCount: 128, OnlineCount: 23,
		Roles: []discordtest.Role{
			{ID: guildID, Name: "@everyone", Position: 0, Permissions: everyonePermissions},
			{ID: playerRoleID, Name: "Player", Position: 1},
			{ID: lanOrgaRoleID, Name: "LAN Orga", Position: 2},
			{ID: botRoleID, Name: "RespawnBot", Position: 3, Permissions: uint64(discord.RequiredPermissions), IsManaged: true},
			{ID: moderatorRoleID, Name: "Moderator", Position: 4, Permissions: uint64(discord.PermissionAdministrator)},
		},
		Members: []discordtest.Member{
			{UserID: discordtest.DefaultApplicationID, Username: "RespawnBot", IsBot: true, RoleIDs: []string{botRoleID}},
			{UserID: firstMemberID, Username: "pixelpete"},
			{UserID: secondMemberID, Username: "nightowl"},
			{UserID: thirdMemberID, Username: "frag_queen"},
		},
		Channels: []discordtest.Channel{
			{ID: newsChannelID, Name: "tournament-news", Type: 5, Position: 1},
			{ID: generalChannelID, Name: "general", Type: 0, Position: 2},
		},
	})
}

// writeReceivedMails copies every mail the fake SMTP server receives into mailDir as
// <number>.eml, polling until ctx ends (the fake has no callback; four times a second is
// enough for a script that waits for one mail).
func writeReceivedMails(ctx context.Context, fakeSMTP *mailtest.Server, mailDir string, log *slog.Logger) {
	writtenCount := 0
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		receivedMails := fakeSMTP.Messages()
		for ; writtenCount < len(receivedMails); writtenCount++ {
			mailPath := filepath.Join(mailDir, strconv.Itoa(writtenCount+1)+".eml")
			if err := os.WriteFile(mailPath, []byte(receivedMails[writtenCount].Data), 0o600); err != nil {
				log.Warn("writing a received mail failed", "error", err)
			}
		}
	}
}
