package ptpanel

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"PortTool/src/ptboard"
	"PortTool/src/ptproto"
)

// The pt.id reply the new board gave on COM9 (2026-12-09, decision 223).
func TestIDOf(t *testing.T) {
	id, _ := ptproto.FindID([]string{"OK uid=0039002F3432510339393938 porttool=0.18.9 rx_errors=0 rx_dropped=0"})
	if id.UID != "0039002F3432510339393938" || id.Version != "0.18.9" || id.KNXTx != "" {
		t.Errorf("pt.id: %+v", id)
	}
	if tail6("0039002F3432510339393938") != "…393938" {
		t.Error(tail6("0039002F3432510339393938"))
	}
}

// idPort answers pt.id with whatever reply the test sets, and pt.caps with an
// empty description of the same version.
type idPort struct {
	mu    sync.Mutex
	reply string
	feed  chan []byte
	rest  []byte
	once  sync.Once
}

func newIDPort(reply string) *idPort { return &idPort{reply: reply, feed: make(chan []byte, 16)} }

func (p *idPort) set(reply string) { p.mu.Lock(); p.reply = reply; p.mu.Unlock() }

func (p *idPort) Read(b []byte) (int, error) {
	if len(p.rest) == 0 {
		r, ok := <-p.feed
		if !ok {
			return 0, io.EOF
		}
		p.rest = r
	}
	n := copy(b, p.rest)
	p.rest = p.rest[n:]
	return n, nil
}

func (p *idPort) Write(b []byte) (int, error) {
	p.mu.Lock()
	reply := p.reply
	p.mu.Unlock()
	switch s := string(b); {
	case strings.Contains(s, "pt.id"):
		p.feed <- []byte(reply + "\r\n")
	case strings.Contains(s, "pt.caps"):
		p.feed <- []byte("OK porttool=0.19.3 ports=0 lines=0 hold=1 led=1\r\n")
	}
	return len(b), nil
}

func (p *idPort) Close() error { p.once.Do(func() { close(p.feed) }); return nil }

// A fixture built with KNX_TX_IDLE_HIGH=1 has the same version number as the
// normal build; the panel carries pt.id's knx_tx= into /api/state and
// /api/conn, and a flash between the two builds (same UID, same version) is
// noticed by the periodic pt.id (reid.go).
func TestKNXTxVariantInState(t *testing.T) {
	const uid = "0039002F3432510339393938"
	normal := "OK uid=" + uid + " porttool=0.19.3 rx_errors=0 rx_dropped=0"
	port := newIDPort(normal + " knx_tx=idle_high")
	s := New()
	b := ptboard.New(port, 0)
	t.Cleanup(func() { _ = b.Close() })
	s.mu.Lock()
	s.board, s.portNam = b, "COM9"
	s.caps = ptproto.Caps{Version: "0.19.3"}
	s.mu.Unlock()

	// /api/uid, the first ask on a connection.
	rec := httptest.NewRecorder()
	s.handleUID(rec, httptest.NewRequest(http.MethodGet, "/api/uid", nil))
	if !strings.Contains(rec.Body.String(), uid) {
		t.Fatalf("/api/uid: %s", rec.Body.String())
	}
	check := func(want string) {
		t.Helper()
		st := s.stateJSON()
		if st["knxTx"] != want || st["firmware"] != "0.19.3" {
			t.Errorf("state knxTx=%v firmware=%v, want %q 0.19.3", st["knxTx"], st["firmware"], want)
		}
		if c := s.connJSON(); c["knx_tx"] != want || c["firmware"] != "0.19.3" {
			t.Errorf("conn knx_tx=%v firmware=%v, want %q 0.19.3", c["knx_tx"], c["firmware"], want)
		}
	}
	check(ptproto.KNXTxIdleHigh)

	// The normal build flashed over it: same UID, same version, no knx_tx=.
	port.set(normal)
	s.reidentify(b)
	check("")

	// And back to the test build.
	port.set(normal + " knx_tx=idle_high")
	s.reidentify(b)
	check(ptproto.KNXTxIdleHigh)

	// The big screen's tile shows it for that board only.
	x := &lineStation{n: 1, srv: s}
	x.tile = lineTile{N: 1, UID: uid, FW: "0.19.3"}
	if got := x.view().KNXTx; got != ptproto.KNXTxIdleHigh {
		t.Errorf("tile knx_tx = %q", got)
	}
	x.tile = lineTile{N: 1, UID: "003A00363432510339393938", FW: "0.19.3"}
	if got := x.view().KNXTx; got != "" {
		t.Errorf("another board's tile got knx_tx %q", got)
	}
}
