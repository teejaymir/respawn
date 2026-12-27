package discord

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"testing"

	"respawn/internal/auth"
	"respawn/internal/secrets"
	"respawn/web"
)

// fieldNames returns the sorted keys of a field error map.
func fieldNames(fieldErrors map[string]string) []string {
	names := make([]string, 0, len(fieldErrors))
	for name := range fieldErrors {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// TestIsSnowflake checks the format of Discord IDs.
func TestIsSnowflake(t *testing.T) {
	cases := map[string]bool{
		"80351110224678912":     true,  // 17 digits
		"12345678901234567890":  true,  // 20 digits
		"1234567890123456":      false, // 16 digits
		"123456789012345678901": false, // 21 digits
		"8035111022467891a":     false,
		"":                      false,
		" 80351110224678912":    false,
		"-8035111022467891":     false,
	}
	for value, want := range cases {
		if got := IsSnowflake(value); got != want {
			t.Errorf("IsSnowflake(%q) = %v, want %v", value, got, want)
		}
	}
}

// TestBotInput checks normalizing and validating the bot token.
func TestBotInput(t *testing.T) {
	input := BotInput{BotToken: "  abc.def.ghi \n"}
	input.Normalize()
	if input.BotToken != "abc.def.ghi" {
		t.Errorf("normalized token = %q", input.BotToken)
	}
	cases := []struct {
		token      string
		wantFields []string
	}{
		{"abc.def.ghi", []string{}},
		{"", []string{"bot_token"}},
		{"abc def", []string{"bot_token"}},
		{strings.Repeat("a", maxBotTokenLength), []string{}},
		{strings.Repeat("a", maxBotTokenLength+1), []string{"bot_token"}},
	}
	for _, testCase := range cases {
		if got := fieldNames(BotInput{BotToken: testCase.token}.Validate()); !slices.Equal(got, testCase.wantFields) {
			t.Errorf("token %q: fields %v, want %v", testCase.token, got, testCase.wantFields)
		}
	}
}

// TestGuildInput checks the server selection.
func TestGuildInput(t *testing.T) {
	input := GuildInput{GuildID: " 80351110224678912 "}
	input.Normalize()
	if input.GuildID != "80351110224678912" {
		t.Errorf("normalized guild = %q", input.GuildID)
	}
	for guildID, wantFields := range map[string][]string{
		"80351110224678912": {},
		"":                  {"guild_id"},
		"guild":             {"guild_id"},
	} {
		if got := fieldNames(GuildInput{GuildID: guildID}.Validate()); !slices.Equal(got, wantFields) {
			t.Errorf("guild %q: fields %v, want %v", guildID, got, wantFields)
		}
	}
}

// TestLoginInput checks the client secret (Respawn's address is checked by internal/site).
func TestLoginInput(t *testing.T) {
	input := LoginInput{ClientSecret: " secret "}
	input.Normalize()
	if input.ClientSecret != "secret" {
		t.Errorf("normalized input = %+v", input)
	}

	cases := []struct {
		name            string
		input           LoginInput
		hasStoredSecret bool
		wantFields      []string
	}{
		{"valid", LoginInput{ClientSecret: "secret"}, false, []string{}},
		{"stored secret kept", LoginInput{}, true, []string{}},
		{"secret missing", LoginInput{}, false, []string{"client_secret"}},
		{"secret with space", LoginInput{ClientSecret: "a b"}, true, []string{"client_secret"}},
		{"secret too long", LoginInput{ClientSecret: strings.Repeat("s", maxClientSecretLength+1)}, true, []string{"client_secret"}},
	}
	for _, testCase := range cases {
		if got := fieldNames(testCase.input.Validate(testCase.hasStoredSecret)); !slices.Equal(got, testCase.wantFields) {
			t.Errorf("%s: fields %v, want %v", testCase.name, got, testCase.wantFields)
		}
	}
}

// TestOptions checks the announcement channel.
func TestOptions(t *testing.T) {
	input := Options{AnnouncementChannelID: " 80351110224678912 "}
	input.Normalize()
	if input.AnnouncementChannelID != "80351110224678912" {
		t.Errorf("normalized channel = %q", input.AnnouncementChannelID)
	}
	for channelID, wantFields := range map[string][]string{
		"":                  {},
		"80351110224678912": {},
		"general":           {"announcement_channel_id"},
	} {
		if got := fieldNames(Options{AnnouncementChannelID: channelID}.Validate()); !slices.Equal(got, wantFields) {
			t.Errorf("channel %q: fields %v, want %v", channelID, got, wantFields)
		}
	}
}

// TestNewsOptions checks trimming, validation and the Settings round trip of the news
// channel, its mentioned role and the news switch.
func TestNewsOptions(t *testing.T) {
	input := Options{NewsChannelID: " 80351110224678912 ", NewsMentionRoleID: "\t80351110224678913 "}
	input.Normalize()
	if input.NewsChannelID != "80351110224678912" || input.NewsMentionRoleID != "80351110224678913" {
		t.Errorf("normalized news fields = %q, %q", input.NewsChannelID, input.NewsMentionRoleID)
	}
	if got := fieldNames(input.Validate()); len(got) != 0 {
		t.Errorf("valid news fields: %v", got)
	}
	invalid := Options{NewsChannelID: "news", NewsMentionRoleID: "@everyone"}
	if got, want := fieldNames(invalid.Validate()), []string{"news_channel_id", "news_mention_role_id"}; !slices.Equal(got, want) {
		t.Errorf("invalid news fields = %v, want %v", got, want)
	}
	settings := Settings{NewsChannelID: "1", NewsMentionRoleID: "2", NotifiesNewsPublished: true}
	if got := settings.Options(); got.NewsChannelID != "1" || got.NewsMentionRoleID != "2" || !got.NotifiesNewsPublished {
		t.Errorf("Settings.Options lost the news fields: %+v", got)
	}
}

// TestRedirectURL checks the address for the developer portal.
func TestRedirectURL(t *testing.T) {
	if got := (Settings{}).RedirectURL(); got != "" {
		t.Errorf("without address: %q", got)
	}
	if got := (Settings{PublicURL: "https://lan.example.org"}).RedirectURL(); got != "https://lan.example.org/account/discord/callback" {
		t.Errorf("redirect URL = %q", got)
	}
}

// TestInviteURL checks the invite link: real Discord, bot scope, exactly the required permissions.
func TestInviteURL(t *testing.T) {
	if got := (Settings{}).InviteURL(); got != "" {
		t.Errorf("without application: %q", got)
	}

	inviteURL := Settings{ApplicationID: "100000000000000001"}.InviteURL()
	parsed, err := url.Parse(inviteURL)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Scheme+"://"+parsed.Host+parsed.Path != "https://discord.com/oauth2/authorize" {
		t.Errorf("invite URL points to %q", inviteURL)
	}
	query := parsed.Query()
	if query.Get("client_id") != "100000000000000001" || query.Get("scope") != "bot" ||
		query.Get("permissions") != "402672641" || query.Has("guild_id") {
		t.Errorf("invite query = %v", query)
	}

	withGuild, _ := url.Parse(Settings{ApplicationID: "100000000000000001", GuildID: "200000000000000002"}.InviteURL())
	if withGuild.Query().Get("guild_id") != "200000000000000002" {
		t.Errorf("invite URL with guild = %q", withGuild)
	}
}

// TestRequiredPermissions pins the bit value, so a changed constant shows up here.
func TestRequiredPermissions(t *testing.T) {
	// 1 + 1024 + 2048 + 16384 + 134217728 + 268435456
	if RequiredPermissions != 402672641 {
		t.Errorf("RequiredPermissions = %d", RequiredPermissions)
	}
}

// TestSettingsCompleteness checks IsComplete and IsUsable.
func TestSettingsCompleteness(t *testing.T) {
	complete := Settings{BotToken: "token", ApplicationID: "100000000000000001", GuildID: "200000000000000002",
		PublicURL: "https://lan.example.org", ClientSecret: "secret"}
	if !complete.IsComplete() || complete.IsUsable() {
		t.Errorf("complete but disabled: complete=%v usable=%v", complete.IsComplete(), complete.IsUsable())
	}
	complete.IsEnabled = true
	if !complete.IsUsable() {
		t.Error("complete and enabled is not usable")
	}
	withoutSecret := complete
	withoutSecret.ClientSecret = ""
	if withoutSecret.IsComplete() || withoutSecret.IsUsable() {
		t.Error("settings without client secret count as complete")
	}
}

// ---------- Service without database ----------

// testActor is the account the setup steps run for.
var testActor = auth.NewCurrentUser(auth.User{ID: 1}, nil, "")

// newTestService creates a service without store: only paths that stop before saving may run.
func newTestService(t *testing.T, baseURL string, box *secrets.Box) *Service {
	t.Helper()
	return newService(nil, box, baseURL, slog.New(slog.DiscardHandler))
}

// newTestBox returns a secret box with a fixed test key.
func newTestBox(t *testing.T) *secrets.Box {
	t.Helper()
	box, err := secrets.New([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	return box
}

// validationFields returns the field names of a web.FieldErrors, or fails.
func validationFields(t *testing.T, err error) []string {
	t.Helper()
	var fieldErrors web.FieldErrors
	if !errors.As(err, &fieldErrors) {
		t.Fatalf("error = %v, want web.FieldErrors", err)
	}
	return fieldNames(fieldErrors)
}

// TestNilService checks that a nil service is safe to ask.
func TestNilService(t *testing.T) {
	var service *Service
	if service.IsEnabled() || service.Current().HasBotToken() {
		t.Error("nil service reports a connection")
	}
}

// TestServiceRejectsInvalidInput checks that every step validates before contacting Discord or saving.
func TestServiceRejectsInvalidInput(t *testing.T) {
	// No Discord behind this address: a request would fail with ErrUnavailable instead
	service := newTestService(t, "http://127.0.0.1:1", newTestBox(t))
	hasFired := false
	service.SettingsChanged.Add(func(context.Context, struct{}) error {
		hasFired = true
		return nil
	})
	ctx := context.Background()

	err := service.UpdateBot(ctx, testActor, BotInput{BotToken: "with space"})
	if got := validationFields(t, err); !slices.Equal(got, []string{"bot_token"}) {
		t.Errorf("UpdateBot fields = %v", got)
	}
	if got := validationFields(t, service.UpdateGuild(ctx, testActor, GuildInput{GuildID: "nope"})); !slices.Equal(got, []string{"guild_id"}) {
		t.Errorf("UpdateGuild fields = %v", got)
	}
	if got := validationFields(t, service.UpdateLogin(ctx, testActor, LoginInput{})); !slices.Equal(got, []string{"client_secret"}) {
		t.Errorf("UpdateLogin fields = %v", got)
	}
	// A client secret needs the application ID from step 1
	if got := validationFields(t, service.UpdateLogin(ctx, testActor, LoginInput{ClientSecret: "secret"})); !slices.Equal(got, []string{"client_secret"}) {
		t.Errorf("UpdateLogin without bot fields = %v", got)
	}
	if got := validationFields(t, service.UpdateOptions(ctx, testActor, Options{AnnouncementChannelID: "general"})); !slices.Equal(got, []string{"announcement_channel_id"}) {
		t.Errorf("UpdateOptions fields = %v", got)
	}
	// A channel needs a chosen server
	if got := validationFields(t, service.UpdateOptions(ctx, testActor, Options{AnnouncementChannelID: "300000000000000003"})); !slices.Equal(got, []string{"announcement_channel_id"}) {
		t.Errorf("UpdateOptions without guild fields = %v", got)
	}
	if got := validationFields(t, service.SetEnabled(ctx, testActor, true)); !slices.Equal(got, []string{"is_enabled"}) {
		t.Errorf("SetEnabled fields = %v", got)
	}
	// Without a bot token there is no client for the server list
	if err := service.UpdateGuild(ctx, testActor, GuildInput{GuildID: "200000000000000002"}); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("UpdateGuild without token = %v, want ErrNotConfigured", err)
	}
	if hasFired {
		t.Error("hook fired although nothing was saved")
	}
}

// TestCurrentPublicURL checks that Current takes Respawn's address from the site settings
// every time, never from what is stored with the Discord settings.
func TestCurrentPublicURL(t *testing.T) {
	service := newTestService(t, "http://127.0.0.1:1", newTestBox(t))
	service.settings.PublicURL = "https://stale.example.org"
	if got := service.Current().PublicURL; got != "" {
		t.Errorf("without a source PublicURL = %q, want empty", got)
	}
	siteAddress := "https://lan.example.org"
	service.publicURL = func() string { return siteAddress }
	if got := service.Current().RedirectURL(); got != "https://lan.example.org/account/discord/callback" {
		t.Errorf("RedirectURL = %q", got)
	}
	siteAddress = "http://192.168.1.10:8080/respawn"
	if got := service.Current().RedirectURL(); got != "http://192.168.1.10:8080/respawn/account/discord/callback" {
		t.Errorf("RedirectURL after change = %q", got)
	}
}

// TestPublicURLChanged checks that a changed site address wakes the gateway runner and fires
// SettingsChanged, like a save under Admin → Discord.
func TestPublicURLChanged(t *testing.T) {
	service := newTestService(t, "http://127.0.0.1:1", newTestBox(t))
	hasFired := false
	service.SettingsChanged.Add(func(context.Context, struct{}) error {
		hasFired = true
		return nil
	})
	changed := service.settingsChangedSignal()
	service.PublicURLChanged(context.Background())
	select {
	case <-changed:
	default:
		t.Error("gateway signal not sent")
	}
	if !hasFired {
		t.Error("hook not fired")
	}
	var nilService *Service
	nilService.PublicURLChanged(context.Background()) // must not panic
}

// TestServiceWithoutSecretKey checks that secrets are refused without APP_SECRET_KEY before Discord is asked.
func TestServiceWithoutSecretKey(t *testing.T) {
	service := newTestService(t, "http://127.0.0.1:1", nil)
	if err := service.UpdateBot(context.Background(), testActor, BotInput{BotToken: "token"}); !errors.Is(err, secrets.ErrNoKey) {
		t.Errorf("UpdateBot = %v, want secrets.ErrNoKey", err)
	}
	if err := service.UpdateLogin(context.Background(), testActor, LoginInput{ClientSecret: "secret"}); !errors.Is(err, secrets.ErrNoKey) {
		t.Errorf("UpdateLogin = %v, want secrets.ErrNoKey", err)
	}
}

// TestServiceUnreachable checks that an unreachable Discord is ErrUnavailable, not a field error.
func TestServiceUnreachable(t *testing.T) {
	service := newTestService(t, "http://127.0.0.1:1", newTestBox(t))
	if err := service.UpdateBot(context.Background(), testActor, BotInput{BotToken: "token"}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("UpdateBot = %v, want ErrUnavailable", err)
	}
}
