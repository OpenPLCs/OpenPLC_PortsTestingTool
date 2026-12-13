//go:build linux

package stlinkusb

// Linux: enumerate through /sys/bus/usb, then move bulk transfers with usbfs
// ioctls on /dev/bus/usb/<bus>/<dev>. No cgo, no libusb. Reading the ST-Link may
// need the usual udev rule for ST-Link access as a non-root user (ST ships one).

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

const supported = true

// usbdevfsBulk mirrors struct usbdevfs_bulktransfer.
type usbdevfsBulk struct {
	ep      uint32
	len     uint32
	timeout uint32 // milliseconds
	_       uint32 // padding before the pointer on 64-bit
	data    uintptr
}

// ioctl request codes are built the way the kernel's _IOxx macros do, using the
// Go struct size so 32- and 64-bit agree.
func iocDir(dir, typ, nr, size uintptr) uintptr {
	return (dir << 30) | (size << 16) | (typ << 8) | nr
}

var (
	usbdevfsBulkReq    = iocDir(3, 'U', 2, unsafe.Sizeof(usbdevfsBulk{}))
	usbdevfsClaimReq   = iocDir(2, 'U', 15, 4)
	usbdevfsReleaseReq = iocDir(2, 'U', 16, 4)
	// USBDEVFS_IOCTL wraps a per-interface ioctl; its sub-code USBDEVFS_DISCONNECT
	// detaches whatever kernel driver is bound to the interface.
	usbdevfsIoctlReq = iocDir(3, 'U', 18, unsafe.Sizeof(usbdevfsIoctl{}))
	usbDisconnect    = iocDir(0, 'U', 22, 0)
)

type usbdevfsIoctl struct {
	ifno      int32
	ioctlCode int32
	data      uintptr
}

type linuxEntry struct {
	devNode string
	intf    uint8
	cmdOut  uint8
	dataIn  uint8
	serial  string
}

// openers lists ST-Link interfaces from /sys/bus/usb/devices.
func openers() ([]func() (transport, error), error) {
	devs, err := filepath.Glob("/sys/bus/usb/devices/*")
	if err != nil {
		return nil, err
	}
	var out []func() (transport, error)
	for _, dir := range devs {
		vid := readHex(filepath.Join(dir, "idVendor"))
		pid := readHex(filepath.Join(dir, "idProduct"))
		if vid != stVID || !isStlinkPID(uint16(pid)) {
			continue
		}
		bus := readInt(filepath.Join(dir, "busnum"))
		dev := readInt(filepath.Join(dir, "devnum"))
		if bus == 0 || dev == 0 {
			continue
		}
		desc, err := os.ReadFile(filepath.Join(dir, "descriptors"))
		if err != nil {
			continue
		}
		intf, cmdOut, dataIn, ok := bulkEndpoints(desc)
		if !ok {
			continue
		}
		e := linuxEntry{
			devNode: fmt.Sprintf("/dev/bus/usb/%03d/%03d", bus, dev),
			intf:    intf, cmdOut: cmdOut, dataIn: dataIn,
			serial: strings.TrimSpace(readStr(filepath.Join(dir, "serial"))),
		}
		out = append(out, func() (transport, error) { return openUsbfs(e) })
	}
	return out, nil
}

// bulkEndpoints walks the USB descriptors and returns the first interface that
// has both a bulk OUT and a bulk IN endpoint (the ST-Link debug interface; its
// virtual COM ports are CDC, not bulk pairs).
func bulkEndpoints(desc []byte) (intf, cmdOut, dataIn uint8, ok bool) {
	var curIntf uint8
	var haveOut, haveIn bool
	var cOut, dIn uint8
	flush := func() bool {
		if haveOut && haveIn {
			intf, cmdOut, dataIn = curIntf, cOut, dIn
			return true
		}
		return false
	}
	for i := 0; i+1 < len(desc); {
		l := int(desc[i])
		if l < 2 || i+l > len(desc) {
			break
		}
		switch desc[i+1] {
		case 0x04: // interface
			if flush() {
				return intf, cmdOut, dataIn, true
			}
			curIntf = desc[i+2]
			haveOut, haveIn = false, false
		case 0x05: // endpoint
			if l >= 5 && desc[i+3]&0x03 == 0x02 { // bulk
				addr := desc[i+2]
				if addr&0x80 != 0 {
					if !haveIn || addr < dIn {
						dIn, haveIn = addr, true
					}
				} else {
					if !haveOut || addr < cOut {
						cOut, haveOut = addr, true
					}
				}
			}
		}
		i += l
	}
	if flush() {
		return intf, cmdOut, dataIn, true
	}
	return 0, 0, 0, false
}

// usbfs is one open ST-Link over usbfs.
type usbfs struct {
	fd      int
	intf    uint8
	cmdOut  uint8
	dataIn  uint8
	serial  string
}

func openUsbfs(e linuxEntry) (transport, error) {
	fd, err := unix.Open(e.devNode, unix.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("打开 %s 失败：%w", e.devNode, err)
	}
	d := &usbfs{fd: fd, intf: e.intf, cmdOut: e.cmdOut, dataIn: e.dataIn, serial: e.serial}
	// Detach a kernel driver if one is bound, then claim the interface.
	ioc := usbdevfsIoctl{ifno: int32(e.intf), ioctlCode: int32(usbDisconnect)}
	ioctl(fd, usbdevfsIoctlReq, uintptr(unsafe.Pointer(&ioc)))
	ifno := uint32(e.intf)
	if err := ioctl(fd, usbdevfsClaimReq, uintptr(unsafe.Pointer(&ifno))); err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("认领接口失败（可能被别的程序占着）：%w", err)
	}
	return d, nil
}

func (d *usbfs) bulk(ep uint8, buf []byte) (int, error) {
	bt := usbdevfsBulk{ep: uint32(ep), len: uint32(len(buf)), timeout: transferTimeoutMs}
	if len(buf) > 0 {
		bt.data = uintptr(unsafe.Pointer(&buf[0]))
	}
	r, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(d.fd), usbdevfsBulkReq, uintptr(unsafe.Pointer(&bt)))
	if errno != 0 {
		return 0, fmt.Errorf("USB 传输失败/超时：%w", errno)
	}
	return int(r), nil
}

const transferTimeoutMs = 800

func (d *usbfs) WriteCmd(b []byte) error {
	n, err := d.bulk(d.cmdOut, b)
	if err != nil {
		return err
	}
	if n != len(b) {
		return fmt.Errorf("写命令只送了 %d/%d 字节", n, len(b))
	}
	return nil
}

func (d *usbfs) Read(n int) ([]byte, error) {
	buf := make([]byte, n)
	got, err := d.bulk(d.dataIn|0x80, buf)
	if err != nil {
		return nil, err
	}
	return buf[:got], nil
}

// Serial returns the serial read from /sys during enumeration.
func (d *usbfs) Serial() (string, error) { return d.serial, nil }

func (d *usbfs) Close() error {
	ifno := uint32(d.intf)
	ioctl(d.fd, usbdevfsReleaseReq, uintptr(unsafe.Pointer(&ifno)))
	return unix.Close(d.fd)
}

func ioctl(fd int, req, arg uintptr) error {
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), req, arg); errno != 0 {
		return errno
	}
	return nil
}

func readStr(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func readHex(path string) int {
	v, _ := strconv.ParseInt(readStr(path), 16, 32)
	return int(v)
}

func readInt(path string) int {
	v, _ := strconv.Atoi(readStr(path))
	return v
}
