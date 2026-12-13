// Package knxip finds KNXnet/IP interfaces on the local networks and opens a
// tunnelling connection to one (decision 221, PORTTOOL-FLOW.md C.3.6 "KNX 接口"):
// the same link-layer tunnel ETS uses, so this PC hears the bus and can send
// on it. KNX IP Secure is recognised, not spoken.
//
// Frames: KNXnet/IP core (search, description, connect, connection state,
// disconnect) and tunnelling (TUNNELING_REQUEST / ACK carrying cEMI), as in
// the KNX standard volume 3/8; the cEMI body is read and written by knxusb.
package knxip

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Port is the KNXnet/IP port; Multicast the system setup multicast address.
const (
	Port      = 3671
	Multicast = "224.0.23.12"
)

// Service types.
const (
	svcSearchReq      = 0x0201
	svcSearchRes      = 0x0202
	svcDescReq        = 0x0203
	svcDescRes        = 0x0204
	svcConnectReq     = 0x0205
	svcConnectRes     = 0x0206
	svcStateReq       = 0x0207
	svcStateRes       = 0x0208
	svcDisconnectReq  = 0x0209
	svcDisconnectRes  = 0x020A
	svcTunnelReq      = 0x0420
	svcTunnelAck      = 0x0421
	headerLen         = 6
	protocolVersion   = 0x10
	dibDeviceInfo     = 0x01
	dibSuppSvc        = 0x02
	dibSecuredSvc     = 0x06
	familyTunnelling  = 0x04
	familySecurity    = 0x09
	connTunnel        = 0x04
	tunnelLinkLayer   = 0x02
	heartbeatEvery    = 60 * time.Second
	heartbeatWait     = 10 * time.Second
	ackWait           = time.Second
	descriptionWait   = 1500 * time.Millisecond
	connectWait       = 3 * time.Second
	statusNoError     = 0x00
	statusConnType    = 0x22
	statusConnOption  = 0x23
	statusNoMoreConns = 0x24
)

// RefuseReal makes Discover find nothing and Dial refuse, so the PortTool test
// instance never touches a real installation (decision 214).
var RefuseReal bool

var errRefused = errors.New("the test instance does not use real KNXnet/IP interfaces")

// Device is one KNXnet/IP interface as found on the network.
type Device struct {
	Name      string `json:"name"`
	Addr      string `json:"addr"`  // ip:port its control endpoint answers on
	Local     string `json:"local"` // this PC's address on the network that found it
	IA        string `json:"ia"`    // KNX individual address, area.line.device
	MAC       string `json:"mac,omitempty"`
	Tunnel    bool   `json:"tunnel"`     // offers tunnelling
	Secure    bool   `json:"secure"`     // tunnelling needs KNX IP Secure
	SecureCap bool   `json:"secure_cap"` // can do KNX IP Secure (on or off)
}

// Label is how the device reads in a list: name, address, individual address.
func (d Device) Label() string {
	l := fmt.Sprintf("%s · %s · %s", d.Name, strings.TrimSuffix(d.Addr, ":"+strconv.Itoa(Port)), d.IA)
	if d.Secure {
		l += " · Secure"
	}
	return l
}

func header(svc uint16, body int) []byte {
	b := make([]byte, headerLen, headerLen+body)
	b[0], b[1] = headerLen, protocolVersion
	binary.BigEndian.PutUint16(b[2:], svc)
	binary.BigEndian.PutUint16(b[4:], uint16(headerLen+body))
	return b
}

// hpai is a UDP host protocol address information block for addr.
func hpai(addr *net.UDPAddr) []byte {
	b := []byte{8, 0x01, 0, 0, 0, 0, 0, 0}
	if ip4 := addr.IP.To4(); ip4 != nil {
		copy(b[2:6], ip4)
	}
	binary.BigEndian.PutUint16(b[6:], uint16(addr.Port))
	return b
}

// parseHeader checks a frame's header and returns its service and body.
func parseHeader(b []byte) (uint16, []byte, error) {
	if len(b) < headerLen || b[0] != headerLen || b[1] != protocolVersion {
		return 0, nil, errors.New("not a KNXnet/IP frame")
	}
	n := int(binary.BigEndian.Uint16(b[4:]))
	if n < headerLen || n > len(b) {
		return 0, nil, errors.New("KNXnet/IP frame length wrong")
	}
	return binary.BigEndian.Uint16(b[2:]), b[headerLen:n], nil
}

func iaText(v uint16) string { return fmt.Sprintf("%d.%d.%d", v>>12, (v>>8)&0x0F, v&0xFF) }

// readDIBs fills d from a run of description information blocks.
func readDIBs(d *Device, b []byte) {
	for len(b) >= 2 {
		n := int(b[0])
		if n < 2 || n > len(b) {
			return
		}
		body := b[2:n]
		switch b[1] {
		case dibDeviceInfo:
			if len(body) >= 52 {
				d.IA = iaText(binary.BigEndian.Uint16(body[2:]))
				d.MAC = net.HardwareAddr(body[16:22]).String()
				d.Name = strings.TrimRight(string(body[22:52]), "\x00 ")
			}
		case dibSuppSvc:
			for i := 0; i+1 < len(body); i += 2 {
				switch body[i] {
				case familyTunnelling:
					d.Tunnel = true
				case familySecurity:
					d.SecureCap = true
				}
			}
		case dibSecuredSvc:
			for i := 0; i+1 < len(body); i += 2 {
				if body[i] == familyTunnelling {
					d.Secure = true
				}
			}
		}
		b = b[n:]
	}
}

// localIPv4s are this PC's IPv4 addresses on interfaces that are up and can multicast.
func localIPv4s() []net.IP {
	var out []net.IP
	ifs, _ := net.Interfaces()
	for _, it := range ifs {
		if it.Flags&net.FlagUp == 0 || it.Flags&net.FlagLoopback != 0 || it.Flags&net.FlagMulticast == 0 {
			continue
		}
		addrs, _ := it.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil {
				out = append(out, n.IP.To4())
			}
		}
	}
	return out
}

// SearchWindow is how long a search listens; the request goes out again every
// SearchEvery inside it, so a lost answer costs one repeat, not the interface
// (decisions 239, 240).
const (
	SearchWindow = 6 * time.Second
	SearchEvery  = 2 * time.Second // three searches a window (decision 250)
)

// Discover searches every IPv4 network for KNXnet/IP interfaces (SEARCH_REQUEST
// to the KNX multicast address, from each local address), describes each one
// that answers, and returns them all when the search window is over.
func Discover() ([]Device, error) {
	var out []Device
	err := DiscoverEach(nil, func(d Device) { out = append(out, d) })
	return out, err
}

// DiscoverEach is Discover reporting as it goes: found runs (one at a time)
// for each interface the moment its description is read, so a list can show
// it at once. extra are addresses (ip or ip:port) also asked directly - the
// remembered interface, on a network that does not carry the multicast. It
// returns when the window is over and every description has been tried.
func DiscoverEach(extra []string, found func(Device)) error {
	if RefuseReal {
		return nil
	}
	ips := localIPv4s()
	if len(ips) == 0 && len(extra) == 0 {
		return errors.New("no IPv4 network is up")
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	seen := map[string]bool{}
	// report describes one control endpoint (three tries) and hands it on, once.
	report := func(d Device, ctl *net.UDPAddr) {
		mu.Lock()
		if seen[ctl.String()] {
			mu.Unlock()
			return
		}
		seen[ctl.String()] = true
		mu.Unlock()
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = describe(&d, ctl)
			if d.Name == "" && d.IA == "" {
				// Never described and nothing from the search either: not an interface we can show.
				mu.Lock()
				delete(seen, ctl.String())
				mu.Unlock()
				return
			}
			mu.Lock()
			defer mu.Unlock()
			found(d)
		}()
	}
	for _, a := range extra {
		if !strings.Contains(a, ":") {
			a += ":" + strconv.Itoa(Port)
		}
		if ctl, err := net.ResolveUDPAddr("udp4", a); err == nil {
			report(Device{Addr: ctl.String()}, ctl)
		}
	}
	var opened int
	var lastErr error
	for _, ip := range ips {
		c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip})
		if err != nil {
			lastErr = err
			continue
		}
		opened++
		local := c.LocalAddr().(*net.UDPAddr)
		req := append(header(svcSearchReq, 8), hpai(local)...)
		wg.Add(2)
		go func() { // the search, again every SearchEvery
			defer wg.Done()
			for t := time.Duration(0); t < SearchWindow; t += SearchEvery {
				_, _ = c.WriteToUDP(req, &net.UDPAddr{IP: net.ParseIP(Multicast), Port: Port})
				time.Sleep(SearchEvery)
			}
		}()
		go func() { // the answers, until the window is over
			defer wg.Done()
			defer c.Close()
			buf := make([]byte, 1024)
			_ = c.SetReadDeadline(time.Now().Add(SearchWindow))
			for {
				n, from, err := c.ReadFromUDP(buf)
				if err != nil {
					return
				}
				svc, body, err := parseHeader(buf[:n])
				if err != nil || svc != svcSearchRes || len(body) < 8 {
					continue
				}
				ctl := &net.UDPAddr{IP: net.IP(append([]byte(nil), body[2:6]...)), Port: int(binary.BigEndian.Uint16(body[6:8]))}
				if ctl.IP.IsUnspecified() {
					ctl.IP = from.IP // behind NAT, or it does not fill its own address in
				}
				if ctl.Port == 0 {
					ctl.Port = Port
				}
				d := Device{Addr: ctl.String(), Local: local.IP.String()}
				readDIBs(&d, body[8:])
				report(d, ctl)
			}
		}()
	}
	wg.Wait()
	if opened == 0 && len(extra) == 0 {
		return fmt.Errorf("no network could be searched: %v", lastErr)
	}
	return nil
}

// describe reads the device's description into d: secured service families
// appear only there, not in the search response.
func describe(d *Device, ctl *net.UDPAddr) error {
	// Asked up to three times, a second apart: answers get lost, but a gateway
	// asked too often may stop answering for a while (decisions 239, 248, 250).
	var err error
	for try := 0; try < 3; try++ {
		if try > 0 {
			time.Sleep(time.Second)
		}
		if err = describeOnce(d, ctl); err == nil {
			return nil
		}
	}
	return err
}

func describeOnce(d *Device, ctl *net.UDPAddr) error {
	c, err := net.DialUDP("udp4", nil, ctl)
	if err != nil {
		return err
	}
	defer c.Close()
	local := c.LocalAddr().(*net.UDPAddr)
	if _, err := c.Write(append(header(svcDescReq, 8), hpai(local)...)); err != nil {
		return err
	}
	_ = c.SetReadDeadline(time.Now().Add(descriptionWait))
	buf := make([]byte, 1024)
	for {
		n, err := c.Read(buf)
		if err != nil {
			return err
		}
		svc, body, err := parseHeader(buf[:n])
		if err == nil && svc == svcDescRes {
			readDIBs(d, body)
			return nil
		}
	}
}

// Describe reads one device's description by address (ip or ip:port).
func Describe(addr string) (Device, error) {
	if !strings.Contains(addr, ":") {
		addr += ":" + strconv.Itoa(Port)
	}
	ctl, err := net.ResolveUDPAddr("udp4", addr)
	if err != nil {
		return Device{}, err
	}
	d := Device{Addr: ctl.String()}
	return d, describe(&d, ctl)
}

// ConnectError is a refused CONNECT_REQUEST: Status is the interface's code.
type ConnectError struct{ Status byte }

func (e ConnectError) Error() string {
	switch e.Status {
	case statusNoMoreConns:
		return "the interface has no free tunnel (E_NO_MORE_CONNECTIONS)"
	case statusConnType:
		return "the interface does not offer this connection type (E_CONNECTION_TYPE)"
	case statusConnOption:
		return "the interface does not offer link-layer tunnelling (E_CONNECTION_OPTION)"
	}
	return fmt.Sprintf("the interface refused the connection (status 0x%02X)", e.Status)
}

// Busy reports a refusal for want of a free tunnel.
func (e ConnectError) Busy() bool { return e.Status == statusNoMoreConns }
