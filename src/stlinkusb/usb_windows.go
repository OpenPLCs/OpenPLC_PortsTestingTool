//go:build windows

package stlinkusb

// Windows: setupapi.dll lists the ST-Link WinUSB interfaces, winusb.dll moves the
// bulk command/data transfers. No cgo, no libusb. The ST-Links on this PC use the
// WinUSB driver (ST's STLinkUSBDriver is WinUSB-based), so access needs no admin.

import (
	"fmt"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

const supported = true

// stlinkIfaceGUID is the device-interface GUID ST's WinUSB INF registers for the
// ST-Link debug interface ({DBCE1CD9-A320-4b51-A365-A0C3F3C5FB29}). Read off this
// PC's registry (Device Parameters\DeviceInterfaceGUIDs) for the V3MINIE probes.
var stlinkIfaceGUID = guid{0xDBCE1CD9, 0xA320, 0x4B51, [8]byte{0xA3, 0x65, 0xA0, 0xC3, 0xF3, 0xC5, 0xFB, 0x29}}

type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

type spDeviceInterfaceData struct {
	cbSize   uint32
	guid     guid
	flags    uint32
	reserved uintptr
}

// usbInterfaceDescriptor is the 9-byte USB interface descriptor.
type usbInterfaceDescriptor struct {
	bLength, bDescriptorType, bInterfaceNumber, bAlternateSetting byte
	bNumEndpoints, bInterfaceClass, bInterfaceSubClass             byte
	bInterfaceProtocol, iInterface                                 byte
}

// winusbPipeInfo mirrors WINUSB_PIPE_INFORMATION (12 bytes with padding).
type winusbPipeInfo struct {
	pipeType      uint32
	pipeID        byte
	_             byte
	maxPacketSize uint16
	interval      byte
	_             [3]byte
}

const (
	digcfPresent         = 0x02
	digcfDeviceInterface = 0x10
	errorNoMoreItems     = 259
	errorIoPending       = 997
	fileFlagOverlapped   = 0x40000000
	pipeTransferTimeout  = 0x03
	pipeTypeBulk         = 2
	usbDeviceDescriptor  = 1
	usbStringDescriptor  = 3
	transferTimeoutMs    = 800
)

var (
	dllOnce sync.Once
	dllErr  error

	pClassDevs, pEnumIfaces, pIfaceDetail, pDestroyList *syscall.LazyProc
	pCreateEvent, pWaitSingle, pCloseHandle, pCancelIoEx, pResetEvent *syscall.LazyProc
	pWinUsbInit, pWinUsbFree, pWinUsbQueryIface, pWinUsbQueryPipe,
	pWinUsbWritePipe, pWinUsbReadPipe, pWinUsbSetPolicy,
	pWinUsbGetDescriptor, pWinUsbOverlappedResult *syscall.LazyProc
	pWinUsbAbortPipe, pWinUsbResetPipe *syscall.LazyProc
)

// systemDLL loads a DLL from the system directory only.
func systemDLL(name string) *syscall.LazyDLL {
	buf := make([]uint16, 300)
	r, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	n := int(r)
	if n > len(buf) {
		n = len(buf)
	}
	return syscall.NewLazyDLL(syscall.UTF16ToString(buf[:n]) + `\` + name)
}

func loadDLLs() error {
	dllOnce.Do(func() {
		setup, winusb, k32 := systemDLL("setupapi.dll"), systemDLL("winusb.dll"), systemDLL("kernel32.dll")
		pClassDevs = setup.NewProc("SetupDiGetClassDevsW")
		pEnumIfaces = setup.NewProc("SetupDiEnumDeviceInterfaces")
		pIfaceDetail = setup.NewProc("SetupDiGetDeviceInterfaceDetailW")
		pDestroyList = setup.NewProc("SetupDiDestroyDeviceInfoList")
		pCreateEvent = k32.NewProc("CreateEventW")
		pWaitSingle = k32.NewProc("WaitForSingleObject")
		pCloseHandle = k32.NewProc("CloseHandle")
		pCancelIoEx = k32.NewProc("CancelIoEx")
		pResetEvent = k32.NewProc("ResetEvent")
		pWinUsbInit = winusb.NewProc("WinUsb_Initialize")
		pWinUsbFree = winusb.NewProc("WinUsb_Free")
		pWinUsbQueryIface = winusb.NewProc("WinUsb_QueryInterfaceSettings")
		pWinUsbQueryPipe = winusb.NewProc("WinUsb_QueryPipe")
		pWinUsbWritePipe = winusb.NewProc("WinUsb_WritePipe")
		pWinUsbReadPipe = winusb.NewProc("WinUsb_ReadPipe")
		pWinUsbSetPolicy = winusb.NewProc("WinUsb_SetPipePolicy")
		pWinUsbAbortPipe = winusb.NewProc("WinUsb_AbortPipe")
		pWinUsbResetPipe = winusb.NewProc("WinUsb_ResetPipe")
		pWinUsbGetDescriptor = winusb.NewProc("WinUsb_GetDescriptor")
		pWinUsbOverlappedResult = winusb.NewProc("WinUsb_GetOverlappedResult")
		for _, p := range []*syscall.LazyProc{pClassDevs, pEnumIfaces, pIfaceDetail, pDestroyList,
			pCreateEvent, pWaitSingle, pCloseHandle, pCancelIoEx, pResetEvent, pWinUsbInit, pWinUsbFree,
			pWinUsbQueryIface, pWinUsbQueryPipe, pWinUsbWritePipe, pWinUsbReadPipe, pWinUsbSetPolicy,
			pWinUsbGetDescriptor, pWinUsbOverlappedResult} {
			if err := p.Find(); err != nil {
				dllErr = err
				return
			}
		}
	})
	return dllErr
}

// openers lists the ST-Link WinUSB interfaces and returns one opener each.
func openers() ([]func() (transport, error), error) {
	if err := loadDLLs(); err != nil {
		return nil, err
	}
	set, _, err := pClassDevs.Call(uintptr(unsafe.Pointer(&stlinkIfaceGUID)), 0, 0, digcfPresent|digcfDeviceInterface)
	if set == uintptr(syscall.InvalidHandle) {
		return nil, fmt.Errorf("SetupDiGetClassDevs: %w", err)
	}
	defer pDestroyList.Call(set)
	var out []func() (transport, error)
	for i := uint32(0); ; i++ {
		d := spDeviceInterfaceData{cbSize: uint32(unsafe.Sizeof(spDeviceInterfaceData{}))}
		ok, _, e := pEnumIfaces.Call(set, 0, uintptr(unsafe.Pointer(&stlinkIfaceGUID)), uintptr(i), uintptr(unsafe.Pointer(&d)))
		if ok == 0 {
			if errno, _ := e.(syscall.Errno); errno == errorNoMoreItems {
				break
			}
			return out, fmt.Errorf("SetupDiEnumDeviceInterfaces: %w", e)
		}
		path, ok2 := interfacePath(set, &d)
		if !ok2 || !pathIsStlink(path) {
			continue
		}
		p := path
		out = append(out, func() (transport, error) { return openWinUSB(p) })
	}
	return out, nil
}

// pathIsStlink keeps only ST-Link device-interface paths: VID 0483 with a known
// ST-Link PID (not a board's own USB CDC).
func pathIsStlink(path string) bool {
	low := strings.ToLower(path)
	if !strings.Contains(low, "vid_0483") {
		return false
	}
	i := strings.Index(low, "pid_")
	if i < 0 || i+8 > len(low) {
		return false
	}
	var pid uint16
	if _, err := fmt.Sscanf(low[i+4:i+8], "%04x", &pid); err != nil {
		return false
	}
	return isStlinkPID(pid)
}

func interfacePath(set uintptr, d *spDeviceInterfaceData) (string, bool) {
	var need uint32
	pIfaceDetail.Call(set, uintptr(unsafe.Pointer(d)), 0, 0, uintptr(unsafe.Pointer(&need)), 0)
	if need < 8 {
		return "", false
	}
	buf := make([]uint16, (need+1)/2+1)
	cb := uint32(6)
	if unsafe.Sizeof(uintptr(0)) == 8 {
		cb = 8
	}
	*(*uint32)(unsafe.Pointer(&buf[0])) = cb
	ok, _, _ := pIfaceDetail.Call(set, uintptr(unsafe.Pointer(d)), uintptr(unsafe.Pointer(&buf[0])), uintptr(need), 0, 0)
	if ok == 0 {
		return "", false
	}
	return syscall.UTF16ToString(buf[2:]), true
}

// winUSB is one open ST-Link over WinUSB.
type winUSB struct {
	h       syscall.Handle
	iface   uintptr // WINUSB_INTERFACE_HANDLE
	event   syscall.Handle
	cmdOut  byte
	dataIn  byte
	mu      sync.Mutex
	ov      [1]overlapped // reused; calls are serial under mu
}

// overlapped mirrors the Windows OVERLAPPED structure.
type overlapped struct {
	internal     uintptr
	internalHigh uintptr
	offset       uint32
	offsetHigh   uint32
	hEvent       syscall.Handle
}

func openWinUSB(path string) (transport, error) {
	if err := loadDLLs(); err != nil {
		return nil, err
	}
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	// Shared, so STM32_Programmer_CLI can still open the probe when we are done.
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, fileFlagOverlapped, 0)
	if err != nil {
		return nil, fmt.Errorf("打开 ST-Link 失败（可能被别的程序占着）：%w", err)
	}
	d := &winUSB{h: h}
	if ok, _, e := pWinUsbInit.Call(uintptr(h), uintptr(unsafe.Pointer(&d.iface))); ok == 0 {
		syscall.CloseHandle(h)
		return nil, fmt.Errorf("WinUsb_Initialize: %w", e)
	}
	ev, _, e := pCreateEvent.Call(0, 1, 0, 0)
	if ev == 0 {
		d.closeHandles()
		return nil, fmt.Errorf("CreateEvent: %w", e)
	}
	d.event = syscall.Handle(ev)
	d.ov[0].hEvent = d.event
	if err := d.findPipes(); err != nil {
		d.Close()
		return nil, err
	}
	d.recover()
	return d, nil
}

// recover clears what a process that died mid-command can leave in the probe
// (decision 232): a stalled or toggled pipe, an answer nobody read. Without it
// the next command reads the stale answer or times out, and the probe looked
// dead until it was unplugged. Pipes are aborted and reset, then whatever
// waits on the data endpoint is read and thrown away (50 ms a try).
func (d *winUSB) recover() {
	for _, pid := range []byte{d.cmdOut, d.dataIn} {
		pWinUsbAbortPipe.Call(d.iface, uintptr(pid))
		pWinUsbResetPipe.Call(d.iface, uintptr(pid))
	}
	short, long := uint32(50), uint32(transferTimeoutMs)
	pWinUsbSetPolicy.Call(d.iface, uintptr(d.dataIn), pipeTransferTimeout, 4, uintptr(unsafe.Pointer(&short)))
	buf := make([]byte, 64)
	for i := 0; i < 8; i++ {
		if n, err := d.transferWait(pWinUsbReadPipe, d.dataIn, buf, 50); err != nil || n == 0 {
			break
		}
	}
	pWinUsbSetPolicy.Call(d.iface, uintptr(d.dataIn), pipeTransferTimeout, 4, uintptr(unsafe.Pointer(&long)))
}

// Reset is recover for a caller that saw a command fail on an open probe.
func (d *winUSB) Reset() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.recover()
}

// findPipes picks the bulk command OUT endpoint and the bulk data IN endpoint
// from alternate setting 0, and arms a transfer timeout on both.
func (d *winUSB) findPipes() error {
	var id usbInterfaceDescriptor
	if ok, _, e := pWinUsbQueryIface.Call(d.iface, 0, uintptr(unsafe.Pointer(&id))); ok == 0 {
		return fmt.Errorf("WinUsb_QueryInterfaceSettings: %w", e)
	}
	d.cmdOut, d.dataIn = 0, 0
	for i := byte(0); i < id.bNumEndpoints; i++ {
		var pi winusbPipeInfo
		if ok, _, _ := pWinUsbQueryPipe.Call(d.iface, 0, uintptr(i), uintptr(unsafe.Pointer(&pi))); ok == 0 {
			continue
		}
		if pi.pipeType != pipeTypeBulk {
			continue
		}
		if pi.pipeID&0x80 != 0 {
			if d.dataIn == 0 || pi.pipeID < d.dataIn {
				d.dataIn = pi.pipeID
			}
		} else {
			if d.cmdOut == 0 || pi.pipeID < d.cmdOut {
				d.cmdOut = pi.pipeID
			}
		}
	}
	if d.cmdOut == 0 || d.dataIn == 0 {
		return fmt.Errorf("没找到 ST-Link 的命令/数据端点")
	}
	timeout := uint32(transferTimeoutMs)
	for _, pid := range []byte{d.cmdOut, d.dataIn} {
		pWinUsbSetPolicy.Call(d.iface, uintptr(pid), pipeTransferTimeout, 4, uintptr(unsafe.Pointer(&timeout)))
	}
	return nil
}

// transfer runs one WinUSB bulk read or write and waits for it to finish.
func (d *winUSB) transfer(proc *syscall.LazyProc, pipe byte, buf []byte) (int, error) {
	return d.transferWait(proc, pipe, buf, transferTimeoutMs)
}

func (d *winUSB) transferWait(proc *syscall.LazyProc, pipe byte, buf []byte, waitMs int) (int, error) {
	d.ov[0].internal, d.ov[0].internalHigh = 0, 0
	pResetEvent.Call(uintptr(d.event))
	var moved uint32
	var ptr *byte
	if len(buf) > 0 {
		ptr = &buf[0]
	}
	ok, _, e := proc.Call(d.iface, uintptr(pipe), uintptr(unsafe.Pointer(ptr)),
		uintptr(len(buf)), uintptr(unsafe.Pointer(&moved)), uintptr(unsafe.Pointer(&d.ov[0])))
	if ok == 0 {
		if errno, _ := e.(syscall.Errno); errno != errorIoPending {
			return 0, e
		}
		pWaitSingle.Call(uintptr(d.event), uintptr(waitMs+400))
		if r, _, ge := pWinUsbOverlappedResult.Call(d.iface, uintptr(unsafe.Pointer(&d.ov[0])),
			uintptr(unsafe.Pointer(&moved)), 1); r == 0 {
			pCancelIoEx.Call(uintptr(d.h), uintptr(unsafe.Pointer(&d.ov[0])))
			return int(moved), fmt.Errorf("USB 传输失败/超时：%w", ge)
		}
	}
	return int(moved), nil
}

func (d *winUSB) WriteCmd(b []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	n, err := d.transfer(pWinUsbWritePipe, d.cmdOut, b)
	if err != nil {
		return err
	}
	if n != len(b) {
		return fmt.Errorf("写命令只送了 %d/%d 字节", n, len(b))
	}
	return nil
}

func (d *winUSB) Read(n int) ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	buf := make([]byte, n)
	got, err := d.transfer(pWinUsbReadPipe, d.dataIn, buf)
	if err != nil {
		return nil, err
	}
	return buf[:got], nil
}

// Serial reads the probe's USB serial number string.
func (d *winUSB) Serial() (string, error) {
	dev := make([]byte, 18)
	if _, err := d.getDescriptor(usbDeviceDescriptor, 0, 0, dev); err != nil {
		return "", err
	}
	idx := dev[16]
	if idx == 0 {
		return "", nil
	}
	buf := make([]byte, 255)
	n, err := d.getDescriptor(usbStringDescriptor, idx, 0x0409, buf)
	if err != nil {
		return "", err
	}
	if n < 2 {
		return "", nil
	}
	length := int(buf[0])
	if length > n {
		length = n
	}
	var u16 []uint16
	for i := 2; i+1 < length; i += 2 {
		u16 = append(u16, uint16(buf[i])|uint16(buf[i+1])<<8)
	}
	return syscall.UTF16ToString(u16), nil
}

func (d *winUSB) getDescriptor(typ, index byte, langID uint16, buf []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var moved uint32
	ok, _, e := pWinUsbGetDescriptor.Call(d.iface, uintptr(typ), uintptr(index), uintptr(langID),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&moved)))
	if ok == 0 {
		return 0, fmt.Errorf("WinUsb_GetDescriptor: %w", e)
	}
	return int(moved), nil
}

func (d *winUSB) closeHandles() {
	if d.iface != 0 {
		pWinUsbFree.Call(d.iface)
		d.iface = 0
	}
	if d.h != 0 {
		syscall.CloseHandle(d.h)
		d.h = 0
	}
}

func (d *winUSB) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closeHandles()
	if d.event != 0 {
		syscall.CloseHandle(d.event)
		d.event = 0
	}
	return nil
}
