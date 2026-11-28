package ptpanel

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"PortTool/src/serialx"
)

// fakeUSB is the PC's ports for the USB companion: a list and a pipe per opened port.
type fakeUSB struct {
	mu     sync.Mutex
	list   []serialx.PortInfo
	writer map[string]*io.PipeWriter
	opens  map[string]int
}

func newFakeUSB(list ...serialx.PortInfo) *fakeUSB {
	return &fakeUSB{list: list, writer: map[string]*io.PipeWriter{}, opens: map[string]int{}}
}

func (f *fakeUSB) List() ([]serialx.PortInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]serialx.PortInfo(nil), f.list...), nil
}

func (f *fakeUSB) Open(name string) (io.ReadCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if name == "COM99" {
		return nil, errors.New("access denied")
	}
	r, w := io.Pipe()
	f.writer[name] = w
	f.opens[name]++
	return r, nil
}

func (f *fakeUSB) send(t *testing.T, name string, n int) {
	t.Helper()
	f.mu.Lock()
	w := f.writer[name]
	f.mu.Unlock()
	if _, err := w.Write(make([]byte, n)); err != nil {
		t.Fatalf("write to %s: %v", name, err)
	}
}

func boardPort(name, serial string) serialx.PortInfo {
	return serialx.PortInfo{Name: name, VID: "0483", PID: "5740", Serial: serial, IsUSB: true}
}

func rowsOf(u *USBRun) map[string]usbRunRow {
	out := map[string]usbRunRow{}
	for _, r := range u.view()["ports"].([]usbRunRow) {
		out[r.COM] = r
	}
	return out
}

func waitRow(t *testing.T, u *USBRun, com string, ok func(usbRunRow) bool) usbRunRow {
	t.Helper()
	end := time.Now().Add(2 * time.Second)
	for {
		r := rowsOf(u)[com]
		if ok(r) {
			return r
		}
		if time.Now().After(end) {
			t.Fatalf("%s: %+v", com, r)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Only the fixture boards' CDC ports not at a station are opened; their data is
// counted, an unplugged one closes and comes back when plugged in again (C.3.9).
func TestUSBRunReadsTheBoardsNotAtAStation(t *testing.T) {
	f := newFakeUSB(boardPort("COM5", "AAAA00001111"), boardPort("COM6", "BBBB00002222"),
		serialx.PortInfo{Name: "COM7", VID: "0403", PID: "6001", Serial: "FT1", IsUSB: true},
		boardPort("COM99", "CCCC00003333"))
	clock := time.Unix(1000, 0)
	var cmu sync.Mutex
	u := &USBRun{List: f.List, Open: f.Open,
		Skip: func() map[string]bool { return map[string]bool{"BBBB00002222": true} },
		Now:  func() time.Time { cmu.Lock(); defer cmu.Unlock(); return clock }}
	// On without the scan loop: the test scans by hand.
	u.on, u.ports, u.stop, u.done = true, map[string]*usbRunPort{}, make(chan struct{}), make(chan struct{})
	close(u.done)
	defer u.halt()

	u.scan()
	rows := rowsOf(u)
	if len(rows) != 2 || !rows["COM5"].Reading || rows["COM99"].Reading {
		t.Fatalf("after the first scan: %+v; want COM5 read, COM99 (failed to open) listed as disconnected", rows)
	}
	if r := rows["COM5"]; r.IdleMS != -1 || r.Stale {
		t.Errorf("just opened, nothing yet: %+v", r)
	}
	f.send(t, "COM5", 3000)
	waitRow(t, u, "COM5", func(r usbRunRow) bool { return r.Bytes == 3000 })

	cmu.Lock()
	clock = clock.Add(11 * time.Second)
	cmu.Unlock()
	if r := rowsOf(u)["COM5"]; !r.Stale || r.IdleMS != 11000 {
		t.Errorf("11 s without data: %+v, want stale", r)
	}

	// Unplugged: closed, row kept as disconnected with its count.
	f.mu.Lock()
	f.list = f.list[1:]
	f.mu.Unlock()
	u.scan()
	if r := rowsOf(u)["COM5"]; r.Reading || r.Bytes != 3000 || !r.Stale {
		t.Errorf("unplugged: %+v", r)
	}
	// Plugged in again on another COM number: the same row, open again.
	f.mu.Lock()
	f.list = append(f.list, boardPort("COM8", "aaaa00001111"))
	f.mu.Unlock()
	u.scan()
	r := waitRow(t, u, "COM8", func(r usbRunRow) bool { return r.Reading })
	if r.Bytes != 3000 || len(rowsOf(u)) != 2 {
		t.Errorf("plugged in again: %+v in %+v", r, rowsOf(u))
	}
	// A read error (port gone under the reader) marks it disconnected until the next scan.
	f.mu.Lock()
	w := f.writer["COM8"]
	f.mu.Unlock()
	_ = w.CloseWithError(errors.New("device removed"))
	waitRow(t, u, "COM8", func(r usbRunRow) bool { return !r.Reading })
	u.scan()
	waitRow(t, u, "COM8", func(r usbRunRow) bool { return r.Reading })
	f.mu.Lock()
	n := f.opens["COM8"]
	f.mu.Unlock()
	if n != 2 {
		t.Errorf("COM8 opened %d times, want 2", n)
	}
}

// On / off is remembered next to the exe; closing PortTool keeps it, so the
// next start resumes (C.3.9 「开关」).
func TestUSBRunRemembersOnOff(t *testing.T) {
	USBRunFile = filepath.Join(t.TempDir(), "porttool_usbrun.json")
	t.Cleanup(func() { USBRunFile = "" })
	f := newFakeUSB()
	mk := func() *USBRun { return &USBRun{List: f.List, Open: f.Open} }

	u := mk()
	u.Resume()
	if u.view()["on"] != false {
		t.Fatal("on with no file")
	}
	u.Set(true)
	u.Close()
	v := mk()
	v.Resume()
	if v.view()["on"] != true {
		t.Fatal("not resumed after closing while on")
	}
	v.Set(false)
	w := mk()
	w.Resume()
	if w.view()["on"] != false {
		t.Fatal("resumed after being switched off")
	}
}

func TestUSBRunAPI(t *testing.T) {
	USBRunFile = filepath.Join(t.TempDir(), "porttool_usbrun.json")
	t.Cleanup(func() { USBRunFile = "" })
	f := newFakeUSB(boardPort("COM5", "AAAA00001111"))
	st := &Stations{USB: &USBRun{List: f.List, Open: f.Open}}
	defer st.USB.Close()
	h := st.Handler()
	post := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/usbrun", strings.NewReader(body)))
		return rec
	}
	if rec := post(`{}`); rec.Code != 400 {
		t.Errorf("no on: %d", rec.Code)
	}
	if rec := post(`{"on":true}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"on":true`) {
		t.Errorf("switch on: %d %s", rec.Code, rec.Body)
	}
	waitRow(t, st.USB, "COM5", func(r usbRunRow) bool { return r.Reading })
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/usb.html", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "js/usbrun.js") {
		t.Errorf("page: %d", rec.Code)
	}
}

// The stations' boards are skipped by the USB serial their UID gives.
func TestStationBoardSerials(t *testing.T) {
	StationsFile = filepath.Join(t.TempDir(), "stations.json")
	t.Cleanup(func() { StationsFile = "" })
	st := &Stations{New: func(int) *Server { return New() }, NoLine: true}
	st.Load()
	defer st.Close()
	uid := "003400413135511439303538"
	x := st.list[1]
	x.line.mu.Lock()
	x.line.tile.UID = uid
	x.line.mu.Unlock()
	if got := st.boardSerials(); len(got) != 1 || !got[boardUSBSerial(uid)] {
		t.Errorf("%v, want only %s", got, boardUSBSerial(uid))
	}
}
