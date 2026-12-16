package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"

	"PortTool/src/ptspec"
)

func runChecks(p *Page, com string) {
	// ---------------------------------------------------- before registering
	Section("before a control port is registered")
	// R&D is station 1, shown as three gated steps (decision 225): 1 ST-Link,
	// 2 控制口（RS232）, 3 其余端口; the firmware is handled in the header.
	p.WaitSel("#rdstep1 .crow", 0)
	heads := []string{"第一步：ST-Link", "第二步：控制口（RS232）", "第三步：其余端口"}
	for i, h := range heads {
		got := p.L(`[data-rdstep="` + strconv.Itoa(i+1) + `"]`).First().Text()
		check(strings.HasPrefix(got, h), "R&D step "+strconv.Itoa(i+1)+" heading is "+h+" (decision 225)", got)
	}
	check(p.L(`[data-rdstep="4"]`).Count() == 0, "there is no fourth step (decision 225)")
	// Before an ST-Link is chosen, step 1 says it is not registered and the later
	// steps are gated behind it (decision 219). The probe listing settles a beat
	// after the first poll, so wait for the not-registered word.
	reg := p.WaitFunc(`() => document.querySelector('#rdstep1').textContent.includes('未登记')`, nil, 6000)
	check(reg.B(), "step 1 shows the ST-Link is not registered", p.L("#rdstep1").Text())
	// No ST-Link chosen: the offline mode - step 1 says so, step 2 is gated and
	// nothing looks for the board on RS232 (decision 227).
	off := p.WaitFunc(`() => !!document.querySelector('#rdstep1 [data-rdoffline]')`, nil, 6000)
	check(off.B() && strings.Contains(p.L("#rdstep2").Text(), "先完成第"),
		"with no ST-Link chosen, R&D is offline: step 1 says so and step 2 is gated", p.L("#rdstep1").Text()+" | "+p.L("#rdstep2").Text())
	// The page's own URL for the global ST-Link endpoint must reach the server, not
	// the per-station /st/1/ prefix (the GLOBAL_API 404 bug, decision 218).
	check(p.Eval(`() => apiURL('/api/stlink/select')`).S() == "/api/stlink/select",
		"the page sends /api/stlink/select to the server, not under /st/1/", p.Eval(`() => apiURL('/api/stlink/select')`).S())
	check(strings.Contains(p.L("header #typechip").Text(), "研发测试"), "the top bar starts with the test type: R&D", p.L("header #typechip").Text())
	// The whole rest of the page is inert: everything on it is a reading that
	// arrives over the control port.
	gate := p.L("#afterconn")
	check(!strings.Contains(gate.Attr("class"), "live"), "the rest of the page is gated off before connecting")

	checkStateWordsAndQmark(p)
	checkTestInstanceMark(p)

	// ---------------------------------------------------- register and connect
	Section("registering the control port")
	p.L("#rdstep2 .step").First().Click()
	if try(func() { p.WaitSel(`#lnbox button[data-gear="control"]`, 5000) }) != nil {
		check(false, "clicking the wiring column opens station 1's wiring registration")
		return
	}
	// Decision 216: the serial-number note is in the title's "?", so the title text ends with the glyph.
	check(strings.HasPrefix(p.L("#lnbox h2").Text(), "研发测试接线登记"), "clicking the wiring column opens station 1's wiring registration", p.L("#lnbox h2").Text())
	// The simulated board is picked in the ST-Link row, not among the control
	// ports (user 2026-12-16); a real port is picked as the control port.
	gear := "control"
	if isSim(com) {
		gear = "stlink"
		check(p.L(`#lnbox button[data-gear="control"]`).Count() == 1, "before the simulated board is chosen the control port can be changed")
		// 自动找 heads the control port's menu (decision 263); only looked at
		// here, so no serial port on this machine is opened.
		p.L(`#lnbox button[data-gear="control"]`).Click()
		p.WaitSel(".popmenu div", 3000)
		first := strings.TrimSpace(p.L(".popmenu div").First().Text())
		check(first == "自动找", "the control port's menu starts with 自动找", first)
		p.Eval(`() => document.querySelectorAll(".popmenu").forEach(x => x.remove())`)
	}
	p.L(`#lnbox button[data-gear="` + gear + `"]`).Click()
	p.WaitSel(".popmenu div", 3000)
	opts := p.L(".popmenu div")
	var texts []string
	for i := 0; i < opts.Count(); i++ {
		texts = append(texts, strings.TrimSpace(opts.Nth(i).Text()))
	}
	// R4-03: a port name alone does not say which adapter it is. An option with
	// USB ids must also say what the device calls itself or which driver took it.
	var unnamed []string
	for _, t := range texts {
		if strings.Contains(t, "[") && !strings.Contains(t, " - ") && !strings.Contains(t, " (") {
			unnamed = append(unnamed, t)
		}
	}
	check(len(unnamed) == 0, "every USB port option says what the adapter is", strings.Join(unnamed, "; "))
	pick := -1
	for i, t := range texts {
		if (isSim(com) && t == "模拟板") || (!isSim(com) && (t == com || strings.HasPrefix(t, com+" "))) {
			pick = i
		}
	}
	if !check(pick >= 0, "the control port "+com+" is offered", show(texts)) {
		return
	}
	if isSim(com) {
		// It is invented data: after every real probe, only 「没登记」 below it.
		check(pick == len(texts)-2, "the simulated board comes after every real ST-Link", show(texts))
	}
	opts.Nth(pick).Click()
	if try(func() { p.WaitSel("#afterconn.live", 20000) }) != nil {
		check(false, "registering the control port connects by itself")
		return
	}
	check(true, "registering the control port connects by itself")
	if isSim(com) {
		// Everything follows the simulated board: the control port is not
		// changed on its own, the ST-Link row and step 1 say 模拟板.
		_ = try(func() { p.WaitFunc(`() => !document.querySelector('#lnbox button[data-gear="control"]')`, nil, 5000) })
		check(p.L(`#lnbox button[data-gear="control"]`).Count() == 0, "with the simulated board chosen, the control port is not changed on its own")
		check(p.Eval(`() => [...document.querySelectorAll("#lnbox tr")].some(r => r.textContent.includes(T("line.gear.stlink")) && r.textContent.includes("模拟板"))`).B(),
			"the registration's ST-Link row says 模拟板")
		p.Eval("() => closeModal()")
		_ = try(func() { p.WaitSel(`#rdstep1 [data-stlinksim]`, 5000) })
		check(p.L(`#rdstep1 [data-stlinksim]`).Count() == 1 && p.L(`#rdstep1 [data-rdoffline]`).Count() == 0,
			"step 1 says 模拟板, not offline", p.L("#rdstep1").Text())
	}
	p.Eval("() => closeModal()")
	name := com
	if isSim(com) {
		name = "模拟板"
	}
	// The row shows only the port's name; the firmware is on its hover, no ID at
	// all (user 2026-12-07: 「控制口那只显示 com 口名字和系统时间」; 2026-12-01:
	// 「232口不用任何id」, decision 264).
	_ = try(func() {
		p.WaitFunc("(n) => { const r=document.querySelector('#ctlrow .crow'); return !!(r && r.textContent.includes(n) && (r.title||'').includes('工装固件')); }", name, 6000)
	})
	ctl := p.L("#ctlrow").Text() + " | " + p.L("#ctlrow .crow").Attr("title")
	check(strings.Contains(ctl, name) && strings.Contains(ctl, "工装固件") && !strings.Contains(ctl, "UID"),
		"step two shows the registered port, the firmware on its hover, no board ID", ctl)
	status := p.L("#status").Text()
	check(strings.Contains(strings.ToLower(status), "porttool") || regexp.MustCompile(`\d+\.\d+\.\d+`).MatchString(status),
		"the header shows the firmware version the board reported", status)
	checkKNXTxTag(p)

	for _, g := range checkGroups(com) {
		if onlyWants(g.name) {
			g.run(p)
		}
	}

	// ---------------------------------------------------- disconnect
	Section("clearing the registration")
	p.Eval("api('/api/stations/set', {n: 1, control: ''})")
	ok := try(func() { p.WaitSel("#afterconn:not(.live)", 20000) }) == nil
	check(ok, "clearing the control port in the registration drops the board and gates the page again")
}

// checkStateWordsAndQmark proves the control-port states are each one short
// exact word and that the "?" component hides the specifics until hover / focus
// / tap (decision 213, user 2026-12-04). The words cannot be forced live on the
// simulated board (it always connects), so the words and the component are
// checked directly: short, no sentence punctuation, and a "?" that carries the
// detail in a hidden tip node (decision 216 made the whole panel reuse it, so
// it is rendered as a component and reveals the detail, not a native title).
func checkStateWordsAndQmark(p *Page) {
	r := p.Eval(`() => {
		const host = document.createElement('div');
		document.body.appendChild(host);
		pvRender(html` + "`" + `<${Qmark} tip="DETAIL-TEXT"/>` + "`" + `, host);
		const q = host.querySelector('.qmark');
		const tip = q && q.querySelector('.qtip');
		const out = {
			isFn: typeof Qmark === 'function',
			hasQ: !!q,
			label: q ? q.getAttribute('aria-label') : '',
			tipText: tip ? tip.textContent : '',
			tipHidden: tip ? getComputedStyle(tip).display === 'none' : false,
			inuse: T('line.st.inuse'), cantopen: T('line.st.cantopen'),
			noanswer: T('line.st.noanswer'), notfixture: T('line.st.notfixture'),
			blank: T('line.st.blank'),
		};
		host.remove();
		return out;
	}`)
	check(r.K("isFn").B() && r.K("hasQ").B(), "the shared \"?\" component renders", r.String())
	check(r.K("label").S() == "DETAIL-TEXT" && r.K("tipText").S() == "DETAIL-TEXT",
		"the \"?\" carries the detail (aria-label and hidden tip)", r.String())
	check(r.K("tipHidden").B(), "the detail is hidden until hover / focus / tap", r.String())
	for _, k := range []string{"inuse", "cantopen", "noanswer", "notfixture", "blank"} {
		w := r.K(k).S()
		short := w != "" && len([]rune(w)) <= 8 && !strings.ContainsAny(w, "。.：:")
		check(short, "control-port state "+k+" is one short exact word", w)
	}
}

// checkTestInstanceMark proves T4-02's panel runs as a test instance and says
// so at a glance (decision 214): /api/state reports it, the top bar carries the
// 「测试实例」 bar, and the browser tab title carries the same mark.
func checkTestInstanceMark(p *Page) {
	Section("the test-instance mark")
	r := p.Eval(`() => ({
		badge: (document.getElementById('testbadge') || {}).textContent || '',
		title: document.title,
		mark: T('html.test_instance'),
		flag: (typeof TEST_INSTANCE !== 'undefined') && TEST_INSTANCE,
	})`)
	mark := r.K("mark").S()
	check(r.K("flag").B(), "the page knows it is a test instance", r.String())
	check(mark != "" && strings.Contains(r.K("badge").S(), mark), "the top bar shows the test-instance mark", r.String())
	check(mark != "" && strings.Contains(r.K("title").S(), mark), "the tab title carries the test-instance mark", r.String())
}

func checkLogPane(p *Page) {
	Section("the log pane")
	p.L("#pause").Click()
	check(p.L("#paused").Visible(), "pausing the log says so - it pauses drawing, not reading")

	// Timed: resuming rebuilds the whole pane, and a layout per line freezes the
	// page for seconds. The bound is loose; it catches per-line layout, not milliseconds.
	t0 := time.Now()
	p.L("#pause").Click()
	check(!p.L("#paused").Visible(), "resuming clears that")
	resume := time.Since(t0).Milliseconds()
	check(resume < 3000, "resuming the log redraws in one go, not a layout per line",
		fmt.Sprintf("took %d ms - see redrawLog()", resume))

	p.L("#clear").Click()
	_ = p.L("#log").Text()
	check(true, "clearing the log does not throw")

	for _, box := range p.L(".filt").All() {
		box.Uncheck()
		box.Check()
	}
	check(true, "every log filter can be switched off and on")

	// Exporting the log: .txt, so it opens by double-click and mails as an attachment.
	if err := try(func() {
		name, path := p.ExpectDownload(10000, func() { p.L("#save").Click() })
		check(strings.HasSuffix(name, ".txt"), "the log exports as .txt", name)
		saved := filepath.Join(os.TempDir(), "porttool_export_check.txt")
		b, err := os.ReadFile(path)
		if err != nil {
			throw("reading the download: %v", err)
		}
		_ = os.WriteFile(saved, b, 0o644)
		body := string(b)
		first := "(empty)"
		if body != "" {
			first = strings.SplitN(body, "\n", 2)[0]
		}
		check(strings.HasPrefix(body, "PortTool log"), "the exported file says what it is on the first line", first)
		// A log exported to send somebody has to carry which port and which
		// firmware produced it, or it cannot be matched to a board later.
		check(strings.Contains(body, "control port:") && strings.Contains(body, "firmware:"),
			"the export records the port and the firmware it came from")
		n := len(splitLines(body))
		check(n > 4, "the export has the log lines under that header", fmt.Sprintf("%d lines", n))
	}); err != nil {
		Fail("FAIL  exporting the log threw: " + strings.SplitN(err.Error(), "\n", 2)[0])
		addFailure("log export")
	}
}

// splitLines is Python's str.splitlines for \n and \r\n text.
func splitLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// checkWhichLimits: a tick must say which limit set produced it, and limits
// switch only by choosing a named plan, never by editing a number.
func checkWhichLimits(p *Page) {
	Section("which limits the verdicts came from")
	// Decision 241: the header names the plan and its limit version in a "?"; it is chosen in the template.
	crit := p.L("#critbox")
	check(crit.Count() > 0 && crit.Visible(), "the page says which limits it is judging by, in the header")
	plan := crit.Attr("data-critplan")
	check(strings.HasSuffix(plan, ".json"), "a plan file supplies the limits", plan)
	tip := crit.TextContent()
	check(strings.Contains(tip, "限值版本") && p.L("#critplan").Count() == 0, "its ? shows the limit version; no plan picker in the R&D header", tip)
	// The template carries the plan.
	p.View("func")
	sel := p.L(`select[data-tplplanpick]`)
	if check(sel.Count() == 1, "the template window has a criteria plan picker") {
		options := sel.L("option").AllTextContents()
		// One standard (decision 255): the other plan is the no-wiring smoke run.
		smoke := ""
		for _, o := range options {
			if strings.Contains(o, "bench-smoke") {
				smoke = o
			}
		}
		if check(smoke != "", "the smoke plan is offered next to the default", strings.Join(options, ", ")) {
			sel.Select(smoke)
			p.Wait(600)
			got := p.Eval("() => fetch('/api/stagecfg').then(r => r.json()).then(j => j.plan)").S()
			check(got == smoke, "choosing it keeps it with the template", got)
			sel.Select("")
			p.Wait(600)
		}
	}
	p.View("rd")
	// No editable limit anywhere: that is the property being protected.
	check(p.L("#itemcards input[data-limit]").Count() == 0, "no limit is editable on the item cards")
}

// openSub opens step k's configuration in the template window.
func openSub(p *Page, k string) { p.View(k) }

// startedLines are the log lines of a session start: the command sent and the board's answer.
func startedLines(log string) []string {
	var out []string
	for _, l := range splitLines(log) {
		if strings.Contains(l, "> pt.start ") || strings.Contains(l, "OK started") {
			out = append(out, l)
		}
	}
	return out
}

func lport(port string) string { return `.lport[data-lport="` + port + `"]` }

// openInfo opens a card's 「说明」 so its explanations can be read (decision 195).
func openInfo(p *Page, card string) {
	b := p.L(card + ` > .ih button[data-info]`)
	if b.Count() > 0 && !strings.Contains(b.First().Attr("class"), "on") {
		b.First().Click()
		p.Wait(100)
	}
}

// attrs reads one attribute of every match, in order.
func attrs(l *Loc, name string) []string {
	var out []string
	for i := 0; i < l.Count(); i++ {
		out = append(out, l.Nth(i).Attr(name))
	}
	return out
}

func eqStrings(a []string, b ...string) bool { return slices.Equal(a, b) }

// checkLogFold: below 1400 px the log column folds to a strip by itself, the
// strip opens it and 收起 folds it again (decision 217); the window then goes
// back to the bench width.
func checkLogFold(p *Page) {
	narrow := func(w int64) {
		if err := chromedp.Run(p.ctx, emulation.SetDeviceMetricsOverride(w, benchH, 1, false)); err != nil {
			throw("viewport: %v", err)
		}
		p.Wait(400)
	}
	folded := func() bool { return p.Eval("() => document.querySelector('main.shell').classList.contains('logfolded')").B() }
	check(!folded() && p.L("#logfold").Visible() && !p.L("#logopen").Visible(), "at the bench width the log column is open, with 收起")
	narrow(1280)
	check(folded() && p.L("#logopen").Visible() && !p.L("#log").Visible() &&
		p.Eval("() => document.documentElement.scrollWidth <= innerWidth").B(),
		"at 1280 px the log folds to the strip by itself and the page needs no sideways scrolling")
	p.L("#logopen").Click()
	p.Wait(200)
	check(!folded() && p.L("#log").Visible(), "the strip opens the log")
	p.L("#logfold").Click()
	p.Wait(200)
	check(folded(), "收起 folds it again")
	p.L("#logopen").Click()
	narrow(benchW)
	check(!folded(), "back at the bench width the log is open")
}

// checkFiveBlocks: the redesigned shell (decision 97; PORTTOOL-FLOW.md
// C.3.6). Left menus only choose what is shown; clicking every menu sends no pt.start.
func checkFiveBlocks(p *Page) {
	Section("layout (decision 128)")
	check(p.L(".tab").Count() == 0, "no tab bar for the main flow")
	for _, b := range [][2]string{{"#connzone", "wiring"},
		{"#mid", "port list"}, {"#right", "test items"}, {"#logcol", "log"}} {
		check(p.L(b[0]).Visible(), "R&D: the "+b[1]+" block is on screen")
	}
	checkLogFold(p)
	// The test type is the top bar's chip; the fixture test is the big screen (C.3.6 「顶栏」).
	check(p.L("#typemenu").Count() == 0 && p.L("#tolinelink").Count() == 0, "no test-type menu and no link back: the type is the top bar's chip")

	// The connect-time address probe runs its own eth session (C.3.6 「网口」); a
	// real board's reply can land after the clear, so it is let finish first.
	_ = try(func() {
		p.WaitFunc("() => ((connInfo.boardIP || state.boardIP || {}).state || 'probing') !== 'probing'", nil, 20000)
	})
	p.Wait(300)
	p.L("#clear").Click()
	// The configurations are the template window's five step blocks (C.3.10 「模板」).
	for _, k := range []string{"func", "aging", "check", "safety", "user"} {
		openSub(p, k)
		check(strings.Contains(p.L(`.tplblk[data-tplstep="`+k+`"]`).Attr("class"), "cur") && p.Eval("view").S() == k,
			"clicking the template window's "+k+" block shows it")
	}
	p.View("rd")
	p.WaitSel(".lport", 0)
	// Every page open checks every port again (decision 247): let it finish,
	// it is not a menu sending pt.start.
	_ = try(func() { p.WaitFunc("() => rdAutoDone && !rdChecking && ((connInfo.boardIP || state.boardIP || {}).state || 'probing') !== 'probing'", nil, 30000) })
	p.Wait(1500)
	// Back on R&D the page is new and replays the log so far: cleared again.
	p.L("#clear").Click()
	rows := p.L(".lport:not(.dim)")
	for i := 0; i < rows.Count(); i++ {
		rows.Nth(i).Click()
	}
	p.Wait(300)
	p.WaitFunc("() => !(libRunning() || (libData.open || []).length) && !rdStarting && !rdBusy", nil, 15000)
	// The port header in two halves (PORTTOOL-FLOW.md C.3.6 「页头和日志」); nothing tested yet.
	hl, hr := p.L("#rtop .phl").Box(), p.L("#rtop .phr").Box()
	check(p.L("#rtop .phl h2").Count() == 1 && strings.Contains(p.L("#rtop .phl .sub").Text(), "端子") &&
		hl != nil && hr != nil && hr.X >= hl.X+hl.W,
		"R&D port header: name and terminals on the left half, the rest on the right", show([]any{hl, hr}))
	check(strings.TrimSpace(p.L("#rtop .phr").Text()) == "还没测过。",
		"a port not tested yet says only 还没测过。 on the right", p.L("#rtop .phr").Text())
	// Decision 137: the AI and DI pages read only after 开始读取.
	starts := startedLines(p.L("#log").Text())
	check(len(starts) == 0, "menus and the port list send no pt.start, the AI / DI pages included", cut(strings.Join(starts, " "), 200))

	names := attrs(p.L(".lport"), "data-lport")
	check(slices.Contains(names, "rtc") && slices.Contains(names, "eth") && slices.Contains(names, "din") &&
		slices.Contains(names, "can") && slices.Contains(names, "aout"),
		"the port list comes from the catalogue (rtc is the crystal page, decision 160)", strings.Join(names, " "))
	p.L(lport("can")).Click()
	p.Wait(200)
	ids := attrs(p.L("#itemcards .item"), "data-item")
	check(eqStrings(ids, "can.bus", "can.recover", "can.peer", "can.loop", "can.ext"),
		"R&D shows every CAN item as a card, the analyser window and disconnect-and-recover in the once group", show(ids))
	check(p.L(`#itemcards button[data-start="repeat"]`).Count() == 1 && p.L(`#itemcards button[data-start="once"]`).Count() == 0,
		"R&D: the repeatable group has its Start, the once group none (decisions 115, 116)")
	check(p.L(`#itemcards .item[data-item="can.recover"] .ih button[data-startitem="can.recover"]`).Count() == 1 &&
		p.L(`#itemcards input[data-pick="can.recover"]`).Count() == 0,
		"a once card has its own Start beside its name and no tick (decision 116)")
	check(p.L(`#itemcards button[data-startitem="can.bus"]`).Count() == 0 &&
		p.L(`#itemcards input[data-pick="can.bus"]`).Count() == 0,
		"the CAN analysis card has no Start and no tick: it starts from its window (decision 173)")
	var ticked []string
	for _, i := range ids {
		b := p.L(`#itemcards input[data-pick="` + i + `"]`)
		if b.Count() > 0 && b.Checked() {
			ticked = append(ticked, i)
		}
	}
	check(eqStrings(ticked, "can.peer"), "of one exclusive group only the first starts ticked", show(ticked))
	p.L(`#itemcards input[data-pick="can.ext"]`).Check()
	p.Wait(100)
	check(!p.L(`#itemcards input[data-pick="can.peer"]`).Checked(), "ticking one CAN mode unticks the others in its group")

	openSub(p, "func")
	p.L(lport("can")).Click()
	p.Wait(200)
	ids = attrs(p.L("#itemcards .item"), "data-item")
	check(eqStrings(ids, "can.peer"), "the functional test offers only the production CAN item", show(ids))
	checkTemplateCards(p)
	p.View("rd")

	// Decision 133: R&D is done by hand; the DI card has no data source.
	p.L(lport("din")).Click()
	p.Wait(200)
	check(p.L("#itemcards .diocard").Count() == 1 && p.L("#itemcards .diocard select[data-diosrc]").Count() == 0,
		"the R&D DI card has no data-source choice")
	check(p.Eval("(libPicks().find(p => p.id === 'din.level') || {}).peer").S() == "human",
		"and Start would send a person as the peer")
}

// checkLeftResize: the connection column is dragged wider and keeps that width
// across a reload (decision 112); the stored width is cleared afterwards.
func checkLeftResize(p *Page) {
	Section("widening the connection column")
	grip := p.L("#leftgrip")
	if !check(grip.Count() == 1 && grip.Visible(), "there is a handle on the connection column's edge") {
		return
	}
	before := p.L("#connzone").Box().W
	g := grip.Box()
	x, y := g.X+g.W/2, g.Y+200
	p.MouseMove(x, y, 1, false)
	p.MouseDown()
	p.MouseMove(x+60, y, 5, true)
	p.MouseMove(x+120, y, 5, true)
	p.MouseUp()
	after := p.L("#connzone").Box().W
	check(after > before+80, "dragging the handle widens the column", fmt.Sprintf("%.0f -> %.0f", before, after))
	p.Reload()
	p.WaitSel("#afterconn.live", 20000)
	kept := p.L("#connzone").Box().W
	check(math.Abs(kept-after) < 3, "the width is the same after a reload", fmt.Sprintf("%.0f vs %.0f", kept, after))
	// The width lives in the page memo's "ui" section (decision 162): cleared there.
	p.Eval("() => { uiMemo.leftw = ''; return memoSave(); }")
	p.Reload()
	p.WaitSel("#afterconn.live", 20000)
}

// checkTemplateCards: the template window's layer 3 (PORTTOOL-FLOW.md C.3.10
// 「模板」): ports with ticked / total, cards with settings and criteria only -
// no Start, no group duration, no result. Opened on 功能测试 · CAN.
func checkTemplateCards(p *Page) {
	Section("template window: configuration cards")
	check(p.L("#logcol").Count() == 0 || !p.L("#logcol").Visible(), "the template window shows no log")
	check(strings.Contains(p.L("#midtitle").Text(), "功能测试") && strings.HasSuffix(p.L("#midtitle").Text(), "· 端口"),
		"the port list is headed by its step", p.L("#midtitle").Text())
	cnt := p.L(`.lport[data-lport="can"] [data-ticked]`)
	cntText := "none"
	if cnt.Count() > 0 {
		cntText = cnt.Text()
	}
	check(cnt.Count() == 1 && regexp.MustCompile(`^\d+/\d+$`).MatchString(cnt.Text()), "each port says ticked / total", cntText)
	check(p.L("#afterconn button").HasText("开始").Count() == 0, "the template window has no start button")
	check(p.L(".tplblk").Count() == 5, "layer 2 is the five step blocks")
	hd := ""
	if p.L("#itemcards [data-sechd]").Count() > 0 {
		hd = p.L("#itemcards [data-sechd]").Text()
	}
	// Decision 216: the "this is config, results on the big screen" note is in the
	// heading's "?", so the heading text now ends with the "?" glyph.
	check(p.L("#itemcards [data-sechd]").Count() == 1 && strings.Contains(hd, "· CAN") && strings.Contains(hd, "功能测试") &&
		strings.Contains(p.L("#itemcards [data-sechd] .qtip").First().TextContent(), "改动当场记住"),
		"layer 3 is headed step · port, with the config note behind a \"?\"", hd)
	check(p.L("#itemcards button[data-start]").Count() == 0 && p.L(`#itemcards select[data-shell="duration"]`).Count() == 0 &&
		p.L("#itemcards .pill").Count() == 0,
		"the cards have no Start, no group duration and no result badge")
	heads := p.Eval("[...document.querySelectorAll('#itemcards table.crit tr:first-child')].map(r => r.children.length)")
	allTwo := heads.Len() > 0
	for _, n := range heads.Arr() {
		allTwo = allTwo && n.N() == 2
	}
	check(allTwo, "the criteria tables have 项目 / 预期 only, no 结果", heads.String())
}

var readItemRe = regexp.MustCompile(`^(ain\.read|aout\.out)\d$`)

// checkCfgItemNotes: layer 3 of the template window says, for every item of every port,
// what it tests, the peer, what a person fills, the criteria and how it runs
// in this step (PORTTOOL-FLOW.md C.3.6). Default configurations, no
// reference board connected.
func checkCfgItemNotes(p *Page) {
	Section("sub-test cards say what, peer, criteria and how each item runs")
	order := []string{"eth", "usb", "sd", "sdram", "din", "ain", "aout", "rs232", "rs485", "can", "dout", "relay", "temp"}
	for _, stage := range []string{"func", "user"} {
		openSub(p, stage)
		for _, port := range order {
			row := p.L(lport(port))
			ids := p.Eval(`p => itemsOf('`+stage+`', p).filter(it => !/\.cal\d$/.test(it.id)).map(it => it.id)`, port).Strings()
			if len(ids) == 0 {
				continue
			}
			row.Click()
			p.Wait(250)
			// AI / AO readings and outputs carry one note of method and criterion instead (decision 139).
			var reads, missing []string
			for _, i := range ids {
				if readItemRe.MatchString(i) {
					reads = append(reads, i)
				}
			}
			for _, i := range ids {
				if slices.Contains(reads, i) {
					continue
				}
				if strings.TrimSpace(p.L(`#itemcards [data-cfgrun="`+i+`"]`).Text()) == "" ||
					p.L(`#itemcards [data-cfgin="`+i+`"]`).Count() != 1 {
					missing = append(missing, i)
				}
			}
			check(len(missing) == 0, stage+" · "+port+": every item says how it runs here and which sub-tests have it", strings.Join(missing, ", "))
			if len(reads) > 0 {
				note := p.L(`#itemcards [data-cfgananote="` + port + `"]`)
				text := ""
				if note.Count() > 0 {
					text = note.Text()
				}
				check(note.Count() == 1 && strings.Contains(text, "测法") && strings.Contains(text, "判据") && strings.Contains(text, "±"+ptspec.AnalogTolPct()+" %") &&
					p.L(`#itemcards [data-cfgrun="`+reads[0]+`"]`).Count() == 0,
					stage+" · "+port+": one short note, method and criterion only (decision 139)", cut(text, 200))
			}
			if stage == "user" {
				check(p.L("#itemcards [data-userdemo]").Count() == 1, "user · "+port+": the page says the real board runs the demo")
			}
		}
	}
	run := func(i string) string { return p.L(`#itemcards [data-cfgrun="` + i + `"]`).Text() }

	openSub(p, "user")
	// Decision 139: SDRAM read/write is functional only; the demo has none. The window CRC is gone (decision 141).
	funcOnly := map[string][]string{"sdram": {}, "rs232": {}} // sdram.hold is in user level too (decision 184)
	for _, port := range []string{"sdram", "rs232"} {
		same := p.Eval("p => [itemsOf('user', p).map(it => it.id), itemsOf('func', p).map(it => it.id)]", port)
		user, fn := same.I(0).Strings(), same.I(1).Strings()
		var less []string
		for _, i := range fn {
			if !slices.Contains(funcOnly[port], i) {
				less = append(less, i)
			}
		}
		allIn := true
		for _, i := range funcOnly[port] {
			allIn = allIn && slices.Contains(fn, i)
		}
		check(len(user) > 0 && slices.Equal(user, less) && allIn,
			"user-level has the functional test's "+port+" items, less the functional-only ones (decisions 127, 139)", same.String())
	}

	openSub(p, "func")
	p.L(lport("eth")).Click()
	p.Wait(250)
	check(strings.Contains(run("eth.link"), "单次"), "func once: ETH link runs one time", run("eth.link"))
	p.L(lport("usb")).Click()
	p.Wait(250)
	check(p.L(`#itemcards .item[data-item="usb.info"] table.crit tr`).Count() >= 2,
		"USB enumeration has a criterion now (state configured)")
	p.L(lport("din")).Click()
	p.Wait(250)
	// Decisions 129, 196, 197: outside R&D the DI test method is the loop-back
	// harness, the reference board or an outside instrument, never a person;
	// the reference board by default.
	meth := p.L(`#itemcards select[data-cfgmethod="din"]`)
	opts := p.Eval("() => [...document.querySelectorAll('#itemcards select[data-cfgmethod=\"din\"] option')].map(o => o.value).join(',')").S()
	check(meth.Count() == 1 && meth.Value() == "ref" && opts == "self,ref,ext",
		"DI: the test method is the reference board by default; the harness and an outside instrument are the other choices (decisions 129, 196, 197)", opts)
	check(p.L(`#itemcards [data-cfghuman="din.level"]`).Count() == 0 &&
		p.L(`#itemcards [data-cfginfo="din.level"] table.crit tr`).Count() >= 2,
		"DI: nothing for a person to do, the criteria are on the card",
		cut(p.L(`#itemcards [data-cfginfo="din.level"]`).Text(), 300))
	p.L(lport("ain")).Click()
	p.Wait(250)
	// Decision 134: the default wiring is same-number, reference AO1 -> AI1, so AI1 read starts ticked.
	check(p.L(`#itemcards [data-cfgnoauto="ain.read1"]`).Count() == 0 && p.L(`#itemcards input[data-pick="ain.read1"]`).Checked(),
		"AI1 read starts ticked: the default wiring gives it the reference AO1 (decision 134)")
	// Decisions 136, 139: the range is a dropdown; the details stay in a summary that opens to the whole block.
	rs := p.L(`#itemcards [data-rngsum="AI1"]`)
	rsText := "no summary"
	if rs.Count() > 0 {
		rsText = cut(rs.First().Text(), 200)
	}
	check(rs.Count() >= 1 && rs.First().L("select").Count() == 0 && rs.First().L(`[data-rng="AI1"]`).Count() == 1 &&
		p.L(`#itemcards select[data-cfgrange="AI1"]`).Count() == 1,
		"the configuration card has AI1's range dropdown and a summary holding the range block (decisions 136, 139)", rsText)
	check(p.L(`#itemcards [data-cfghuman="ain.read2"]`).Count() == 0 &&
		strings.Count(p.L(`#itemcards [data-cfgananote="ain"]`).Text(), "±"+ptspec.AnalogTolPct()+" %") >= 1,
		"AI2 read: nobody types anything, the analog-accuracy criterion is on the card",
		cut(p.L(`#itemcards [data-cfgananote="ain"]`).Text(), 200))
	checkSharedRange(p)
	p.L(lport("can")).Click()
	p.Wait(250)
	check(p.L(`#itemcards select[data-peer="can.peer"]`).Value() == "pc", "CAN defaults to the PC with no reference board connected")
	check(p.L(`#itemcards .item[data-item="can.peer"] table.crit tr`).Count() == 4, "and lists only the PC peer's three criteria")
	p.L(lport("dout")).Click()
	p.Wait(250)
	check(p.L(`#itemcards [data-cfghuman="dout.load"]`).Count() == 0, "DO: nobody measures anything, the reference board reads it (decision 129)")
	p.L(lport("relay")).Click()
	p.Wait(250)
	check(p.L(`#itemcards [data-cfginfo="relay.cycle"]`).Count() == 1, "relays: what, criterion and how it runs under the card")

	p.View("rd")
}

// checkRdHasCfgItems: R&D is the fullest test type: an item a configuration
// offers is on its R&D card too, with the same parameters.
func checkRdHasCfgItems(p *Page) {
	Section("R&D has every configuration item, with the same parameters")
	p.View("rd")
	p.L(lport("aout")).Click()
	p.Wait(500)
	// Decisions 137, 138: in R&D the AO load is part of 实测, output from its one 开始 / 停止.
	blk := p.L(`#itemcards [data-anablk="meas"]`)
	blkText := "no block"
	if blk.Count() > 0 {
		blkText = cut(blk.Text(), 300)
	}
	check(p.L(`#itemcards [data-anablk="load"]`).Count() == 0 && blk.Count() == 1 && blk.L(`button[data-rdout="aout"]`).Count() == 1,
		"the R&D AO card has 带负载 merged into 实测, with one 开始 / 停止 (decisions 137, 138)", blkText)
	// DO under load keeps its output on, so it has no period (user 2026-11-26, PORTTOOL-FLOW C.3.6).
	for _, pi := range []struct {
		port, item string
		period     int
	}{{"din", "din.level", 1}, {"dout", "dout.load", 0}} {
		p.L(lport(pi.port)).Click()
		p.Wait(300)
		got := []int{p.L(`#itemcards [data-libparam="` + pi.item + `.ch"]`).Count(), p.L(`#itemcards [data-libparam="` + pi.item + `.period"]`).Count()}
		check(got[0] == 0 && got[1] == pi.period, fmt.Sprintf("the R&D %s block has %d period field(s); channels are the rows' ticks (decision 137)", pi.item, pi.period), show(got))
	}
	p.L(lport("relay")).Click()
	p.Wait(300)
	// Decision 216: the criterion is behind the card's "?" (hidden tip text).
	check(strings.Contains(p.L(`#itemcards .relaycard [data-relaycrit] .qtip`).First().TextContent(), "负载反馈的实际开合次数"), "the R&D relay card states its criterion in its \"?\"")
}

// checkSharedRange (decision 139): AI2's range set on the functional page is the
// aging page's too, and its test points go back to the new range's defaults.
func checkSharedRange(p *Page) {
	sel := p.L(`#itemcards select[data-cfgrange="AI2"]`)
	selText := "no dropdown"
	if sel.Count() > 0 {
		selText = sel.Value()
	}
	if !check(sel.Count() == 1 && sel.Value() == "i", "AI2's range dropdown starts on current (decision 134)", selText) {
		return
	}
	pts := p.L(`#itemcards input[data-ana-points="ain.read2"]`)
	pts.Fill("4, 12, 18")
	pts.Dispatch("change")
	p.Wait(400)
	sel.Select("v")
	p.Wait(500)
	got := p.L(`#itemcards input[data-ana-points="ain.read2"]`).Value()
	allOver := true
	for _, x := range strings.Split(strings.ReplaceAll(got, " ", ""), ",") {
		if x == "" {
			continue
		}
		f, err := strconv.ParseFloat(x, 64)
		allOver = allOver && err == nil && f > 20
	}
	check(got != "4, 12, 18" && allOver, "changing AI2 to voltage puts its test points back to the voltage defaults", got)
	openSub(p, "user")
	p.L(lport("ain")).Click()
	p.Wait(300)
	other := p.L(`#itemcards select[data-cfgrange="AI2"]`)
	otherText := "no dropdown"
	if other.Count() > 0 {
		otherText = other.Value()
	}
	check(other.Count() == 1 && other.Value() == "v", "the user-level page shows the same AI2 range", otherText)
	// Decision 203: ⑤ follows ①; only its duration is its own.
	check(other.Count() == 1 && other.Disabled() && p.L(`#lports input[data-cfgport="ain"]`).Disabled() &&
		p.L(`#itemcards [data-userdur="once"]`).Count() == 1,
		"the user-level page shows ①'s settings read-only, and runs once like ① (decision 203, user 2026-12-14)")
	openSub(p, "func")
	p.L(lport("ain")).Click()
	p.Wait(300)
	p.L(`#itemcards select[data-cfgrange="AI2"]`).Select("i")
	p.Wait(500)
}

// checkConnZone: the connection block and the log column
// (PORTTOOL-FLOW.md C.3.6 "连接区").
func checkConnZone(p *Page, com string) {
	Section("connection block")
	check(p.L("#connzone #ctlrow .crow").Count() == 1 && p.L("#connzone #boardclock").Count() == 1,
		"step three is one row, the registered control port, with the board time under it")
	// The control port row names no ID, not even on the hover (decision 264).
	uid := p.Eval(`() => fetch('/api/conn').then(r=>r.json()).then(c=>c.uid||'')`).S()
	ctlRow := p.L("#connzone #ctlrow .crow")
	ctlAll := ctlRow.Text() + " " + ctlRow.Attr("title")
	check(!strings.Contains(ctlAll, "UID") && (uid == "" || !strings.Contains(ctlAll, uid[len(uid)-8:])),
		"the control port row shows no board ID (decision 264)", ctlAll)
	// 「连着电脑的板子」 after the steps: real boards by UID; the simulated board is not listed.
	seen := p.L("#connzone #seenboards")
	check(seen.Count() == 1 && strings.Contains(seen.Text(), "连着电脑的板子"), "the boards list is in the wiring column", seen.Text())
	if realBoard {
		check(uid != "" && p.L(`#seenboards [data-seenuid="`+uid+`"]`).Count() == 1,
			"the boards list names the board on the control port by its UID", seen.Text())
	} else {
		check(p.L("#seenboards [data-seennone]").Count() == 1 && !strings.Contains(seen.Text(), "FACADE"),
			"on the simulated board the boards list says 没有", seen.Text())
	}
	// With the board connected on the shipped fixture the header shows no
	// firmware action and step 3 (the other ports) is open (decision 225).
	check(p.L("header [data-fwhead]").Count() == 0, "the header has no firmware action on the shipped fixture", p.L("header").Text())
	check(!strings.Contains(p.L("#rdstep3").Text(), "先完成第"),
		"with the board connected, step 3 (the other ports) is open", p.L("#rdstep3").Text())
	p.WaitSel("#connrows .crow", 0)
	keys := attrs(p.L("#connrows .crow"), "data-conn")
	check(eqStrings(keys, "usb", "eth", "rs485", "can", "ref", "knxusb", "instrument"),
		"step 3: USB, network, RS485 / CAN, reference board, KNX interface, instrument rows; no RS232 (it is the control port) and no ST-Link (it is step 1)", show(keys))
	// Decision 163: grouped by machine - the board under test, the reference board, this PC.
	check(eqStrings(attrs(p.L("#connrows .cgroup"), "data-cgroup"), "dut", "ref", "pc"),
		"the rows are grouped: board under test, reference board, this PC's devices")
	heads := p.L("#connrows .cghead")
	var names []string
	for i := 0; i < heads.Count(); i++ {
		names = append(names, heads.Nth(i).Text())
	}
	check(eqStrings(names, "被测板", "标准机", "电脑上的设备"), "each group is headed by its name", show(names))
	check(p.L(`#connrows select[data-pick]`).Count() == 0, "the rows show what the registration chose: no port dropdowns")
	check(strings.Contains(p.L(`.crow[data-conn="instrument"]`).Text(), "预留"), "the instrument row is reserved")

	// ST-Link: R&D tests one board, so step 1 shows at most one ST-Link row, and
	// the test instance refuses the blink API like other real hardware (decision 218).
	check(p.L(`#rdstep1 .crow[data-conn="stlink"]`).Count() == 1,
		"step 1 shows at most one ST-Link row")
	blink := p.Eval(`async () => { const r = await fetch('/api/stlink/blink', {method:'POST',` +
		` headers:{'Content-Type':'application/json'}, body: JSON.stringify({sn:'ANYSN', seconds:5})});` +
		` return await r.json(); }`)
	check(blink.Has("error") && !blink.K("ok").B(), "the test instance refuses the ST-Link blink API", blink.String())

	// The simulated board has no ST-Link and is not offline (decision 227).
	check(p.L(`#rdstep1 [data-rdoffline]`).Count() == 0 && p.L(`#rdstep2 #ctlrow`).Count() == 1,
		"the simulated board: not offline, step 2 has the board on RS232", p.L("#rdstep1").Text()+" | "+p.L("#rdstep2").Text())

	clock := p.L("#boardclock")
	_ = try(func() {
		p.WaitFunc(`/\d\d:\d\d:\d\d/.test(document.querySelector('#boardclock').textContent)`, nil, 5000)
	})
	first := clock.Text()
	if check(regexp.MustCompile(`\d\d:\d\d:\d\d`).MatchString(first), "the board time shows under the control port", first) {
		t0 := time.Now()
		_ = try(func() {
			p.WaitFunc("t => document.querySelector('#boardclock').textContent !== t", first, 2500)
		})
		second := clock.Text()
		check(second != first, fmt.Sprintf("the board time moves (%.1f s)", time.Since(t0).Seconds()), first+" -> "+second)
	}

	ver := p.L("#toolver").Text()
	check(regexp.MustCompile(`PC \d+\.\d+\.\d+`).MatchString(ver), "the header names the panel's own version (decision 112)", ver)
	// The 网口 row finds the board's address without a network test; the
	// simulated board's is this PC's 127.0.0.1 and says so on hover (C.3.6 「网口」,
	// short values only, decision 190).
	if realBoard {
		ok := try(func() {
			p.WaitFunc(`() => { const e = document.querySelector('#connrows .crow[data-conn="eth"] [data-ethip]');`+
				` return !!e && /^\d+\.\d+\.\d+\.\d+$/.test(e.dataset.ethip) && e.dataset.ethip !== '127.0.0.1'; }`, nil, 20000)
		}) == nil
		eth := p.L(`#connrows .crow[data-conn="eth"]`).Attr("title")
		check(ok && !strings.Contains(eth, "模拟板"), "the network row shows the board's own address right after connecting", eth)
	} else {
		ok := try(func() { p.WaitSel(`#connrows .crow[data-conn="eth"] [data-ethip="127.0.0.1"]`, 20000) }) == nil
		row := p.L(`#connrows .crow[data-conn="eth"]`)
		eth, tip := row.Text(), row.Attr("title")
		check(ok && strings.Contains(eth, "127.0.0.1") && !strings.Contains(eth, ":") && strings.Contains(tip, "模拟板"),
			"the network row shows the board's address right after connecting, the port and 模拟板 on hover", eth+" | "+tip)
	}

	log := p.L("#logcol").Box()
	right := log != nil
	for _, s := range []string{"#connzone", "#mid", "#right"} {
		b := p.L(s).Box()
		right = right && b != nil && log.X >= b.X+b.W-1
	}
	check(right, "the log is the rightmost column")
	p.L("#clear").Click()
	p.Wait(100)
	n := p.L("#log > *").Count()
	check(n <= 3, "clearing empties the log", fmt.Sprintf("%d lines left", n))
}

// checkGroup is one --only group: checks that only make sense together
// (a sweep and what reads its results) share one.
type checkGroup struct {
	name, what string
	run        func(p *Page)
}

// checkGroups are runChecks' checks in their order; the last rewires the
// simulated adapters and runs matching three times.
func checkGroups(com string) []checkGroup {
	return []checkGroup{
		{"layout", "five blocks, left column width, connection zone", func(p *Page) { checkFiveBlocks(p); checkLeftResize(p); checkConnZone(p, com) }},
		{"config", "configuration pages, their item notes, R&D has their items", func(p *Page) {
			checkCfgItemNotes(p)
			checkRdHasCfgItems(p)
			checkStageConfigs(p)
		}},
		{"runner", "R&D Start / Stop of item cards", checkItemRunner},
		{"relay", "the relay card in R&D", checkRelayRd},
		{"lse", "the crystal page", checkLsePage},
		{"sweep", "every port once, then what reads its results", func(p *Page) {
			checkEveryPort(p, com)
			checkCtrlCounts(p)
			checkNothingInEnglish(p)
			checkRunLogShown(p)
		}},
		{"timed", "timed runs, ports side by side", func(p *Page) { checkTimedReadable(p); checkPortsSideBySide(p) }},
		{"log", "the log pane", checkLogPane},
		{"limits", "which limits judge", checkWhichLimits},
		{"peer", "peer ports, errors, a field judged only when reported", func(p *Page) {
			checkPeerBinding(p)
			checkPeerErrorLine(p)
			checkAbsentField(p)
		}},
		{"can", "CAN card and analyser window", func(p *Page) { checkCanPeer(p); checkCanWindow(p, com) }},
		{"dout", "the R&D DO card", checkDoutBlink},
		{"analog", "the R&D AI / AO cards", checkAnalogCards},
		{"knx", "KNX frames, port verdict, analyser window", func(p *Page) {
			checkKnxPortVerdict(p)
			checkKnxWindow(p, com)
		}},
		{"rs232", "the RS232 baud", checkRs232Baud},
		{"recover", "pull and plug back cards", func(p *Page) { checkRecoverCards(p, com) }},
		{"dio", "the R&D DI / DO sessions, leave and come back", func(p *Page) { checkLiveCards(p, com) }},
		{"match", "adapter matching", func(p *Page) { checkAdapterMatch(p, com) }},
	}
}

// checkKNXTxTag: a fixture built with KNX_TX_IDLE_HIGH=1 has the normal build's
// version number, so the panel says the variant right after the board version
// (pt.id knx_tx=, PORTTOOL-FLOW C.3.6 「顶栏」). The simulated board is built
// from the normal sources and never reports it, so the page is rendered once
// with the state as the server serves it for such a board (the server side is
// ptpanel's TestKNXTxVariantInState), then put back.
func checkKNXTxTag(p *Page) {
	if p.Eval(`() => !!state.knxTx`).B() {
		// A real board running the test build: the header must already say so.
		check(p.L("#status [data-knxtx]").Count() == 1, "the board runs the KNX TX test build: the header says so after the version", p.L("#status").Text())
		return
	}
	check(p.L("#status [data-knxtx]").Count() == 0, "a normal fixture build shows no KNX TX variant in the header", p.L("#status").Text())
	got := p.Eval(`() => {
		const keep = state;
		state = Object.assign({}, keep, { knxTx: "idle_high" });
		renderHeader();
		const s = document.querySelector("#status");
		const tag = s.querySelector("[data-knxtx]");
		const r = { text: s.innerText, tag: tag ? tag.innerText : "", q: !!(tag && tag.nextElementSibling && tag.nextElementSibling.classList.contains("qmark")),
			tip: tag && tag.nextElementSibling ? tag.nextElementSibling.querySelector(".qtip").textContent : "",
			fwhead: !!document.querySelector("header [data-fwhead]"),
			tile: fwText({ fw: keep.firmware, want: keep.firmware, knx_tx: "idle_high" }) };
		state = keep;
		renderHeader();
		return JSON.stringify(r);
	}`).S()
	var r struct {
		Text, Tag, Tip, Tile string
		Q, Fwhead            bool
	}
	_ = json.Unmarshal([]byte(got), &r)
	check(regexp.MustCompile(`Bd \d+\.\d+\.\d+ TX反相测试版`).MatchString(r.Text) && r.Q,
		"the KNX TX test build: the header reads 'Bd <version> TX反相测试版' with a '?'", got)
	check(strings.Contains(r.Tip, "KNX_TX_IDLE_HIGH=1") && strings.Contains(r.Tip, "U12") && strings.Contains(r.Tip, "PB14"),
		"its '?' says it is the KNX_TX_IDLE_HIGH=1 build for the modified TX circuit", r.Tip)
	check(!r.Fwhead, "the variant alone does not offer to flash the package's fixture", got)
	check(strings.HasSuffix(r.Tile, " TX反相测试版"), "the big screen's tile says the variant after the version", r.Tile)
	check(p.L("#status [data-knxtx]").Count() == 0, "the header is back to the board's own state afterwards", p.L("#status").Text())
}
