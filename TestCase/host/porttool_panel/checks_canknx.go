package main

import (
	"encoding/json"
	"fmt"
	"strings"
)

// checkCanWindow: the CAN analyser window (decisions 111, 172, PORTTOOL-FLOW.md
// C.3.6 "CAN 分析"): the card's 打开高级窗口 starts can.bus and opens the
// window without Start (decision 171); a box the page refuses says why under
// that box; one send form with a direction, each direction's frame is matched
// on the other side and the line under the form says so; 停止连续发 stops both
// directions' repeats; the record is a list of fixed height; ending it records.
// On the simulated board the analyser end is the panel-side wire (simboard),
// not a CANable - no bit rate, no transceiver.
func checkCanWindow(p *Page, com string) {
	Section("CAN: the analyser window")
	if !isSim(com) {
		check(true, "a real bench: needs the CANable - not run here")
		return
	}
	p.View("rd")
	p.L(lport("can")).Click()
	p.Wait(300)
	if !check(p.L(`#itemcards .item[data-item="can.bus"]`).Count() == 1, "the CAN port has the analyser card") {
		return
	}
	check(p.L(`#itemcards button[data-startitem="can.bus"]`).Count() == 0, "the analyser card has no Start (decision 173)")
	p.L(`#itemcards button[data-canwin-open="can.bus"]`).Click()
	if try(func() {
		p.WaitSel("#canwin:not([hidden])", 20000)
		p.WaitFunc("() => !!(libData.states['can.bus'] || {}).running", nil, 20000)
	}) != nil {
		check(false, "打开高级窗口 starts the item and opens the window without Start", cut(p.Eval("libData.states['can.bus']").String(), 300))
		return
	}
	check(true, "打开高级窗口 starts the item and opens the window without Start")
	check(p.L("#cwrepf").Hidden(), "the interval and count are hidden until 连续发 is ticked")
	dir := func(side string) { p.L(`#canwin button[data-cwdir="` + side + `"]`).Click() }
	fill := func(id, data string) {
		p.L(`#canwin input[data-cw="id"]`).Fill(id)
		p.L(`#canwin input[data-cw="data"]`).Fill(data)
	}
	// Decision 171: more than one send needs an interval of at least 50 ms;
	// the refusal shows under the interval box, nothing is sent.
	dir("board")
	fill("123", "112233")
	p.L("#cwrep").SetChecked(true)
	p.L(`#canwin input[data-cw="every"]`).Fill("1")
	p.L(`#canwin input[data-cw="count"]`).Fill("5")
	p.L("#cwsend").Click()
	everyErr := p.L(`#canwin [data-cwerr="every"]`)
	check(strings.Contains(everyErr.Text(), "50"), "an interval under 50 ms with a count of 5 is refused under the interval box", everyErr.Text())
	check(p.L("#cwerr").Hidden(), "and not on the window's error line", p.L("#cwerr").Text())
	check(p.Eval(`document.querySelector("#cwsend").dataset.stop !== "1"`).B(), "and nothing repeats")
	p.L("#cwrep").SetChecked(false)
	fill("123", "11 22 33")
	p.L("#cwsend").Click()
	if try(func() {
		p.WaitSel(`#canwin tr[data-cwrow="msg"][data-from="board"][data-pc="1"][data-match="ok"]`, 10000)
		p.WaitSel("#cwresult.ok", 5000)
	}) == nil {
		check(true, "被测板 → 电脑: matched on the PC side, and the line under the form says it arrived")
	} else {
		check(false, "被测板 → 电脑: matched on the PC side, and the line under the form says it arrived",
			cut(p.L("#cwresult").Text()+" | "+p.L("#cwtable").Text(), 300))
	}
	check(p.L("#cwerr").Hidden() && everyErr.Text() == "", "a good send clears the refusals", p.L("#cwerr").Text()+" | "+everyErr.Text())
	dir("pc")
	fill("7FF", "AA")
	p.L("#cwsend").Click()
	if try(func() {
		p.WaitSel(`#canwin tr[data-cwrow="msg"][data-from="pc"][data-board="1"][data-match="ok"]`, 10000)
		p.WaitFunc("() => /7FF/.test(document.querySelector('#cwresult').textContent) &&"+
			" document.querySelector('#cwresult').classList.contains('ok')", nil, 5000)
	}) == nil {
		check(true, "电脑 → 被测板: matched on the board side, and the line under the form follows the new send")
	} else {
		check(false, "电脑 → 被测板: matched on the board side, and the line under the form follows the new send",
			cut(p.L("#cwresult").Text()+" | "+p.L("#cwtable").Text(), 300))
	}
	// Decision 245: one frame a row, both sides beside each other; the time is a date and time.
	check(p.L(`#canwin tr[data-cwrow="msg"]`).Count() == 2, "two frames sent, two rows: each side's send and the other's receipt are one row",
		cut(p.L("#cwtable").Text(), 300))
	tm := p.L(`#canwin tr[data-cwrow="msg"] td`).First().Text()
	check(p.Eval(`s => /^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d\.\d{3}$/.test(s)`, tm).B(), "the time is a date and time of day", tm)
	_ = try(func() { p.WaitSel(`#canwin [data-cwbus="ok"] .qmark`, 5000) })
	check(p.L(`#canwin [data-cwbus="ok"] .qmark`).Count() == 1, "the green ? says board and PC are on one working bus", p.Eval("JSON.stringify(canBusSay(canMsgs(canWin.v.rows||[]), canWin.v, 99999))").S())
	p.L(`#canwin button[data-cwview="board_tx"]`).Click()
	check(p.L(`#canwin tr[data-cwrow="msg"]`).Count() == 1, "板子发的 keeps the board's frame only")
	p.L(`#canwin button[data-cwview="all"]`).Click()
	check(p.L("#cwend").Count() == 0 && p.L("#cwstart").Text() == "暂停", "no 结束 at the bottom; the title bar reads 暂停 while it runs", p.L("#cwstart").Text())
	// Decision 151 #7: 停止连续发 stops both directions' repeats, the session stays up.
	p.L("#cwrep").SetChecked(true)
	p.L(`#canwin input[data-cw="every"]`).Fill("100")
	p.L(`#canwin input[data-cw="count"]`).Fill("1000")
	for _, side := range []string{"board", "pc"} {
		dir(side)
		p.L("#cwsend").Click()
	}
	both := "() => { const c = (libData.states['can.bus'].live || {}).can || {};" +
		" return !!((c.board || {}).every && (c.pc || {}).every); }"
	if try(func() {
		p.WaitFunc(both, nil, 5000)
		p.WaitSel(`#cwsend[data-stop="1"]`, 5000)
	}) == nil {
		check(true, "both directions repeat and 发送 turns into 停止")
	} else {
		check(false, "both directions repeat and 发送 turns into 停止", cut(p.Eval("libData.states['can.bus'].live").String(), 300))
	}
	p.Wait(1500)
	check(p.Eval("(() => { const l = document.querySelector('#cwtable'); return l.scrollHeight > l.clientHeight && l.clientHeight <= 300; })()").B(),
		"the record scrolls inside a list of fixed height")
	// Decision 231: the form of a running repeat can be edited; the repeat takes it without stopping.
	check(p.L("#cwrep").Disabled(), "while repeating, 连续发 cannot be unticked (stop first)")
	p.L(`#canwin input[data-cw="data"]`).Fill("AA BB")
	if try(func() {
		p.WaitFunc(`() => document.querySelector('#cwtable').textContent.includes("AA BB")`, nil, 5000)
	}) == nil {
		check(true, "an edit of the data while repeating goes out from the next frame on")
	} else {
		check(false, "an edit of the data while repeating goes out from the next frame on", cut(p.L("#cwtable").Text(), 300))
	}
	check(p.Eval("!!(((libData.states['can.bus'].live || {}).can || {}).pc || {}).every").B(), "and the repeat did not stop")
	// 停止 stops the chosen direction only; stop both, one after the other.
	for _, side := range []string{"pc", "board"} {
		dir(side)
		p.WaitSel(`#cwsend[data-stop="1"]`, 5000)
		p.L("#cwsend").Click()
	}
	if try(func() {
		p.WaitFunc("() => { const c = libData.states['can.bus'].live.can; return !c.board.every && !c.pc.every; }", nil, 5000)
		p.WaitSel(`#cwsend[data-stop="0"]`, 5000)
	}) == nil {
		check(true, "停止 stops each direction and the button turns back into 发送")
	} else {
		check(false, "停止 stops each direction and the button turns back into 发送", cut(p.Eval("libData.states['can.bus'].live").String(), 300))
	}
	check(p.Eval("!!libData.states['can.bus'].running").B(), "and the session keeps running")
	// 暂停 ends the session and keeps the table; 开始 starts afresh (decision 245).
	p.L("#cwstart").Click()
	_ = try(func() { p.WaitFunc("() => !(libState('can.bus') || {}).running && !!(libState('can.bus') || {}).outcome", nil, 10000) })
	check(p.Eval("libData.states['can.bus'].outcome").S() == "RECORDED", "暂停 ends CAN 分析: recorded, nothing judged",
		cut(p.Eval("libData.states['can.bus']").String(), 200))
	check(p.L(`#canwin tr[data-cwrow="msg"]`).Count() > 0, "and the table stays")
	p.L("#cwstart").Click()
	_ = try(func() { p.WaitFunc("() => !canWin.starting && !!(libState('can.bus') || {}).running", nil, 15000) })
	check(p.Eval("!!(libState('can.bus') || {}).running").B(), "开始 runs it again")
	// Closing the window ends the session (decision 245).
	p.Press("Escape", 27)
	check(p.L("#canwin").Hidden(), "Esc closes the window")
	_ = try(func() { p.WaitFunc("() => !(libState('can.bus') || {}).running", nil, 10000) })
	check(!p.Eval("!!(libState('can.bus') || {}).running").B(), "closing the window ends the session, the adapter is let go")
	p.L(`#itemcards button[data-canwin-open="can.bus"]`).Click()
	_ = try(func() { p.WaitFunc("() => !canWin.starting && !!(libState('can.bus') || {}).running", nil, 15000) })
	check(p.L("#canwin").Visible() && p.Eval("!!(libState('can.bus') || {}).running").B(), "the card's button opens and starts it again")
	p.L("#cwclose").Click()
	check(p.L("#canwin").Hidden(), "× closes the window")
	_ = try(func() { p.WaitFunc("() => !(libState('can.bus') || {}).running", nil, 10000) })
	check(!p.Eval("!!(libState('can.bus') || {}).running").B(), "and ends the session")
}

// checkKnxPortVerdict: the KNX port verdict comes from the judged items alone,
// whatever the diagnostics ended as (decision 103).
func checkKnxPortVerdict(p *Page) {
	Section("KNX: the port verdict ignores the diagnostics")
	if p.L(lport("knx")).Count() == 0 {
		check(true, "no KNX on this board - nothing to check")
		return
	}
	p.View("rd")
	p.L(lport("knx")).Click()
	p.Wait(200)
	ids := p.Eval("itemsOf('rd', 'knx').map(it => it.id)").Strings()
	check(indexOfStr(ids, "knx.frames") < 0, "收发整帧 is gone: the analyser window sends repeatedly instead (decision 220)", show(ids))
	run := []string{"knx.bus", "knx.loop"}
	for _, it := range ids {
		pick(p, it, it == run[0] || it == run[1])
	}
	// Once: a duration left by an earlier group would keep knx.loop repeating.
	if p.L(`#itemcards select[data-shell="duration"]`).Count() > 0 {
		p.L(`#itemcards select[data-shell="duration"]`).Select("once")
	}
	runBothGroups(p, []string{"knx.bus"})
	if try(func() {
		p.WaitFunc("ids => !libData.running && ids.every(i => {"+
			" const o = (libData.states[i] || {}).outcome; return o && o !== 'SKIPPED'; })", run, 60000)
	}) != nil {
		check(false, "the KNX items finish", p.Eval("libData.states").String())
		return
	}
	st := p.Eval("ids => ids.map(i => libData.states[i].outcome)", run).Strings()
	check(eqStrings(st, "RECORDED", "PASS"), "the diagnostic only records, the loopback is judged", show(st))
	check(p.Eval("(libData.ports || {}).knx").S() == "pass", "the KNX port passes on the judged loopback alone", p.Eval("libData.ports").String())
}

func indexOfStr(v []string, want string) int {
	for i, s := range v {
		if s == want {
			return i
		}
	}
	return -1
}

// checkKnxWindow: the KNX analyser window (decisions 151 #8, 220;
// PORTTOOL-FLOW.md C.3.6 "KNX 分析"). On the simulated board this PC's side
// stays off and says why, the board's half works: a telegram the board sends
// shows under 我发的 with its read-back, and under 完整报文 as its own; a DPT 9
// value reads as degrees. Runs after checkKnxPortVerdict, so the record-only
// outcome cannot touch that check.
func checkKnxWindow(p *Page, com string) {
	Section("KNX: the analyser window")
	check(p.L(`#connrows [data-conn="knxusb"]`).Count() == 1, "the connection block has a KNX USB interface row")
	if !isSim(com) {
		check(true, "a real bench: needs the KNX USB interface - not run here")
		return
	}
	p.View("rd")
	if p.L(lport("knx")).Count() == 0 {
		check(true, "no KNX on this board - nothing to check")
		return
	}
	p.L(lport("knx")).Click()
	p.Wait(300)
	if !check(p.L(`#itemcards .item[data-item="knx.live"]`).Count() == 1, "the KNX port has the analyser card") {
		return
	}
	check(p.L(`#itemcards .item[data-item="knx.live"] input[data-pick]`).Count() == 0, "the KNX analyser card has no tick: it never runs with the page (decision 226)")
	p.L(`#itemcards button[data-knxwin-open="knx.live"]`).Click()
	if try(func() { p.WaitSel("#knxwin:not([hidden])", 20000) }) != nil {
		check(false, "打开高级窗口 opens the analyser window and starts it", cut(p.Eval("libData.states['knx.live']").String(), 300))
		return
	}
	_ = try(func() { p.WaitFunc("() => !!(libState('knx.live') || {}).running", nil, 10000) })
	check(true, "打开高级窗口 opens the analyser window and starts it")
	_ = try(func() { p.WaitSel(`#knxwin [data-kwend="pc"][data-kwpc-why="sim"]`, 10000) })
	check(p.L(`#knxwin [data-kwend="pc"][data-kwpc-why="sim"]`).Count() == 1, "① this PC's side says the simulated board has no KNX bus",
		cut(p.L(`#knxwin .kwends`).Text(), 300))
	check(p.L(`#knxwin [data-kwseg="who"] button[data-v="pc"]`).Disabled(), "② and 电脑发 is off")
	w := p.L("#knxwin")
	w.L(`input[data-kw="ga"]`).Fill("1/2/3")
	w.L(`[data-kwseg="type"] button[data-v="num"]`).Click()
	w.L(`input[data-kw="num"]`).Fill("5")
	w.L(`input[data-kw="src"]`).Fill("1.1.250")
	say := p.L(`#knxwin [data-kwsay]`).Text()
	check(strings.Contains(say, "1.1.250") && strings.Contains(say, "1/2/3") && strings.Contains(say, "5"),
		"② one sentence says who writes what where", say)
	check(p.L(`#knxwin [data-kwraw]`).Text() == "BC 11 FA 0A 03 E1 00 85 C5", "and the octets it puts on the bus", p.L(`#knxwin [data-kwraw]`).Text())
	w.L(`button[data-kwsend="board"]`).Click()
	// One telegram, one row (decision 230): who sent it, what the board and the PC made of it.
	w.L(`button[data-kwview="board_tx"]`).Click()
	row := `#knxwin tr[data-kwrow="msg"][data-from="board"]`
	if try(func() { p.WaitSel(row, 10000) }) == nil {
		check(true, "③ 板子发的 lists the board's telegram")
	} else {
		check(false, "③ 板子发的 lists the board's telegram", cut(p.L("#kwtable").Text(), 300))
	}
	_ = try(func() {
		p.WaitFunc(`() => (document.querySelector('#knxwin tr[data-kwrow="msg"][data-from="board"] [data-kwside="board"]') || {}).textContent === T("knxwin.s.sent_heard")`, nil, 5000)
	})
	check(p.L(row+` [data-kwside="board"]`).First().Text() == p.Eval(`T("knxwin.s.sent_heard")`).S(),
		"its board column: sent, read back", p.L(row).First().Text())
	check(p.L(row+` [data-kwside="pc"]`).First().Text() == p.Eval(`T("knxwin.s.noconn")`).S(),
		"its PC column: no interface on the simulated board", p.L(row).First().Text())
	tm := p.L(row + " td").First().Text()
	check(p.Eval(`s => /^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d\.\d{3}$/.test(s)`, tm).B(), "the time is a date and time of day", tm)
	check(p.L(`#knxwin button[data-kwview="mine"]`).Count() == 0 && p.L(`#knxwin button[data-kwview="pc_tx"]`).Count() == 1,
		"no 我发的 filter: 板子发的 and 电脑发的 instead")
	w.L(`button[data-kwview="all"]`).Click()
	check(p.L(`#knxwin tr[data-kwrow="msg"]`).Count() == 1, "read back by the board, it is still one telegram, one row",
		cut(p.L("#kwtable").Text(), 300))
	w.L(`[data-kwseg="type"] button[data-v="temp"]`).Click()
	w.L(`input[data-kw="temp"]`).Fill("23.7")
	w.L(`input[data-kw="ga"]`).Fill("7/5/4")
	w.L(`button[data-kwsend="board"]`).Click()
	if try(func() {
		p.WaitFunc(`() => [...document.querySelectorAll('#knxwin tr[data-kwrow="msg"]')].some(r => r.textContent.includes("0C A1 → 23.7"))`, nil, 5000)
	}) == nil {
		check(true, "a temperature reads as 0C A1 → 23.7")
	} else {
		check(false, "a temperature reads as 0C A1 → 23.7", cut(p.L("#kwtable").Text(), 300))
	}
	w.L(`input[data-kwfilter="fdst"]`).Fill("7/5")
	n := p.Eval(`document.querySelectorAll('#knxwin tr[data-kwrow="msg"]').length`).N()
	check(n == 1, "the group address filter keeps only 7/5/x", show([]string{p.L("#kwtable").Text()}))
	w.L(`input[data-kwfilter="fdst"]`).Fill("")
	// No 两边都收到 / 确认 filters; an acknowledge is in the note of the telegram it answers.
	check(p.L(`#knxwin button[data-kwview="both"]`).Count() == 0 && p.L(`#knxwin button[data-kwview="ack"]`).Count() == 0,
		"no 两边都收到 and no 确认 filter")
	note := p.Eval(`[...document.querySelectorAll('#knxwin tr[data-kwrow="msg"][data-from="board"]')].map(r => r.lastElementChild.textContent).join(" | ")`).S()
	check(strings.Contains(note, "确认 ACK"), "the board's telegram notes the acknowledge that followed it", note)
	check(strings.TrimSpace(p.L(`#knxwin label:has(input[data-kwmerge])`).Text()) == "合并一行", "the merge box reads 合并一行",
		p.L(`#knxwin label:has(input[data-kwmerge])`).Text())
	check(p.Eval(`(() => { const a = document.querySelector('#knxwin [data-kwview="all"]').closest('.kwbar'), b = document.getElementById('kwpause').closest('.kwbar');
		return a !== b && !!b && b.contains(document.getElementById('kwclear')); })()`).B(), "暂停表格 and 清空 are on their own row")
	check(p.L("#kwpause").Text() == "暂停表格", "the table's pause reads 暂停表格", p.L("#kwpause").Text())

	// Nothing in the send rows moves or appears when 连续发 is picked or starts:
	// the same "?"s, the send button in place, its one "?" on its left saying
	// how both modes work (user 2026-12-16).
	sendRow := func() string {
		return p.Eval(`() => { const r = document.querySelector('#knxwin .kwsend'), b = r.querySelector('button[data-kwsend]').getBoundingClientRect();
			return r.querySelectorAll('.qmark').length + " ? | send at " + Math.round(b.left) + "," + Math.round(b.top); }`).S()
	}
	once := sendRow()
	check(p.Eval(`() => { const b = document.querySelector('#knxwin button[data-kwsend]'), q = b.previousElementSibling;
		return !!q && q.classList.contains('qmark') && q.textContent.includes(T("knxwin.stop_rep")); }`).B(),
		"a ? left of 发送 says how to send once or repeatedly and how to stop")
	check(w.L(`input[data-kw="every"]`).Disabled() && w.L(`input[data-kw="secs"]`).Disabled(), "for 发一次 the interval and length are there, greyed")
	w.L(`[data-kwseg="how"] button[data-v="rep"]`).Click()
	check(sendRow() == once, "picking 连续发 adds no ? and moves nothing", once+" -> "+sendRow())
	w.L(`input[data-kw="every"]`).Fill("200")
	w.L(`input[data-kw="secs"]`).Fill("200")
	w.L(`button[data-kwsend="board"]`).Click()
	_ = try(func() { p.WaitSel(`#knxwin button[data-kwsend="board"][data-stop="1"]`, 3000) })
	check(p.L(`#knxwin button[data-kwsend="board"]`).Text() == p.Eval(`T("knxwin.stop_rep")`).S(), "发送 turns into 停止连发", p.L(`#knxwin button[data-kwsend="board"]`).Text())
	check(sendRow() == once, "and still no new ?, the button where it was", once+" -> "+sendRow())
	rep := `#knxwin [data-kwrepeat="board"]`
	if try(func() { p.WaitFunc("s => document.querySelector(s).textContent", rep, 5000) }) == nil {
		check(true, "the board shows it is repeating")
	} else {
		check(false, "the board shows it is repeating", p.L(rep).Text())
	}
	// Decision 231: the value changed while repeating goes out without stopping.
	check(w.L(`[data-kwseg="how"] button[data-v="once"]`).Disabled(), "while repeating, 发一次 cannot be picked (stop first)")
	w.L(`input[data-kw="temp"]`).Fill("30")
	if try(func() {
		p.WaitFunc(`() => [...document.querySelectorAll('#knxwin tr[data-kwrow="msg"][data-from="board"]')].some(r => r.textContent.includes("→ 30"))`, nil, 5000)
	}) == nil {
		check(true, "a value changed while repeating goes out from the next telegram on")
	} else {
		check(false, "a value changed while repeating goes out from the next telegram on", cut(p.L("#kwtable").Text(), 300))
	}
	check(p.L(rep).Text() != "", "and the repeat did not stop", p.L(rep).Text())
	w.L(`button[data-kwsend="board"]`).Click()
	if try(func() { p.WaitFunc("s => !document.querySelector(s).textContent", rep, 5000) }) == nil {
		check(true, "the send button, now 停止连发, stops the repeat")
		_ = try(func() { p.WaitSel(`#knxwin button[data-kwsend="board"][data-stop="0"]`, 3000) })
		check(p.L(`#knxwin button[data-kwsend="board"]`).Text() == p.Eval(`T("canwin.send")`).S(), "and reads 发送 again", p.L(`#knxwin button[data-kwsend="board"]`).Text())
	} else {
		check(false, "the send button, now 停止连发, stops the repeat", p.L(rep).Text())
	}
	check(p.Eval("!!libData.states['knx.live'].running").B(), "and the session keeps running")

	// 开始 / 暂停 in the title bar; no 结束 KNX 分析 at the bottom (decision 230).
	check(p.L("#kwend").Count() == 0, "no 结束 KNX 分析 at the bottom")
	check(p.L("#kwstart").Text() == "暂停", "while it runs the title bar button reads 暂停", p.L("#kwstart").Text())
	p.L("#kwstart").Click()
	_ = try(func() { p.WaitFunc("() => !(libState('knx.live') || {}).running && !!(libState('knx.live') || {}).outcome", nil, 10000) })
	check(p.Eval("libData.states['knx.live'].outcome").S() == "RECORDED", "暂停 ends the session: recorded, nothing judged",
		cut(p.Eval("libData.states['knx.live']").String(), 200))
	_ = try(func() { p.WaitFunc(`() => document.getElementById('kwstart').textContent === "开始"`, nil, 5000) })
	check(p.L("#kwstart").Text() == "开始", "then it reads 开始", p.L("#kwstart").Text())
	check(p.Eval(`(() => { const e = document.querySelector('#knxwin .kwhead #kwerr'); return !!e && !e.hidden && e.textContent.length > 0; })()`).B(),
		"why it cannot send stands beside the title KNX 分析 (decision 234)")
	check(p.L(`#knxwin tr[data-kwrow="msg"]`).Count() > 0, "and the table stays as it was")
	p.L("#kwstart").Click()
	_ = try(func() { p.WaitFunc("() => !knxWin.starting && !!(libState('knx.live') || {}).running", nil, 15000) })
	check(p.Eval("!!(libState('knx.live') || {}).running").B(), "开始 runs it again")
	_ = try(func() { p.WaitFunc(`() => document.querySelectorAll('#knxwin tr[data-kwrow="msg"]').length === 0`, nil, 5000) })
	check(p.L(`#knxwin tr[data-kwrow="msg"]`).Count() == 0, "with an empty table")
	check(!p.Eval("libRunning()").B(), "the KNX window does not lock the page (decision 228)")

	// Closing the window ends the session: the board and the PC's interface are let go.
	p.Press("Escape", 27)
	check(p.L("#knxwin").Hidden(), "Esc closes the window")
	_ = try(func() { p.WaitFunc("() => !(libState('knx.live') || {}).running", nil, 10000) })
	check(!p.Eval("!!(libState('knx.live') || {}).running").B(), "closing the window ends the session (decision 230)")
	p.L(`#itemcards button[data-knxwin-open="knx.live"]`).Click()
	_ = try(func() {
		p.WaitFunc("() => !knxWin.starting && !!(libState('knx.live') || {}).running && document.querySelector('#knxwin').dataset.running === '1'", nil, 15000)
	})
	check(p.L("#knxwin").Visible() && p.Eval("!!(libState('knx.live') || {}).running").B(), "the card's button opens and starts it again")
	p.L("#kwclose").Click()
	check(p.L("#knxwin").Hidden(), "the × closes the window")
	_ = try(func() { p.WaitFunc("() => !(libState('knx.live') || {}).running", nil, 10000) })
	check(!p.Eval("!!(libState('knx.live') || {}).running").B(), "and ends the session")
	checkKnxLineSay(p)
	checkKnxExt(p)
}

// checkKnxExt: the board and the PC exchanging (decision 246) needs this PC's KNX
// interface; the simulated board has none, so it does not run and says why.
func checkKnxExt(p *Page) {
	if !check(p.L(`#itemcards .item[data-item="knx.ext"]`).Count() == 1, "the KNX port has the exchange-with-the-PC item (和电脑对发)") {
		return
	}
	for _, it := range p.Eval("itemsOf('rd', 'knx').map(it => it.id)").Strings() {
		pick(p, it, it == "knx.ext")
	}
	if p.L(`#itemcards select[data-shell="duration"]`).Count() > 0 {
		p.L(`#itemcards select[data-shell="duration"]`).Select("once")
	}
	runBothGroups(p, []string{"knx.ext"})
	_ = try(func() { p.WaitFunc("() => !libData.running && !!(libState('knx.ext') || {}).outcome", nil, 30000) })
	st := p.Eval("libState('knx.ext') || {}")
	reason := p.Eval("(libState('knx.ext') || {}).reason || ''").S()
	check(st.K("outcome").S() == "SKIPPED" && strings.Contains(reason, "没连 KNX 接口") && strings.Contains(reason, "模拟板"),
		"without a KNX interface (the simulated board) the exchange does not run and says why", cut(st.String(), 300))
}

// checkKnxLineSay feeds the table's folding and its same-line sentence rows a
// real bench gives and the simulated board cannot (it has no PC side): an
// interface on another line, one on the same line, a board missing telegrams
// (decision 230).
func checkKnxLineSay(p *Page) {
	say := func(rows string) J {
		return p.Eval(`(rows) => { const v = { pc: { open: true }, rows }; const m = knxMsgs(rows);
			const l = knxLineSay(m, v, 100000); return { n: m.length, both: m.filter(x => x.board && x.pc).length, cls: l ? l.cls : "", w: l ? l.w : "" }; }`, json.RawMessage(rows))
	}
	var pcOther, sameLine, missing []string
	for i := 0; i < 6; i++ {
		pcOther = append(pcOther, fmt.Sprintf(`{"ms":%d,"side":"pc","dir":"rx","src":"1.1.%d","dst":"2/0/%d","apci":"write","value":"1"}`, i*1000, 20+i, i))
		pcOther = append(pcOther, fmt.Sprintf(`{"ms":%d,"side":"board","dir":"rx","src":"9.0.12","dst":"7/5/4","apci":"write","value":"0C A1","long":true}`, i*1000+300))
		sameLine = append(sameLine, fmt.Sprintf(`{"ms":%d,"side":"board","dir":"rx","src":"9.0.12","dst":"7/5/4","apci":"write","value":"%d"}`, i*1000, i),
			fmt.Sprintf(`{"ms":%d,"side":"pc","dir":"rx","src":"9.0.12","dst":"7/5/4","apci":"write","value":"%d"}`, i*1000+40, i))
		missing = append(missing, fmt.Sprintf(`{"ms":%d,"side":"pc","dir":"rx","src":"9.0.12","dst":"7/5/4","apci":"write","value":"%d"}`, i*1000, i))
		if i < 2 {
			missing = append(missing, fmt.Sprintf(`{"ms":%d,"side":"board","dir":"rx","src":"9.0.12","dst":"7/5/4","apci":"write","value":"%d"}`, i*1000+40, i))
		}
	}
	o := say("[" + strings.Join(pcOther, ",") + "]")
	check(o.K("both").N() == 0 && o.K("cls").S() == "bad" && strings.Contains(o.K("w").S(), "1.1.x") && strings.Contains(o.K("w").S(), "9.0.x"),
		"an interface on another line: none heard by both, the sentence says not the same line and names 1.1.x and 9.0.x", o.String())
	o = say("[" + strings.Join(sameLine, ",") + "]")
	check(o.K("n").N() == 6 && o.K("both").N() == 6 && o.K("cls").S() == "ok",
		"the same line: each telegram heard by both is one row, the sentence says the same line", o.String())
	o = say("[" + strings.Join(missing, ",") + "]")
	check(o.K("cls").S() == "warn" && strings.Contains(o.K("w").S(), "4"), "the board missing some: it says how many", o.String())
	// Decision 233: the sentence is a "?" right of 坏帧, red on a problem, green when fine.
	dom := func(rows string) J {
		return p.Eval(`(rows) => { const st = { running: true, live: { kind: "knx", knx: { began: Date.now() - 100000, rows, bads: [], acks: [], pc: { open: true } } } };
			knxWin.st = st; knxWin.v = null; knxWin.shown = true; knxWin.view = "all"; knxWinDraw(true);
			const q = document.querySelector('#knxwin .kwlineq'); const prev = q && q.previousElementSibling;
			const r = { cls: q ? q.className : "", afterBad: !!(prev && prev.dataset.kwview === "bad"), tip: q ? q.textContent : "" };
			knxWin.shown = false; knxWinDraw(true); return r; }`, json.RawMessage(rows))
	}
	d := dom("[" + strings.Join(pcOther, ",") + "]")
	check(strings.Contains(d.K("cls").S(), "bad") && d.K("afterBad").B() && strings.Contains(d.K("tip").S(), "1.1.x"),
		"another line: a red ? right of 坏帧 holds the sentence", d.String())
	d = dom("[" + strings.Join(sameLine, ",") + "]")
	check(strings.Contains(d.K("cls").S(), "ok"), "the same line: the ? is green", d.String())
	// The PC end follows the interface list (user 2026-12-16): a session that
	// started with no interface opens one found later, once; with none usable it
	// searches again. The page's actions are caught, nothing is sent.
	follow := p.Eval(`() => { const acts = [], loads = [], keep = [anaWinAct, knxUsbLoad, knxUsbInfo, knxWin.st, knxWin.shown];
		anaWinAct = (w, d, b) => { acts.push(b.op); return Promise.resolve(true); };
		knxUsbLoad = b => { loads.push(JSON.stringify(b || {})); return Promise.resolve(); };
		const st = { running: true, live: { kind: "knx", knx: { began: Date.now(), rows: [], bads: [], acks: [], pc: { open: false, why: "none" } } } };
		knxWin.st = st; knxWin.shown = true; knxWin.pcRun = false; knxWin.v = null;
		knxUsbInfo = { ifaces: [], pick: "" }; knxWinDraw(true);
		const first = acts.length;
		knxWin.searchAt = 0; knxWinDraw(true);
		const searched = loads.length;
		knxUsbInfo = { ifaces: [{ id: "ip:10.0.0.9:3671", kind: "ip", label: "IP" }], pick: "ip:10.0.0.9:3671" };
		knxWinDraw(true); knxWinDraw(true);
		const r = { first, searched, acts: acts.join(",") };
		[anaWinAct, knxUsbLoad, knxUsbInfo, knxWin.st, knxWin.shown] = keep; knxWin.pcRun = false; knxWinDraw(true);
		return r; }`)
	check(follow.K("first").N() == 0 && follow.K("searched").N() == 1 && follow.K("acts").S() == "knx_reopen",
		"the KNX window's PC end: no interface - it searches again; one found later - it is opened, once", follow.String())
	// The picked interface would not open (still booting, no free tunnel) or
	// was lost: the pick stays the same, so it is tried again every 30 s.
	retry := p.Eval(`() => { const acts = [], keep = [anaWinAct, knxUsbLoad, knxUsbInfo, knxWin.st, knxWin.shown];
		anaWinAct = (w, d, b) => { acts.push(b.op); return Promise.resolve(true); };
		knxUsbLoad = b => Promise.resolve();
		knxUsbInfo = { ifaces: [{ id: "ip:10.0.0.9:3671", kind: "ip", label: "IP" }], pick: "ip:10.0.0.9:3671" };
		knxWin.st = { running: true, live: { kind: "knx", knx: { began: Date.now(), rows: [], bads: [], acks: [], pc: { open: false, why: "open" } } } };
		knxWin.shown = true; knxWin.pcRun = false; knxWin.v = null;
		knxWinDraw(true); knxWinDraw(true);
		const soon = acts.length;
		knxWin.reopenAt = Date.now() - 31000; knxWinDraw(true); knxWinDraw(true);
		const r = { soon, acts: acts.join(",") };
		[anaWinAct, knxUsbLoad, knxUsbInfo, knxWin.st, knxWin.shown] = keep; knxWin.pcRun = false; knxWinDraw(true);
		return r; }`)
	check(retry.K("soon").N() == 0 && retry.K("acts").S() == "knx_reopen",
		"the KNX window's PC end: the picked interface that would not open is tried again after 30 s, once", retry.String())
	// A PC send no device acknowledged (L_Data.con negative) but the board
	// heard: not "not sent" in red (user 2026-12-16).
	noack := p.Eval(`() => { const r = { side: "pc", dir: "tx", match: "ok", con: "fail" };
		return knxSideWord({ pc: r, ms: 0 }, "pc", { pc: { open: true } }, 0).cls + "|" + knxMineResult(r).cls; }`).S()
	check(noack == "warn|ok", "a PC send nobody acknowledged that the board heard: amber word, green result", noack)
	// Decision 249: telegrams that pass only inverted are said in the board's box.
	inv := p.Eval(`() => { const st = { running: true, live: { kind: "knx", knx: { began: Date.now(), rows: [], bads: [], acks: [], good: 5,
			board: { bus: "ok", pps: 40, crc_inv: 3 }, pc: { open: true } } } };
		knxWin.st = st; knxWin.v = null; knxWin.shown = true; knxWinDraw(true);
		const e = document.querySelector('#knxwin [data-kwinv]'); const t = e ? e.textContent : "";
		knxWin.shown = false; knxWinDraw(true); return t; }`).S()
	check(strings.Contains(inv, "取反") && strings.Contains(inv, "3"), "telegrams passing only inverted are said in red in the board's box", inv)
}

// checkRs232Baud: RS232 at another rate, picked from the board's own list, and
// the whole control port follows for the test and back (decision 104). The
// simulated board talks over a pipe, so this proves the switch handshake and
// the keepalive, not that a USB-232 adapter runs at 19200.
func checkRs232Baud(p *Page) {
	Section("RS232: picking a baud rate")
	p.View("rd")
	p.L(lport("rs232")).Click()
	p.Wait(200)
	sel := p.L(`#itemcards select[data-libparam="rs232.peer.baud"]`)
	if !check(sel.Count() == 1, "the rate is a dropdown on the RS232 card") {
		return
	}
	opts := sel.L("option").AllTexts()
	// Options are the bare rates, so the dropdown keeps one width; what 230400
	// needs is in the "?" beside it (decision 217).
	check(len(opts) == 6 && opts[len(opts)-1] == "230400" && strings.Contains(p.L(`#itemcards [data-libparam="rs232.peer.baud"] ~ .qmark .qtip`).Last().TextContent(), "转换器"),
		"six bare rates; that 230400 is up to the adapter is in the ? beside the dropdown", show(opts))
	sel.Select("19200")
	p.L(`#itemcards input[data-pick="rs232.peer"]`).SetChecked(true)
	pressStart(p, "", "")
	if try(func() {
		p.WaitFunc("() => { const s = (libData.states || {})['rs232.peer'];"+
			" return !libData.running && s && !s.running && s.outcome; }", nil, 30000)
	}) != nil {
		check(false, "the RS232 item finishes at 19200", p.Eval("libData.states['rs232.peer']").String())
		return
	}
	st := p.Eval("libData.states['rs232.peer']")
	baud := ""
	for _, kv := range st.K("values").Arr() {
		if kv.I(0).S() == "baud" {
			baud = kv.I(1).S()
		}
	}
	check(st.K("outcome").S() == "PASS" && baud == "19200", "it passes, with frames reporting 19200", cut(st.String(), 300))
	j := p.Eval("api('/api/command', {cmd: 'pt.list'})")
	check(!j.K("error").Truthy() && !j.K("refused").Truthy(),
		"and the panel still talks to the board afterwards, at the default rate", cut(j.String(), 200))
}
