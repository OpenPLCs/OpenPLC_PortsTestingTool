package main

import (
	"os"
	"strings"
)

// checkStflow drives the ST-Link-first flow (decision 218/219) against a test
// instance fed a TEST-ONLY fake probe source (PORTTOOL_FAKE_STLINK), so no real
// ST-Link is ever touched: the test instance refuses real ST-Link actions, and
// nothing is flashed here.
//
// Detection is an EVENT, not a loop (decision 219): /api/stlink/select registers
// the probe and ANSWERS AT ONCE, and the slow part (read chip, BOR, find control
// port) runs in the background and shows up on the 1-s poll. So these checks read
// the verdict from the cached detection in /api/conn (detect.state), not from the
// select reply. They also pin the three things the user's report (2026-12-07) was
// about: the column shows the choice within 1.5 s, step 2 does not keep flashing
// up 「正在读芯片上的固件…」 once a result is shown, and the chip is read once per
// event, not on a timer.
func checkStflow(p *Page, exe string) {
	Section("ST-Link-first flow (fake probes, decision 218/219)")

	dd, err := os.MkdirTemp("", "porttool-stflow-")
	if err != nil {
		check(false, "a data dir for the stflow panel", err.Error())
		return
	}
	savedDD := panelDataDir
	panelDataDir = dd
	// Three fake probes: one on the sim board (shipped fixture), one blank, one on
	// another board. The sim board's UID is 00FACADE... (simboard sim_main.c).
	// FAKEMATCH's board starts at BOR 0 so the automatic set (no prompt) can be
	// seen; FAKEBORFAIL models a board whose BOR cannot be set, for the failure word.
	panelExtraEnv = []string{"PORTTOOL_FAKE_STLINK=" +
		"sn=FAKEOFF,uid=,volts=0.08;" +
		"sn=FAKEMATCH,uid=00FACADE00FACADE00FACADE,class=shipped,bor=0;" +
		"sn=FAKEBLANK,uid=00112233445566778899AABB,class=blank;" +
		"sn=FAKEOTHER,uid=0BADF00D0BADF00D0BADF00D,class=other_firmware;" +
		"sn=FAKEBORFAIL,uid=00DEAD0000DEAD0000DEAD00,class=shipped,bor=0,borfail=1"}
	defer func() {
		panelExtraEnv = nil
		panelDataDir = savedDD
		_ = os.RemoveAll(dd)
	}()

	proc, base, _ := startPanel(exe)
	// Leave the page before stopping the panel so its SSE connection is dropped
	// cleanly (as the main run does); otherwise the browser logs a reset error.
	defer func() { p.Goto("about:blank"); stopPanel(proc) }()
	p.Goto(base + "/index.html")
	p.WaitSel("#connzone", 10000)

	post := func(sn string) J {
		return p.Eval("(sn) => fetch('/api/stlink/select',{method:'POST',headers:{'Content-Type':'application/json'},"+
			"body:JSON.stringify({n:1,sn})}).then(r=>r.json())", sn)
	}
	// waitState polls the cached detection in /api/conn until it is done and its
	// state equals want (decision 219): the select reply no longer carries it.
	waitState := func(want string) J {
		return p.WaitFunc("(want) => fetch('/api/conn').then(r=>r.json()).then(c=>"+
			"c.detect&&c.detect.done&&!c.detect.running&&c.detect.state===want?c.detect.state:null)", want, 8000)
	}

	// (immediate) Selecting a probe ANSWERS AT ONCE with the registration, and the
	// column shows the registered probe (a 闪灯 button in step 1) within 1.5 s -
	// the slow detection runs in the background. This is the user's complaint #1
	// (2026-12-07 「关闭窗口…等很久才会显示我选的 stlink」).
	shown := p.Eval("async (sn) => { const t0=Date.now();"+
		" await fetch('/api/stlink/select',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({n:1,sn})});"+
		" while (Date.now()-t0 < 2500) { const s=document.querySelector('#rdstep1'); if (s && !s.textContent.includes('未登记')) return Date.now()-t0;"+
		" await new Promise(r=>setTimeout(r,30)); } return -1; }", "FAKEOFF")
	ms := shown.N()
	check(ms >= 0 && ms < 1500, "the chosen ST-Link shows in the column within 1.5 s", shown.String())
	reg := post("FAKEOFF")
	check(reg.K("registered").B(), "the select reply registers at once", "")

	// (f/gating) A not-powered probe settles at unpowered; step 1 says 板子没上电 and
	// the later steps are gated 先完成第 1 步 (decision 219).
	off := waitState("unpowered")
	check(off.S() == "unpowered", "a not-powered probe settles at unpowered", off.S())
	noPow := p.WaitFunc("() => { const s=document.querySelector('#rdstep1'); return !!(s && s.textContent.includes('板子没上电')); }", nil, 6000)
	check(noPow.B(), "step 1 shows 板子没上电 for a not-powered board", "")
	gated := p.WaitFunc("() => { const s=document.querySelector('#rdstep2'); return !!(s && s.textContent.includes('先完成第')); }", nil, 6000)
	check(gated.B(), "with the board not powered, the control-port step is gated", "")

	// (c/page) A blank probe, selected while no control port is connected: the
	// header offers 烧录最新工装固件 beside the guide link and step 2 says the
	// board is not on RS232 (decision 225); the test instance will not run the flash.
	post("FAKEBLANK")
	bk0 := waitState("needflash")
	check(bk0.S() == "needflash", "a blank probe ends in the flash offer", bk0.S())
	offer := p.WaitFunc("() => { const b=document.querySelector('header [data-fwhead] button[data-flash]'); return b?b.textContent:null; }", nil, 6000)
	check(strings.Contains(offer.S(), "烧录"), "the header offers 烧录最新工装固件 for a blank chip", offer.S())
	none := p.WaitFunc("() => !!document.querySelector('#rdstep2 [data-rdstop=\"rs232\"]')", nil, 6000)
	check(none.B(), "step 2 says the board was not found on RS232", p.L("#rdstep2").Text())

	// (once) With the board unchanged, the chip is read once per event, not on a
	// timer: the detection counter does not move over the next 10 s (decision 219).
	runsDelta := p.Eval("async () => { const g=()=>fetch('/api/conn').then(r=>r.json()).then(c=>(c.detect&&c.detect.runs)||0);" +
		" const a=await g(); await new Promise(r=>setTimeout(r,10000)); const b=await g(); return b-a; }")
	check(runsDelta.N() == 0, "the chip is not re-read on a timer (detection count steady over 10 s)", runsDelta.String())

	// (refuse) The flash does not run on the test instance; the reason shows behind the header's "?".
	p.Eval(`() => fetch('/api/line/act',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({n:1,act:'flash'})})`)
	refusal := p.WaitFunc(`() => { const q=document.querySelector('header [data-fwhead] .qtip'); if(!q) return null;`+
		` const t=q.textContent; return (t.includes('烧写失败')||t.includes('没找到工装固件')||t.includes('烧录'))?t:null; }`, nil, 8000)
	check(refusal.S() != "", "the flash does not run on the test instance; the reason shows behind the header's ?", refusal.S())

	// (b/d) A shipped probe whose chip UID matches the board switches the control
	// port to the simulated board (verdict read from the cache now).
	post("FAKEMATCH")
	m := waitState("switched")
	check(m.S() == "switched", "a shipped probe whose UID matches the board switches the control port", m.S())
	port := p.Eval("() => fetch('/api/conn').then(r=>r.json()).then(c=>c.detect&&c.detect.port)")
	check(port.S() == "sim", "it switched to the simulated board", port.S())

	// (d/page) After the switch the sim board connects: step 2 shows the control
	// port, step 3's other-port rows appear, the header has no firmware action.
	ctl := p.WaitFunc(`() => document.querySelectorAll('#rdstep2 #ctlrow .crow').length`, nil, 8000)
	check(ctl.N() == 1, "step 2 shows the control port", ctl.String())
	rows := p.WaitFunc(`() => document.querySelectorAll('#rdstep3 #connrows .crow').length`, nil, 6000)
	check(rows.N() >= 4, "step 3's other-port rows appear", rows.String())

	// (c) A blank probe offers to flash the latest fixture; nothing is flashed.
	post("FAKEBLANK")
	bk := waitState("needflash")
	check(bk.S() == "needflash", "a blank probe offers to flash the latest fixture", bk.S())
	reason := p.Eval("() => fetch('/api/conn').then(r=>r.json()).then(c=>c.detect&&c.detect.reason)")
	check(reason.S() == "blank", "the offer says the chip is blank", reason.S())

	// (e) A probe on another board never switches the control port, and the guard
	// sees the two are different boards.
	post("FAKEOTHER")
	ot := waitState("needflash")
	check(ot.S() == "needflash", "a probe on another board does not switch the control port", ot.S())
	// Step 1 says only whether the ST-Link is there and the board powered (decision 223).
	p.Wait(1200)
	check(p.L("[data-stlinkguard]").Count() == 0, "the ST-Link row does not say 不是同一块板 (decision 223)")

	// (BOR) Selecting FAKEMATCH set its BOR from 0 to 3 automatically, with no
	// prompt and no failure, and the panel log records the change (decision 218).
	borConn := p.Eval("() => fetch('/api/conn',{method:'POST',headers:{'Content-Type':'application/json'}," +
		"body:'{\"stlink\":true}'}).then(r=>r.json()).then(c=>(c.stlink&&c.stlink.bor&&c.stlink.bor.failed)||false)")
	check(!borConn.B(), "the BOR set on the matching board did not fail (automatic, no prompt)", "")
	logTxt := p.Eval("() => { const l = document.querySelector('#log'); return l ? l.textContent : ''; }")
	check(strings.Contains(logTxt.S(), "设到 3 档"), "the panel log records the BOR change", logTxt.S())

	// (BOR failure) A board whose BOR cannot be set: the server says so, step 1
	// does not (decision 223: BOR is set without a prompt, a failure goes to the log).
	post("FAKEBORFAIL")
	bf := p.WaitFunc("() => fetch('/api/conn').then(r=>r.json()).then(c=>(c.stlink&&c.stlink.bor&&c.stlink.bor.failed)||false)", nil, 6000)
	check(bf.B(), "the server records the BOR failure", "")
	check(p.L("[data-stborfail]").Count() == 0, "step 1 shows no BOR word (decision 223)")

	// 重新检测 sits beside 接线, not in step 2 (decision 224).
	check(p.L(".wirehead button[data-redetect]").Count() == 1 && p.L(".rdstep button[data-redetect]").Count() == 0,
		"重新检测 is beside 接线, once")

	// (modal) The wiring registration window closes on an outside click (the dimmed
	// backdrop) and on Esc; a click inside #lnbox never closes it (decision 219,
	// user 2026-12-07 「接线登记，可以做到我点击窗口外，自动关闭么？」).
	checkRegModalClose(p)
}

// checkRegModalClose opens the registration window and checks the three close
// rules: a backdrop click closes it, a click inside does not, Esc closes it.
func checkRegModalClose(p *Page) {
	open := func() bool {
		p.Eval("() => gearModal(1, ()=>{})")
		return p.WaitFunc("() => document.getElementById('lnmodal').classList.contains('open')", nil, 6000).B()
	}
	isOpen := func() bool {
		return p.Eval("() => document.getElementById('lnmodal').classList.contains('open')").B()
	}

	check(open(), "the registration window opens", "")
	// Decision 234: the PC's KNX interface (USB or IP) is registered here too.
	check(p.Eval("() => !!document.querySelector('#lnmodal button[data-gear=\\'knx\\']') && document.getElementById('lnmodal').textContent.includes('KNX 接口')").B(),
		"the registration window has a KNX interface row with 更改", p.L("#lnmodal").Text())
	// A click inside the box does not close it.
	p.Eval("() => document.getElementById('lnbox').dispatchEvent(new MouseEvent('mousedown',{bubbles:true}))")
	inside := p.WaitFunc("() => document.getElementById('lnmodal').classList.contains('open')", nil, 1500)
	check(inside.B(), "a click inside the window does not close it", "")

	// A click on the dimmed backdrop closes it.
	p.Eval("() => document.getElementById('lnmodal').dispatchEvent(new MouseEvent('mousedown',{bubbles:true}))")
	closedOutside := p.WaitFunc("() => !document.getElementById('lnmodal').classList.contains('open')", nil, 3000)
	check(closedOutside.B(), "a click outside the window (the backdrop) closes it", "")

	// Esc closes it too.
	check(open(), "the registration window re-opens", "")
	p.Eval("() => document.dispatchEvent(new KeyboardEvent('keydown',{key:'Escape',bubbles:true}))")
	closedEsc := p.WaitFunc("() => !document.getElementById('lnmodal').classList.contains('open')", nil, 3000)
	check(closedEsc.B(), "Esc closes the registration window", "")
	_ = isOpen
}
