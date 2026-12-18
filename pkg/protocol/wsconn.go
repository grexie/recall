package protocol

import (
	"bytes"
	"io"
	"net"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// WSNetConn adapts a gorilla/websocket.Conn into a net.Conn suitable for hashicorp/yamux.
// All frames are sent as WebSocket binary messages with synchronized writes and 20s ping/pong heartbeats.
type WSNetConn struct {
	ws      *websocket.Conn
	readMu  sync.Mutex
	writeMu sync.Mutex
	reader  io.Reader
	closed  chan struct{}
	once    sync.Once
}

func NewWSNetConn(ws *websocket.Conn) *WSNetConn {
	ws.SetReadLimit(MaxFrameBytes)
	c := &WSNetConn{
		ws:     ws,
		closed: make(chan struct{}),
	}
	return c
}

// StartHeartbeat sends WebSocket ping frames every interval (20s per Codex Section 5)
// and updates read deadlines on pong so dead NAT/proxy tunnels are detected swiftly.
func (c *WSNetConn) StartHeartbeat(interval, pongWait time.Duration) {
	if interval <= 0 {
		interval = 20 * time.Second
	}
	if pongWait <= 0 {
		pongWait = interval*2 + 10*time.Second
	}
	_ = c.ws.SetReadDeadline(time.Now().Add(pongWait))
	c.ws.SetPongHandler(func(string) error {
		return c.ws.SetReadDeadline(time.Now().Add(pongWait))
	})
	c.ws.SetPingHandler(func(appData string) error {
		_ = c.ws.SetReadDeadline(time.Now().Add(pongWait))
		c.writeMu.Lock()
		defer c.writeMu.Unlock()
		return c.ws.WriteControl(websocket.PongMessage, []byte(appData), time.Now().Add(5*time.Second))
	})

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-c.closed:
				return
			case <-ticker.C:
				c.writeMu.Lock()
				err := c.ws.WriteControl(websocket.PingMessage, []byte("recall-hb"), time.Now().Add(5*time.Second))
				c.writeMu.Unlock()
				if err != nil {
					_ = c.Close()
					return
				}
			}
		}
	}()
}

func (c *WSNetConn) Read(p []byte) (int, error) {
	c.readMu.Lock()
	defer c.readMu.Unlock()

	for {
		if c.reader == nil {
			msgType, r, err := c.ws.NextReader()
			if err != nil {
				return 0, err
			}
			if msgType != websocket.BinaryMessage && msgType != websocket.TextMessage {
				continue
			}
			// Buffer single message to avoid partial reader hazards if needed, bounded by ReadLimit.
			var buf bytes.Buffer
			if _, err := io.Copy(&buf, r); err != nil {
				return 0, err
			}
			c.reader = bytes.NewReader(buf.Bytes())
		}

		n, err := c.reader.Read(p)
		if err == io.EOF {
			c.reader = nil
			if n > 0 {
				return n, nil
			}
			continue
		}
		return n, err
	}
}

func (c *WSNetConn) Write(p []byte) (int, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	if err := c.ws.WriteMessage(websocket.BinaryMessage, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (c *WSNetConn) Close() error {
	var err error
	c.once.Do(func() {
		close(c.closed)
		c.writeMu.Lock()
		_ = c.ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
		c.writeMu.Unlock()
		err = c.ws.Close()
	})
	return err
}

func (c *WSNetConn) LocalAddr() net.Addr  { return c.ws.LocalAddr() }
func (c *WSNetConn) RemoteAddr() net.Addr { return c.ws.RemoteAddr() }

func (c *WSNetConn) SetDeadline(t time.Time) error {
	if err := c.SetReadDeadline(t); err != nil {
		return err
	}
	return c.SetWriteDeadline(t)
}

func (c *WSNetConn) SetReadDeadline(t time.Time) error {
	return c.ws.SetReadDeadline(t)
}

func (c *WSNetConn) SetWriteDeadline(t time.Time) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return c.ws.SetWriteDeadline(t)
}
