package ptpanel

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"testing"
)

// lockFor gives this test a lock name that works on both platforms: a file path
// on unix (flock), a mutex name in the session namespace on Windows (where a
// path's backslashes would be illegal in a mutex name).
func lockFor(t *testing.T) string {
	base := t.TempDir()
	if runtime.GOOS == "windows" {
		return `Local\porttool-test-` + filepath.Base(base)
	}
	return filepath.Join(base, "panel.lock")
}

// A second start on this machine does not get the singleton and is handed the
// address of the one already running, so it can point a browser there instead
// of serving a rival (decision 214). Once the first releases, the lock is free.
func TestSingletonSecondStartRefusesAndPointsToFirst(t *testing.T) {
	singletonLockName = lockFor(t)
	singletonAddrFile = filepath.Join(t.TempDir(), "panel.addr")
	t.Cleanup(func() { singletonLockName, singletonAddrFile = "", "" })

	rel, _, held := acquireSingleton()
	if !held {
		t.Fatal("the first start should hold the singleton")
	}

	// The first panel records its live address for a later start to find.
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	recordPanelAddr(srv.URL + "/")

	rel2, other, held2 := acquireSingleton()
	if held2 {
		t.Fatal("a second start must not hold the singleton")
	}
	if other != srv.URL+"/" {
		t.Fatalf("the second start should be pointed at the first: got %q", other)
	}
	rel2()

	rel()
	rel3, _, held3 := acquireSingleton()
	if !held3 {
		t.Fatal("once the first releases, the singleton is free again")
	}
	rel3()
}

// A record a crash left behind, whose address no longer answers, must not block
// a start and must not be shown as a running panel (decision 214).
func TestSingletonStaleRecordDoesNotBlock(t *testing.T) {
	singletonLockName = lockFor(t)
	singletonAddrFile = filepath.Join(t.TempDir(), "panel.addr")
	t.Cleanup(func() { singletonLockName, singletonAddrFile = "", "" })

	recordPanelAddr("http://127.0.0.1:1/") // nothing listens on port 1

	rel, other, held := acquireSingleton()
	if !held {
		t.Fatal("a stale record must not keep the one panel from starting")
	}
	if other != "" {
		t.Fatalf("a dead address reads as none, got %q", other)
	}
	rel()

	if got := runningPanelAddr(); got != "" {
		t.Fatalf("a stale address reads as no running panel, got %q", got)
	}
}
