// One websocket connection of a session: Hello, the login, the heartbeats, the read loop, and what it means when
// the connection ends.

package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// clientCloseCode is the code Run closes with when it wants to resume: anything but 1000 and
// 1001 keeps the session resumable on Discord's side.
const clientCloseCode = 4000

// connection is one websocket connection of a session.
type connection struct {
	session *session
	conn    *websocket.Conn

	writeMutex sync.Mutex // one message at a time
	// heartbeatNow asks the heartbeat goroutine for a heartbeat right away (op 1 from Discord).
	heartbeatNow chan struct{}
	// isAwaitingAck: a heartbeat was sent and its ACK has not arrived yet.
	isAwaitingAck atomic.Bool

	// plannedEnd is set by whoever closes the connection on purpose (shutdown, zombie,
	// reconnect, invalid session) before closing, so the reader knows the read error is
	// expected. The first one wins.
	endMutex   sync.Mutex
	plannedEnd *connectionEnd
}

// serve runs the connection: Hello, heartbeats, Identify or Resume, then reads until it ends.
func (c *connection) serve(ctx context.Context, isResuming bool) connectionEnd {
	defer func() { _ = c.conn.CloseNow() }()

	// 1. Hello with the heartbeat interval
	interval, err := c.readHello()
	if err != nil {
		return c.endAfterReadError(err)
	}

	// 2. Helpers: the watcher closes with 1000 when ctx ends, the other goroutine beats
	connectionDone := make(chan struct{})
	var helpers sync.WaitGroup
	helpers.Go(func() {
		select {
		case <-ctx.Done():
			c.closeWith(websocket.StatusNormalClosure, "shutting down", connectionEnd{action: actionStop})
		case <-connectionDone:
		}
	})
	helpers.Go(func() { c.sendHeartbeats(interval, connectionDone) })
	defer func() {
		close(connectionDone)
		helpers.Wait()
	}()

	// 3. Identify or resume (the payloads carry the token: never logged)
	if err := c.sendLogin(isResuming); err != nil {
		if end, isPlanned := c.takePlannedEnd(); isPlanned {
			return end
		}
		return connectionEnd{action: actionResume, isFailure: true, detail: "sending login: " + err.Error()}
	}

	// 4. Read until the connection ends. The read has no deadline: the heartbeats notice a
	//    dead connection and close it, which ends the read.
	for {
		_, message, err := c.conn.Read(context.Background())
		if err != nil {
			return c.endAfterReadError(err)
		}
		if end, isEnd := c.handleMessage(message); isEnd {
			return end
		}
	}
}

// readHello reads the first message, which must be Hello, and returns the heartbeat interval.
func (c *connection) readHello() (time.Duration, error) {
	helloContext, cancel := context.WithTimeout(context.Background(), helloTimeout)
	defer cancel()
	_, message, err := c.conn.Read(helloContext)
	if err != nil {
		return 0, err
	}
	var hello struct {
		Op   int `json:"op"`
		Data struct {
			HeartbeatInterval int64 `json:"heartbeat_interval"`
		} `json:"d"`
	}
	if err := json.Unmarshal(message, &hello); err != nil || hello.Op != opHello || hello.Data.HeartbeatInterval <= 0 {
		return 0, fmt.Errorf("expected hello, got op %d", hello.Op)
	}
	return time.Duration(hello.Data.HeartbeatInterval) * time.Millisecond, nil
}

// closeWith closes the connection on purpose with code and records end for the reader
// (only the first planned end counts). Close waits for Discord's answer, at most a few seconds.
func (c *connection) closeWith(code websocket.StatusCode, reason string, end connectionEnd) {
	c.endMutex.Lock()
	if c.plannedEnd == nil {
		c.plannedEnd = &end
	}
	c.endMutex.Unlock()
	_ = c.conn.Close(code, reason)
}

// takePlannedEnd returns the planned end, if someone closed the connection on purpose.
func (c *connection) takePlannedEnd() (connectionEnd, bool) {
	c.endMutex.Lock()
	defer c.endMutex.Unlock()
	if c.plannedEnd == nil {
		return connectionEnd{}, false
	}
	return *c.plannedEnd, true
}

// endAfterReadError decides what a failed read means: a planned end, a close code of Discord
// (fatal, identify anew or resume) or a network error (resume).
func (c *connection) endAfterReadError(err error) connectionEnd {
	if end, isPlanned := c.takePlannedEnd(); isPlanned {
		return end
	}
	closeCode := int(websocket.CloseStatus(err))
	switch {
	case IsFatalCloseCode(closeCode):
		return connectionEnd{action: actionFatal, closeCode: closeCode, detail: "closed by discord"}
	case closeCode == CloseInvalidSequence || closeCode == CloseSessionTimedOut:
		return connectionEnd{action: actionIdentify, isFailure: true, closeCode: closeCode, detail: "closed by discord"}
	case closeCode > 0:
		return connectionEnd{action: actionResume, isFailure: true, closeCode: closeCode, detail: "closed by discord"}
	default:
		return connectionEnd{action: actionResume, isFailure: true, detail: "connection lost: " + err.Error()}
	}
}

// ---------- Heartbeats ----------

// sendHeartbeats beats until done is closed: the first heartbeat after interval × random,
// then one per interval, plus one whenever Discord asks. If the previous heartbeat is still
// unacknowledged when the next is due, the connection is dead: close it and resume.
func (c *connection) sendHeartbeats(interval time.Duration, done <-chan struct{}) {
	timer := time.NewTimer(time.Duration(float64(interval) * c.session.random()))
	defer timer.Stop()
	for {
		select {
		case <-done:
			return
		case <-c.heartbeatNow:
			if c.sendHeartbeat() != nil {
				return // the reader notices the broken connection
			}
		case <-timer.C:
			if c.isAwaitingAck.Load() {
				c.session.log.Warn("discord gateway heartbeat not acknowledged, reconnecting")
				c.closeWith(clientCloseCode, "heartbeat not acknowledged",
					connectionEnd{action: actionResume, isFailure: true, detail: "heartbeat not acknowledged"})
				return
			}
			if c.sendHeartbeat() != nil {
				return
			}
			timer.Reset(interval)
		}
	}
}

// sendHeartbeat sends op 1 with the last sequence number (null before the first event).
func (c *connection) sendHeartbeat() error {
	var sequence *int64
	if last := c.session.sequence.Load(); last != noSequence {
		sequence = &last
	}
	c.isAwaitingAck.Store(true)
	return c.write(outgoingMessage{Op: opHeartbeat, Data: sequence})
}
