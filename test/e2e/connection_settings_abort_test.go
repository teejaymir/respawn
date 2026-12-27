//go:build e2e

package e2e

// Einstellungen der Anbindungen (Discord, Push, Keycloak, E-Mail, PayPal): Der Browser ist weg, während gespeichert wird.
// Der Speicher muss danach denselben Stand haben wie die Datenbank, sonst bliebe ein Abschalten im Ernstfall wirkungslos.
// Was vor dem Speichern liegt (Anfragen an Discord, Grundlinie der Benachrichtigungen), endet weiter mit der Anfrage.
// Eigene Datenbank und eigene Services, damit die Einstellungen der Regression bleiben, wie sie sind.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/auth"
	"respawn/internal/database"
	"respawn/internal/discord"
	"respawn/internal/discord/discordtest"
	"respawn/internal/keycloak"
	"respawn/internal/mail"
	"respawn/internal/paypal"
	"respawn/internal/secrets"
	"respawn/internal/webpush"
	"respawn/web"
)

// settingsActor handelt in diesen Prüfungen; das Konto braucht es nur für die Log-Zeile.
var settingsActor = auth.NewCurrentUser(auth.User{ID: 1}, nil, "")

// newSettingsDatabase liefert eine migrierte leere Datenbank und den Schlüssel für die Geheimnisse.
func newSettingsDatabase(t *testing.T) (*pgxpool.Pool, *secrets.Box) {
	t.Helper()
	pool := newFreshDatabase(t)
	if err := database.Migrate(context.Background(), pool, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	box, err := secrets.New(testSecretKey)
	if err != nil {
		t.Fatal(err)
	}
	return pool, box
}

// abortingHandler beendet die Anfrage, sobald die Zeile message ins Log kommt: Die Services schreiben sie gleich nach dem COMMIT.
type abortingHandler struct {
	slog.Handler
	message *string
	abort   *context.CancelFunc
}

// Handle bricht bei der erwarteten Zeile ab.
func (handler abortingHandler) Handle(_ context.Context, record slog.Record) error {
	if record.Message == *handler.message {
		(*handler.abort)()
	}
	return nil
}

// TestDiscordSettingsAfterAbort geht die Schritte der Einrichtung durch, die Anfrage endet jeweils gleich nach dem COMMIT.
func TestDiscordSettingsAfterAbort(t *testing.T) {
	s := *testSuite
	s.section = "Discord-Einstellungen nach Abbruch"
	pool, box := newSettingsDatabase(t)
	s.db = pool
	fake := discordtest.NewServer()
	defer fake.Close()
	fake.AddGuild(discordtest.Guild{ID: discordGuildID, Name: discordGuildName, OwnerID: "740000000000000001",
		Roles:    []discordtest.Role{{ID: discordGuildID, Name: "@everyone", Permissions: 1 << 10}},
		Channels: []discordtest.Channel{{ID: discordTextChannelID, Name: "ankuendigungen"}}})

	var awaitedMessage string
	var abort context.CancelFunc
	load := func(log *slog.Logger) *discord.Service {
		service, err := discord.Load(context.Background(), pool, auth.NewStore(pool), box, fake.URL(), func() string { return discordPublicURL }, log)
		if err != nil {
			t.Fatalf("discord-service laden: %v", err)
		}
		return service
	}
	service := load(slog.New(abortingHandler{slog.NewTextHandler(io.Discard, nil), &awaitedMessage, &abort}))
	changeCount := 0
	service.SettingsChanged.Add(func(context.Context, struct{}) error { changeCount++; return nil })
	// isInMemory: Der Speicher hat denselben Stand, den ein neu geladener Service aus der Datenbank liest
	isInMemory := func() string {
		return boolText(service.Current() == load(slog.New(slog.DiscardHandler)).Current())
	}
	setEnabled := func(isEnabled bool) func(ctx context.Context) error {
		return func(ctx context.Context) error { return service.SetEnabled(ctx, settingsActor, isEnabled) }
	}

	saveCard := func(ctx context.Context) error {
		return service.UpdateServerCard(ctx, settingsActor, discord.ServerCardInput{IsServerCardEnabled: true, ServerCardHeader: web.DiscordCardHeaderBanner})
	}

	const cardWhileEnabled = "Banner bei eingeschalteter Anbindung"
	for _, step := range []struct {
		name, logMessage string
		save             func(ctx context.Context) error
		hasHook          string
	}{
		{"Bot", "discord bot saved", func(ctx context.Context) error {
			return service.UpdateBot(ctx, settingsActor, discord.BotInput{BotToken: discordtest.DefaultBotToken})
		}, "1"},
		{"Server", "discord server saved", func(ctx context.Context) error {
			return service.UpdateGuild(ctx, settingsActor, discord.GuildInput{GuildID: discordGuildID})
		}, "1"},
		{"Anmeldung", "discord client secret saved", func(ctx context.Context) error {
			return service.UpdateLogin(ctx, settingsActor, discord.LoginInput{ClientSecret: discordtest.DefaultClientSecret})
		}, "1"},
		{"Ankündigungen", "discord options saved", func(ctx context.Context) error {
			return service.UpdateOptions(ctx, settingsActor, discord.Options{AnnouncementChannelID: discordTextChannelID})
		}, "1"},
		{"Banner", "discord server card saved", saveCard, "0"},
		{"Einschalten", "discord connection switched", setEnabled(true), "1"},
		{cardWhileEnabled, "discord server card saved", saveCard, "0"},
		{"Ausschalten", "discord connection switched", setEnabled(false), "1"},
	} {
		var ctx context.Context
		ctx, abort = context.WithCancel(context.Background())
		awaitedMessage, changeCount = step.logMessage, 0
		err := step.save(ctx)
		s.check(t, step.name+": Anfrage endet nach dem COMMIT, der Speicher hat trotzdem den neuen Stand, Abgleich wie immer", "true|ok|1|"+step.hasHook,
			fmt.Sprint(ctx.Err() != nil)+"|"+outcomeOf(err)+"|"+isInMemory()+"|"+boolText(changeCount == 1))
		if step.name == cardWhileEnabled { // Discord ist erreichbar, dem Server fehlt nur ein Kanal für die Einladung
			s.check(t, "… die Karte ist trotz beendeter Anfrage aufgefrischt", discord.ServerCardProblemNoInvite, service.ServerCardStatus().Problem)
		}
		abort()
	}
	s.check(t, "Ausgeschaltet, auch im Speicher", "false|false",
		fmt.Sprint(service.Current().IsEnabled)+"|"+s.queryText(t, "SELECT is_enabled::text FROM discord_settings WHERE id=1"))

	// Anfrage schon vorher beendet: Discord wird nicht mehr gefragt, gespeichert wird nichts
	awaitedMessage = ""
	s.exec(t, "UPDATE discord_settings SET guild_id='' WHERE id=1")
	ended, end := context.WithCancel(context.Background())
	end()
	err := service.UpdateGuild(ended, settingsActor, discord.GuildInput{GuildID: discordGuildID})
	s.check(t, "Anfrage vor der Frage an Discord beendet: nichts gespeichert", "true|", fmt.Sprint(errors.Is(err, context.Canceled) || errors.Is(err, discord.ErrUnavailable))+
		"|"+s.queryText(t, "SELECT guild_id FROM discord_settings WHERE id=1"))
	s.checkDiscordFailedSave(t, service, setEnabled(true), isInMemory, &changeCount)
}

// checkDiscordFailedSave: Nach einem Fehler beim Speichern weiß niemand, was in der Datenbank steht (die Frist kann mitten im
// COMMIT enden). Der Speicher übernimmt deshalb, was dort steht; hat sich nichts geändert, gibt es auch keinen Abgleich.
func (s *suite) checkDiscordFailedSave(t *testing.T, service *discord.Service, enable func(ctx context.Context) error, isInMemory func() string, changeCount *int) {
	t.Helper()
	s.exec(t, "UPDATE discord_settings SET guild_id=$1 WHERE id=1", discordGuildID)
	s.exec(t, `CREATE FUNCTION refuse_discord_settings() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused by the test'; END $$`)
	s.exec(t, `CREATE TRIGGER refuse_discord_settings BEFORE UPDATE OF is_enabled ON discord_settings FOR EACH ROW EXECUTE FUNCTION refuse_discord_settings()`)
	for _, isChanged := range []bool{false, true} {
		if isChanged { // Stand in der Datenbank, den der Speicher nicht kennt
			s.exec(t, "UPDATE discord_settings SET bot_name='Anderer Bot' WHERE id=1")
		}
		*changeCount = 0
		err := enable(context.Background())
		s.check(t, "Speichern scheitert, Datenbank anders als der Speicher: "+fmt.Sprint(isChanged),
			"1|1|"+boolText(isChanged), has(outcomeOf(err), "refused by the test")+"|"+isInMemory()+"|"+boolText(*changeCount == 1))
	}
	s.check(t, "… der Stand der Datenbank gilt", "Anderer Bot", service.Current().BotName)
}

// TestDiscordRolesAfterAbort: Die Zuordnung der Rollen wartet beim Speichern auf eine Rolle, da ist der Browser weg. Die
// Rolle bei Discord ist schon angelegt; bliebe die Zuordnung aus, stünde sie dort für immer unbenutzt.
func TestDiscordRolesAfterAbort(t *testing.T) {
	s := *testSuite
	s.section = "Discord-Rollen nach Abbruch"
	pool, box := newSettingsDatabase(t)
	s.db, s.appConfig.DatabaseURL = pool, pool.Config().ConnString()
	fake := discordtest.NewServer()
	defer fake.Close()
	fake.AddGuild(discordtest.Guild{ID: discordGuildID, Name: discordGuildName, OwnerID: "740000000000000001",
		Roles: []discordtest.Role{{ID: discordGuildID, Name: "@everyone", Permissions: 1 << 10},
			{ID: discordBotRoleID, Name: "RespawnBot", Position: 5, Permissions: 402672641}},
		Members: []discordtest.Member{{UserID: discordtest.DefaultApplicationID, Username: "RespawnBot", IsBot: true, RoleIDs: []string{discordBotRoleID}}}})
	service, err := discord.Load(context.Background(), pool, auth.NewStore(pool), box, fake.URL(), nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("discord-service laden: %v", err)
	}
	if err := errors.Join(service.UpdateBot(context.Background(), settingsActor, discord.BotInput{BotToken: discordtest.DefaultBotToken}),
		service.UpdateGuild(context.Background(), settingsActor, discord.GuildInput{GuildID: discordGuildID})); err != nil {
		t.Fatalf("discord einrichten: %v", err)
	}
	changeCount := 0
	service.RoleMappingChanged.Add(func(context.Context, []string) error { changeCount++; return nil })
	roleID := s.lockID(t, "INSERT INTO roles (name) VALUES ('Abbruch') RETURNING id")
	// mapping: „zugeordnete Rolle bei Discord|Rollen dieses Namens bei Discord“
	mapping := func() string {
		createdCount := 0
		for _, role := range fake.GuildRoles(discordGuildID) {
			if role.Name == "Abbruch" {
				createdCount++
			}
		}
		return s.queryText(t, "SELECT coalesce((SELECT discord_role_id FROM discord_role_mappings WHERE role_id=$1), '–')", roleID) + "|" + fmt.Sprint(createdCount)
	}
	// abortWhileSaving: save wartet auf die Rolle, dann endet die Anfrage, dann wird die Rolle frei
	abortWhileSaving := func(save func(ctx context.Context) error) string {
		ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
		defer cancel()
		holder := s.holdRow(t, ctx, heldRow{"SELECT 1 FROM roles WHERE id = $1 FOR UPDATE", []any{roleID}})
		observer := s.connectForLocks(t, ctx)
		defer observer.Close(context.Background())
		request, abort := context.WithCancel(ctx)
		defer abort()
		done := startSide(ctx, lockSide{"Zuordnung speichern", func(context.Context) string { return outcomeOf(save(request)) }})
		waiterPID := waitBlockedBy(t, ctx, observer, holder.pid, done)
		abort()
		holder.release()
		return fmt.Sprint(waiterPID != 0) + "|" + <-done
	}

	created := abortWhileSaving(func(ctx context.Context) error {
		_, err := service.CreateDiscordRole(ctx, settingsActor, roleID)
		return err
	})
	createdRoleID := s.queryText(t, "SELECT coalesce(max(discord_role_id), 'keine') FROM discord_role_mappings")
	s.check(t, "Rolle bei Discord angelegt, Anfrage endet beim Speichern: trotzdem zugeordnet", "true|ok|true|"+createdRoleID+"|1|1",
		created+"|"+fmt.Sprint(createdRoleID != "keine")+"|"+mapping()+"|"+fmt.Sprint(changeCount))

	actor := auth.NewCurrentUser(auth.User{ID: 1, Roles: []auth.Role{{IsSuperuser: true}}}, nil, "")
	saved := abortWhileSaving(func(ctx context.Context) error {
		return service.UpdateRoleMappings(ctx, actor, discord.RoleMappingInput{DiscordRoleIDs: map[int64]string{roleID: discordBotRoleID}})
	})
	s.check(t, "Zuordnungen speichern, Anfrage endet dabei: gespeichert, Abgleich erfährt es", "true|ok|"+discordBotRoleID+"|1|2",
		saved+"|"+mapping()+"|"+fmt.Sprint(changeCount))
}

// TestOtherSettingsAfterAbort: Push, Keycloak, E-Mail und PayPal speichern, obwohl die Anfrage schon beendet ist. Hinge das
// Speichern an ihr, könnte der COMMIT gelungen sein, während der Speicher den alten Stand behält.
func TestOtherSettingsAfterAbort(t *testing.T) {
	s := *testSuite
	s.section = "Einstellungen nach Abbruch"
	pool, box := newSettingsDatabase(t)
	s.db = pool
	log := slog.New(slog.DiscardHandler)
	ended, end := context.WithCancel(context.Background())
	end()
	mustLoad := func(name string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s laden: %v", name, err)
		}
	}

	// ---------- Push ----------
	loadPush := func() *webpush.Service {
		service, err := webpush.Load(context.Background(), pool, box, webpush.Options{}, log)
		mustLoad("push", err)
		return service
	}
	push := loadPush()
	err := push.Update(ended, settingsActor, webpush.SettingsInput{IsEnabled: true, Contact: "mailto:push@example.org"})
	firstKey := push.PublicKey()
	s.check(t, "Push einschalten: gespeichert, Schlüssel im Speicher wie in der Datenbank", "ok|1|1",
		outcomeOf(err)+"|"+boolText(push.IsEnabled())+"|"+boolText(push.Current() == loadPush().Current()))
	err = push.RegenerateKeys(ended, settingsActor)
	s.check(t, "Neue Schlüssel: gespeichert, im Speicher wie in der Datenbank", "ok|1|1",
		outcomeOf(err)+"|"+boolText(push.PublicKey() != firstKey)+"|"+boolText(push.Current() == loadPush().Current()))
	err = push.Update(ended, settingsActor, webpush.SettingsInput{Contact: "mailto:push@example.org"})
	s.check(t, "Push ausschalten", "ok|0|1", outcomeOf(err)+"|"+boolText(push.IsEnabled())+"|"+boolText(push.Current() == loadPush().Current()))

	// ---------- Keycloak ----------
	loadKeycloak := func() *keycloak.Service {
		service, err := keycloak.Load(context.Background(), pool, auth.NewStore(pool), box, log)
		mustLoad("keycloak", err)
		return service
	}
	keycloakService := loadKeycloak()
	changeCount := 0
	keycloakService.SettingsChanged.Add(func(context.Context, struct{}) error { changeCount++; return nil })
	keycloakInput := keycloak.SettingsInput{IsEnabled: true, IssuerURL: "https://sso.example.org/realms/lan", ClientID: "respawn", ClientSecret: "geheim", GroupParentName: "Respawn"}
	for _, isEnabled := range []bool{true, false} {
		keycloakInput.IsEnabled = isEnabled
		err = keycloakService.Update(ended, settingsActor, keycloakInput)
		s.check(t, "Keycloak eingeschaltet: "+fmt.Sprint(isEnabled), "ok|"+boolText(isEnabled)+"|1",
			outcomeOf(err)+"|"+boolText(keycloakService.IsEnabled())+"|"+boolText(keycloakService.Current() == loadKeycloak().Current()))
	}
	s.check(t, "… der Abgleich erfährt es beide Male", "1", boolText(changeCount == 2))

	// ---------- E-Mail ----------
	loadMail := func() *mail.Service {
		service, err := mail.Load(context.Background(), pool, box, mail.Site{}, log)
		mustLoad("mail", err)
		return service
	}
	mailService := loadMail()
	mailInput := mail.SettingsInput{IsEnabled: true, Host: "mail.example.org", Port: "587", Encryption: mail.EncryptionStartTLS,
		Username: "lan", Password: "geheim", FromAddress: "lan@example.org"}
	for _, isEnabled := range []bool{true, false} {
		mailInput.IsEnabled = isEnabled
		_, _, err = mailService.Update(ended, mailInput)
		s.check(t, "E-Mail eingeschaltet: "+fmt.Sprint(isEnabled), "ok|"+boolText(isEnabled)+"|1",
			outcomeOf(err)+"|"+boolText(mailService.IsEnabled())+"|"+boolText(mailService.Current() == loadMail().Current()))
	}
	mailService.SetSwitchedOnListener(func(ctx context.Context, _ time.Time) error { return ctx.Err() })
	mailInput.IsEnabled = true
	_, _, err = mailService.Update(ended, mailInput)
	s.check(t, "Grundlinie der Benachrichtigungen endet mit der Anfrage: nichts gespeichert", "1|0|1",
		boolText(errors.Is(err, context.Canceled))+"|"+boolText(mailService.IsEnabled())+"|"+boolText(mailService.Current() == loadMail().Current()))

	// ---------- PayPal ----------
	loadPayPal := func() *paypal.Service {
		service, err := paypal.Load(context.Background(), pool, box, "", log)
		mustLoad("paypal", err)
		return service
	}
	payPal := loadPayPal()
	for _, isEnabled := range []bool{true, false} {
		err = payPal.Update(ended, paypal.SettingsInput{IsEnabled: isEnabled, Mode: paypal.ModeSandbox, ClientID: "client", ClientSecret: "geheim"})
		s.check(t, "PayPal eingeschaltet: "+fmt.Sprint(isEnabled), "ok|"+boolText(isEnabled)+"|1",
			outcomeOf(err)+"|"+boolText(payPal.IsReady())+"|"+boolText(payPal.Current() == loadPayPal().Current()))
	}
}
