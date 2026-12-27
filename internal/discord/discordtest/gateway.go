// The fake gateway: GET /gateway/bot and the websocket endpoint /gateway, speaking the server
// side of Discord's gateway protocol (Hello, heartbeat ACKs, Identify → READY, Resume → replay
// and RESUMED, Reconnect, Invalid Session, close codes 4004 and 4014). Member changes through
// the test API and through the REST API (roles, nickname, adding a member) are sent as
// dispatches to every session, like Discord sends them to the bot.

package discordtest

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// Gateway opcodes (see internal/discord/gateway).
const (
	gatewayOpDispatch       = 0
	gatewayOpHeartbeat      = 1
	gatewayOpIdentify       = 2
	gatewayOpResume         = 6
	gatewayOpReconnect      = 7
	gatewayOpInvalidSession = 9
	gatewayOpHello          = 10
	gatewayOpHeartbeatACK   = 11
)

// defaultHeartbeatInterval is Discord's usual interval; tests set short ones.
const defaultHeartbeatInterval = 41250 * time.Millisecond

// intentGuildMembers is the gateway intent that needs the Server Members Intent flag.
const intentGuildMembers = 1 << 1

// applicationFlagsGuildMembers are the application flags of the Server Members Intent (verified
// and limited kind).
const applicationFlagsGuildMembers uint64 = 1<<14 | 1<<15

// gatewayPath is the websocket endpoint of the fake gateway.
const gatewayPath = "/gateway"

// gatewayConnection is one connected client. outgoing is drained by its writer goroutine, so
// messages keep their order and nobody writes while holding a mutex.
type gatewayConnection struct {
	conn     *websocket.Conn
	outgoing chan []byte
	closed   chan struct{}
	// session and isReady are guarded by Server.gatewayMutex.
	session *gatewaySession
	isReady bool
}

// gatewaySession is a session created by Identify. It keeps every dispatch with its sequence
// number, so a Resume can replay the missed ones.
type gatewaySession struct {
	id         string
	sequence   int64
	dispatches []gatewayDispatch
	connection *gatewayConnection // nil while disconnected
}

// gatewayDispatch is one sent event.
type gatewayDispatch struct {
	sequence  int64
	eventType string
	data      any
}

// send queues a message for the client (dropped if the client stopped reading – never in tests).
func (connection *gatewayConnection) send(message map[string]any) {
	encoded, err := json.Marshal(message)
	if err != nil {
		return
	}
	select {
	case connection.outgoing <- encoded:
	default:
	}
}

// writeMessages is the writer goroutine of a connection.
func (connection *gatewayConnection) writeMessages() {
	for {
		select {
		case <-connection.closed:
			return
		case message := <-connection.outgoing:
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err := connection.conn.Write(ctx, websocket.MessageText, message)
			cancel()
			if err != nil {
				return
			}
		}
	}
}

// ---------- Test API ----------

// SetGatewayHeartbeatInterval sets the interval the next Hello announces.
func (server *Server) SetGatewayHeartbeatInterval(interval time.Duration) {
	server.gatewayMutex.Lock()
	defer server.gatewayMutex.Unlock()
	server.heartbeatInterval = interval
}

// SetResumeGatewayURL sets the resume_gateway_url the next READY announces ("" = the fake's
// own address) – e.g. a closed port, a gateway node that went away.
func (server *Server) SetResumeGatewayURL(resumeURL string) {
	server.gatewayMutex.Lock()
	defer server.gatewayMutex.Unlock()
	server.resumeGatewayURL = resumeURL
}

// StopHeartbeatAcks stops (true) or resumes (false) acknowledging heartbeats – a dead connection.
func (server *Server) StopHeartbeatAcks(isStopped bool) {
	server.gatewayMutex.Lock()
	defer server.gatewayMutex.Unlock()
	server.areHeartbeatAcksStopped = isStopped
}

// SendMemberAdd puts a member on a guild (like AddMember) and sends GUILD_MEMBER_ADD.
func (server *Server) SendMemberAdd(guildID string, member Member) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.putMemberLocked(guildID, member)
	server.dispatchMemberLocked("GUILD_MEMBER_ADD", guildID, member)
}

// SendMemberUpdate replaces a member of a guild (like AddMember) and sends GUILD_MEMBER_UPDATE.
func (server *Server) SendMemberUpdate(guildID string, member Member) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.putMemberLocked(guildID, member)
	server.dispatchMemberLocked("GUILD_MEMBER_UPDATE", guildID, member)
}

// SendMemberRemove takes a member off a guild (like RemoveMember) and sends GUILD_MEMBER_REMOVE.
func (server *Server) SendMemberRemove(guildID, userID string) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	username := ""
	if index := server.guildIndexLocked(guildID); index >= 0 {
		guild := &server.guilds[index]
		if memberIndex := memberIndex(guild.Members, userID); memberIndex >= 0 {
			username = guild.Members[memberIndex].Username
			guild.Members = append(guild.Members[:memberIndex], guild.Members[memberIndex+1:]...)
		}
	}
	server.dispatchLocked("GUILD_MEMBER_REMOVE", map[string]any{"guild_id": guildID,
		"user": map[string]any{"id": userID, "username": username}})
}

// SendReconnect asks every connected client to reconnect (op 7).
func (server *Server) SendReconnect() {
	server.gatewayMutex.Lock()
	defer server.gatewayMutex.Unlock()
	for connection := range server.gatewayConnections {
		connection.send(map[string]any{"op": gatewayOpReconnect, "d": nil})
	}
}

// SendInvalidSession sends Invalid Session (op 9) to every connected client; not resumable
// also ends their sessions, so a Resume fails as well.
func (server *Server) SendInvalidSession(isResumable bool) {
	server.gatewayMutex.Lock()
	defer server.gatewayMutex.Unlock()
	for connection := range server.gatewayConnections {
		if !isResumable && connection.session != nil {
			delete(server.gatewaySessions, connection.session.id)
			connection.session.connection = nil
			connection.session, connection.isReady = nil, false
		}
		connection.send(map[string]any{"op": gatewayOpInvalidSession, "d": isResumable})
	}
}

// CloseGatewayConnections closes every client connection with code (e.g. 4000 for a
// resumable error, 4009 for a timed out session). Sessions stay resumable unless code is
// 4007 or 4009.
func (server *Server) CloseGatewayConnections(code int) {
	server.gatewayMutex.Lock()
	connections := make([]*gatewayConnection, 0, len(server.gatewayConnections))
	for connection := range server.gatewayConnections {
		connections = append(connections, connection)
		if (code == 4007 || code == 4009) && connection.session != nil {
			delete(server.gatewaySessions, connection.session.id)
		}
	}
	server.gatewayMutex.Unlock()
	for _, connection := range connections {
		go func() { _ = connection.conn.Close(websocket.StatusCode(code), "closed by the fake") }()
	}
}

// IdentifyCount is the number of Identify messages received.
func (server *Server) IdentifyCount() int {
	server.gatewayMutex.Lock()
	defer server.gatewayMutex.Unlock()
	return server.identifyCount
}

// ResumeCount is the number of Resume messages received.
func (server *Server) ResumeCount() int {
	server.gatewayMutex.Lock()
	defer server.gatewayMutex.Unlock()
	return server.resumeCount
}

// HeartbeatCount is the number of heartbeats received.
func (server *Server) HeartbeatCount() int {
	server.gatewayMutex.Lock()
	defer server.gatewayMutex.Unlock()
	return server.heartbeatCount
}

// IsGatewayConnected reports whether a client is connected with a ready session (READY or
// RESUMED sent).
func (server *Server) IsGatewayConnected() bool {
	server.gatewayMutex.Lock()
	defer server.gatewayMutex.Unlock()
	for connection := range server.gatewayConnections {
		if connection.isReady {
			return true
		}
	}
	return false
}

// LastPresenceStatus is the presence status of the last Identify ("" = none yet).
func (server *Server) LastPresenceStatus() string {
	server.gatewayMutex.Lock()
	defer server.gatewayMutex.Unlock()
	return server.lastPresenceStatus
}

// closeGatewayConnections drops every connection without a handshake (Close of the fake).
func (server *Server) closeGatewayConnections() {
	server.gatewayMutex.Lock()
	defer server.gatewayMutex.Unlock()
	for connection := range server.gatewayConnections {
		_ = connection.conn.CloseNow()
	}
}

// ---------- Dispatches ----------

// putMemberLocked adds or replaces a member; the caller holds the mutex.
func (server *Server) putMemberLocked(guildID string, member Member) {
	index := server.guildIndexLocked(guildID)
	if index < 0 {
		return
	}
	guild := &server.guilds[index]
	member.RoleIDs = append([]string(nil), member.RoleIDs...)
	if memberIndex := memberIndex(guild.Members, member.UserID); memberIndex >= 0 {
		guild.Members[memberIndex] = member
		return
	}
	guild.Members = append(guild.Members, member)
}

// dispatchMemberLocked sends a member event (member object plus guild_id); the caller holds
// the mutex.
func (server *Server) dispatchMemberLocked(eventType, guildID string, member Member) {
	data := memberJSON(member)
	data["guild_id"] = guildID
	server.dispatchLocked(eventType, data)
}

// dispatchLocked sends an event to every session: connected ones get it at once, the others
// keep it for a Resume. The caller holds server.mutex (lock order: mutex, then gatewayMutex).
func (server *Server) dispatchLocked(eventType string, data any) {
	server.gatewayMutex.Lock()
	defer server.gatewayMutex.Unlock()
	for _, session := range server.gatewaySessions {
		session.sequence++
		dispatch := gatewayDispatch{sequence: session.sequence, eventType: eventType, data: data}
		session.dispatches = append(session.dispatches, dispatch)
		if session.connection != nil && session.connection.isReady {
			session.connection.send(dispatchMessage(dispatch))
		}
	}
}

// dispatchMessage is the op 0 message of a dispatch.
func dispatchMessage(dispatch gatewayDispatch) map[string]any {
	return map[string]any{"op": gatewayOpDispatch, "s": dispatch.sequence, "t": dispatch.eventType, "d": dispatch.data}
}

// ---------- Endpoints ----------

// gatewayURL is the websocket address of the fake gateway.
func (server *Server) gatewayURL() string {
	return "ws" + strings.TrimPrefix(server.httpServer.URL, "http") + gatewayPath
}

// serveGatewayBot answers GET /gateway/bot with the fake's websocket address and an unused
// session start limit.
func (server *Server) serveGatewayBot(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"url": server.gatewayURL(), "shards": 1,
		"session_start_limit": map[string]any{"total": 1000, "remaining": 1000, "reset_after": 0, "max_concurrency": 1}})
}

// serveGateway is the websocket endpoint: Hello, then the client's messages until it
// disconnects. A client closing with 1000 or 1001 ends its session, any other way of losing
// the connection keeps it resumable (like Discord).
func (server *Server) serveGateway(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(1 << 20)
	if r.URL.Query().Get("v") != "10" || r.URL.Query().Get("encoding") != "json" {
		_ = conn.Close(4012, "invalid api version")
		return
	}

	// 1. Register and greet
	connection := &gatewayConnection{conn: conn, outgoing: make(chan []byte, 1024), closed: make(chan struct{})}
	server.gatewayMutex.Lock()
	server.gatewayConnections[connection] = true
	interval := server.heartbeatInterval
	server.gatewayMutex.Unlock()
	go connection.writeMessages()
	defer server.dropGatewayConnection(connection)
	connection.send(map[string]any{"op": gatewayOpHello, "d": map[string]any{"heartbeat_interval": interval.Milliseconds()}})

	// 2. Read until the client goes away
	for {
		_, message, err := conn.Read(context.Background())
		if err != nil {
			if code := websocket.CloseStatus(err); code == websocket.StatusNormalClosure || code == websocket.StatusGoingAway {
				server.endSessionOf(connection)
			}
			return
		}
		if !server.handleGatewayMessage(connection, message) {
			return
		}
	}
}

// dropGatewayConnection unregisters a connection; its session waits for a Resume.
func (server *Server) dropGatewayConnection(connection *gatewayConnection) {
	server.gatewayMutex.Lock()
	delete(server.gatewayConnections, connection)
	if connection.session != nil && connection.session.connection == connection {
		connection.session.connection = nil
	}
	connection.isReady = false
	server.gatewayMutex.Unlock()
	close(connection.closed)
	_ = connection.conn.CloseNow()
}

// endSessionOf deletes the session of a connection (the client closed with 1000 or 1001).
func (server *Server) endSessionOf(connection *gatewayConnection) {
	server.gatewayMutex.Lock()
	defer server.gatewayMutex.Unlock()
	if connection.session != nil {
		delete(server.gatewaySessions, connection.session.id)
	}
}

// handleGatewayMessage handles one client message; false ends the connection (closed by the fake).
func (server *Server) handleGatewayMessage(connection *gatewayConnection, message []byte) bool {
	var incoming struct {
		Op   int             `json:"op"`
		Data json.RawMessage `json:"d"`
	}
	if json.Unmarshal(message, &incoming) != nil {
		_ = connection.conn.Close(4002, "decode error")
		return false
	}
	switch incoming.Op {
	case gatewayOpHeartbeat:
		server.gatewayMutex.Lock()
		server.heartbeatCount++
		if !server.areHeartbeatAcksStopped {
			connection.send(map[string]any{"op": gatewayOpHeartbeatACK})
		}
		server.gatewayMutex.Unlock()
	case gatewayOpIdentify:
		return server.identify(connection, incoming.Data)
	case gatewayOpResume:
		return server.resume(connection, incoming.Data)
	}
	return true
}

// identify handles op 2: a wrong token closes with 4004, the members intent without the
// application flag with 4014; otherwise a new session and READY.
func (server *Server) identify(connection *gatewayConnection, data json.RawMessage) bool {
	var identify struct {
		Token    string `json:"token"`
		Intents  int    `json:"intents"`
		Presence struct {
			Status string `json:"status"`
		} `json:"presence"`
	}
	_ = json.Unmarshal(data, &identify)

	// 1. What Discord knows about the bot (lock order: mutex first)
	server.mutex.Lock()
	bot, application := server.bot, server.application
	guildIDs := make([]string, 0, len(server.guilds))
	for _, guild := range server.guilds {
		guildIDs = append(guildIDs, guild.ID)
	}
	server.mutex.Unlock()

	// 2. Count and check
	server.gatewayMutex.Lock()
	server.identifyCount++
	server.lastPresenceStatus = identify.Presence.Status
	server.gatewayMutex.Unlock()
	if identify.Token != bot.Token {
		_ = connection.conn.Close(4004, "authentication failed")
		return false
	}
	if identify.Intents&intentGuildMembers != 0 && application.Flags&applicationFlagsGuildMembers == 0 {
		_ = connection.conn.Close(4014, "disallowed intents")
		return false
	}

	// 3. New session, READY as its first dispatch
	guilds := make([]map[string]any, 0, len(guildIDs))
	for _, guildID := range guildIDs {
		guilds = append(guilds, map[string]any{"id": guildID, "unavailable": true})
	}
	server.gatewayMutex.Lock()
	defer server.gatewayMutex.Unlock()
	server.sessionCount++
	session := &gatewaySession{id: "fake-session-" + strconv.Itoa(server.sessionCount), connection: connection}
	server.gatewaySessions[session.id] = session
	connection.session, connection.isReady = session, true
	session.sequence++
	resumeURL := cmp.Or(server.resumeGatewayURL, server.gatewayURL())
	connection.send(dispatchMessage(gatewayDispatch{sequence: session.sequence, eventType: "READY", data: map[string]any{
		"v": 10, "user": map[string]any{"id": bot.ID, "username": bot.Username, "bot": true},
		"guilds": guilds, "session_id": session.id, "resume_gateway_url": resumeURL,
		"application": map[string]any{"id": application.ID, "flags": application.Flags},
	}}))
	return true
}

// resume handles op 6: a wrong token closes with 4004; an unknown session gets Invalid Session
// (not resumable); otherwise the missed dispatches and RESUMED.
func (server *Server) resume(connection *gatewayConnection, data json.RawMessage) bool {
	var resume struct {
		Token     string `json:"token"`
		SessionID string `json:"session_id"`
		Sequence  int64  `json:"seq"`
	}
	_ = json.Unmarshal(data, &resume)
	server.mutex.Lock()
	botToken := server.bot.Token
	server.mutex.Unlock()

	server.gatewayMutex.Lock()
	server.resumeCount++
	server.gatewayMutex.Unlock()
	if resume.Token != botToken {
		_ = connection.conn.Close(4004, "authentication failed")
		return false
	}

	server.gatewayMutex.Lock()
	defer server.gatewayMutex.Unlock()
	session, isKnown := server.gatewaySessions[resume.SessionID]
	if !isKnown {
		connection.send(map[string]any{"op": gatewayOpInvalidSession, "d": false})
		return true
	}
	if session.connection != nil && session.connection != connection {
		session.connection.isReady = false // the old connection loses the session
	}
	session.connection = connection
	connection.session, connection.isReady = session, true
	for _, dispatch := range session.dispatches {
		if dispatch.sequence > resume.Sequence {
			connection.send(dispatchMessage(dispatch))
		}
	}
	session.sequence++
	connection.send(dispatchMessage(gatewayDispatch{sequence: session.sequence, eventType: "RESUMED", data: map[string]any{}}))
	return true
}
