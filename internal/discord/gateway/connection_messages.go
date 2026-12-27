// The messages of a connection: what Respawn sends (Identify, Resume; the heartbeat is in connection.go) and what
// Discord sends, with the events that change the session or go to the handler.

package gateway

import (
	"context"
	"encoding/json"
	"runtime"

	"github.com/coder/websocket"
)

// Gateway opcodes (the field "op" of every message).
const (
	opDispatch       = 0
	opHeartbeat      = 1
	opIdentify       = 2
	opResume         = 6
	opReconnect      = 7
	opInvalidSession = 9
	opHello          = 10
	opHeartbeatACK   = 11
)

// ---------- Sending ----------

// write sends one message as JSON; writes of the reader and the heartbeat goroutine take turns.
func (c *connection) write(message any) error {
	encoded, err := json.Marshal(message)
	if err != nil {
		return err
	}
	c.writeMutex.Lock()
	defer c.writeMutex.Unlock()
	writeContext, cancel := context.WithTimeout(context.Background(), writeTimeout)
	defer cancel()
	return c.conn.Write(writeContext, websocket.MessageText, encoded)
}

// outgoingMessage is a message to Discord: opcode and data.
type outgoingMessage struct {
	Op   int `json:"op"`
	Data any `json:"d"`
}

// identifyData is the data of Identify (op 2).
type identifyData struct {
	Token      string             `json:"token"`
	Intents    int                `json:"intents"`
	Properties identifyProperties `json:"properties"`
	Presence   presenceData       `json:"presence"`
}

// identifyProperties describe the client to Discord.
type identifyProperties struct {
	OS      string `json:"os"`
	Browser string `json:"browser"`
	Device  string `json:"device"`
}

// presenceData is the bot's presence: online, no activity.
type presenceData struct {
	Status     string     `json:"status"`
	Since      *int64     `json:"since"` // null: not idle
	Activities []struct{} `json:"activities"`
	IsAFK      bool       `json:"afk"`
}

// resumeData is the data of Resume (op 6).
type resumeData struct {
	Token     string `json:"token"`
	SessionID string `json:"session_id"`
	Sequence  int64  `json:"seq"`
}

// sendLogin sends Identify for a new session or Resume for the stored one.
func (c *connection) sendLogin(isResuming bool) error {
	options := c.session.options
	if isResuming {
		sequence := max(c.session.sequence.Load(), 0)
		return c.write(outgoingMessage{Op: opResume, Data: resumeData{Token: options.Token,
			SessionID: c.session.sessionID, Sequence: sequence}})
	}
	return c.write(outgoingMessage{Op: opIdentify, Data: identifyData{
		Token: options.Token, Intents: options.Intents,
		Properties: identifyProperties{OS: runtime.GOOS, Browser: "respawn", Device: "respawn"},
		Presence:   presenceData{Status: "online", Activities: []struct{}{}},
	}})
}

// ---------- Reading ----------

// incomingMessage is a message from Discord.
type incomingMessage struct {
	Op       int             `json:"op"`
	Data     json.RawMessage `json:"d"`
	Sequence *int64          `json:"s"`
	Type     string          `json:"t"`
}

// handleMessage handles one message; isEnd tells the read loop to stop with end.
func (c *connection) handleMessage(message []byte) (end connectionEnd, isEnd bool) {
	var incoming incomingMessage
	if err := json.Unmarshal(message, &incoming); err != nil {
		c.session.log.Warn("discord gateway sent an unreadable message", "error", err)
		return connectionEnd{}, false
	}
	switch incoming.Op {
	case opDispatch:
		if incoming.Sequence != nil {
			c.session.sequence.Store(*incoming.Sequence)
		}
		c.handleDispatch(incoming.Type, incoming.Data)
	case opHeartbeat:
		select {
		case c.heartbeatNow <- struct{}{}:
		default: // one is pending already
		}
	case opHeartbeatACK:
		c.isAwaitingAck.Store(false)
	case opReconnect:
		c.closeWith(clientCloseCode, "reconnect requested", connectionEnd{action: actionResume, detail: "reconnect requested"})
		end, _ = c.takePlannedEnd()
		return end, true
	case opInvalidSession:
		var isResumable bool
		_ = json.Unmarshal(incoming.Data, &isResumable) // anything but true means "identify anew"
		next := connectionEnd{action: actionIdentify, wait: c.session.invalidSessionWait(), detail: "invalid session"}
		if isResumable {
			next.action = actionResume
		}
		c.closeWith(clientCloseCode, "invalid session", next)
		end, _ = c.takePlannedEnd()
		return end, true
	}
	return connectionEnd{}, false
}

// memberPayload is a member in GUILD_MEMBER_ADD, GUILD_MEMBER_UPDATE and GUILD_MEMBER_REMOVE
// (the last one only has guild_id and user).
type memberPayload struct {
	GuildID string `json:"guild_id"`
	User    struct {
		ID       string `json:"id"`
		Username string `json:"username"`
		IsBot    bool   `json:"bot"`
	} `json:"user"`
	Roles []string `json:"roles"`
	Nick  *string  `json:"nick"` // null = no nickname
}

// toMember converts the payload.
func (payload memberPayload) toMember() Member {
	member := Member{GuildID: payload.GuildID, UserID: payload.User.ID, Username: payload.User.Username,
		IsBot: payload.User.IsBot, RoleIDs: payload.Roles}
	if payload.Nick != nil {
		member.Nick = *payload.Nick
	}
	return member
}

// handleDispatch handles an event (op 0): READY and RESUMED change the session, the member
// events go to the worker, everything else is ignored.
func (c *connection) handleDispatch(eventType string, data json.RawMessage) {
	switch eventType {
	case "READY":
		var ready struct {
			SessionID        string `json:"session_id"`
			ResumeGatewayURL string `json:"resume_gateway_url"`
		}
		if err := json.Unmarshal(data, &ready); err != nil {
			c.session.log.Warn("discord gateway sent an unreadable ready event", "error", err)
			return
		}
		c.session.sessionID, c.session.resumeURL = ready.SessionID, ready.ResumeGatewayURL
		c.session.markConnected(false)
		c.session.enqueue(event{kind: eventReady})
	case "RESUMED":
		c.session.markConnected(true)
	case "GUILD_MEMBER_ADD", "GUILD_MEMBER_UPDATE", "GUILD_MEMBER_REMOVE":
		var payload memberPayload
		if err := json.Unmarshal(data, &payload); err != nil || payload.User.ID == "" || payload.GuildID == "" {
			c.session.log.Warn("discord gateway sent an unreadable member event", "type", eventType)
			return
		}
		kind := eventMemberAdd
		switch eventType {
		case "GUILD_MEMBER_UPDATE":
			kind = eventMemberUpdate
		case "GUILD_MEMBER_REMOVE":
			kind = eventMemberRemove
		}
		c.session.enqueue(event{kind: kind, member: payload.toMember()})
	}
}
