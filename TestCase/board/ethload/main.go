// Command ethload is T4-11: the fixture's Ethernet at full rate on a real
// board, first alone, then with every other session the fixture can run on its
// own going at the same time; and the longest time the superloop left Ethernet
// unserviced while it did.
// Criteria: HOW-TO-RUN-PORTTOOL-TESTS.md 「T4-11」 (decision 254).
//
//	go run ./TestCase/board/ethload --port COM3 [--secs 6] [--min 9]
//
// The board needs fixture 0.19.0 or later (eth_wait_max_us in the eth frame) and an
// Ethernet cable to the PC's network with DHCP. Close the panel first: it
// holds the control port.
//
// Exit: 0 pass, 1 fail, 2 could not run.
package main

import (
	"flag"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"PortTool/src/ptboard"
	"PortTool/src/ptecho"
	"PortTool/src/ptproto"
	"PortTool/src/ptrate"
	"PortTool/src/ptspec"
	"PortTool/src/serialx"
)

var (
	port   = flag.String("port", "", "the board's control port (RS232), e.g. COM3")
	secs   = flag.Float64("secs", 6, "seconds each direction is measured, after one second of warm-up")
	minMB  = flag.Float64("min", specMB("eth.down.rate_min"), "lowest rate that passes, MB/s (1 MB = 1048576 B); default from the port spec table (eth.down.rate_min); 100 Mbit/s carries about 11.3 of TCP payload")
	maxGap = flag.Uint64("max-wait-us", specUint("eth.wait_max_us"), "longest time Ethernet may go unserviced, µs; default from the port spec table (eth.wait_max_us): 32 Rx descriptors hold about 4 ms at full rate")
	settle = flag.Duration("settle", 12*time.Second, "pause before a download that follows an upload or echo: over Wi-Fi one measured within ~10 s reads low (PORTTOOL-FLOW B.9); 0 on a wired link")
)

// others are the sessions that run without a PC peer or an operator. Each is
// a "pt.start" argument. rs485 runs with nobody answering: what matters here
// is what it costs the superloop, not its verdict.
var others = []string{
	"din period=200",
	"dout mode=blink period=200",
	"relay mode=hold",
	"ain period=200",
	"aout mv=1:1000,2:2000 period=200",
	"temp period=500",
	"rs485 period=200",
	"can mode=loopback period=200",
	"knx mode=loopback period=500",
	"usb mode=echo period=500",
	"sd period=500",
	"sdram wait=1000 period=500",
}

const mib = 1048576.0

type rates struct {
	down, up, echo float64 // MB/s
	lost, bad      uint64  // echo packets
	ethWaitUS      uint64  // longest time Ethernet went unserviced, any measured frame
}

// frames keeps the eth frames of the running session.
type frames struct {
	mu   sync.Mutex
	list []ptproto.Frame
}

func (f *frames) add(fr ptproto.Frame) {
	f.mu.Lock()
	f.list = append(f.list, fr)
	f.mu.Unlock()
}

func (f *frames) reset() {
	f.mu.Lock()
	f.list = nil
	f.mu.Unlock()
}

func (f *frames) snapshot() []ptproto.Frame {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ptproto.Frame(nil), f.list...)
}

func field(fr ptproto.Frame, k string) (uint64, bool) {
	v, ok := ptproto.Get(fr.Fields, k)
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseUint(v, 10, 64)
	return n, err == nil
}

func main() {
	flag.Parse()
	os.Exit(run())
}

func run() int {
	if *port == "" {
		fmt.Println("usage: go run ./TestCase/board/ethload --port COMx")
		return 2
	}
	sp, err := serialx.Open(*port, serialx.DefaultBaud)
	if err != nil {
		fmt.Printf("cannot open %s: %v (close the panel; it holds the control port)\n", *port, err)
		return 2
	}
	b := ptboard.New(sp, 0)
	defer b.Close()

	lines, err := b.Send("pt.id", ptboard.ExpectOne, 3*time.Second)
	if err != nil {
		fmt.Printf("the board does not answer pt.id: %v\n", err)
		return 2
	}
	fmt.Printf("board: %s\n", strings.Join(lines, " "))

	var fr frames
	events, stop := b.Subscribe(1024)
	defer stop()
	go func() {
		for ev := range events {
			if ev.Kind == ptproto.LineFrame && ev.Frame.Port == "eth" {
				fr.add(ev.Frame)
			}
		}
	}()

	send := func(cmd string) error {
		_, err := b.Send(cmd, ptboard.ExpectFor(cmd), ptboard.TimeoutFor(cmd))
		return err
	}
	_ = send("pt.stop all")

	alone, err := round(b, &fr, send)
	if err != nil {
		fmt.Println("could not measure:", err)
		return 2
	}
	report("eth alone", alone)

	for _, o := range others {
		if err := send("pt.start " + o); err != nil {
			fmt.Printf("  note: pt.start %s: %v\n", o, err)
		}
	}
	time.Sleep(*settle)
	busy, err := round(b, &fr, send)
	_ = send("pt.stop all")
	if err != nil {
		fmt.Println("could not measure:", err)
		return 2
	}
	report(fmt.Sprintf("eth + %d other sessions", len(others)), busy)

	fails := 0
	check := func(ok bool, what string) {
		if ok {
			fmt.Println("PASS ", what)
		} else {
			fmt.Println("FAIL ", what)
			fails++
		}
	}
	for _, r := range []struct {
		name string
		v    rates
	}{{"alone", alone}, {"with the other sessions", busy}} {
		check(r.v.down >= *minMB, fmt.Sprintf("%s: download %.2f MB/s >= %.1f", r.name, r.v.down, *minMB))
		check(r.v.up >= *minMB, fmt.Sprintf("%s: upload %.2f MB/s >= %.1f", r.name, r.v.up, *minMB))
		check(r.v.echo >= *minMB, fmt.Sprintf("%s: echo %.2f MB/s each way >= %.1f", r.name, r.v.echo, *minMB))
		check(r.v.lost == 0 && r.v.bad == 0, fmt.Sprintf("%s: echo lost %d, bad %d", r.name, r.v.lost, r.v.bad))
		check(r.v.ethWaitUS > 0 && r.v.ethWaitUS <= *maxGap, fmt.Sprintf("%s: Ethernet unserviced at most %d µs <= %d (0 = the board does not report it: fixture before 0.19.0)", r.name, r.v.ethWaitUS, *maxGap))
	}
	if fails > 0 {
		fmt.Printf("\nFAIL - %d check(s)\n", fails)
		return 1
	}
	fmt.Println("\nPASS - every check held")
	return 0
}

func report(label string, r rates) {
	fmt.Printf("%-28s download %5.2f  upload %5.2f  echo %5.2f MB/s each way  lost %d  bad %d  Ethernet unserviced at most %d µs\n",
		label, r.down, r.up, r.echo, r.lost, r.bad, r.ethWaitUS)
}

// round measures download, upload and echo, one session each.
func round(b *ptboard.Board, fr *frames, send func(string) error) (rates, error) {
	var r rates
	var err error
	if r.down, err = measure(fr, send, "sink", &r); err != nil {
		return r, err
	}
	if r.up, err = measure(fr, send, "source", &r); err != nil {
		return r, err
	}
	if r.echo, err = measure(fr, send, "mirror", &r); err != nil {
		return r, err
	}
	return r, nil
}

// measure runs one eth session in mode and returns its rate in MB/s: from the
// board's own byte counts for sink / source, from what came back for mirror.
func measure(fr *frames, send func(string) error, mode string, r *rates) (float64, error) {
	_ = send("pt.stop eth")
	fr.reset()
	if err := send("pt.start eth mode=" + mode + " port=5000 ip=dhcp period=250"); err != nil {
		return 0, fmt.Errorf("pt.start eth: %w", err)
	}
	defer func() { _ = send("pt.stop eth") }()

	ip := ""
	for deadline := time.Now().Add(20 * time.Second); ip == "" && time.Now().Before(deadline); {
		for _, f := range fr.snapshot() {
			if v, ok := ptproto.Get(f.Fields, "ip"); ok && v != "0.0.0.0" && net.ParseIP(v) != nil {
				ip = v
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if ip == "" {
		return 0, fmt.Errorf("the board has no address after 20 s (cable, DHCP?)")
	}
	// Dialled again until it answers: a board fresh from reset may not answer
	// a connect for a few seconds after it has its address (the executor's
	// peer plan retries the same way, src/ptseq/peer.go).
	var conn net.Conn
	var err error
	for deadline := time.Now().Add(20 * time.Second); ; {
		conn, err = net.DialTimeout("tcp", net.JoinHostPort(ip, "5000"), 2*time.Second)
		if err == nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if err != nil {
		return 0, fmt.Errorf("connect %s: %w", ip, err)
	}
	peer := ptecho.New("eth", conn, nil)
	defer peer.Stop()

	switch mode {
	case "sink":
		stopPush := peer.Push(nil, nil)
		defer stopPush()
	case "source":
		peer.SetDrain(true)
	case "mirror":
		peer.StartFlood(ptecho.FloodTCP)
	}

	startIdx := len(fr.snapshot()) // the warm-up starts here, for ptrate.WindowKbit below
	time.Sleep(time.Second)        // warm-up: TCP opens its window
	winIdx := len(fr.snapshot())
	time.Sleep(time.Duration(*secs * float64(time.Second)))
	all := fr.snapshot()
	win := all[winIdx:] // window only: the Ethernet-unserviced figure

	var modeMax uint64
	for _, f := range win {
		if v, ok := field(f, "eth_wait_max_us"); ok && v > modeMax {
			modeMax = v
		}
	}
	if modeMax > r.ethWaitUS {
		r.ethWaitUS = modeMax
	}
	fmt.Printf("  mode=%-6s Ethernet unserviced at most %d µs\n", mode, modeMax)

	if mode == "mirror" {
		st, _ := peer.StopFlood(2 * time.Second)
		r.lost, r.bad = st.Lost, st.Bad
		return float64(st.Kbps) * 1000 / 8 / mib, nil
	}
	counter := "rx_bytes"
	if mode == "source" {
		counter = "tx_bytes"
	}
	// Rate over warm-up + window by the one shared measurement
	// (ptrate.WindowKbit), so T4-11 and the plan steps read the same rate on a
	// link (decision 254). It drops the slow start inside the warm-up itself.
	samples := make([]ptrate.Sample, 0, len(all)-startIdx)
	for _, f := range all[startIdx:] {
		if v, ok := field(f, counter); ok {
			samples = append(samples, ptrate.Sample{Tick: f.Tick, Bytes: v})
		}
	}
	kbps, ok := ptrate.WindowKbit(samples, time.Second, time.Duration(*secs*float64(time.Second)))
	if !ok {
		return 0, fmt.Errorf("mode=%s: not enough frames in %.0f s to measure", mode, *secs)
	}
	return float64(kbps) * 1000 / 8 / mib, nil
}

// specMB is a kbit/s spec in MB/s (1 MB = 1048576 B), the unit this program
// prints (decision 253); specUint is a spec's number as is. Both read the port
// spec table, so this test and the plans judge by the same number (decision 255).
func specMB(key string) float64 {
	v, err := strconv.ParseFloat(ptspec.Limit(key), 64)
	if err != nil {
		panic(key + ": " + err.Error())
	}
	return v * 1000 / 8 / 1048576
}

func specUint(key string) uint64 {
	v, err := strconv.ParseUint(ptspec.Limit(key), 10, 64)
	if err != nil {
		panic(key + ": " + err.Error())
	}
	return v
}
