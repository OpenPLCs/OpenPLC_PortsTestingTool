package knxip

// Bench: a scripted interface on 127.0.0.1 that answers CONNECT, acknowledges
// tunnelling requests and sends one indication. It does not see a real
// interface's timing or KNX IP Secure; the real 732 and HDL devices on the
// office network were checked by hand (decision 221).

import (
	"encoding/binary"
	"encoding/hex"
	"net"
	"testing"
	"time"

	"PortTool/src/knxusb"
)

// The description a real KNX IP Interface 732 answered (2026-12-09), and the
// same with a secured-service-families DIB naming tunnelling.
func TestDIBs(t *testing.T) {
	b, _ := hex.DecodeString("3601" + "02009001000000c50105b98fe000170c00246d02e551" +
		hex.EncodeToString(append([]byte("KNX IP Interface 732 secure"), 0, 0, 0)) + "0802" + "020203020402")
	var d Device
	readDIBs(&d, b)
	if d.Name != "KNX IP Interface 732 secure" || d.IA != "9.0.1" || !d.Tunnel || d.Secure || d.MAC != "00:24:6d:02:e5:51" {
		t.Errorf("732: %+v", d)
	}
	readDIBs(&d, []byte{0x04, dibSecuredSvc, familyTunnelling, 0x01})
	if !d.Secure {
		t.Error("a secured tunnelling family was not seen")
	}
}

func fakeInterface(t *testing.T, refuse byte) (*net.UDPConn, chan []byte) {
	t.Helper()
	return fakeInterfaceAck(t, refuse, true)
}

// fakeInterfaceAck is fakeInterface that, with ack false, never acknowledges a
// tunnelling request.
func fakeInterfaceAck(t *testing.T, refuse byte, ack bool) (*net.UDPConn, chan []byte) {
	t.Helper()
	srv, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	got := make(chan []byte, 16)
	go func() {
		buf := make([]byte, 1024)
		for {
			n, from, err := srv.ReadFromUDP(buf)
			if err != nil {
				return
			}
			svc, body, err := parseHeader(buf[:n])
			if err != nil {
				continue
			}
			switch svc {
			case svcConnectReq:
				res := header(svcConnectRes, 2+8+4)
				res = append(res, 7, refuse)
				res = append(res, hpai(srv.LocalAddr().(*net.UDPAddr))...)
				res = append(res, 4, connTunnel, 0x90, 0x02)
				_, _ = srv.WriteToUDP(res, from)
				if refuse != 0 {
					continue
				}
				// One indication: 9.0.12 writes 0C A1 to 7/5/4.
				cemi := []byte{0x29, 0x00, 0xBC, 0xE0, 0x90, 0x0C, 0x3D, 0x04, 0x03, 0x00, 0x80, 0x0C, 0xA1}
				ind := append(header(svcTunnelReq, 4+len(cemi)), 4, 7, 0, 0)
				_, _ = srv.WriteToUDP(append(ind, cemi...), from)
			case svcTunnelReq:
				got <- append([]byte(nil), body...)
				if !ack {
					continue
				}
				_, _ = srv.WriteToUDP(append(header(svcTunnelAck, 4), 4, 7, body[2], 0), from)
			case svcTunnelAck:
				got <- append([]byte{0xAC}, body...)
			case svcDisconnectReq:
				got <- []byte{0xDC}
			}
		}
	}()
	return srv, got
}

func TestTunnel(t *testing.T) {
	srv, got := fakeInterface(t, 0)
	tn, err := Dial(srv.LocalAddr().String(), "fake")
	if err != nil {
		t.Fatal(err)
	}
	if tn.EMI() != "KNXnet/IP 9.0.2" {
		t.Errorf("EMI %q", tn.EMI())
	}
	select {
	case ev := <-tn.Events():
		if ev.Kind != knxusb.KindInd || ev.T.DstText() != "7/5/4" || ev.T.Value() != "0C A1" {
			t.Errorf("indication %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no indication")
	}
	if b := <-got; b[0] != 0xAC || b[2] != 7 || b[3] != 0 {
		t.Errorf("the indication was not acknowledged right: % X", b)
	}
	if err := tn.Send(knxusb.GroupWrite(0, 0x0A03, 1)); err != nil {
		t.Fatal(err)
	}
	b := <-got
	if b[1] != 7 || b[2] != 0 || b[4] != 0x11 || binary.BigEndian.Uint16(b[10:]) != 0x0A03 {
		t.Errorf("tunnelling request % X", b)
	}
	if err := tn.Send(knxusb.GroupWrite(0, 0x0A03, 0)); err != nil {
		t.Fatal(err)
	}
	if b := <-got; b[2] != 1 {
		t.Errorf("the second request has sequence %d, want 1", b[2])
	}
	_ = tn.Close()
	if b := <-got; b[0] != 0xDC {
		t.Errorf("no disconnect: % X", b)
	}
	if _, ok := <-tn.Events(); ok {
		t.Error("events still open after Close")
	}
}

func TestTunnelRefused(t *testing.T) {
	srv, _ := fakeInterface(t, statusNoMoreConns)
	_, err := Dial(srv.LocalAddr().String(), "fake")
	ce, ok := err.(ConnectError)
	if !ok || !ce.Busy() {
		t.Fatalf("got %v, want a busy refusal", err)
	}
}

// A telegram the interface never acknowledges drops the tunnel with a
// DISCONNECT, so the interface frees it at once rather than after its timeout
// and the KNX window's next try is not refused as busy.
func TestTunnelNoAckDisconnects(t *testing.T) {
	srv, got := fakeInterfaceAck(t, 0, false)
	tn, err := Dial(srv.LocalAddr().String(), "fake")
	if err != nil {
		t.Fatal(err)
	}
	if err := tn.Send(knxusb.GroupWrite(0, 0x0A03, 1)); err == nil {
		t.Fatal("an unacknowledged send reported success")
	}
	disc := false
	for !disc {
		select {
		case b := <-got:
			disc = b[0] == 0xDC
		case <-time.After(2 * time.Second):
			t.Fatal("no disconnect after the unacknowledged send")
		}
	}
	for range tn.Events() {
	}
}
