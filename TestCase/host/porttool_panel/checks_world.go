package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"PortTool/src/ptecho"
	"PortTool/src/ptproto"
	"PortTool/src/simboard"
)

// checkWorld drives the panel through what a person does on the bench - power
// the board off and on, pull and plug the ST-Link, refresh the page, swap the
// board, put older or no firmware on it, flash it, plug a second ST-Link, cut
// the KNX bus, a noisy KNX line - by editing the simulated world (decision 229)
// the test instance and the simulated board follow. Every scenario the user
// met on the real board (2026-12-09) is here; a new one is added here first,
// so it can never again pass the simulated tests and fail on the bench.
func checkWorld(p *Page, exe string) {
	Section("the simulated world: power, ST-Links, firmware, KNX bus (decision 229)")

	dd, err := os.MkdirTemp("", "porttool-world-")
	if err != nil {
		check(false, "a data dir for the world panel", err.Error())
		return
	}
	worldFile := filepath.Join(dd, "world.json")
	on, off := true, false
	w := simboard.World{
		Board:  simboard.WorldBoard{Power: &on},
		Probes: []simboard.WorldProbe{{SN: "FAKEMATCH", On: "board"}},
	}
	save := func() {
		b, _ := json.MarshalIndent(w, "", " ")
		tmp := worldFile + ".tmp"
		_ = os.WriteFile(tmp, b, 0o644)
		_ = os.Rename(tmp, worldFile)
	}
	// The panel's fake flash rewrites the file: read it back before a change.
	load := func() {
		if b, err := os.ReadFile(worldFile); err == nil {
			var nw simboard.World // fresh: a field the file leaves out is unset
			if json.Unmarshal(b, &nw) == nil {
				w = nw
			}
		}
	}
	set := func(f func()) { load(); f(); save() }
	save()

	// The panel offers a flash only when it ships an image; this one is never
	// written anywhere (the fake flash only rewrites the world), it gives the
	// shipped version: the simulated board's own.
	ver := simVersion()
	if !check(ver != "", "WT the simulated board says its version", ver) {
		return
	}
	img := filepath.Join(filepath.Dir(exe), "openplc_fixture_"+ver+".hex")
	_ = os.WriteFile(img, []byte(":00000001FF\n"), 0o644)
	defer os.Remove(img)

	savedDD := panelDataDir
	panelDataDir = dd
	panelExtraEnv = []string{simboard.WorldEnv + "=" + worldFile}
	defer func() {
		panelExtraEnv = nil
		panelDataDir = savedDD
		_ = os.RemoveAll(dd)
	}()
	proc, base, _ := startPanel(exe)
	defer func() { p.Goto("about:blank"); stopPanel(proc) }()
	p.Goto(base + "/index.html")
	p.WaitSel("#connzone", 10000)

	api := func(path, body string) J {
		return p.Eval("([u, b]) => fetch(u,{method:'POST',headers:{'Content-Type':'application/json'},body:b}).then(r=>r.json())",
			[]string{path, body})
	}
	api("/api/stations/set", `{"n":1,"control":"sim"}`)
	api("/api/stlink/select", `{"n":1,"sn":"FAKEMATCH"}`)
	p.View("rd")

	// What the page shows, for a failure's detail.
	snap := func() string {
		return cut(p.Eval(`() => JSON.stringify({s1: (document.querySelector('#rdstep1')||{}).innerText, s2: (document.querySelector('#rdstep2')||{}).innerText,
			s3: ((document.querySelector('#rdstep3')||{}).innerText||'').slice(0,160), head: (document.querySelector('header [data-fwhead]')||{}).innerText||'',
			connected: !!state.connected, fw: state.firmware})`).S(), 600)
	}
	// await waits for a page condition; a miss is a failure with what the page showed.
	await := func(cond string, ms int, what string) bool {
		if try(func() { p.WaitFunc(cond, nil, ms) }) == nil {
			return check(true, what)
		}
		return check(false, what, snap())
	}
	const onJS = `() => !document.querySelector('#rdstep1 [data-rdoffline]') && state.connected &&
		document.querySelectorAll('#rdstep2 #ctlrow .crow').length === 1 && document.querySelectorAll('#rdstep3 #connrows .crow').length >= 4`
	offJS := func(word string) string {
		return `() => !!document.querySelector('#rdstep1 [data-rdoffline]') && !state.connected &&
			(document.querySelector('#rdstep2')||{}).innerText.includes('先完成第') && (document.querySelector('#rdstep1')||{}).innerText.includes(` + word + `)`
	}
	const noFwHead = `() => !document.querySelector('header [data-fwhead]')`
	const unpowered = `T("conn.stlink_no_power")`

	// ---- start, refresh ----
	await(onJS, 25000, "W1 start: the chosen ST-Link with a powered board -> RS232 -> other ports, connected")
	await(noFwHead, 3000, "W1 this package's firmware: the header offers nothing")
	p.Reload()
	await(onJS, 25000, "W2 refreshing the page checks everything again and connects")

	// Decision 231: the panel address is text, not a way into the registration.
	if p.L("#panaddr").Count() == 1 {
		p.L("#panaddr").Click()
		p.Wait(400)
		check(!p.Eval("() => document.getElementById('lnmodal').classList.contains('open')").B(), "W2 a click on the panel address opens nothing")
	}
	// Decision 231: an item card's 项目 / 预期 / 结果 table gives the result column its share.
	p.L(lport("rs232")).Click()
	p.Wait(500)
	share := p.Eval(`() => { const t = document.querySelector('#itemcards table.crit.fixcols'); if (!t) return -1;
		const c = t.querySelector('tr').children; return c.length < 3 ? -1 : c[2].getBoundingClientRect().width / t.getBoundingClientRect().width; }`)
	check(share.N() >= 0.25, "W2 the result column has at least a quarter of the table", share.String())
	// Decision 231: the template window's port list is narrow, its settings get the rest.
	p.Goto(base + "/index.html?embed=template")
	p.Wait(2500)
	cols := p.Eval(`() => getComputedStyle(document.querySelector('main.shell')).gridTemplateColumns`).S()
	check(strings.HasPrefix(cols, "170px "), "W2 the template window: port list 170 px, the settings the rest", cols)
	p.Goto(base + "/index.html")
	p.WaitSel("#connzone", 10000)
	p.View("rd")
	await(onJS, 25000, "W2 back on the R&D page: connected")

	// ---- power ----
	set(func() { w.Board.Power = &off })
	await(offJS(unpowered), 12000, "W3 board switched off: the offline mode, 板子没上电, steps 2-3 grey")
	check(!p.Eval("() => fetch('/api/state').then(r=>r.json()).then(s=>s.connected)").B(), "W3 and the server holds no control port")
	set(func() { w.Board.Power = &on })
	await(onJS, 30000, "W4 board switched on: RS232 and the other ports come back by themselves")

	// ---- the ST-Link pulled and plugged ----
	set(func() { w.Probes[0].Plugged = &off })
	await(offJS(`T("conn.stlink_unplugged")`), 12000, "W5 ST-Link pulled: the offline mode, 未连接")
	// Decision 251: another ST-Link plugged in while the registered one is out is shown and offered.
	v33b := 3.3
	set(func() {
		w.Probes = append(w.Probes, simboard.WorldProbe{SN: "FAKEOTHER9", UID: "0BADF00D0BADF00D0BADF00D", Volts: &v33b, Class: "other_firmware"})
	})
	await(`() => !!document.querySelector('#rdstep1 [data-stother="FAKEOTHER9"]') && !!document.querySelector('#rdstep1 button[data-stlinkpick="FAKEOTHER9"]')`,
		12000, "W5 another ST-Link plugged in: step 1 names it and offers 换成这个")
	set(func() { w.Probes = w.Probes[:1] })
	set(func() { w.Probes[0].Plugged = nil })
	await(onJS, 30000, "W5 ST-Link plugged back: connected again by itself")

	// ---- refresh while off ----
	set(func() { w.Board.Power = &off })
	await(offJS(unpowered), 12000, "W6 board off")
	p.Reload()
	p.View("rd")
	await(offJS(unpowered), 15000, "W6 refreshed while off: still the offline mode")
	p.Wait(4000)
	check(p.Eval(offJS(unpowered)).B(), "W6 and it does not connect to the old board meanwhile", snap())
	set(func() { w.Board.Power = &on })
	await(onJS, 30000, "W6 switched on: connected")

	// ---- another board behind the same ST-Link ----
	const other = "0039002F3432510339393938"
	set(func() { w.Board.UID = other })
	if try(func() {
		p.WaitFunc(`() => fetch('/api/conn').then(r=>r.json()).then(c=>c.uid==='`+other+`' && !!state.connected)`, nil, 30000)
	}) == nil {
		check(true, "W7 the board swapped: the panel reads the new board's UID and connects to it")
	} else {
		check(false, "W7 the board swapped: the panel reads the new board's UID and connects to it", snap())
	}
	set(func() { w.Board.UID = "" })
	await(`() => fetch('/api/conn').then(r=>r.json()).then(c=>c.uid==='`+simboard.DefaultUID+`' && !!state.connected)`, 30000, "W7 and back")

	// ---- several ST-Links ----
	v33 := 3.3
	set(func() {
		w.Probes = append(w.Probes, simboard.WorldProbe{SN: "FAKE2", UID: "0BADF00D0BADF00D0BADF00D", Volts: &v33, Class: "other_firmware"})
	})
	await(`() => fetch('/api/conn').then(r=>r.json()).then(c=>(c.stlink.probes||[]).some(p=>p.sn==='FAKE2'))`, 10000,
		"W8 a second ST-Link plugged in shows in the list")
	check(p.Eval(onJS).B(), "W8 and the chosen one stays connected", snap())
	// 「连着电脑的板子」 (decision 264): the second ST-Link's board by its chip UID;
	// the simulated board on the control port is not listed.
	const other2 = "0BADF00D0BADF00D0BADF00D"
	seenJS := func(sel string) string { return `() => !!document.querySelector('#seenboards ` + sel + `')` }
	await(seenJS(`.seenrow[data-seen="`+other2+`"] [data-seenuid="`+other2+`"]`), 10000,
		"W8 the boards list names the second ST-Link's board by its UID")
	check(!strings.Contains(p.L("#seenboards").Text(), simboard.DefaultUID), "W8 the simulated board is not in the boards list", p.L("#seenboards").Text())
	set(func() { w.Probes = w.Probes[:1] })
	await(`() => fetch('/api/conn').then(r=>r.json()).then(c=>!(c.stlink.probes||[]).some(p=>p.sn==='FAKE2'))`, 10000,
		"W8 pulled again: it leaves the list")
	check(p.Eval(onJS).B(), "W8 and the chosen one is still connected", snap())

	// ---- a board seen only on USB (decision 264) ----
	// That board's USB is now all the PC sees of it: its UID comes from the
	// memory; a board never seen on RS232 / ST-Link says UID 未知 with a "?".
	serial2, _ := ptecho.USBSerial(other2)
	set(func() {
		w.USB = []simboard.WorldUSB{{Name: "COMSIMUSB1", Serial: serial2}, {Name: "COMSIMUSB2", Serial: "DEADBEEF0001"}}
	})
	await(seenJS(`.seenrow[data-seen="`+other2+`"] [data-seenuid="`+other2+`"]`), 10000,
		"W16 a board seen before, now only on USB: the list shows its remembered UID")
	await(seenJS(`.seenrow [data-seenunknown="DEADBEEF0001"]`), 5000,
		"W16 a board never seen on RS232 / ST-Link: UID 未知（只在 USB 上看到）")
	check(p.Eval(`() => { const e = document.querySelector('#seenboards [data-seenunknown="DEADBEEF0001"]');
		return !!e && !!e.parentElement.querySelector('.qmark'); }`).B(), "W16 and a \"?\" says why")
	mem, _ := os.ReadFile(filepath.Join(dd, "porttool_boards.json"))
	check(strings.Contains(string(mem), other2) && !strings.Contains(string(mem), simboard.DefaultUID),
		"W16 the memory beside the exe has the ST-Link's board and not the simulated one", string(mem))
	set(func() { w.USB = nil })
	await(`() => !document.querySelector('#seenboards [data-seenunknown]') && !document.querySelector('#seenboards [data-seen="`+other2+`"]')`, 10000,
		"W16 USB unplugged: both rows leave the list")

	// ---- firmware versions (decision 227) ----
	set(func() { w.Board.Power = &off })
	await(offJS(unpowered), 12000, "W9 board off (to put older firmware on it)")
	// Same first two numbers as this package's fixture, another third one:
	// derived from the package, so a version bump does not break the case.
	sibling := siblingVersion(p.Eval(`() => (typeof rdTile === 'undefined' ? {} : rdTile || {}).want || ''`).S())
	set(func() { w.Board.FW = sibling; w.Board.Power = &on })
	await(`() => state.connected && state.firmware === '`+sibling+`' && (document.querySelector('header [data-fwhead]')||{}).innerText.includes(T('rd.fw_upgrade'))`,
		30000, "W9 same first two numbers ("+sibling+"): usable, the header says 建议升级")
	await(`() => document.querySelectorAll('#rdstep3 #connrows .crow').length >= 4`, 5000, "W9 and step 3 stays open")
	set(func() { w.Board.Power = &off })
	await(offJS(unpowered), 12000, "W10 board off")
	set(func() { w.Board.FW = "0.17.0"; w.Board.Power = &on })
	await(`() => state.connected && (document.querySelector('header [data-fwhead]')||{}).innerText.includes(T('rd.fw_must'))`,
		30000, "W10 other first two numbers (0.17.0): the header says 必须升级")
	await(`() => (document.querySelector('#rdstep3')||{}).innerText.includes(T('rd.gated_fw'))`, 5000, "W10 and step 3 is grey: 先升级固件")

	// A probe that loses data: the flash fails and says so.
	set(func() { w.Probes[0].FlashFail = true })
	p.Wait(400)
	p.L(`header [data-fwhead] button[data-flash]`).Click()
	await(`() => (document.querySelector('header [data-fwhead]')||{}).innerText.includes(T('rd.flash_failed'))`, 20000,
		"W11 flashing through an ST-Link that loses data: the header says 烧录失败")
	set(func() { w.Probes[0].FlashFail = false })
	p.Wait(400)
	_ = try(func() {
		p.WaitFunc(`() => { const b=document.querySelector('header [data-fwhead] button[data-flash]'); return b && !b.disabled; }`, nil, 20000)
	})
	p.L(`header [data-fwhead] button[data-flash]`).Click()
	await(`() => state.connected && !document.querySelector('header [data-fwhead]') && document.querySelectorAll('#rdstep3 #connrows .crow').length >= 4`,
		40000, "W12 flashing the latest fixture: it reconnects with this package's firmware, step 3 open")

	// No firmware at all: nothing answers on RS232, the header offers the flash.
	set(func() { w.Board.Power = &off })
	await(offJS(unpowered), 12000, "W13 board off")
	set(func() { w.Board.FW = simboard.FWNone; w.Board.Power = &on })
	await(`() => !state.connected && !!document.querySelector('header [data-fwhead] button[data-flash]')`, 30000,
		"W13 a blank chip: not connected, the header offers 烧录")
	_ = try(func() {
		p.WaitFunc(`() => { const b=document.querySelector('header [data-fwhead] button[data-flash]'); return b && !b.disabled; }`, nil, 10000)
	})
	p.L(`header [data-fwhead] button[data-flash]`).Click()
	await(onJS, 45000, "W13 flashed: it connects by itself")
	await(noFwHead, 10000, "W13 and the header offers nothing any more")

	// ---- a stuck ST-Link (decision 232): its own word, not 板子没上电; back when it answers ----
	set(func() { w.Probes[0].Hang = true })
	await(`() => !!document.querySelector('#rdstep1 [data-rdoffline]') && !state.connected && !!document.querySelector('#rdstep1 [data-stnoanswer]')`,
		12000, "W14 the ST-Link stops answering: the offline mode, step 1 says ST-Link 没应答")
	check(!p.Eval(`() => (document.querySelector('#rdstep1')||{}).innerText.includes(T("conn.stlink_no_power"))`).B(), "W14 and not 板子没上电", snap())
	set(func() { w.Probes[0].Hang = false })
	await(onJS, 30000, "W14 it answers again (replugged): connected by itself")

	checkWorldKNX(p, set, &w, await, onJS, offJS(unpowered), snap)

	// ---- quitting (decision 232): asked, the panel stops by itself ----
	p.Goto("about:blank")
	var out []byte
	if r, err := http.Post(base+"/api/quit", "application/json", strings.NewReader("{}")); err == nil {
		out, _ = io.ReadAll(r.Body)
		r.Body.Close()
	}
	stopped := false
	select {
	case <-panelExited[proc]:
		stopped = true
	case <-time.After(15 * time.Second):
	}
	check(stopped && strings.Contains(string(out), "quitting"), "W15 POST /api/quit: the panel waits for the ST-Link and stops by itself", string(out))
}

// simVersion asks the simulated board (built in) for its version over pt.id.
func simVersion() string {
	c, err := simboard.Open()
	if err != nil {
		return ""
	}
	defer c.Close()
	_, _ = c.Write([]byte("pt.id\n"))
	got := make(chan string, 1)
	go func() {
		r := bufio.NewReader(c)
		for {
			l, err := r.ReadString('\n')
			if err != nil {
				got <- ""
				return
			}
			if id, ok := ptproto.ParseID(l); ok {
				got <- id.Version
				return
			}
		}
	}()
	select {
	case v := <-got:
		return v
	case <-time.After(5 * time.Second):
		return ""
	}
}

// checkWorldKNX is the KNX analyser window against the board's power and the
// KNX bus's own power (decisions 228, 229): the user's 「KNX 高级不刷新」.
func checkWorldKNX(p *Page, set func(func()), w *simboard.World, await func(string, int, string) bool,
	onJS, offJS string, snap func() string) {
	on, off := true, false
	if !await(`() => !!document.querySelector('.lport[data-lport="knx"]')`, 15000, "WK the KNX port is listed") {
		return
	}
	openWin := func() {
		p.L(lport("knx")).Click()
		p.Wait(300)
		p.L(`#itemcards button[data-knxwin-open="knx.live"]`).Click()
	}
	running := `() => !knxWin.starting && !!(libState('knx.live') || {}).running && document.querySelector('#knxwin').dataset.running === '1'`
	send := func(ga string) {
		k := p.L("#knxwin")
		k.L(`input[data-kw="ga"]`).Fill(ga)
		k.L(`[data-kwseg="how"] button[data-v="once"]`).Click()
		k.L(`button[data-kwsend="board"]`).Click()
		k.L(`button[data-kwview="board_tx"]`).Click()
	}

	// Board off: the window opens and says why it cannot run; the page is not stuck.
	set(func() { w.Board.Power = &off })
	await(offJS, 12000, "WK1 board off")
	if p.L(lport("knx")).Visible() {
		openWin()
		await(`() => !document.querySelector('#knxwin').hidden && document.querySelector('#knxwin').dataset.running !== '1' && !knxWin.starting && !!(document.querySelector('#kwerr')||{}).innerText`,
			15000, "WK1 opened with the board off: the window says why it cannot run")
		check(!p.Eval("libRunning()").B(), "WK1 and the page is not locked")
		p.L("#kwclose").Click()
	} else {
		check(true, "WK1 offline: the port pages are not reachable, nothing to open")
	}
	set(func() { w.Board.Power = &on })
	await(onJS, 30000, "WK2 board on: connected")
	openWin()
	await(running, 20000, "WK2 opened again after power came back: it starts afresh and runs")
	await(`() => !(document.querySelector('#knxwin [data-kwend="board"]')||{className:''}).className.includes('bad')`, 10000,
		"WK2 the board's end sees a powered bus")
	send("1/2/3")
	await(`() => document.querySelectorAll('#knxwin tr[data-kwrow="msg"][data-from="board"]').length >= 1`, 10000, "WK3 the board sends: 板子发的 lists it")
	check(!p.Eval("libRunning()").B(), "WK3 the open window does not lock the page")

	// The KNX bus's own supply, the board staying on.
	set(func() { w.Board.KNXBus = "dead" })
	await(`() => (document.querySelector('#knxwin [data-kwend="board"]')||{className:''}).className.includes('bad')`, 12000,
		"WK4 KNX bus switched off: the board's end turns red")
	check(p.Eval(running).B(), "WK4 the board stays connected and the session runs", snap())
	set(func() { w.Board.KNXBus = "" })
	await(`() => (document.querySelector('#knxwin [data-kwend="board"]')||{className:''}).className.includes('ok')`, 12000,
		"WK4 KNX bus back: the board's end is green again")

	// A noisy receive line.
	set(func() { w.Board.KNXNoise = 50 })
	await(`() => Number((document.querySelector('#knxwin button[data-kwview="bad"] .n')||{}).textContent||0) > 0`, 12000,
		"WK5 a noisy KNX line: bad frames are counted")
	// Heavy noise (decision 261): the board describes at most 10 noise events a
	// second and counts the rest, so the control port keeps answering.
	set(func() { w.Board.KNXNoise = 200 })
	p.Wait(8000)
	hidden := p.Eval(`() => ((knxWin.v || {}).board || {}).hidden || 0`).N()
	quiet := p.Eval(`() => connInfo.ctl_quiet_ms ?? -1`).N()
	check(hidden > 0, "WK5 heavy noise: the board only counts what is over its line budget", fmt.Sprint(hidden))
	check(quiet >= 0 && quiet < 3000, "WK5 and the control port keeps answering (no 没应答 / 忙)", fmt.Sprint(quiet))
	set(func() { w.Board.KNXNoise = 0 })

	// Board loses power with the window open and running; then comes back.
	set(func() { w.Board.Power = &off })
	await(`() => document.querySelector('#knxwin').dataset.running !== '1'`, 15000, "WK6 board off under the open window: the session ends, the window shows it")
	await(offJS, 12000, "WK6 and the page is in the offline mode")
	set(func() { w.Board.Power = &on })
	await(onJS, 30000, "WK7 board back on: connected")
	if p.L("#knxwin").Visible() && p.L("#kwstart").Text() == "开始" {
		p.L("#kwstart").Click()
	} else {
		openWin()
	}
	await(running, 20000, "WK7 开始 in the window: a fresh session runs")
	await(`() => document.querySelectorAll('#knxwin tr[data-kwrow="msg"][data-from="board"]').length === 0`, 5000, "WK7 with an empty table")
	send("1/2/4")
	await(`() => document.querySelectorAll('#knxwin tr[data-kwrow="msg"][data-from="board"]').length >= 1`, 10000, "WK7 and it sends again")

	// 打开高级窗口 while it runs starts over (decision 228); the card is reached
	// with the window out of the way, so a click outside it, not Esc (which ends it).
	p.Eval(`() => { document.getElementById('knxwin').hidden = true; knxWin.shown = false; }`)
	openWin()
	await(running, 20000, "WK8 reopening while it runs: it starts over")
	await(`() => document.querySelectorAll('#knxwin tr[data-kwrow="msg"][data-from="board"]').length === 0`, 5000, "WK8 with an empty table")
	p.L("#kwclose").Click()
	await(`() => !(libState('knx.live') || {}).running`, 10000, "WK9 closing the window ends the session")
	time.Sleep(200 * time.Millisecond)

	// The CAN analyser window, the same way (decision 228).
	if !await(`() => !!document.querySelector('.lport[data-lport="can"]')`, 15000, "WC the CAN port is listed") {
		return
	}
	openCan := func() {
		p.L(lport("can")).Click()
		p.Wait(300)
		p.L(`#itemcards button[data-canwin-open="can.bus"]`).Click()
	}
	canRun := `() => !canWin.starting && !!(libState('can.bus') || {}).running && !document.querySelector('#canwin').hidden`
	openCan()
	await(canRun, 20000, "WC1 打开高级窗口 on CAN: it runs")
	check(!p.Eval("libRunning()").B(), "WC1 and the page is not locked")
	set(func() { w.Board.Power = &off })
	await(`() => !(libState('can.bus') || {}).running`, 15000, "WC2 board off under the CAN window: the session ends")
	await(offJS, 12000, "WC2 and the page is in the offline mode")
	set(func() { w.Board.Power = &on })
	await(onJS, 30000, "WC3 board back on: connected")
	if p.L("#canwin").Visible() {
		p.L("#cwclose").Click()
	}
	openCan()
	await(canRun, 20000, "WC3 打开高级窗口 again: a fresh session runs")
	// The card is reached with the window out of the way (Esc would end it, decision 245).
	p.Eval(`() => { document.getElementById('canwin').hidden = true; canWin.shown = false; }`)
	openCan()
	await(canRun, 20000, "WC4 打开高级窗口 while it runs: it starts over and runs")
	p.L("#cwclose").Click()
	await(`() => !(libState('can.bus') || {}).running`, 10000, "WC5 closing the CAN window ends the session")
}

// siblingVersion is a version with want's first two numbers and another
// third: one lower, or one higher when want's is 0 (decision 227 treats both
// as 建议升级). "" when want is not x.y.z.
func siblingVersion(want string) string {
	f := strings.Split(want, ".")
	if len(f) != 3 {
		return ""
	}
	n, err := strconv.Atoi(f[2])
	if err != nil {
		return ""
	}
	if n > 0 {
		n--
	} else {
		n++
	}
	return f[0] + "." + f[1] + "." + strconv.Itoa(n)
}
