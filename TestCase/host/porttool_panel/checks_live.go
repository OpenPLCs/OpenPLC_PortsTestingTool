package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// waitJS checks that js turns truthy within 10 s; on failure the detail is detailJS's value.
func waitJS(p *Page, js string, arg any, what, detailJS string) bool {
	if try(func() { p.WaitFunc(js, arg, 10000) }) == nil {
		return check(true, what)
	}
	return check(false, what, p.Eval(detailJS, arg).String())
}

// sendRaw sends one line from the log column's raw-command box; on the full
// test's page, where that column gives way to the run status (decision 128),
// the same request the box makes.
func sendRaw(p *Page, cmd string) {
	if p.L("#raw").Visible() {
		p.L("#raw").Fill(cmd)
		p.L("#send").Click()
	} else {
		p.Eval("c => run(c)", cmd)
	}
	p.Wait(500)
}

func trimmed(ss []string) []string {
	var out []string
	for _, s := range ss {
		out = append(out, strings.TrimSpace(s))
	}
	return out
}

// checkDoutBlink: the R&D DO card (decisions 137, 206, 212): no 开始, one 输出 /
// 停止输出 for the single table, each channel picking 带负载 / 翻转 / PWM. PWM duty
// is checked on the page; a PWM row's duty follows edits while it outputs
// (decision 210); the toggle count stops by itself after the plan's toggles
// and is judged by the count typed. The simulated board has no LEDs or scope:
// the count typed is the board's own, and the scope verdict is the person's.
func checkDoutBlink(p *Page) {
	Section("DO card: one 输出 table, each row 带负载/翻转/PWM, no 开始 (decisions 206, 212)")
	p.View("rd")
	p.L(lport("dout")).Click()
	p.Wait(300)
	card := p.L(`#itemcards [data-diocard="dout"]`)
	check(card.L("select[data-diosrc]").Count() == 0, "the DO card has no data source")
	check(!slices.Contains(trimmed(card.L("button").AllTexts()), "开始"), "the DO card has no 开始 (decision 137)")
	check(card.L(`button[data-rdout="dout:out"]`).Count() == 1 && card.L(`button[data-rdout="dout:pwm"]`).Count() == 0,
		"the DO card has one 输出 table, no separate PWM table (decision 212)")
	check(card.L(`[data-dioblk="out"] input[data-rdtick="out|1"]`).Count() == 1 &&
		card.L(`[data-dioblk="out"] select[data-diomode]`).Count() == 8 &&
		card.L(`[data-dioblk="out"] select[data-diomode="1"] option`).Count() == 4,
		"the 输出 table has a tick and a four-way mode (输出高/输出低/翻转/PWM) per row (decisions 212, 239)")
	check(p.Eval("!(libRunning() || (libData.open || []).length)").Truthy(), "opening the DO page outputs nothing")
	// A PWM row carries its own frequency and duty, checked on the page.
	p.L(`#itemcards select[data-diomode="2"]`).Select("pwm")
	p.Wait(200)
	check(p.L(`#itemcards input[data-diopwmduty="2"]`).Count() == 1 && p.L(`#itemcards input[data-diopwmfreq="2"]`).Count() == 1,
		"a PWM row shows its own frequency and duty; non-PWM rows do not")
	p.L(`#itemcards input[data-diopwmduty="2"]`).Fill("300")
	p.L(`#itemcards input[data-diopwmduty="2"]`).Dispatch("change")
	p.Wait(200)
	// The cell itself goes red with the range under it and is not kept (C.3.6 「填数超量程」).
	duty := p.L(`#itemcards input[data-diopwmduty="2"]`)
	hint := p.L(`#itemcards [data-dioblk="out"] tr[data-ch="2"] .cellhint:not([hidden])`)
	ht := "no red cell"
	if hint.Count() > 0 {
		ht = hint.Text()
	}
	check(strings.Contains(duty.Attr("class"), "badcell") && hint.Count() == 1 && strings.Contains(hint.Text(), "255"),
		"a duty above 255 at 8 bits is refused on the page before anything is sent", ht)
	p.L(`#itemcards input[data-diopwmduty="2"]`).Fill("64")
	p.L(`#itemcards input[data-diopwmduty="2"]`).Dispatch("change")
	p.Wait(200)
	check(!strings.Contains(p.L(`#itemcards input[data-diopwmduty="2"]`).Attr("class"), "badcell"), "and accepted once it fits")
	p.L(`#itemcards select[data-diomode="2"]`).Select("drop")
	p.Wait(200)
	// One 输出 table, a mode per row (decision 206): DO1 toggles and stops by
	// itself, DO2 under load stays on.
	p.L(`#itemcards select[data-diomode="1"]`).Select("blink")
	p.Wait(200)
	p.L(`#itemcards input[data-rdtick="out|1"]`).SetChecked(true)
	p.L(`#itemcards input[data-rdtick="out|2"]`).SetChecked(true)
	// Which outputs the board reports on while it blinks (its frames, not the command).
	p.Eval("() => { window.__doSeen = new Set(); window.__doT = setInterval(() => { const lv = rdLive('dout');" +
		" if (lv && String(lv.mode).includes('blink') && lv.duty) { lv.duty.forEach((d, i) => { if (d === 0 && i < 2) { __doSeen.add(i + 1); } }); } }, 20); }")
	p.L(`#itemcards button[data-rdout="dout:out"]`).Click()
	if !waitJS(p, "() => { const lv = rdLive('dout'); return !!lv && lv.blink_of > 0 && lv.blink >= lv.blink_of; }", nil,
		"the ticked DO toggles the plan's count and stops by itself", "() => libState('dout.manual')") {
		p.Eval("libStop()")
		return
	}
	n := int(p.Eval("rdLive('dout').blink_of").N())
	seen := p.Eval("() => { clearInterval(__doT); return [...__doSeen]; }")
	check(seen.Len() == 1 && seen.I(0).N() == 1, "only DO1 went dark while toggling: DO2 under load stayed on", seen.String())
	check(p.Eval("((rdLive('dout') || {}).duty || [])[1] > 0").Truthy(), "DO2 under load is still on once DO1 has stopped toggling")
	v := p.L(`#itemcards input[data-diostd="blink|1"]`)
	v.Fill(strconv.Itoa(n))
	v.Dispatch("change")
	waitJS(p, "() => (document.querySelector('[data-dioblk=\"out\"] [data-cmp=\"1\"]') || {dataset: {}}).dataset.pass === '1'", nil,
		fmt.Sprintf("the %d toggles typed are judged right as they are typed", n), "() => libState('dout.manual')")
	p.L(`#itemcards button[data-rdout="dout:out"]`).Click()
	waitJS(p, "() => { const s = libState('dout.blink') || {}; return !(libRunning() || (libData.open || []).length) && (s.chans || []).length === 1"+
		" && s.chans[0].ch === 1 && s.chans[0].outcome === 'PASS'; }", nil,
		"停止输出 records only the ticked DO1 on the toggle count, passed", "() => libState('dout.blink')")
	check(p.Eval("!((libState('dout.load') || {}).chans || []).some(c => c.ch === 2)").Truthy(),
		"DO2 under load had no value typed and is not judged")
	p.L(`#itemcards input[data-rdtick="out|1"]`).SetChecked(false)
	p.L(`#itemcards input[data-rdtick="out|2"]`).SetChecked(false)
	p.L(`#itemcards select[data-diomode="1"]`).Select("drop")

	// PWM joins the same 输出 table (decision 212): a PWM row outputs with the
	// others, its duty follows edits while running (decision 210), and the
	// person's scope verdict records on dout.square.
	p.L(`#itemcards select[data-diomode="3"]`).Select("pwm")
	p.Wait(200)
	p.L(`#itemcards input[data-diopwmduty="3"]`).Fill("64")
	p.L(`#itemcards input[data-diopwmduty="3"]`).Dispatch("change")
	p.L(`#itemcards input[data-rdtick="out|3"]`).SetChecked(true)
	p.L(`#itemcards button[data-rdout="dout:out"]`).Click()
	if !waitJS(p, "() => { const lv = rdLive('dout'); return !!lv && !!lv.duty && lv.duty[2] === 64; }", nil,
		"输出 drives the PWM row DO3 at its own duty, in the one session", "() => (rdLive('dout') || {}).duty") {
		p.Eval("libStop()")
		return
	}
	p.L(`#itemcards input[data-diopwmduty="3"]`).Fill("100")
	p.L(`#itemcards input[data-diopwmduty="3"]`).Dispatch("change")
	waitJS(p, "() => { const lv = rdLive('dout'); return !!lv && !!lv.duty && lv.duty[2] === 100; }", nil,
		"editing the PWM duty while it outputs re-sends it at once (decision 210)", "() => (rdLive('dout') || {}).duty")
	p.L(`#itemcards select[data-diostd="pwmok|3"]`).Select("1")
	waitJS(p, "() => (document.querySelector('[data-dioblk=\"out\"] tr[data-ch=\"3\"] [data-cmp=\"3\"]') || {dataset:{}}).dataset.pass === '1'", nil,
		"a PWM row's scope verdict is judged as it is picked", "() => (rdLive('dout') || {}).blocks")
	p.L(`#itemcards button[data-rdout="dout:out"]`).Click()
	waitJS(p, "() => { const s = libState('dout.square') || {}; return !(libRunning() || (libData.open || []).length) && (s.chans || []).length === 1"+
		" && s.chans[0].ch === 3 && s.chans[0].outcome === 'PASS'; }", nil,
		"停止输出 records the PWM row DO3 on dout.square, passed (decision 212)", "() => libState('dout.square')")
	p.L(`#itemcards input[data-rdtick="out|3"]`).SetChecked(false)
	p.L(`#itemcards select[data-diomode="3"]`).Select("drop")
}

// checkLiveCards: the R&D DI and DO cards (decisions 108, 137; PORTTOOL-FLOW.md
// C.3.6 「研发四张卡的会话」「离开端口页」): opening the DI page sends no pt.start,
// 开始读取 starts the reading, lamps and counts follow the inputs live, all eight
// levels and the ticked encoder groups are judged as values are typed and
// recorded on 停止读取 or on leaving (decision 151); coming back shows the last
// test time, the kept result and the typed values and reads nothing. DO outputs
// only the ticked rows on 输出. The person's signals are sim.din / sim.quad, so
// this proves the card and the round trip, not real 24 V inputs or a meter.
func checkLiveCards(p *Page, com string) {
	Section("R&D DI / DO cards: 开始读取 / 停止读取, ticked rows, leave and come back")
	if !isSim(com) {
		check(true, "not on a simulated board - the inputs need a person, checked by hand")
		return
	}

	p.View("rd")
	dinStarts := func() int { return strings.Count(p.L("#log").Text(), "> pt.start din") }
	n0 := dinStarts()
	p.L(lport("din")).Click()
	card := p.L(`#itemcards [data-diocard="din"]`)
	p.Wait(1500)
	n1 := dinStarts()
	check(!p.Eval("!!rdLive('din')").B() && n1 == n0 && card.L(`[data-rdnote="din"]`).Count() == 1,
		"opening the DI page sends no pt.start: it waits for 开始读取 (decision 137)", fmt.Sprintf("%d -> %d", n0, dinStarts()))
	card.L(`button[data-rdread="din"]`).Click()
	waitJS(p, "() => !!rdLive('din')", nil, "开始读取 starts the DI reading", "() => [libData.running, rdReadWhy]")
	waitJS(p, `n => (document.querySelector('#log').innerText.match(/> pt\.start din /g) || []).length > n`, n0,
		"the log shows the pt.start the panel sent, word for word (C.3.6 「研发测试」)",
		"() => document.querySelector('#log').innerText.slice(-300)")
	check(strings.TrimSpace(card.L(`button[data-rdread="din"]`).Text()) == "停止读取", "while it reads the button is 停止读取")
	check(!slices.Contains(trimmed(card.L("button").AllTexts()), "开始") && card.L(`[data-libparam="din.level.ch"]`).Count() == 0,
		"the DI card has no 开始 and no channel parameter: the rows are ticked")
	lamp := "c => (document.querySelector('[data-dioblk=\"level\"] [data-di=\"' + c + '\"]') || {dataset: {}}).dataset.on"
	sendRaw(p, "sim.din 0x05")
	waitJS(p, "() => ("+lamp+")(1) === '1' && ("+lamp+")(2) === '0'", nil, "the lamps follow the inputs live", "() => (rdLive('din') || {}).bits")
	cmp := "([b, c]) => (document.querySelector('[data-dioblk=\"' + b + '\"] [data-cmp=\"' + c + '\"]') || {dataset: {}}).dataset.pass"
	check(card.L(`input[data-rdtick^="level|"]`).Count() == 0 && card.L(`[data-dioblk="level"] tr[data-ch]`).Count() == 8,
		"逐路电平 has no ticks: all eight rows are read (decision 151 item 4)")
	quad := card.L(`[data-dioblk="quad"]`)
	// Decision 216: "two neighbouring DI form one A/B pair" is now in the block
	// heading's "?" tip, not an inline line.
	check(strings.Contains(quad.Text(), "编码器计数") && !strings.Contains(card.Text(), "正交") &&
		strings.Contains(quad.L(".khead .qtip").First().TextContent(), "DI1+DI2"),
		"the block is called 编码器计数 and says (in its \"?\") two neighbouring DI form one A / B pair (decision 151 item 4)")
	for _, ch := range []int{1, 2} {
		p.L(fmt.Sprintf(`#itemcards select[data-diostd="level|%d"]`, ch)).Select("1")
	}
	waitJS(p, "() => ("+cmp+")(['level', 1]) === '1' && ("+cmp+")(['level', 2]) === '0'", nil,
		"DI1 high matches the standard high, DI2 low does not, marked as chosen", "() => (rdLive('din') || {}).blocks")

	counts := "() => [...document.querySelectorAll('[data-dioblk=\"quad\"] tr[data-group]')].map(r => r.children[3].textContent).join(',')"
	// sim.quad steps every pair from A = B = 0, so the inputs start there.
	sendRaw(p, "sim.din 0x00")
	p.Wait(500)
	p.L(`#itemcards button[data-livereset="din.quad"]`).Click()
	waitJS(p, "() => ("+counts+")() === '0,0,0,0'", nil, "清零 puts every count back to 0", counts)
	// 27 steps end each pair on A high, B low: DI1 high, DI2 low again for the level
	// rows judged at 停止读取, with no jump the decoder would count as an error.
	sendRaw(p, "sim.quad 27")
	waitJS(p, "() => ("+counts+")() === '27,27,27,27'", nil, "27 steps sent count 27 in every group", counts)
	p.L(`#itemcards input[data-rdtick="quad|1"]`).SetChecked(true)
	ref := p.L(`#itemcards [data-liveref="din.quad|1"]`)
	ref.Fill("27")
	ref.Dispatch("change")
	waitJS(p, "() => ("+cmp+")(['quad', 1]) === '1'", nil, "the 27 steps typed for group 1 match", "() => rdLive('din')")

	// 停止读取 records all eight levels (no standard: stopped) and the ticked groups.
	card.L(`button[data-rdread="din"]`).Click()
	got := "() => [libState('din.level'), libState('din.quad')].map(s => ((s || {}).chans || []).map(c => c.name + ':' + c.outcome).join(',')).join(' | ')"
	var stopped []string
	for c := 3; c <= 8; c++ {
		stopped = append(stopped, fmt.Sprintf("DI%d:STOPPED", c))
	}
	want := "DI1:PASS,DI2:FAIL," + strings.Join(stopped, ",") + " | DI1/DI2:PASS"
	waitJS(p, "w => !(libRunning() || (libData.open || []).length) && ("+got+")() === w", want,
		"停止读取 records DI1 passed, DI2 failed, DI3-8 stopped (no standard) and the ticked group 1 passed", got)
	p.L(lport("temp")).Click()
	p.Wait(300)
	n0 = dinStarts()
	p.L(lport("din")).Click()
	p.Wait(1000)
	check(!p.Eval("!!rdLive('din')").B() && dinStarts() == n0, "coming back does not start the reading")
	last := p.L(`#rtop [data-lasttime="din"]`).Text()
	res := p.L(`#rtop [data-lastres="din"]`)
	check(strings.HasPrefix(last, "20") && res.Count() == 1 && strings.Contains(res.Text(), "DI2"),
		"the DI page shows its last test time and the kept results", last)
	check(p.L("#rtop h2").Count() == 1 && p.L("#itemcards [data-lasttest]").Count() == 0,
		"the last test sits in the one header block with the port name, not above the cards (decision 139)")
	keys := p.Eval("async () => { const m = await api('/api/memo'); return [rdUid, Object.keys(m.rd || {}).filter(k => k.startsWith('snap|'))]; }")
	uid, snaps := keys.I(0), keys.I(1).Strings()
	check(uid.Truthy() && slices.Contains(snaps, "snap|"+uid.S()+"|din") && !slices.Contains(snaps, "snap|din"),
		"the kept round is filed under the board's UID (snap|<UID>|din)", keys.String())
	check(p.L(`#itemcards select[data-diostd="level|1"]`).Value() == "1" && p.L(`#itemcards input[data-rdtick="quad|1"]`).Checked() &&
		p.L(`#itemcards [data-liveref="din.quad|1"]`).Value() == "27",
		"the standard values, ticks and typed steps are still there")
	sendRaw(p, "sim.din 0xFF")
	card.L(`button[data-rdread="din"]`).Click()
	waitJS(p, "() => !!rdLive('din')", nil, "开始读取 once more", "() => [libData.running, rdReadWhy]")
	for _, ch := range []int{1, 2} {
		p.L(fmt.Sprintf(`#itemcards select[data-diostd="level|%d"]`, ch)).Select("")
	}

	// DO: the DI reading stays open across the switch (decision 204); 全部停止 ends it.
	p.L(lport("dout")).Click()
	p.Wait(800)
	check(p.Eval("!!rdLive('din') && !rdLive('dout')").B() &&
		strings.Contains(p.L(`#lports [data-portopen="din"]`).Text(), "读取中"),
		"switching DI for DO keeps the reading, the port list marks DI 读取中; DO outputs nothing yet",
		p.L("#lports").Text())
	check(strings.Contains(p.L("#stopall").Text(), "全部停止（1）"), "全部停止 counts the one open session", p.L("#stopall").Text())
	p.L("#stopall").Click()
	lv8 := "() => ((libState('din.level') || {}).chans || []).map(c => c.name + ':' + c.outcome).join(',')"
	var all8 []string
	for c := 1; c <= 8; c++ {
		all8 = append(all8, fmt.Sprintf("DI%d:STOPPED", c))
	}
	waitJS(p, "w => !rdLive('din') && ("+lv8+")() === w", strings.Join(all8, ","),
		"no standard chosen on any DI: 全部停止 records all eight stopped", lv8)
	check(p.L(`#lports [data-portopen]`).Count() == 0 && p.L("#stopall").Disabled(),
		"nothing open: no 读取中 left in the list, 全部停止 greyed")
	p.L(`#itemcards input[data-rdtick="out|3"]`).SetChecked(true)
	p.L(`#itemcards button[data-rdout="dout:out"]`).Click()
	waitJS(p, "() => { const lv = rdLive('dout'); return !!lv && !!lv.duty && lv.duty[2] > 0 && lv.duty[3] === 0 && lv.duty[0] === 0; }", nil,
		"输出 on 带负载 turns on only the ticked DO3", "() => (rdLive('dout') || {}).duty")
	duty := p.Eval("(rdLive('dout') || {}).duty || []").Arr()
	only3 := len(duty) == 8
	for i, d := range duty {
		only3 = only3 && ((d.N() > 0) == (i == 2))
	}
	check(only3, "the board is told the eight duties in one line", show(duty))
	check(strings.TrimSpace(p.L(`#itemcards button[data-rdout="dout:out"]`).Text()) == "停止输出" &&
		p.L(`#itemcards button[data-rdout="dout:pwm"]`).Count() == 0,
		"the button turns to 停止输出; there is no separate PWM table (decision 212)")
	heads := func(b string) string { return strings.Join(p.L(`#itemcards [data-dioblk="`+b+`"] th`).AllTexts(), " ") }
	check(strings.Contains(heads("out"), "模式") && strings.Contains(heads("out"), "实测值") && strings.Contains(heads("out"), "频率"),
		"输出 has mode, frequency and a standard/check column (decisions 206, 212)", heads("out"))
	v := p.L(`#itemcards input[data-diostd="load|3"]`)
	// A half-typed decimal survives the live card's redraws.
	v.Fill("0.")
	time.Sleep(2500 * time.Millisecond)
	check(v.Value() == "0.", "typing 0. into 测量值 during 输出 keeps the dot across redraws", v.Value())
	v.Fill("23.5")
	v.Dispatch("change")
	waitJS(p, "() => ("+cmp+")(['out', 3]) === '1'", nil, "measured 23.5 V on a 24 V supply (a 0.5 V drop) meets the criterion (decision 239)", "() => (rdLive('dout') || {}).blocks")
	// 压降上限 is a parameter on the card (decision 164): default 1 V from the plan; changed during 输出, DO3 is judged again.
	lim := func() *Loc { return p.L(`#itemcards input[data-libparam="dout.load.drop_max"]`) }
	check(lim().Count() == 1 && lim().Value() == "1",
		"输出 shows 压降上限 with the plan's 1 V (one table now mixes modes, so the limit is a parameter above, not in the result head; decision 212)", heads("out"))
	lim().Fill("0.4")
	lim().Dispatch("change")
	waitJS(p, "() => ("+cmp+")(['out', 3]) === '0'", nil, "with 压降上限 0.4 V the 0.5 V drop is judged again and fails", "() => (rdLive('dout') || {}).blocks")
	lim().Fill("1")
	lim().Dispatch("change")
	waitJS(p, "() => ("+cmp+")(['out', 3]) === '1'", nil, "back to 1 V it passes again", "() => (rdLive('dout') || {}).blocks")
	// 输出低 (decision 239): DO5 held off while ticked; its measured terminal ≤ 1 V meets it.
	p.L(`#itemcards select[data-diomode="5"]`).Select("low")
	p.L(`#itemcards input[data-rdtick="out|5"]`).SetChecked(true)
	lo := p.L(`#itemcards input[data-diostd="low|5"]`)
	lo.Fill("0.2")
	lo.Dispatch("change")
	waitJS(p, "() => { const lv = rdLive('dout'); return ("+cmp+")(['out', 5]) === '1' && !!lv && !!lv.duty && lv.duty[4] === 0; }", nil,
		"输出低 keeps DO5 off and a measured 0.2 V meets it", "() => (rdLive('dout') || {}).blocks")
	p.L(`#itemcards input[data-rdtick="out|5"]`).SetChecked(false)
	p.L(`#itemcards select[data-diomode="5"]`).Select("drop")
	// Ticking DO4 while it outputs turns DO4 on at once; left blank, it is not judged.
	p.L(`#itemcards input[data-rdtick="out|4"]`).SetChecked(true)
	waitJS(p, "() => { const lv = rdLive('dout'); return !!lv && !!lv.duty && lv.duty[3] > 0 && lv.duty[4] === 0; }", nil,
		"ticking DO4 during 输出 turns it on too: only ticked rows output (decision 151 item 9)", "() => (rdLive('dout') || {}).duty")
	p.L(`#itemcards button[data-rdout="dout:out"]`).Click()
	waitJS(p, "() => { const s = libState('dout.load') || {}; return !(libRunning() || (libData.open || []).length) && (s.chans || []).map(c => c.name + ':' + c.outcome).join(',') === 'DO3:PASS'; }",
		nil, "停止输出 ends the output and records DO3 on DO 带负载; DO4 had no 测量值 and is not judged", "() => libState('dout.load')")
	p.L(`#itemcards input[data-rdtick="out|4"]`).SetChecked(false)
}
