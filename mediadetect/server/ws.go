package server

import (
	"bufio"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// A minimal WebSocket (RFC 6455), enough for the browser bridge: text messages
// of up to 1 MiB, pings answered, close. The extension's service worker uses a
// WebSocket because Chrome keeps the worker alive while one is in use (since
// Chrome 116), which a polled fetch does not.

const wsMaxMessage = 1 << 20

var errWSClosed = errors.New("websocket closed")

type wsConn struct {
	c      net.Conn
	r      *bufio.Reader
	client bool // masks what it sends (the test's side)
	wmu    sync.Mutex
}

// wsAccept upgrades the request to a WebSocket.
func wsAccept(w http.ResponseWriter, r *http.Request) (*wsConn, error) {
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") || !headerHas(r.Header.Get("Connection"), "upgrade") ||
		r.Header.Get("Sec-WebSocket-Version") != "13" || r.Header.Get("Sec-WebSocket-Key") == "" {
		return nil, errors.New("not a websocket request")
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		return nil, errors.New("connection cannot be taken over")
	}
	c, brw, err := hj.Hijack()
	if err != nil {
		return nil, err
	}
	c.SetDeadline(time.Time{}) // the server's header timeout no longer applies
	resp := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " +
		wsAcceptKey(r.Header.Get("Sec-WebSocket-Key")) + "\r\n\r\n"
	if _, err := c.Write([]byte(resp)); err != nil {
		c.Close()
		return nil, err
	}
	return &wsConn{c: c, r: brw.Reader}, nil
}

func wsAcceptKey(key string) string {
	h := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	return base64.StdEncoding.EncodeToString(h[:])
}

func headerHas(v, token string) bool {
	for _, p := range strings.Split(v, ",") {
		if strings.EqualFold(strings.TrimSpace(p), token) {
			return true
		}
	}
	return false
}

// Read returns the next text message. Pings are answered on the way.
func (ws *wsConn) Read() ([]byte, error) {
	var msg []byte
	for {
		fin, op, payload, err := ws.frame()
		if err != nil {
			return nil, err
		}
		switch op {
		case 0x8: // close
			ws.write(0x8, nil)
			return nil, errWSClosed
		case 0x9: // ping
			if err := ws.write(0xA, payload); err != nil {
				return nil, err
			}
			continue
		case 0xA: // pong
			continue
		case 0x1, 0x0: // text, continuation
			msg = append(msg, payload...)
			if len(msg) > wsMaxMessage {
				return nil, errors.New("websocket message too large")
			}
			if fin {
				return msg, nil
			}
		default: // binary or unknown: not part of this protocol
			return nil, errors.New("unexpected websocket frame")
		}
	}
}

func (ws *wsConn) frame() (fin bool, op byte, payload []byte, err error) {
	var h [2]byte
	if _, err = io.ReadFull(ws.r, h[:]); err != nil {
		return
	}
	fin, op = h[0]&0x80 != 0, h[0]&0x0F
	masked := h[1]&0x80 != 0
	if masked == ws.client { // a client must mask, a server must not
		return false, 0, nil, errors.New("websocket masking is wrong")
	}
	n := uint64(h[1] & 0x7F)
	switch n {
	case 126:
		var b [2]byte
		if _, err = io.ReadFull(ws.r, b[:]); err != nil {
			return
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err = io.ReadFull(ws.r, b[:]); err != nil {
			return
		}
		n = binary.BigEndian.Uint64(b[:])
	}
	if n > wsMaxMessage {
		return false, 0, nil, errors.New("websocket frame too large")
	}
	var mask [4]byte
	if masked {
		if _, err = io.ReadFull(ws.r, mask[:]); err != nil {
			return
		}
	}
	payload = make([]byte, n)
	if _, err = io.ReadFull(ws.r, payload); err != nil {
		return
	}
	if masked {
		for i := range payload {
			payload[i] ^= mask[i%4]
		}
	}
	return
}

// Write sends a text message.
func (ws *wsConn) Write(msg []byte) error { return ws.write(0x1, msg) }

func (ws *wsConn) write(op byte, payload []byte) error {
	ws.wmu.Lock()
	defer ws.wmu.Unlock()
	h := []byte{0x80 | op, 0}
	var maskBit byte
	if ws.client {
		maskBit = 0x80
	}
	switch n := len(payload); {
	case n < 126:
		h[1] = maskBit | byte(n)
	case n <= 0xFFFF:
		h[1] = maskBit | 126
		h = binary.BigEndian.AppendUint16(h, uint16(n))
	default:
		h[1] = maskBit | 127
		h = binary.BigEndian.AppendUint64(h, uint64(n))
	}
	body := payload
	if ws.client {
		var mask [4]byte
		rand.Read(mask[:])
		h = append(h, mask[:]...)
		body = make([]byte, len(payload))
		for i := range payload {
			body[i] = payload[i] ^ mask[i%4]
		}
	}
	ws.c.SetWriteDeadline(time.Now().Add(10 * time.Second))
	_, err := ws.c.Write(append(h, body...))
	return err
}

func (ws *wsConn) Close() error {
	ws.write(0x8, nil)
	return ws.c.Close()
}
