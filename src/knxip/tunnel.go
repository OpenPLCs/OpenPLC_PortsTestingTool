package knxip

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"PortTool/src/knxusb"
)

// Tunnel is an open link-layer tunnelling connection. It satisfies the KNX
// window's PC end (ptlib.KNXPeer) the same way a KNX USB interface does.
type Tunnel struct {
	name    string
	c       *net.UDPConn
	local   *net.UDPAddr
	channel byte
	ia      string // the individual address the interface gave this tunnel

	mu      sync.Mutex
	sendSeq byte
	recvSeq byte // the next sequence number expected from the interface
	acks    chan byte
	state   chan byte
	events  chan knxusb.Event
	closed  chan struct{}
	once    sync.Once
	sendMu  sync.Mutex
	evMu    sync.Mutex // held while events is written or closed
	dead    bool
}

// Dial opens a tunnel to the interface at addr (ip or ip:port). name labels it.
func Dial(addr, name string) (*Tunnel, error) {
	if RefuseReal {
		return nil, errRefused
	}
	if _, _, err := net.SplitHostPort(addr); err != nil {
		addr = net.JoinHostPort(addr, fmt.Sprint(Port))
	}
	ctl, err := net.ResolveUDPAddr("udp4", addr)
	if err != nil {
		return nil, err
	}
	c, err := net.DialUDP("udp4", nil, ctl)
	if err != nil {
		return nil, err
	}
	t := &Tunnel{name: name, c: c, local: c.LocalAddr().(*net.UDPAddr),
		acks: make(chan byte, 8), state: make(chan byte, 2), events: make(chan knxusb.Event, 256), closed: make(chan struct{})}
	h := hpai(t.local)
	req := header(svcConnectReq, 8+8+4)
	req = append(req, h...)
	req = append(req, h...)
	req = append(req, 4, connTunnel, tunnelLinkLayer, 0)
	if _, err := c.Write(req); err != nil {
		c.Close()
		return nil, err
	}
	_ = c.SetReadDeadline(time.Now().Add(connectWait))
	buf := make([]byte, 1024)
	for {
		n, err := c.Read(buf)
		if err != nil {
			c.Close()
			return nil, fmt.Errorf("the interface did not answer the connect request: %v", err)
		}
		svc, body, err := parseHeader(buf[:n])
		if err != nil || svc != svcConnectRes || len(body) < 2 {
			continue
		}
		if body[1] != statusNoError {
			c.Close()
			return nil, ConnectError{Status: body[1]}
		}
		t.channel = body[0]
		// CRD after the data endpoint: length, type, individual address.
		if len(body) >= 2+8+4 {
			t.ia = iaText(binary.BigEndian.Uint16(body[2+8+2:]))
		}
		break
	}
	_ = c.SetReadDeadline(time.Time{})
	go t.read()
	go t.heartbeat()
	return t, nil
}

// Name is the label it was opened under.
func (t *Tunnel) Name() string { return t.name }

// EMI says what carries the frames, with the tunnel's own address.
func (t *Tunnel) EMI() string {
	if t.ia != "" {
		return "KNXnet/IP " + t.ia
	}
	return "KNXnet/IP"
}

// Events carries L_Data.ind and L_Data.con; closed when the tunnel goes down.
func (t *Tunnel) Events() <-chan knxusb.Event { return t.events }

func (t *Tunnel) connHeader(svc uint16, seq byte, body int) []byte {
	b := header(svc, 4+body)
	return append(b, 4, t.channel, seq, 0)
}

// Send puts one telegram on the bus as a cEMI L_Data.req; the interface
// confirms with an L_Data.con on Events.
func (t *Tunnel) Send(tg knxusb.Telegram) error {
	cemi, err := knxusb.EncodeReq(knxusb.CEMI, tg)
	if err != nil {
		return err
	}
	t.sendMu.Lock()
	defer t.sendMu.Unlock()
	t.mu.Lock()
	seq := t.sendSeq
	t.mu.Unlock()
	frame := append(t.connHeader(svcTunnelReq, seq, len(cemi)), cemi...)
	// One repeat when the acknowledge does not come (KNXnet/IP tunnelling).
	for try := 0; try < 2; try++ {
		if _, err := t.c.Write(frame); err != nil {
			return err
		}
		timer := time.NewTimer(ackWait)
	wait:
		for {
			select {
			case got := <-t.acks:
				if got != seq {
					continue
				}
				timer.Stop()
				t.mu.Lock()
				t.sendSeq++
				t.mu.Unlock()
				return nil
			case <-timer.C:
				break wait
			case <-t.closed:
				timer.Stop()
				return errors.New("the KNXnet/IP tunnel is closed")
			}
		}
	}
	// Disconnect rather than just drop: an interface has few tunnels, and one
	// left behind stays taken until its own timeout (KNXnet/IP: 120 s), so
	// the window's next try would find it busy.
	_ = t.Close()
	return errors.New("the interface did not acknowledge the telegram; the tunnel is dropped")
}

func (t *Tunnel) read() {
	buf := make([]byte, 1024)
	defer t.drop()
	for {
		n, err := t.c.Read(buf)
		if err != nil {
			return
		}
		svc, body, err := parseHeader(buf[:n])
		if err != nil {
			continue
		}
		switch svc {
		case svcTunnelReq:
			if len(body) < 4 || body[1] != t.channel {
				continue
			}
			seq := body[2]
			// Always acknowledge; a repeat of the last one is not passed on twice.
			_, _ = t.c.Write(t.connHeader(svcTunnelAck, seq, 0))
			t.mu.Lock()
			fresh := seq == t.recvSeq
			if fresh {
				t.recvSeq++
			}
			t.mu.Unlock()
			if !fresh {
				continue
			}
			if ev, ok, err := knxusb.DecodeLData(knxusb.CEMI, body[4:]); err == nil && ok {
				t.evMu.Lock()
				if !t.dead {
					select {
					case t.events <- ev:
					default: // the window is not reading; drop rather than stall the ACKs
					}
				}
				t.evMu.Unlock()
			}
		case svcTunnelAck:
			if len(body) >= 4 && body[1] == t.channel {
				select {
				case t.acks <- body[2]:
				default:
				}
			}
		case svcStateRes:
			if len(body) >= 2 && body[0] == t.channel {
				select {
				case t.state <- body[1]:
				default:
				}
			}
		case svcDisconnectReq:
			if len(body) >= 1 && body[0] == t.channel {
				res := append(header(svcDisconnectRes, 2), t.channel, 0)
				_, _ = t.c.Write(res)
				return
			}
		}
	}
}

// heartbeat asks for the connection state every 60 s; three unanswered asks
// in a row drop the tunnel (KNXnet/IP core: CONNECTIONSTATE_REQUEST).
func (t *Tunnel) heartbeat() {
	tick := time.NewTicker(heartbeatEvery)
	defer tick.Stop()
	for {
		select {
		case <-t.closed:
			return
		case <-tick.C:
		}
		ok := false
		for try := 0; try < 3 && !ok; try++ {
			req := append(header(svcStateReq, 2+8), t.channel, 0)
			req = append(req, hpai(t.local)...)
			if _, err := t.c.Write(req); err != nil {
				break
			}
			select {
			case st := <-t.state:
				ok = st == statusNoError
				if !ok {
					try = 3
				}
			case <-time.After(heartbeatWait):
			case <-t.closed:
				return
			}
		}
		if !ok {
			t.drop()
			return
		}
	}
}

// drop ends the tunnel from this side's view: Events closes, nothing more is sent.
func (t *Tunnel) drop() {
	t.once.Do(func() {
		close(t.closed)
		_ = t.c.Close()
		t.evMu.Lock()
		t.dead = true
		close(t.events)
		t.evMu.Unlock()
	})
}

// Close disconnects politely and lets go of the socket.
func (t *Tunnel) Close() error {
	select {
	case <-t.closed:
		return nil
	default:
	}
	req := append(header(svcDisconnectReq, 2+8), t.channel, 0)
	req = append(req, hpai(t.local)...)
	_, _ = t.c.Write(req)
	time.Sleep(50 * time.Millisecond)
	t.drop()
	return nil
}
