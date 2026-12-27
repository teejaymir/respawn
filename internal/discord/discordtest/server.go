// Package discordtest is a fake Discord for tests: the parts of the REST API (v10) that
// internal/discord uses, with Discord's JSON shapes (snowflakes and permission bitfields
// as strings), bot token checks, Discord's error codes, rate limits on request and a log
// of all requests. It is a normal package, not a _test.go file, so the integration tests
// under test/e2e can use it too (like keycloaktest).
//
// The state is set up through the test API (AddGuild, SetApplication, AuthorizeUser,
// BanUser …); every method is safe for concurrent use. Linking is covered: authorization
// codes, access tokens, /users/@me for members and adding members to a guild; so are member
// roles and nicknames, and so are messages: direct message channels and posts in server or
// direct message channels, recorded for the test (SentMessages). gateway.go adds the gateway
// (GET /gateway/bot and the websocket /gateway); changes of members are sent there as events.
package discordtest

import (
	"bytes"
	"cmp"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Defaults of a new fake: application and bot share the ID, as on Discord.
const (
	DefaultApplicationID = "100000000000000001"
	DefaultBotToken      = "test-bot-token"
	DefaultClientSecret  = "test-client-secret"
)

// apiPrefix is the path prefix of the REST API version the client uses.
const apiPrefix = "/api/v10"

// cdnPrefix is the path prefix of the fake CDN for server icons and banners.
const cdnPrefix = "/cdn"

// editableApplicationFlags are the limited intent flags PATCH /applications/@me accepts
// (presence 1<<13, guild members 1<<15, message content 1<<19).
const editableApplicationFlags uint64 = 1<<13 | 1<<15 | 1<<19

// ---------- State ----------

// Application is the bot's application in the developer portal.
type Application struct {
	ID    string
	Name  string
	Flags uint64
	// RedirectURIs: nil = the field is missing in GET /applications/@me (Discord does not
	// always send it); an empty slice = sent, but nothing entered.
	RedirectURIs []string
	ClientSecret string
}

// Bot is the bot user and the token that authenticates it.
type Bot struct {
	ID       string
	Username string
	Token    string
}

// Role is a role of a guild. Permissions is Discord's bitfield; IsMentionable is Discord's
// "mentionable" (everybody may mention the role).
type Role struct {
	ID            string
	Name          string
	Position      int
	Permissions   uint64
	IsManaged     bool
	IsMentionable bool
}

// Member is a member of a guild. Nick "" = no server nickname.
type Member struct {
	UserID   string
	Username string
	IsBot    bool
	RoleIDs  []string
	Nick     string
}

// Overwrite is a permission overwrite of a channel; Type 0 = role, 1 = member.
type Overwrite struct {
	ID    string
	Type  int
	Allow uint64
	Deny  uint64
}

// Channel is a channel of a guild; Type 0 = text, 2 = voice, 4 = category, 5 = announcement.
type Channel struct {
	ID         string
	Name       string
	Type       int
	Position   int
	Overwrites []Overwrite
}

// Guild is a server the bot is on. The role with the guild's ID is @everyone.
type Guild struct {
	ID       string
	Name     string
	OwnerID  string
	Roles    []Role
	Members  []Member
	Channels []Channel
	// The public face of the server (the Discord server card): the hashes of icon and banner
	// ("" = none; the images are served by the fake CDN, see CDNURL), the server's own invite
	// code ("" = no vanity URL) and the counts Discord reports with with_counts=true
	// (MemberCount 0 = the number of Members, OnlineCount 0 = none online).
	IconHash      string
	BannerHash    string
	VanityURLCode string
	MemberCount   int
	OnlineCount   int
}

// Invite is an invite to a channel of a guild, created through the API or by AddInvite.
type Invite struct {
	Code      string
	GuildID   string // "" = Discord's answers leave out the server (the field is optional there)
	ChannelID string
}

// Request is one request the fake received (without headers – they carry the token).
type Request struct {
	Method string
	Path   string
	Query  string // the raw query without "?"
	Body   string
}

// Server is the fake Discord.
type Server struct {
	httpServer *httptest.Server

	mutex       sync.Mutex
	application Application
	bot         Bot
	guilds      []Guild // in the order they were added
	requests    []Request
	// failMemberChange, when set, decides which changes of a member fail (see FailMemberChanges).
	failMemberChange func(userID, roleID string) int
	// rateLimitRetryAfter, when set, makes the next request answer 429 with this wait.
	rateLimitRetryAfter *time.Duration
	// OAuth2 for members: authorization codes (single use) and access tokens, each bound to
	// the user who "authorized"; bans per guild (guild ID → user IDs)
	authorizationCodes map[string]OAuthUser
	accessTokens       map[string]OAuthUser
	issuedTokenCount   int
	bans               map[string][]string
	// createdRoleCount numbers the IDs of roles created through the API
	createdRoleCount int
	// invites by code and the number of invites created through the API (numbers their codes)
	invites            map[string]Invite
	createdInviteCount int
	// requestHolds are the requests tests hold up at the moment (see HoldRequests)
	requestHolds []*requestHold

	// Messages: direct message channels (user ID → channel ID and back), users who block
	// direct messages, the messages sent and failures ordered for the next messages.
	directMessageChannelIDs   map[string]string
	directMessageRecipientIDs map[string]string
	openedChannelCount        int
	directMessageBlockers     map[string]bool
	sentMessages              []SentMessage
	failingMessageCount       int
	failingMessageStatus      int

	// The fake gateway (gateway.go). gatewayMutex guards these fields; when both mutexes are
	// needed, mutex is taken first.
	gatewayMutex            sync.Mutex
	gatewayConnections      map[*gatewayConnection]bool
	gatewaySessions         map[string]*gatewaySession
	heartbeatInterval       time.Duration
	areHeartbeatAcksStopped bool
	// resumeGatewayURL replaces the resume_gateway_url READY announces ("" = the fake's own).
	resumeGatewayURL   string
	identifyCount      int
	resumeCount        int
	heartbeatCount     int
	sessionCount       int
	lastPresenceStatus string
}

// OAuthUser is a Discord user who authorizes the application ("Mit Discord verknüpfen").
// GlobalName is the display name; "" is sent as null, like Discord does.
type OAuthUser struct {
	ID         string
	Username   string
	GlobalName string
}

// NewServer starts the fake with the default application and bot and no guilds.
func NewServer() *Server {
	server := &Server{
		application: Application{ID: DefaultApplicationID, Name: "Respawn-Test", ClientSecret: DefaultClientSecret,
			RedirectURIs: []string{}},
		bot:                Bot{ID: DefaultApplicationID, Username: "RespawnBot", Token: DefaultBotToken},
		authorizationCodes: map[string]OAuthUser{},
		accessTokens:       map[string]OAuthUser{},
		bans:               map[string][]string{},
		invites:            map[string]Invite{},

		directMessageChannelIDs:   map[string]string{},
		directMessageRecipientIDs: map[string]string{},
		directMessageBlockers:     map[string]bool{},
		gatewayConnections:        map[*gatewayConnection]bool{},
		gatewaySessions:           map[string]*gatewaySession{},
		heartbeatInterval:         defaultHeartbeatInterval,
	}

	mux := http.NewServeMux()
	// Bot and application
	// /users/@me answers for the bot or – with a member's access token – for the member
	mux.HandleFunc("GET "+apiPrefix+"/users/@me", server.serveCurrentUser)
	mux.HandleFunc("GET "+apiPrefix+"/applications/@me", server.requireBot(server.serveCurrentApplication))
	mux.HandleFunc("PATCH "+apiPrefix+"/applications/@me", server.requireBot(server.serveEditApplication))
	// Guilds
	mux.HandleFunc("GET "+apiPrefix+"/users/@me/guilds", server.requireBot(server.serveBotGuilds))
	mux.HandleFunc("GET "+apiPrefix+"/guilds/{guild}", server.requireBot(server.serveGuild))
	mux.HandleFunc("GET "+apiPrefix+"/guilds/{guild}/roles", server.requireBot(server.serveGuildRoles))
	mux.HandleFunc("POST "+apiPrefix+"/guilds/{guild}/roles", server.requireBot(server.serveCreateGuildRole))
	mux.HandleFunc("GET "+apiPrefix+"/guilds/{guild}/members", server.requireBot(server.serveGuildMembers))
	mux.HandleFunc("GET "+apiPrefix+"/guilds/{guild}/members/{user}", server.requireBot(server.serveGuildMember))
	mux.HandleFunc("PUT "+apiPrefix+"/guilds/{guild}/members/{user}", server.requireBot(server.serveAddGuildMember))
	mux.HandleFunc("PATCH "+apiPrefix+"/guilds/{guild}/members/{user}", server.requireBot(server.serveEditGuildMember))
	mux.HandleFunc("PUT "+apiPrefix+"/guilds/{guild}/members/{user}/roles/{role}", server.requireBot(server.serveAddMemberRole))
	mux.HandleFunc("DELETE "+apiPrefix+"/guilds/{guild}/members/{user}/roles/{role}", server.requireBot(server.serveRemoveMemberRole))
	mux.HandleFunc("GET "+apiPrefix+"/guilds/{guild}/channels", server.requireBot(server.serveGuildChannels))
	// Invites
	mux.HandleFunc("POST "+apiPrefix+"/channels/{channel}/invites", server.requireBot(server.serveCreateInvite))
	mux.HandleFunc("GET "+apiPrefix+"/invites/{code}", server.requireBot(server.serveInvite))
	// The CDN: icons and banners, no authorization (like the real one)
	mux.HandleFunc("GET "+cdnPrefix+"/icons/{guild}/{file}", server.serveGuildImage("icons"))
	mux.HandleFunc("GET "+cdnPrefix+"/banners/{guild}/{file}", server.serveGuildImage("banners"))
	// Messages
	mux.HandleFunc("POST "+apiPrefix+"/users/@me/channels", server.requireBot(server.serveCreateDirectMessageChannel))
	mux.HandleFunc("POST "+apiPrefix+"/channels/{channel}/messages", server.requireBot(server.serveCreateMessage))
	// OAuth2
	mux.HandleFunc("POST "+apiPrefix+"/oauth2/token", server.serveToken)
	// Gateway address (the websocket itself is outside the recorded API, see below)
	mux.HandleFunc("GET "+apiPrefix+"/gateway/bot", server.requireBot(server.serveGatewayBot))

	// The websocket endpoint bypasses recording and rate limits: it is no REST request, and
	// its messages carry the token
	root := http.NewServeMux()
	root.HandleFunc("GET "+gatewayPath, server.serveGateway)
	root.Handle("/", server.recordAndRateLimit(mux))
	server.httpServer = httptest.NewServer(root)
	return server
}

// ---------- Holding requests ----------

// requestHold holds matching requests until released: reached is closed when the first one arrives.
type requestHold struct {
	method, path string // path without the API prefix
	reached      chan struct{}
	isReached    bool
	released     chan struct{}
}

// HoldRequests holds every request with this method and path (below the API prefix, e.g.
// "/guilds/1/members") until release is called; reached is closed once the first one waits. Lets tests
// act while Respawn is waiting for Discord.
func (server *Server) HoldRequests(method, path string) (reached <-chan struct{}, release func()) {
	hold := &requestHold{method: method, path: apiPrefix + path, reached: make(chan struct{}), released: make(chan struct{})}
	server.mutex.Lock()
	server.requestHolds = append(server.requestHolds, hold)
	server.mutex.Unlock()
	var releaseOnce sync.Once
	return hold.reached, func() {
		releaseOnce.Do(func() {
			server.mutex.Lock()
			server.requestHolds = slices.DeleteFunc(server.requestHolds, func(other *requestHold) bool { return other == hold })
			server.mutex.Unlock()
			close(hold.released)
		})
	}
}

// waitWhileHeld waits while requests like this one are held (or until the request ends).
func (server *Server) waitWhileHeld(r *http.Request) {
	server.mutex.Lock()
	index := slices.IndexFunc(server.requestHolds, func(hold *requestHold) bool {
		return hold.method == r.Method && hold.path == r.URL.Path
	})
	if index < 0 {
		server.mutex.Unlock()
		return
	}
	hold := server.requestHolds[index]
	if !hold.isReached {
		hold.isReached = true
		close(hold.reached)
	}
	server.mutex.Unlock()
	select {
	case <-hold.released:
	case <-r.Context().Done():
	}
}

// ---------- Test API ----------

// URL is the base address to configure (config.DiscordBaseURL), without /api/v10.
func (server *Server) URL() string {
	return server.httpServer.URL
}

// CDNURL is the base address of the fake CDN to configure (config.DiscordCDNBaseURL): icons and
// banners of guilds are served below it.
func (server *Server) CDNURL() string {
	return server.httpServer.URL + cdnPrefix
}

// Close shuts the fake down, gateway connections included.
func (server *Server) Close() {
	server.closeGatewayConnections()
	server.httpServer.Close()
}

// SetApplication replaces the application (ID, flags, redirects, client secret).
func (server *Server) SetApplication(application Application) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.application = application
}

// Application returns the application as it is now (e.g. after a flags change).
func (server *Server) Application() Application {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	application := server.application
	application.RedirectURIs = slices.Clone(application.RedirectURIs)
	return application
}

// SetBot replaces the bot user and its token.
func (server *Server) SetBot(bot Bot) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.bot = bot
}

// AddGuild puts the bot on a guild; a guild with the same ID is replaced.
func (server *Server) AddGuild(guild Guild) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	guild.Roles = slices.Clone(guild.Roles)
	guild.Members = slices.Clone(guild.Members)
	guild.Channels = slices.Clone(guild.Channels)
	if index := server.guildIndexLocked(guild.ID); index >= 0 {
		server.guilds[index] = guild
		return
	}
	server.guilds = append(server.guilds, guild)
}

// UpdateGuild changes a guild in place (name, images, counts, vanity code …) while keeping the rest
// of it; an unknown guild: nothing happens.
func (server *Server) UpdateGuild(guildID string, change func(guild *Guild)) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	if index := server.guildIndexLocked(guildID); index >= 0 {
		change(&server.guilds[index])
	}
}

// Invites returns the invites of a guild, ordered by code.
func (server *Server) Invites(guildID string) []Invite {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	var invites []Invite
	for _, invite := range server.invites {
		if invite.GuildID == guildID {
			invites = append(invites, invite)
		}
	}
	slices.SortFunc(invites, func(first, second Invite) int { return strings.Compare(first.Code, second.Code) })
	return invites
}

// AddInvite adds an invite that exists on Discord already (or replaces the one with the same code).
func (server *Server) AddInvite(invite Invite) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.invites[invite.Code] = invite
}

// DeleteInvite revokes an invite – what an admin does in Discord's invite list.
func (server *Server) DeleteInvite(code string) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	delete(server.invites, code)
}

// Requests returns all requests received so far, oldest first.
func (server *Server) Requests() []Request {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	return slices.Clone(server.requests)
}

// FailMemberChanges asks fail about every change of a member's roles or nickname (roleID is empty then). A status other
// than 0 is the answer, 0 lets the change through. So a single member or role can fail while everything
// else works. nil ends it.
func (server *Server) FailMemberChanges(fail func(userID, roleID string) int) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.failMemberChange = fail
}

// answerFailureLocked answers a change that FailMemberChanges lets fail and reports whether it did. The caller holds
// the mutex.
func (server *Server) answerFailureLocked(w http.ResponseWriter, userID, roleID string) bool {
	if server.failMemberChange == nil {
		return false
	}
	status := server.failMemberChange(userID, roleID)
	if status != 0 {
		writeError(w, status, 0, http.StatusText(status))
	}
	return status != 0
}

// RateLimitNextRequest makes the next request (whatever it is) answer 429 with retry_after.
func (server *Server) RateLimitNextRequest(retryAfter time.Duration) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.rateLimitRetryAfter = &retryAfter
}

// AuthorizeUser plays the member confirming "Mit Discord verknüpfen" on Discord: it returns
// a single-use authorization code that the token endpoint exchanges for an access token of
// this user. The fake has no authorize page, so the redirect address is checked against the
// application's RedirectURIs at the token endpoint.
func (server *Server) AuthorizeUser(user OAuthUser) string {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.issuedTokenCount++
	code := "fake-authorization-code-" + strconv.Itoa(server.issuedTokenCount)
	server.authorizationCodes[code] = user
	return code
}

// BanUser bans a user from a guild: adding them answers 403 (Discord code 40007).
func (server *Server) BanUser(guildID, userID string) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.bans[guildID] = append(server.bans[guildID], userID)
}

// GuildMember returns a member of a guild as it is now (e.g. after adding).
func (server *Server) GuildMember(guildID, userID string) (Member, bool) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	index := server.guildIndexLocked(guildID)
	if index < 0 {
		return Member{}, false
	}
	for _, member := range server.guilds[index].Members {
		if member.UserID == userID {
			member.RoleIDs = slices.Clone(member.RoleIDs)
			return member, true
		}
	}
	return Member{}, false
}

// AddMember puts a member on a guild (or replaces the member with the same user ID).
// Unknown guild: nothing happens.
func (server *Server) AddMember(guildID string, member Member) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.putMemberLocked(guildID, member)
}

// RemoveMember takes a member off a guild – what leaving the server or a kick does.
func (server *Server) RemoveMember(guildID, userID string) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	index := server.guildIndexLocked(guildID)
	if index < 0 {
		return
	}
	guild := &server.guilds[index]
	guild.Members = slices.DeleteFunc(guild.Members, func(member Member) bool { return member.UserID == userID })
}

// SetMemberRoles replaces the roles of a member – what an admin clicking in Discord does.
func (server *Server) SetMemberRoles(guildID, userID string, roleIDs []string) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	if member := server.memberLocked(guildID, userID); member != nil {
		member.RoleIDs = slices.Clone(roleIDs)
	}
}

// AddRole adds a role to a guild (or replaces the role with the same ID).
func (server *Server) AddRole(guildID string, role Role) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	index := server.guildIndexLocked(guildID)
	if index < 0 {
		return
	}
	guild := &server.guilds[index]
	if roleIndex := slices.IndexFunc(guild.Roles, func(existing Role) bool { return existing.ID == role.ID }); roleIndex >= 0 {
		guild.Roles[roleIndex] = role
		return
	}
	guild.Roles = append(guild.Roles, role)
}

// AddChannel adds a channel to a guild, or replaces the channel with the same ID.
func (server *Server) AddChannel(guildID string, channel Channel) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	index := server.guildIndexLocked(guildID)
	if index < 0 {
		return
	}
	guild := &server.guilds[index]
	if channelIndex := slices.IndexFunc(guild.Channels, func(existing Channel) bool { return existing.ID == channel.ID }); channelIndex >= 0 {
		guild.Channels[channelIndex] = channel
		return
	}
	guild.Channels = append(guild.Channels, channel)
}

// SetRolePosition moves a role – what dragging it in Discord's role list does (the other
// roles keep their positions; Discord would renumber them, which changes no order here).
func (server *Server) SetRolePosition(guildID, roleID string, position int) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	if role := server.roleLocked(guildID, roleID); role != nil {
		role.Position = position
	}
}

// GuildRoles returns the roles of a guild as they are now (e.g. after creating one).
func (server *Server) GuildRoles(guildID string) []Role {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	index := server.guildIndexLocked(guildID)
	if index < 0 {
		return nil
	}
	return slices.Clone(server.guilds[index].Roles)
}

// guildIndexLocked returns the position of a guild or -1; the caller holds the mutex.
func (server *Server) guildIndexLocked(guildID string) int {
	return slices.IndexFunc(server.guilds, func(guild Guild) bool { return guild.ID == guildID })
}

// memberIndex returns the position of a member in members or -1.
func memberIndex(members []Member, userID string) int {
	return slices.IndexFunc(members, func(member Member) bool { return member.UserID == userID })
}

// memberLocked returns the member in place (nil if guild or member is unknown); the caller
// holds the mutex.
func (server *Server) memberLocked(guildID, userID string) *Member {
	index := server.guildIndexLocked(guildID)
	if index < 0 {
		return nil
	}
	guild := &server.guilds[index]
	if memberIndex := memberIndex(guild.Members, userID); memberIndex >= 0 {
		return &guild.Members[memberIndex]
	}
	return nil
}

// roleLocked returns the role in place (nil if guild or role is unknown); the caller holds
// the mutex.
func (server *Server) roleLocked(guildID, roleID string) *Role {
	index := server.guildIndexLocked(guildID)
	if index < 0 {
		return nil
	}
	guild := &server.guilds[index]
	if roleIndex := slices.IndexFunc(guild.Roles, func(role Role) bool { return role.ID == roleID }); roleIndex >= 0 {
		return &guild.Roles[roleIndex]
	}
	return nil
}

// Discord permission bits the fake checks itself (Administrator includes all).
const (
	permissionAdministrator   uint64 = 1 << 3
	permissionManageNicknames uint64 = 1 << 27
	permissionManageRoles     uint64 = 1 << 28
)

// botHasPermissionLocked reports whether the bot has a permission on a guild: as owner,
// through @everyone or one of its roles, or through Administrator.
func (server *Server) botHasPermissionLocked(guild Guild, permission uint64) bool {
	if guild.OwnerID == server.bot.ID {
		return true
	}
	var permissions uint64
	var botRoleIDs []string
	if index := memberIndex(guild.Members, server.bot.ID); index >= 0 {
		botRoleIDs = guild.Members[index].RoleIDs
	}
	for _, role := range guild.Roles {
		if role.ID == guild.ID || slices.Contains(botRoleIDs, role.ID) {
			permissions |= role.Permissions
		}
	}
	return permissions&(permission|permissionAdministrator) != 0
}

// highestRolePosition is the position of a member's highest role (0 = only @everyone).
func highestRolePosition(guild Guild, roleIDs []string) int {
	highest := 0
	for _, role := range guild.Roles {
		if slices.Contains(roleIDs, role.ID) && role.Position > highest {
			highest = role.Position
		}
	}
	return highest
}

// botTopPositionLocked is the position of the bot's highest role on a guild.
func (server *Server) botTopPositionLocked(guild Guild) int {
	if index := memberIndex(guild.Members, server.bot.ID); index >= 0 {
		return highestRolePosition(guild, guild.Members[index].RoleIDs)
	}
	return 0
}

// compareSnowflakes orders two snowflakes numerically (shorter = smaller, then by digits).
func compareSnowflakes(first, second string) int {
	if len(first) != len(second) {
		return len(first) - len(second)
	}
	return strings.Compare(first, second)
}

// ---------- Middleware and answers ----------

// recordAndRateLimit logs every request and answers it with 429 if one was ordered.
func (server *Server) recordAndRateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		r.Body = io.NopCloser(bytes.NewReader(body))

		server.mutex.Lock()
		server.requests = append(server.requests, Request{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: string(body)})
		retryAfter := server.rateLimitRetryAfter
		server.rateLimitRetryAfter = nil
		server.mutex.Unlock()
		server.waitWhileHeld(r)

		if retryAfter != nil {
			seconds := retryAfter.Seconds()
			w.Header().Set("Retry-After", strconv.Itoa(int(seconds+0.999)))
			writeJSON(w, http.StatusTooManyRequests, map[string]any{
				"message": "you are being rate limited", "retry_after": seconds, "global": false})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireBot answers 401 unless the request carries the bot's token ("Bot <token>").
func (server *Server) requireBot(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		server.mutex.Lock()
		expected := "Bot " + server.bot.Token
		server.mutex.Unlock()
		if r.Header.Get("Authorization") != expected {
			writeError(w, http.StatusUnauthorized, 0, "401: Unauthorized")
			return
		}
		next(w, r)
	}
}

// writeJSON sends a JSON answer.
func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// writeError sends Discord's error shape {"code": …, "message": …}.
func writeError(w http.ResponseWriter, status, code int, message string) {
	writeJSON(w, status, map[string]any{"code": code, "message": message})
}

// formatBits writes a bitfield the way Discord does: as a decimal string.
func formatBits(bits uint64) string {
	return strconv.FormatUint(bits, 10)
}

// ---------- Bot and application ----------

// serveCurrentUser answers GET /users/@me: with "Bearer <access token>" the member the token
// belongs to, with the bot token the bot user, otherwise 401.
func (server *Server) serveCurrentUser(w http.ResponseWriter, r *http.Request) {
	if accessToken, isBearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); isBearer {
		server.mutex.Lock()
		user, isKnown := server.accessTokens[accessToken]
		server.mutex.Unlock()
		if !isKnown {
			writeError(w, http.StatusUnauthorized, 0, "401: Unauthorized")
			return
		}
		var globalName any // null without a display name, like Discord
		if user.GlobalName != "" {
			globalName = user.GlobalName
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": user.ID, "username": user.Username, "global_name": globalName,
			"discriminator": "0"})
		return
	}
	server.requireBot(func(w http.ResponseWriter, _ *http.Request) {
		server.mutex.Lock()
		bot := server.bot
		server.mutex.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"id": bot.ID, "username": bot.Username, "global_name": nil,
			"discriminator": "0", "bot": true})
	})(w, r)
}

// applicationJSONLocked builds the application object; the caller holds the mutex.
func (server *Server) applicationJSONLocked() map[string]any {
	answer := map[string]any{"id": server.application.ID, "name": server.application.Name,
		"flags": server.application.Flags, "bot_public": false,
		"bot": map[string]any{"id": server.bot.ID, "username": server.bot.Username, "bot": true}}
	if server.application.RedirectURIs != nil {
		answer["redirect_uris"] = server.application.RedirectURIs
	}
	return answer
}

// serveCurrentApplication answers GET /applications/@me.
func (server *Server) serveCurrentApplication(w http.ResponseWriter, _ *http.Request) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	writeJSON(w, http.StatusOK, server.applicationJSONLocked())
}

// serveEditApplication handles PATCH /applications/@me. Like Discord it only accepts the
// limited intent flags and replaces them as a whole; any other bit is a 400.
func (server *Server) serveEditApplication(w http.ResponseWriter, r *http.Request) {
	var edit struct {
		Flags *uint64 `json:"flags"`
	}
	if err := json.NewDecoder(r.Body).Decode(&edit); err != nil {
		writeError(w, http.StatusBadRequest, 50109, "invalid JSON body")
		return
	}
	server.mutex.Lock()
	defer server.mutex.Unlock()
	if edit.Flags != nil {
		if *edit.Flags&^editableApplicationFlags != 0 {
			writeError(w, http.StatusBadRequest, 50035, "invalid form body")
			return
		}
		server.application.Flags = server.application.Flags&^editableApplicationFlags | *edit.Flags
	}
	writeJSON(w, http.StatusOK, server.applicationJSONLocked())
}

// ---------- Guilds ----------

// serveBotGuilds answers GET /users/@me/guilds with the guilds the bot is on.
func (server *Server) serveBotGuilds(w http.ResponseWriter, _ *http.Request) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	guilds := make([]map[string]any, 0, len(server.guilds))
	for _, guild := range server.guilds {
		guilds = append(guilds, map[string]any{"id": guild.ID, "name": guild.Name, "icon": nil, "owner": false,
			"permissions": "0", "features": []string{}})
	}
	writeJSON(w, http.StatusOK, guilds)
}

// lookUpGuild returns a copy of the guild named in the path or answers 404 (unknown guild, code 10004).
func (server *Server) lookUpGuild(w http.ResponseWriter, r *http.Request) (Guild, bool) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	index := server.guildIndexLocked(r.PathValue("guild"))
	if index < 0 {
		writeError(w, http.StatusNotFound, 10004, "unknown guild")
		return Guild{}, false
	}
	return server.guilds[index], true
}

// rolesJSON converts roles to Discord's shape (permissions as strings).
func rolesJSON(roles []Role) []map[string]any {
	answer := make([]map[string]any, 0, len(roles))
	for _, role := range roles {
		answer = append(answer, map[string]any{"id": role.ID, "name": role.Name, "position": role.Position,
			"permissions": formatBits(role.Permissions), "managed": role.IsManaged, "color": 0, "hoist": false,
			"mentionable": role.IsMentionable})
	}
	return answer
}

// serveGuild answers GET /guilds/{guild}.
func (server *Server) serveGuild(w http.ResponseWriter, r *http.Request) {
	guild, isFound := server.lookUpGuild(w, r)
	if !isFound {
		return
	}
	answer := map[string]any{"id": guild.ID, "name": guild.Name, "owner_id": guild.OwnerID,
		"roles": rolesJSON(guild.Roles), "icon": nullable(guild.IconHash), "banner": nullable(guild.BannerHash),
		"vanity_url_code": nullable(guild.VanityURLCode)}
	// The counts only come with with_counts=true, like on Discord
	if r.URL.Query().Get("with_counts") == "true" {
		answer["approximate_member_count"] = cmp.Or(guild.MemberCount, len(guild.Members))
		answer["approximate_presence_count"] = guild.OnlineCount
	}
	writeJSON(w, http.StatusOK, answer)
}

// nullable turns "" into JSON null, like Discord does for icon, banner and vanity code.
func nullable(value string) any {
	if value == "" {
		return nil
	}
	return value
}

// serveGuildRoles answers GET /guilds/{guild}/roles.
func (server *Server) serveGuildRoles(w http.ResponseWriter, r *http.Request) {
	guild, isFound := server.lookUpGuild(w, r)
	if !isFound {
		return
	}
	writeJSON(w, http.StatusOK, rolesJSON(guild.Roles))
}

// serveGuildMember answers GET /guilds/{guild}/members/{user}; 404 (unknown member, code 10007) if absent.
func (server *Server) serveGuildMember(w http.ResponseWriter, r *http.Request) {
	guild, isFound := server.lookUpGuild(w, r)
	if !isFound {
		return
	}
	index := slices.IndexFunc(guild.Members, func(member Member) bool { return member.UserID == r.PathValue("user") })
	if index < 0 {
		writeError(w, http.StatusNotFound, 10007, "unknown member")
		return
	}
	writeJSON(w, http.StatusOK, memberJSON(guild.Members[index]))
}

// serveAddGuildMember handles PUT /guilds/{guild}/members/{user} (sent with the bot token):
// the body's access_token must belong to that user (else 403, code 50025). A banned user:
// 403 (code 40007); already a member: 204; otherwise the user becomes a member: 201.
func (server *Server) serveAddGuildMember(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, 50109, "invalid JSON body")
		return
	}
	userID := r.PathValue("user")
	server.mutex.Lock()
	defer server.mutex.Unlock()
	index := server.guildIndexLocked(r.PathValue("guild"))
	if index < 0 {
		writeError(w, http.StatusNotFound, 10004, "unknown guild")
		return
	}
	user, isKnown := server.accessTokens[body.AccessToken]
	if !isKnown || user.ID != userID {
		writeError(w, http.StatusForbidden, 50025, "invalid OAuth2 access token")
		return
	}
	if slices.Contains(server.bans[r.PathValue("guild")], userID) {
		writeError(w, http.StatusForbidden, 40007, "the user is banned from this guild")
		return
	}
	guild := &server.guilds[index]
	if slices.ContainsFunc(guild.Members, func(member Member) bool { return member.UserID == userID }) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	guild.Members = append(guild.Members, Member{UserID: userID, Username: user.Username})
	server.dispatchMemberLocked("GUILD_MEMBER_ADD", guild.ID, Member{UserID: userID, Username: user.Username})
	writeJSON(w, http.StatusCreated, map[string]any{
		"user": map[string]any{"id": userID, "username": user.Username}, "roles": []string{}, "nick": nil,
		"joined_at": "2026-01-01T00:00:00.000000+00:00"})
}

// memberJSON converts a member to Discord's shape (user nested, nick null without one).
func memberJSON(member Member) map[string]any {
	var nick any // null when the member has no nickname, like Discord
	if member.Nick != "" {
		nick = member.Nick
	}
	roleIDs := member.RoleIDs
	if roleIDs == nil {
		roleIDs = []string{}
	}
	return map[string]any{
		"user":  map[string]any{"id": member.UserID, "username": member.Username, "bot": member.IsBot},
		"roles": roleIDs, "nick": nick, "joined_at": "2026-01-01T00:00:00.000000+00:00"}
}

// serveGuildMembers answers GET /guilds/{guild}/members?limit=…&after=… like Discord: members
// ordered by user ID, those after the given ID (default 0), at most limit (1 to 1000,
// default 1; anything else is a 400).
func (server *Server) serveGuildMembers(w http.ResponseWriter, r *http.Request) {
	guild, isFound := server.lookUpGuild(w, r)
	if !isFound {
		return
	}
	limit := 1
	if value := r.URL.Query().Get("limit"); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 1 || parsed > 1000 {
			writeError(w, http.StatusBadRequest, 50035, "invalid form body")
			return
		}
		limit = parsed
	}
	afterUserID := r.URL.Query().Get("after")
	if afterUserID == "" {
		afterUserID = "0"
	}
	members := slices.Clone(guild.Members)
	slices.SortFunc(members, func(first, second Member) int { return compareSnowflakes(first.UserID, second.UserID) })
	page := []map[string]any{}
	for _, member := range members {
		if compareSnowflakes(member.UserID, afterUserID) > 0 && len(page) < limit {
			page = append(page, memberJSON(member))
		}
	}
	writeJSON(w, http.StatusOK, page)
}

// serveCreateGuildRole handles POST /guilds/{guild}/roles: needs Manage Roles (else 403, code
// 50013). Like Discord the new role goes to position 1 and every role from there up moves
// one higher; the answer is the new role.
func (server *Server) serveCreateGuildRole(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name        string `json:"name"`
		Permissions string `json:"permissions"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, 50109, "invalid JSON body")
		return
	}
	if body.Name == "" || len([]rune(body.Name)) > 100 {
		writeError(w, http.StatusBadRequest, 50035, "invalid form body")
		return
	}
	permissions, err := strconv.ParseUint(body.Permissions, 10, 64)
	if body.Permissions != "" && err != nil {
		writeError(w, http.StatusBadRequest, 50035, "invalid form body")
		return
	}
	server.mutex.Lock()
	defer server.mutex.Unlock()
	index := server.guildIndexLocked(r.PathValue("guild"))
	if index < 0 {
		writeError(w, http.StatusNotFound, 10004, "unknown guild")
		return
	}
	guild := &server.guilds[index]
	if !server.botHasPermissionLocked(*guild, permissionManageRoles) {
		writeError(w, http.StatusForbidden, 50013, "missing permissions")
		return
	}
	for roleIndex := range guild.Roles {
		if guild.Roles[roleIndex].ID != guild.ID && guild.Roles[roleIndex].Position >= 1 {
			guild.Roles[roleIndex].Position++
		}
	}
	server.createdRoleCount++
	role := Role{ID: strconv.FormatUint(800000000000000000+uint64(server.createdRoleCount), 10), Name: body.Name,
		Position: 1, Permissions: permissions}
	guild.Roles = append(guild.Roles, role)
	writeJSON(w, http.StatusOK, rolesJSON([]Role{role})[0])
}

// changeMemberRole handles PUT and DELETE /guilds/{guild}/members/{user}/roles/{role}:
// unknown guild, member or role → 404 (codes 10004, 10007, 10011); the bot without Manage
// Roles, a managed role or one at or above the bot's highest role → 403 (code 50013);
// otherwise the change and 204 (also when nothing changed, like Discord).
func (server *Server) changeMemberRole(w http.ResponseWriter, r *http.Request, shouldHaveRole bool) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	guildID, userID, roleID := r.PathValue("guild"), r.PathValue("user"), r.PathValue("role")
	if server.answerFailureLocked(w, userID, roleID) {
		return
	}
	index := server.guildIndexLocked(guildID)
	if index < 0 {
		writeError(w, http.StatusNotFound, 10004, "unknown guild")
		return
	}
	member := server.memberLocked(guildID, userID)
	if member == nil {
		writeError(w, http.StatusNotFound, 10007, "unknown member")
		return
	}
	role := server.roleLocked(guildID, roleID)
	if role == nil || role.ID == guildID {
		writeError(w, http.StatusNotFound, 10011, "unknown role")
		return
	}
	guild := server.guilds[index]
	if !server.botHasPermissionLocked(guild, permissionManageRoles) || role.IsManaged ||
		(guild.OwnerID != server.bot.ID && role.Position >= server.botTopPositionLocked(guild)) {
		writeError(w, http.StatusForbidden, 50013, "missing permissions")
		return
	}
	hasRole := slices.Contains(member.RoleIDs, roleID)
	switch {
	case shouldHaveRole && !hasRole:
		member.RoleIDs = append(member.RoleIDs, roleID)
	case !shouldHaveRole && hasRole:
		member.RoleIDs = slices.DeleteFunc(member.RoleIDs, func(existing string) bool { return existing == roleID })
	}
	if shouldHaveRole != hasRole { // like Discord: a change comes back as GUILD_MEMBER_UPDATE
		server.dispatchMemberLocked("GUILD_MEMBER_UPDATE", guildID, *member)
	}
	w.WriteHeader(http.StatusNoContent)
}

// serveAddMemberRole handles PUT /guilds/{guild}/members/{user}/roles/{role}.
func (server *Server) serveAddMemberRole(w http.ResponseWriter, r *http.Request) {
	server.changeMemberRole(w, r, true)
}

// serveRemoveMemberRole handles DELETE /guilds/{guild}/members/{user}/roles/{role}.
func (server *Server) serveRemoveMemberRole(w http.ResponseWriter, r *http.Request) {
	server.changeMemberRole(w, r, false)
}

// serveEditGuildMember handles PATCH /guilds/{guild}/members/{user}, only the field nick
// (a string or null = reset; at most 32 characters, else 400). Unknown member: 404 (code
// 10007). The bot without Manage Nicknames, the guild owner and a member whose highest
// role is at or above the bot's: 403 (code 50013). Success: 200 with the member.
func (server *Server) serveEditGuildMember(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Nick *string `json:"nick"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, 50109, "invalid JSON body")
		return
	}
	if body.Nick != nil && len([]rune(*body.Nick)) > 32 {
		writeError(w, http.StatusBadRequest, 50035, "invalid form body")
		return
	}
	server.mutex.Lock()
	defer server.mutex.Unlock()
	guildID, userID := r.PathValue("guild"), r.PathValue("user")
	if server.answerFailureLocked(w, userID, "") {
		return
	}
	index := server.guildIndexLocked(guildID)
	if index < 0 {
		writeError(w, http.StatusNotFound, 10004, "unknown guild")
		return
	}
	member := server.memberLocked(guildID, userID)
	if member == nil {
		writeError(w, http.StatusNotFound, 10007, "unknown member")
		return
	}
	guild := server.guilds[index]
	if !server.botHasPermissionLocked(guild, permissionManageNicknames) || userID == guild.OwnerID ||
		(userID != server.bot.ID && highestRolePosition(guild, member.RoleIDs) >= server.botTopPositionLocked(guild)) {
		writeError(w, http.StatusForbidden, 50013, "missing permissions")
		return
	}
	member.Nick = ""
	if body.Nick != nil {
		member.Nick = *body.Nick
	}
	server.dispatchMemberLocked("GUILD_MEMBER_UPDATE", guildID, *member)
	writeJSON(w, http.StatusOK, memberJSON(*member))
}

// serveGuildChannels answers GET /guilds/{guild}/channels.
func (server *Server) serveGuildChannels(w http.ResponseWriter, r *http.Request) {
	guild, isFound := server.lookUpGuild(w, r)
	if !isFound {
		return
	}
	channels := make([]map[string]any, 0, len(guild.Channels))
	for _, channel := range guild.Channels {
		overwrites := make([]map[string]any, 0, len(channel.Overwrites))
		for _, overwrite := range channel.Overwrites {
			overwrites = append(overwrites, map[string]any{"id": overwrite.ID, "type": overwrite.Type,
				"allow": formatBits(overwrite.Allow), "deny": formatBits(overwrite.Deny)})
		}
		channels = append(channels, map[string]any{"id": channel.ID, "guild_id": guild.ID, "name": channel.Name,
			"type": channel.Type, "position": channel.Position, "permission_overwrites": overwrites})
	}
	writeJSON(w, http.StatusOK, channels)
}

// ---------- Messages ----------

// SentMessage is a message the fake accepted. RecipientUserID is the Discord user of a direct
// message channel and "" for a server channel. AllowedMentionsParse is the parse list of
// allowed_mentions as sent and AllowedMentionsRoles its list of roles that may be notified;
// HasAllowedMentions is false when the request had no allowed_mentions at all (then Discord
// would resolve @everyone and friends).
type SentMessage struct {
	ChannelID            string
	RecipientUserID      string
	Content              string
	AllowedMentionsParse []string
	AllowedMentionsRoles []string
	HasAllowedMentions   bool
}

// maxMessageLength is Discord's limit for message content (characters).
const maxMessageLength = 2000

// firstDirectMessageChannelID is where the IDs of opened direct message channels start
// (they must look like snowflakes – Respawn stores them).
const firstDirectMessageChannelID uint64 = 600000000000000000

// BlockDirectMessages plays a member who does not accept direct messages from server
// members: posting into their direct message channel answers 403 (code 50007).
func (server *Server) BlockDirectMessages(userID string) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.directMessageBlockers[userID] = true
}

// ForgetDirectMessageChannels closes all direct message channels: posting into a channel
// opened before answers 404 (code 10003), opening again gives a new channel ID.
func (server *Server) ForgetDirectMessageChannels() {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	clear(server.directMessageChannelIDs)
	clear(server.directMessageRecipientIDs)
}

// FailNextMessages makes the next count message posts answer with status (e.g. 500 or
// 503) without sending them.
func (server *Server) FailNextMessages(count int, status int) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.failingMessageCount, server.failingMessageStatus = count, status
}

// SentMessages returns the messages accepted so far, oldest first.
func (server *Server) SentMessages() []SentMessage {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	sentMessages := slices.Clone(server.sentMessages)
	for index := range sentMessages {
		sentMessages[index].AllowedMentionsParse = slices.Clone(sentMessages[index].AllowedMentionsParse)
		sentMessages[index].AllowedMentionsRoles = slices.Clone(sentMessages[index].AllowedMentionsRoles)
	}
	return sentMessages
}

// sharesGuildWithBotLocked reports whether a user is a member of any guild of the fake;
// the caller holds the mutex.
func (server *Server) sharesGuildWithBotLocked(userID string) bool {
	return slices.ContainsFunc(server.guilds, func(guild Guild) bool { return memberIndex(guild.Members, userID) >= 0 })
}

// isGuildChannelLocked reports whether a channel belongs to a guild of the fake; the caller
// holds the mutex.
func (server *Server) isGuildChannelLocked(channelID string) bool {
	return slices.ContainsFunc(server.guilds, func(guild Guild) bool {
		return slices.ContainsFunc(guild.Channels, func(channel Channel) bool { return channel.ID == channelID })
	})
}

// serveCreateDirectMessageChannel handles POST /users/@me/channels {"recipient_id": …}: the
// same user always gets the same channel (until ForgetDirectMessageChannels). Like Discord
// opening works for anybody; whether a message may be sent is decided when posting.
func (server *Server) serveCreateDirectMessageChannel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RecipientID string `json:"recipient_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.RecipientID == "" {
		writeError(w, http.StatusBadRequest, 50035, "invalid form body")
		return
	}
	server.mutex.Lock()
	defer server.mutex.Unlock()
	channelID, isOpen := server.directMessageChannelIDs[body.RecipientID]
	if !isOpen {
		server.openedChannelCount++
		channelID = strconv.FormatUint(firstDirectMessageChannelID+uint64(server.openedChannelCount), 10)
		server.directMessageChannelIDs[body.RecipientID] = channelID
		server.directMessageRecipientIDs[channelID] = body.RecipientID
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": channelID, "type": 1,
		"recipients": []map[string]any{{"id": body.RecipientID}}})
}

// serveCreateMessage handles POST /channels/{channel}/messages: a failure ordered by
// FailNextMessages first; empty or too long content → 400 (codes 50006, 50035); a direct
// message channel whose user blocks direct messages or shares no guild with the bot → 403
// (code 50007); a channel that is neither open nor in a guild → 404 (code 10003). Accepted
// messages are recorded.
func (server *Server) serveCreateMessage(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Content         string `json:"content"`
		AllowedMentions *struct {
			Parse []string `json:"parse"`
			Roles []string `json:"roles"`
		} `json:"allowed_mentions"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, 50109, "invalid JSON body")
		return
	}
	server.mutex.Lock()
	defer server.mutex.Unlock()
	if server.failingMessageCount > 0 {
		server.failingMessageCount--
		writeError(w, server.failingMessageStatus, 0, "fake failure")
		return
	}
	if body.Content == "" {
		writeError(w, http.StatusBadRequest, 50006, "cannot send an empty message")
		return
	}
	if len([]rune(body.Content)) > maxMessageLength {
		writeError(w, http.StatusBadRequest, 50035, "invalid form body")
		return
	}
	channelID := r.PathValue("channel")
	recipientUserID, isDirectMessage := server.directMessageRecipientIDs[channelID]
	switch {
	case isDirectMessage && (server.directMessageBlockers[recipientUserID] || !server.sharesGuildWithBotLocked(recipientUserID)):
		writeError(w, http.StatusForbidden, 50007, "cannot send messages to this user")
		return
	case !isDirectMessage && !server.isGuildChannelLocked(channelID):
		writeError(w, http.StatusNotFound, 10003, "unknown channel")
		return
	}
	sentMessage := SentMessage{ChannelID: channelID, RecipientUserID: recipientUserID, Content: body.Content,
		HasAllowedMentions: body.AllowedMentions != nil}
	if body.AllowedMentions != nil {
		sentMessage.AllowedMentionsParse = slices.Clone(body.AllowedMentions.Parse)
		sentMessage.AllowedMentionsRoles = slices.Clone(body.AllowedMentions.Roles)
	}
	server.sentMessages = append(server.sentMessages, sentMessage)
	writeJSON(w, http.StatusOK, map[string]any{"id": strconv.Itoa(900000000000000000 + len(server.sentMessages)),
		"channel_id": channelID, "content": body.Content})
}

// ---------- OAuth2 ----------

// serveToken handles POST /oauth2/token with HTTP basic auth (application ID and client
// secret) for two grants: client_credentials (the setup checks the secret with it) and
// authorization_code (linking: a code from AuthorizeUser, valid once, and a redirect_uri
// entered in the application, else invalid_grant).
func (server *Server) serveToken(w http.ResponseWriter, r *http.Request) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	application := server.application

	clientID, clientSecret, hasBasicAuth := r.BasicAuth()
	if !hasBasicAuth || clientID != application.ID || clientSecret != application.ClientSecret {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid_client"})
		return
	}
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
		return
	}
	switch r.PostForm.Get("grant_type") {
	case "client_credentials":
		writeJSON(w, http.StatusOK, map[string]any{"access_token": "fake-client-credentials-token",
			"token_type": "Bearer", "expires_in": 604800, "scope": strings.Join(strings.Fields(r.PostForm.Get("scope")), " ")})
	case "authorization_code":
		code := r.PostForm.Get("code")
		user, isKnown := server.authorizationCodes[code]
		delete(server.authorizationCodes, code) // single use, even when the rest is wrong
		if !isKnown || !slices.Contains(application.RedirectURIs, r.PostForm.Get("redirect_uri")) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_grant"})
			return
		}
		server.issuedTokenCount++
		accessToken := "fake-access-token-" + strconv.Itoa(server.issuedTokenCount)
		server.accessTokens[accessToken] = user
		writeJSON(w, http.StatusOK, map[string]any{"access_token": accessToken, "token_type": "Bearer",
			"expires_in": 604800, "refresh_token": "fake-refresh-token", "scope": "identify guilds.join"})
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unsupported_grant_type"})
	}
}

// ---------- Invites and images ----------

// permissionCreateInstantInvite is the permission to create invites.
const permissionCreateInstantInvite uint64 = 1 << 0

// channelOfLocked returns the guild and the channel with the given ID; false when no guild has
// it. The caller holds the mutex.
func (server *Server) channelOfLocked(channelID string) (Guild, Channel, bool) {
	for _, guild := range server.guilds {
		if index := slices.IndexFunc(guild.Channels, func(channel Channel) bool { return channel.ID == channelID }); index >= 0 {
			return guild, guild.Channels[index], true
		}
	}
	return Guild{}, Channel{}, false
}

// serveCreateInvite handles POST /channels/{channel}/invites: unknown channel 404 (code 10003),
// a bot without "create invite" 403 (code 50013). Like Discord with unique=false it hands back
// an existing invite of the channel instead of creating another one.
func (server *Server) serveCreateInvite(w http.ResponseWriter, r *http.Request) {
	var body struct {
		MaxAge  *int  `json:"max_age"`
		MaxUses *int  `json:"max_uses"`
		Unique  *bool `json:"unique"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, 50109, "invalid JSON body")
		return
	}
	server.mutex.Lock()
	defer server.mutex.Unlock()
	guild, channel, isFound := server.channelOfLocked(r.PathValue("channel"))
	if !isFound {
		writeError(w, http.StatusNotFound, 10003, "unknown channel")
		return
	}
	if !server.botHasPermissionLocked(guild, permissionCreateInstantInvite) {
		writeError(w, http.StatusForbidden, 50013, "missing permissions")
		return
	}
	if body.Unique == nil || !*body.Unique {
		for _, invite := range server.invites {
			if invite.ChannelID == channel.ID {
				writeJSON(w, http.StatusOK, inviteJSON(invite))
				return
			}
		}
	}
	server.createdInviteCount++
	invite := Invite{Code: "fakeInvite" + strconv.Itoa(server.createdInviteCount), GuildID: guild.ID, ChannelID: channel.ID}
	server.invites[invite.Code] = invite
	writeJSON(w, http.StatusOK, inviteJSON(invite))
}

// serveInvite handles GET /invites/{code}: 404 (code 10006) for a code Discord does not know.
func (server *Server) serveInvite(w http.ResponseWriter, r *http.Request) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	invite, isKnown := server.invites[r.PathValue("code")]
	if !isKnown {
		writeError(w, http.StatusNotFound, 10006, "unknown invite")
		return
	}
	writeJSON(w, http.StatusOK, inviteJSON(invite))
}

// inviteJSON converts an invite to Discord's shape (the parts the client reads).
func inviteJSON(invite Invite) map[string]any {
	answer := map[string]any{"code": invite.Code, "type": 0, "channel": map[string]any{"id": invite.ChannelID}}
	if invite.GuildID != "" {
		answer["guild"] = map[string]any{"id": invite.GuildID}
	}
	return answer
}

// The two images the fake CDN serves: a 2×2 PNG per kind, so tests can tell icon and banner apart
// (and a real PNG passes the client's content check).
var (
	fakeIconPNG   = fakePNG(color.RGBA{R: 0x58, G: 0x65, B: 0xf2, A: 0xff})
	fakeBannerPNG = fakePNG(color.RGBA{R: 0x3b, G: 0xa5, B: 0x5d, A: 0xff})
)

// IconPNG and BannerPNG return the bytes the fake CDN serves, for tests that compare them with
// what Respawn serves.
func IconPNG() []byte   { return slices.Clone(fakeIconPNG) }
func BannerPNG() []byte { return slices.Clone(fakeBannerPNG) }

// fakePNG encodes a small single-colour PNG.
func fakePNG(fill color.Color) []byte {
	picture := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			picture.Set(x, y, fill)
		}
	}
	var encoded bytes.Buffer
	_ = png.Encode(&encoded, picture)
	return encoded.Bytes()
}

// serveGuildImage serves GET <cdn>/icons/{guild}/{hash}.png or …/banners/…: the PNG for the hash
// the guild currently has, 404 for any other.
func (server *Server) serveGuildImage(folder string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		server.mutex.Lock()
		index := server.guildIndexLocked(r.PathValue("guild"))
		var guild Guild
		if index >= 0 {
			guild = server.guilds[index]
		}
		server.mutex.Unlock()

		hash, imageBytes := guild.IconHash, fakeIconPNG
		if folder == "banners" {
			hash, imageBytes = guild.BannerHash, fakeBannerPNG
		}
		if index < 0 || hash == "" || r.PathValue("file") != hash+".png" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(imageBytes)
	}
}
