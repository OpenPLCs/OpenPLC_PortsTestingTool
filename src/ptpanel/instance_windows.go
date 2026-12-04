//go:build windows

package ptpanel

import "golang.org/x/sys/windows"

// defaultLockName is a named mutex in the session-local namespace, so the limit
// is one panel per logged-in user, which is what the person sees as "this
// machine" (decision 214).
func defaultLockName() string { return `Local\OpenPLC-PortTool-Panel` }

// osSingletonLock creates (or opens) the named mutex. A brand-new handle means
// this process is the first: hold it, release closes it. ERROR_ALREADY_EXISTS
// means another process already owns the name: close our handle and report that
// we did not get it.
func osSingletonLock(name string) (func(), bool) {
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return func() {}, true // cannot form the name: do not block the one panel
	}
	h, err := windows.CreateMutex(nil, false, p)
	if h == 0 {
		return func() {}, true // the mutex could not be made: do not block
	}
	if err == windows.ERROR_ALREADY_EXISTS {
		_ = windows.CloseHandle(h)
		return func() {}, false
	}
	return func() { _ = windows.CloseHandle(h) }, true
}
