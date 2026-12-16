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

// checkKnxWindow: the KNX analyser window (decisions 151 #8, 220, 260;
// PORTTOOL-FLOW.md C.3.6 "KNX 分析"). On the simulated board this PC's side
// stays off and says why, the board's half works: a telegram the board sends
// is one row under 板子发的, its read-back and the ACK after it in its cells,
// the PC's cells saying no interface; a DPT 9 value reads as degrees. Runs
// after checkKnxPortVerdict, so the record-only outcome cannot touch that check.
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
	// One telegram, one row (decisions 230, 260): what the board and the PC made of it, in four cells.
	check(p.Eval(`[...document.querySelectorAll('#knxwin button[data-kwview]')].map(b => b.dataset.kwview).join(",")`).S() == "all,problem,board_tx,pc_tx,bus,bad",
		"the filters: 全部, 有问题的, 板子发的, 上位机发的, 总线上其他设备, 坏帧",
		p.Eval(`[...document.querySelectorAll('#knxwin button[data-kwview]')].map(b => b.dataset.kwview).join(",")`).S())
	w.L(`button[data-kwview="board_tx"]`).Click()
	row := `#knxwin tr[data-kwrow="msg"][data-from="board"]`
	if try(func() { p.WaitSel(row, 10000) }) == nil {
		check(true, "③ 板子发的 lists the board's telegram")
	} else {
		check(false, "③ 板子发的 lists the board's telegram", cut(p.L("#kwtable").Text(), 300))
	}
	cell := func(c string) string { return p.L(row + ` [data-kwcell="` + c + `"]`).First().Text() }
	_ = try(func() {
		p.WaitFunc(`() => [...document.querySelectorAll('#knxwin tr[data-kwrow="msg"][data-from="board"] [data-kwcell="b_tx"]')].some(c => c.textContent.includes("ACK"))`, nil, 5000)
	})
	check(strings.HasPrefix(cell("b_rx"), p.Eval(`T("knxwin.c.self")`).S()) && strings.HasSuffix(cell("b_rx"), " ms"),
		"板子 收到: read back its own, with the time after it on the same line", cell("b_rx"))
	check(strings.HasPrefix(cell("b_tx"), p.Eval(`T("knxwin.c.sent")`).S()) && strings.Contains(cell("b_tx"), "ACK"),
		"板子 发出: sent, the ACK that followed it as a tag", cell("b_tx"))
	check(strings.Contains(cell("p_rx"), p.Eval(`T("knxwin.c.noconn")`).S()) && cell("p_tx") == "—",
		"上位机 收到: no interface on the simulated board; 发出: does not apply", cell("p_rx")+" | "+cell("p_tx"))
	check(p.L(row+` [data-kwsay]`).First().Text() == p.Eval(`T("knxwin.vd.nopc")`).S(), "结论: one sentence from the cells",
		p.L(row+` [data-kwsay]`).First().Text())
	check(p.Eval(`[...document.querySelectorAll('#knxwin .kwtbl thead tr')].map(r => r.children.length).join(",")`).S() == "8,4" &&
		p.Eval(`[...document.querySelectorAll('#knxwin .kwtbl thead th.kwg')].map(t => t.textContent).join("|")`).S() == p.Eval(`T("knxwin.col.g_board") + "|" + T("knxwin.col.g_pc")`).S(),
		"two header rows: 板子 and 上位机（KNX 接口）, each over 收到 / 发出", p.Eval(`document.querySelector('#knxwin .kwtbl thead').textContent`).S())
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
	// Every row one line high (decision 260).
	hs := p.Eval(`[...document.querySelectorAll('#knxwin tr[data-kwrow]')].map(r => Math.round(r.getBoundingClientRect().height)).join(",")`).S()
	check(p.Eval(`() => { const h = [...document.querySelectorAll('#knxwin tr[data-kwrow]')].map(r => r.getBoundingClientRect().height);
		const line = parseFloat(getComputedStyle(document.querySelector('#knxwin .kwtbl td')).lineHeight) || 20;
		return h.length > 1 && h.every(x => Math.abs(x - h[0]) < 1.5 && x < line * 2); }`).B(), "every row is one line high", hs)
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
	checkKnxTableGeometry(p)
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

// checkKnxLineSay feeds the table entries a real bench gives and the simulated
// board cannot (it has no PC side), as the server pairs them (decision 260):
// an interface on another line, one on the same line, a board missing
// telegrams (decision 230); and rows of every kind, drawn as they come.
func checkKnxLineSay(p *Page) {
	say := func(ents string) J {
		return p.Eval(`(ents) => { const v = { pc: { open: true }, entries: ents }; const l = knxLineSay(ents, v);
			return { n: ents.length, cls: l ? l.cls : "", w: l ? l.w : "" }; }`, json.RawMessage(ents))
	}
	ent := func(ms int, src, dst, bRx, pRx, sayKey string) string {
		return fmt.Sprintf(`{"id":%d,"ms":%d,"from":"bus","src":"%s","dst":"%s","apci":"write","value":"1","b_rx":"%s","p_rx":"%s","say":"%s"}`,
			ms, ms, src, dst, bRx, pRx, sayKey)
	}
	var pcOther, sameLine, missing []string
	for i := 0; i < 6; i++ {
		pcOther = append(pcOther, ent(i*1000, fmt.Sprintf("1.1.%d", 20+i), fmt.Sprintf("2/0/%d", i), "miss", "got", "bus_pconly"),
			ent(i*1000+300, "9.0.12", "7/5/4", "got", "miss", "bus_boardonly"))
		sameLine = append(sameLine, ent(i*1000, "9.0.12", "7/5/4", "got", "got", "bus_both"))
		if i < 2 {
			missing = append(missing, ent(i*1000, "9.0.12", "7/5/4", "got", "got", "bus_both"))
		} else {
			missing = append(missing, ent(i*1000, "9.0.12", "7/5/4", "miss", "got", "bus_pconly"))
		}
	}
	o := say("[" + strings.Join(pcOther, ",") + "]")
	check(o.K("cls").S() == "bad" && strings.Contains(o.K("w").S(), "1.1.x") && strings.Contains(o.K("w").S(), "9.0.x"),
		"an interface on another line: none received by both, the sentence says not the same line and names 1.1.x and 9.0.x", o.String())
	o = say("[" + strings.Join(sameLine, ",") + "]")
	check(o.K("cls").S() == "ok", "the same line: the sentence says so", o.String())
	o = say("[" + strings.Join(missing, ",") + "]")
	check(o.K("cls").S() == "warn" && strings.Contains(o.K("w").S(), "4"), "the board missing some: it says how many", o.String())
	// Decision 233: the sentence is a "?" right of the chips, red on a problem, green when fine.
	dom := func(ents string) J {
		return p.Eval(`(ents) => { const st = { running: true, live: { kind: "knx", knx: { began: Date.now() - 100000, entries: ents, pc: { open: true } } } };
			knxWin.st = st; knxWin.v = null; knxWin.shown = true; knxWin.view = "all"; knxWinDraw(true);
			const q = document.querySelector('#knxwin .kwlineq'); const prev = q && q.previousElementSibling;
			const r = { cls: q ? q.className : "", afterChip: !!(prev && prev.dataset.kwview === "bad"), tip: q ? q.textContent : "" };
			knxWin.shown = false; knxWinDraw(true); return r; }`, json.RawMessage(ents))
	}
	d := dom("[" + strings.Join(pcOther, ",") + "]")
	check(strings.Contains(d.K("cls").S(), "bad") && d.K("afterChip").B() && strings.Contains(d.K("tip").S(), "1.1.x"),
		"another line: a red ? right of 坏帧 holds the sentence", d.String())
	d = dom("[" + strings.Join(sameLine, ",") + "]")
	check(strings.Contains(d.K("cls").S(), "ok"), "the same line: the ? is green", d.String())

	// Rows of every kind (the preview the user approved, decision 260): the
	// cells and the conclusion as the server gave them, one line each.
	kinds := `[
		{"id":1,"ms":1000,"from":"board","src":"15.15.250","dst":"1/1/1","apci":"write","value":"1","b_rx":"self","b_dt":0,"b_tx":"sent","p_rx":"got","p_dt":23,"ack":"ack","say":"board_ok"},
		{"id":2,"ms":2000,"from":"board","src":"15.15.250","dst":"1/1/1","apci":"write","value":"1","b_rx":"self","b_tx":"sent","p_rx":"miss","ack":"none","reps":2,"say":"board_pcmiss"},
		{"id":3,"ms":2100,"from":"bad","raw":"BC.FF.FA.09.01.E1.00.81.2E.CC","b_rx":"bad","p_rx":"nofwd","n":10,"why":"crc","say":"bad_crc"},
		{"id":4,"ms":3000,"from":"board","src":"15.15.250","dst":"1/1/3","apci":"write","value":"0","b_rx":"noself","b_tx":"sent","p_rx":"miss","say":"board_nobus"},
		{"id":5,"ms":4000,"from":"pc","src":"1.1.255","dst":"1/1/2","apci":"write","value":"0C A1","long":true,"b_rx":"got","b_dt":18,"p_tx":"sent","con":"fail","say":"pc_ok"},
		{"id":6,"ms":5000,"from":"pc","dst":"1/1/2","apci":"write","value":"1","p_tx":"unsent","say":"pc_unsent"},
		{"id":7,"ms":6000,"from":"bus","src":"1.1.12","dst":"3/2/7","apci":"write","value":"1","b_rx":"miss","p_rx":"got","say":"bus_pconly"},
		{"id":8,"ms":7000,"from":"bus","src":"1.1.12","dst":"3/2/7","apci":"write","value":"1","b_rx":"wait","p_rx":"got","say":"wait"}]`
	rows := p.Eval(`(ents) => { const st = { running: true, live: { kind: "knx", knx: { began: Date.now() - 100000, entries: ents, pc: { open: true }, bad_total: 1 } } };
		knxWin.st = st; knxWin.v = null; knxWin.shown = true; knxWin.view = "all"; knxWin.merge = false; knxWinDraw(true);
		const cell = (tr, c) => { const td = tr.querySelector('[data-kwcell="' + c + '"]'); return td.className.replace(/\bkwl\b/, "").trim() + ":" + td.textContent; };
		const trs = [...document.querySelectorAll('#knxwin tr[data-kwrow]')];
		const hs = trs.map(r => r.getBoundingClientRect().height);
		const out = { n: trs.length, oneLine: hs.every(x => Math.abs(x - hs[0]) < 1.5),
			rows: trs.map(tr => [tr.dataset.from, cell(tr, "b_rx"), cell(tr, "b_tx"), cell(tr, "p_rx"), cell(tr, "p_tx"),
				tr.querySelector('[data-kwsay]').dataset.kwsay + ":" + tr.querySelector('[data-kwsay]').textContent].join(" | ")),
			problems: Number(document.querySelector('#knxwin button[data-kwview="problem"] .n').textContent),
			conTag: !!document.querySelector('#knxwin tr[data-from="pc"] [data-kwcell="p_tx"] .kwtag.warn') };
		knxWin.view = "problem"; knxWinDraw(true);
		out.problemRows = document.querySelectorAll('#knxwin tr[data-kwrow]').length;
		knxWin.view = "all"; knxWin.merge = true; knxWinDraw(true);
		out.merged = [...document.querySelectorAll('#knxwin tr[data-kwrow="msg"]')].map(tr => [...tr.querySelectorAll('[data-kwn]')].map(c => c.textContent).join("/")).join(" ");
		knxWin.merge = false; knxWin.shown = false; knxWinDraw(true); return out; }`, json.RawMessage(kinds))
	got := rows.K("rows").Strings()
	// Newest first.
	want := []string{
		`bus | wait:` + p.Eval(`T("knxwin.c.wait")`).S(),
		`bus | bad:` + p.Eval(`T("knxwin.c.miss")`).S(),
		`pc | na:—`,
		`pc | ok:` + p.Eval(`T("knxwin.c.got")`).S() + `+18 ms`,
		`board | bad:` + p.Eval(`T("knxwin.c.noself")`).S(),
		`bad | bad:` + p.Eval(`T("knxwin.c.bad")`).S() + p.Eval(`T("knxwin.c.bad_d", { n: 10, why: T("knxwin.bad.crc") })`).S(),
		`board | wait:` + p.Eval(`T("knxwin.c.self")`).S(),
		`board | wait:` + p.Eval(`T("knxwin.c.self")`).S() + `+0 ms`,
	}
	ok := len(got) == len(want)
	for i := 0; ok && i < len(want); i++ {
		ok = strings.HasPrefix(got[i], want[i]+" | ")
	}
	check(ok, "rows of every kind: the board's 收到 cell as the server says (read back, not read back, bad frame, waiting, missing)", show(got))
	byFrom := func(i int) []string { return strings.Split(got[i], " | ") }
	check(len(got) == 8 && strings.Contains(byFrom(7)[2], "ACK") && strings.Contains(byFrom(7)[3], "+23 ms") && strings.HasPrefix(byFrom(7)[5], "ok:") &&
		strings.Contains(byFrom(6)[2], p.Eval(`T("knxwin.tag.noack")`).S()) && strings.Contains(byFrom(6)[2], p.Eval(`T("knxwin.tag.reps", { n: 2 })`).S()) &&
		strings.HasPrefix(byFrom(6)[3], "bad:"),
		"board's rows: ACK / 无应答 / 重发 2 次 in 发出, the PC's ✓ with its +23 ms on the same line, its ✗ where it should have received", show(got))
	check(len(got) == 8 && strings.Contains(byFrom(5)[3], p.Eval(`T("knxwin.c.nofwd")`).S()) && byFrom(5)[2] == "na:—" && byFrom(5)[4] == "na:—" &&
		byFrom(5)[5] == "bad:"+p.Eval(`T("knxwin.vd.bad_crc")`).S(),
		"a bad frame: 上位机 收到 says interfaces do not pass them on, the rest —, 结论 板子收到坏帧（校验错）", show(got))
	check(len(got) == 8 && strings.HasPrefix(byFrom(2)[4], "bad:"+p.Eval(`T("knxwin.c.unsent_pc")`).S()) && strings.HasPrefix(byFrom(2)[5], "bad:"),
		"a send the PC's interface refused: ✗ in 上位机 发出, 结论 says it did not reach the bus", show(got))
	// A PC send no device acknowledged (L_Data.con negative) that the board received:
	// not a failed send (user 2026-12-16) - an amber tag in a green cell, a green conclusion.
	check(len(got) == 8 && strings.HasPrefix(byFrom(3)[4], "ok:") && rows.K("conTag").B() && strings.HasPrefix(byFrom(3)[5], "ok:"),
		"a PC send nobody acknowledged that the board received: sent (amber tag), the conclusion green", show(got))
	check(rows.K("oneLine").B(), "every kind of row is one line high")
	check(rows.K("problems").N() == 5 && rows.K("problemRows").N() == 5, "有问题的 lists the ✗ rows only", rows.String())
	check(rows.K("merged").S() == "0/0/2/0 0/0/0/0 1/0/0/1 0/1/0/0 0/2/1/0",
		"合并一行 counts per source and address: board received / sent, PC received / sent", rows.K("merged").S())
	// The PC end follows the interface list (user 2026-12-16): a session that
	// started with no interface opens one found later, once; with none usable it
	// searches again. The page's actions are caught, nothing is sent.
	follow := p.Eval(`() => { const acts = [], loads = [], keep = [anaWinAct, knxUsbLoad, knxUsbInfo, knxWin.st, knxWin.shown];
		anaWinAct = (w, d, b) => { acts.push(b.op); return Promise.resolve(true); };
		knxUsbLoad = b => { loads.push(JSON.stringify(b || {})); return Promise.resolve(); };
		const st = { running: true, live: { kind: "knx", knx: { began: Date.now(), entries: [], pc: { open: false, why: "none" } } } };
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
		knxWin.st = { running: true, live: { kind: "knx", knx: { began: Date.now(), entries: [], pc: { open: false, why: "open" } } } };
		knxWin.shown = true; knxWin.pcRun = false; knxWin.v = null;
		knxWinDraw(true); knxWinDraw(true);
		const soon = acts.length;
		knxWin.reopenAt = Date.now() - 31000; knxWinDraw(true); knxWinDraw(true);
		const r = { soon, acts: acts.join(",") };
		[anaWinAct, knxUsbLoad, knxUsbInfo, knxWin.st, knxWin.shown] = keep; knxWin.pcRun = false; knxWinDraw(true);
		return r; }`)
	check(retry.K("soon").N() == 0 && retry.K("acts").S() == "knx_reopen",
		"the KNX window's PC end: the picked interface that would not open is tried again after 30 s, once", retry.String())
	// Decision 249: telegrams that pass only inverted are said in the board's box.
	inv := p.Eval(`() => { const st = { running: true, live: { kind: "knx", knx: { began: Date.now(), entries: [], good: 5,
			board: { bus: "ok", pps: 40, crc_inv: 3 }, pc: { open: true } } } };
		knxWin.st = st; knxWin.v = null; knxWin.shown = true; knxWinDraw(true);
		const e = document.querySelector('#knxwin [data-kwinv]'); const t = e ? e.textContent : "";
		knxWin.shown = false; knxWinDraw(true); return t; }`).S()
	check(strings.Contains(inv, "取反") && strings.Contains(inv, "3"), "telegrams passing only inverted are said in red in the board's box", inv)
}

// knxGeoJS measures the ③ table as drawn: each header cell's box, the column
// edges the header gives (the rowspan cells, then 收到 / 发出 under each group),
// and every body cell against them. Problems come back as words.
const knxGeoJS = `() => {
	const t = document.querySelector('#knxwin .kwtbl');
	if (!t) { return { bad: ["no table"] }; }
	const R = el => el.getBoundingClientRect(), near = (a, b) => Math.abs(a - b) <= 1.5;
	const [r1, r2] = t.tHead.rows, h1 = [...r1.cells], h2 = [...r2.cells], bad = [], cols = [];
	for (const c of [...h1, ...h2]) { if (getComputedStyle(c).display !== "table-cell") { bad.push("header " + c.textContent + " is display " + getComputedStyle(c).display); } }
	let j = 0;
	for (const c of h1) {
		if (c.colSpan === 2) {
			const a = h2[j], b = h2[j + 1];
			if (!a || !b) { bad.push("no sub headers under " + c.textContent); break; }
			if (!near(R(c).left, R(a).left) || !near(R(c).right, R(b).right)) { bad.push(c.textContent + " does not span exactly over its two sub headers"); }
			if (!(R(c).bottom <= R(a).top + 1.5)) { bad.push(c.textContent + " is not above its sub headers"); }
			cols.push(R(a), R(b)); j += 2;
		} else {
			if (c.rowSpan !== 2 || !near(R(c).top, R(r1).top) || !near(R(c).bottom, R(h2[0]).bottom)) { bad.push(c.textContent + " does not span both header rows"); }
			cols.push(R(c));
		}
	}
	if (j !== h2.length) { bad.push(h2.length + " sub headers, " + j + " under groups"); }
	for (let i = 1; i < cols.length; i++) { if (!near(cols[i].left, cols[i - 1].right)) { bad.push("header column " + i + " does not start where " + (i - 1) + " ends"); } }
	if (!near(cols[0].left, R(t).left) || !near(cols[cols.length - 1].right, R(t).right)) { bad.push("the header columns do not fill the table"); }
	let rows = 0;
	for (const tr of t.tBodies[0].rows) {
		rows++;
		const cs = [...tr.cells];
		if (cs.length !== cols.length) { bad.push("a body row has " + cs.length + " cells for " + cols.length + " columns"); continue; }
		cs.forEach((c, i) => { if (!near(R(c).left, cols[i].left) || !near(R(c).right, cols[i].right)) { bad.push("row " + rows + " cell " + i + " is off its header column"); } });
	}
	return { bad: bad.slice(0, 6), n: cols.length, rows, last: h1[h1.length - 1].textContent, lastRight: near(R(h1[h1.length - 1]).right, R(t).right),
		width: Math.round(R(t).width), lefts: cols.map(r => Math.round(r.left)).join(","), groups: h1.filter(c => c.colSpan === 2).map(c => c.textContent).join("|"),
		subs: h2.map(c => c.textContent).join("|") };
}`

// checkKnxTableGeometry: the ③ table's two header rows sit as in the approved
// preview, in a real browser - 板子 and 上位机（KNX 接口） each exactly over its
// 收到 / 发出, 结论 the last column, every body cell under its header (user
// 2026-12-17: the page's log-line class .l once made them display:block and
// stacked them) - and rows arriving, long bad frames and long values among
// them, never change the table's width or move a column.
func checkKnxTableGeometry(p *Page) {
	Section("KNX: the telegram table's header and fixed columns")
	draw := `(ents, merge) => { const st = { running: true, live: { kind: "knx", knx: { began: Date.now() - 100000, entries: ents, pc: { open: true }, bad_total: 3 } } };
		knxWin.st = st; knxWin.v = null; knxWin.shown = true; knxWin.view = "all"; knxWin.merge = merge; knxWin.fsrc = ""; knxWin.fdst = ""; knxWinDraw(true); return true; }`
	base := `[
		{"id":1,"ms":1000,"from":"board","src":"15.15.250","dst":"1/1/1","apci":"write","value":"1","b_rx":"self","b_dt":0,"b_tx":"sent","p_rx":"got","p_dt":23,"ack":"ack","say":"board_ok"},
		{"id":2,"ms":2100,"from":"bad","raw":"BC.11.FF.09","b_rx":"bad","p_rx":"nofwd","n":4,"why":"short","say":"bad_short"},
		{"id":3,"ms":4000,"from":"pc","src":"1.1.255","dst":"1/1/2","apci":"write","value":"0C A1","long":true,"b_rx":"got","b_dt":18,"p_tx":"sent","con":"ok","say":"pc_ok"},
		{"id":4,"ms":6000,"from":"bus","src":"1.1.12","dst":"3/2/7","apci":"write","value":"1","b_rx":"miss","p_rx":"got","say":"bus_pconly"}]`
	p.Eval(draw, json.RawMessage(base), false)
	g := p.Eval(knxGeoJS)
	wantSubs := p.Eval(`[T("knxwin.col.rx"), T("knxwin.col.tx"), T("knxwin.col.rx"), T("knxwin.col.tx")].join("|")`).S()
	check(len(g.K("bad").Strings()) == 0 && g.K("n").N() == 10 && g.K("rows").N() == 4, "the header in a real browser: 时间 … 值 over both rows, "+
		"板子 and 上位机（KNX 接口） each exactly over its 收到 / 发出, every body cell under its header column", g.String())
	check(g.K("groups").S() == p.Eval(`T("knxwin.col.g_board") + "|" + T("knxwin.col.g_pc")`).S() && g.K("subs").S() == wantSubs,
		"the groups read 板子 | 上位机（KNX 接口）, the second row 收到 | 发出 | 收到 | 发出", g.String())
	check(g.K("last").S() == p.Eval(`T("knxwin.col.say")`).S() && g.K("lastRight").B(), "结论 is the last column, at the table's right edge", g.String())
	// A long bad frame: three octets, "…" and a "?" holding all of them.
	var octs []string
	for i := 0; i < 40; i++ {
		octs = append(octs, fmt.Sprintf("%02X", (i*37+11)&0xFF))
	}
	longVal := strings.Repeat("A5 ", 30) + "5A"
	more := strings.TrimSuffix(base, "]") + fmt.Sprintf(`,
		{"id":5,"ms":7000,"from":"bad","raw":"%s","b_rx":"bad","p_rx":"nofwd","n":40,"why":"long","say":"bad_long"},
		{"id":6,"ms":7100,"from":"bad","raw":"%s","b_rx":"bad","p_rx":"nofwd","n":23,"why":"crc","say":"bad_crc"},
		{"id":7,"ms":8000,"from":"bus","src":"11.15.255","dst":"31/7/255","apci":"write","value":"%s","long":true,"b_rx":"got","b_dt":12,"ack":"nak","inv":true,"p_rx":"got","p_dt":4000,"reps":3,"say":"bus_both"}]`,
		strings.Join(octs, "."), strings.Join(octs[:23], "."), longVal)
	p.Eval(draw, json.RawMessage(more), false)
	g2 := p.Eval(knxGeoJS)
	check(len(g2.K("bad").Strings()) == 0 && g2.K("rows").N() == 7, "with long bad frames and a long value the cells still sit under their headers", g2.String())
	check(g2.K("width").N() == g.K("width").N() && g2.K("lefts").S() == g.K("lefts").S(),
		"rows with long bad frames and long values change neither the table's width nor any column's place",
		g.K("width").String()+" "+g.K("lefts").S()+" -> "+g2.K("width").String()+" "+g2.K("lefts").S())
	cells := p.Eval(`() => {
		const v = tr => tr.querySelector('[data-kwcell="value"]'), rows = [...document.querySelectorAll('#knxwin tr[data-kwrow="bad"]')];
		const tipOf = tr => (tr.querySelector('.qtip') || {}).textContent || "";
		const long = rows.filter(tr => tr.querySelector('.qmark')).sort((a, b) => tipOf(b).length - tipOf(a).length)[0];
		const tip = long ? tipOf(long) : "";
		const lv = [...document.querySelectorAll('#knxwin tr[data-kwrow="msg"]')].map(tr => v(tr).querySelector('.kwcut')).find(c => c.textContent.length > 60);
		return { longShown: long ? v(long).querySelector('.kwcut').textContent : "", longMore: long ? v(long).textContent.includes("…") : false, tip,
			qInCell: long ? v(long).contains(long.querySelector('.qmark')) : false,
			valCut: lv ? lv.scrollWidth > lv.clientWidth : false, valTitle: lv ? lv.title === lv.textContent : false,
			oneLine: (() => { const h = [...document.querySelectorAll('#knxwin tr[data-kwrow]')].map(r => r.getBoundingClientRect().height); return h.every(x => Math.abs(x - h[0]) < 1.5); })() }; }`)
	check(cells.K("longShown").S() == strings.Join(octs[:3], " ") && cells.K("longMore").B() && cells.K("qInCell").B() &&
		strings.Contains(cells.K("tip").S(), strings.Join(octs, " ")),
		"a long bad frame shows its first 3 octets, then … and a ? whose tip holds all of them", cells.String())
	check(cells.K("valCut").B() && cells.K("valTitle").B(), "a value too long for its column ends in … and says the whole of it on hover", cells.String())
	check(cells.K("oneLine").B(), "and every row stays one line high", cells.String())
	// 合并一行 has the same two groups over its counts.
	p.Eval(draw, json.RawMessage(more), true)
	gm := p.Eval(knxGeoJS)
	check(len(gm.K("bad").Strings()) == 0 && gm.K("n").N() == 10 && gm.K("subs").S() == wantSubs, "合并一行: the same two groups, each exactly over its 收到 / 发出", gm.String())
	p.Eval(`() => { knxWin.merge = false; knxWin.shown = false; knxWinDraw(true); }`)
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
