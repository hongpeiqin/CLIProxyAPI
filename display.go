package main

import (
	"github.com/gorilla/websocket"
	"net/http"
	"sync"
	"time"
)

// The ABI handles finite HTTP calls. Carry the display byte stream over
// authenticated bounded reads and writes without publishing a WebSocket port.
type screen struct {
	name, seq string
	conn      *websocket.Conn
	chunks    chan []byte
	done      chan struct{}
	once      sync.Once
	send      sync.Mutex
	poll      sync.Mutex
}

func (s *screen) close() {
	s.once.Do(func() { close(s.done); s.conn.Close() })
}
func (s *screen) run() {
	defer s.close()
	s.conn.SetReadLimit(8 << 20)
	for {
		kind, msg, err := s.conn.ReadMessage()
		if err != nil || kind != websocket.BinaryMessage {
			return
		}
		for len(msg) > 0 {
			n := min(len(msg), 256<<10)
			select {
			case <-s.done:
				return
			case s.chunks <- msg[:n]:
				msg = msg[n:]
			case <-time.After(20 * time.Second):
				return
			}
		}
	}
}
func (reg *registry) stopRoom(id, name string) {
	reg.Lock()
	defer reg.Unlock()
	if rec := reg.windows[id]; rec != nil && rec.Display != nil && rec.Display.name == name {
		rec.Display.close()
		rec.Display = nil
	}
}
func (reg *registry) attach(id, name string) response {
	owner := reg.owner(id)
	if owner == "" {
		return fail(428)
	}
	d := websocket.Dialer{NetDialContext: dialPortal, HandshakeTimeout: 14 * time.Second, Subprotocols: []string{"binary"}}
	h := http.Header{}
	h.Set("Origin", origin)
	h.Set("Cookie", (&http.Cookie{Name: "musePortal", Value: owner}).String())
	ws, _, e := d.Dial("ws://"+privateHost+"/api/view/"+name, h)
	if e != nil {
		return fail(502)
	}
	s := &screen{name: name, seq: time.Now().UTC().Format("150405.000000000"), conn: ws, chunks: make(chan []byte, 4), done: make(chan struct{})}
	reg.Lock()
	defer reg.Unlock()
	w := reg.windows[id]
	if w == nil || w.Owner != owner {
		ws.Close()
		return fail(409)
	}
	if w.Display != nil {
		w.Display.close()
	}
	w.Display = s
	go s.run()
	time.AfterFunc(20*time.Minute, s.close)
	return payload([]byte(`{"ok":true,"view":"` + s.seq + `"}`))
}
func (reg *registry) transfer(id, op string, q request) response {
	reg.Lock()
	w := reg.windows[id]
	if w == nil || w.Display == nil || time.Now().After(w.Expires) || w.Display.seq != q.Headers.Get("X-Muse-View") {
		reg.Unlock()
		return fail(410)
	}
	s := w.Display
	if op == "detach" {
		w.Display = nil
	}
	reg.Unlock()
	switch op {
	case "detach":
		s.close()
		return ok()
	case "write":
		if len(q.Body) < 1 || len(q.Body) > 256<<10 {
			return fail(413)
		}
		s.send.Lock()
		defer s.send.Unlock()
		s.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if s.conn.WriteMessage(websocket.BinaryMessage, q.Body) != nil {
			s.close()
			return fail(410)
		}
		return ok()
	case "read":
		if !s.poll.TryLock() {
			return fail(409)
		}
		defer s.poll.Unlock()
		select {
		case <-s.done:
			return fail(410)
		case b := <-s.chunks:
			return binary(b)
		case <-time.After(1250 * time.Millisecond):
			return binary(nil)
		}
	}
	return fail(400)
}
