"use strict";

// The KNX analyser window (decisions 151 #8, 220; PORTTOOL-FLOW.md C.3.6
// "KNX 分析"): ① both ends' state in a word each, ② send one telegram or
// many, ③ what the board saw on the bus, picked by kind. Also the connection
// block's KNX USB interface row (C.3.6 "连接区").

const KNXWIN_WHY = { sim: "knxwin.why.sim", unsupported: "knxwin.why.unsupported", none: "knxwin.why.none",
  pick: "knxwin.why.pick", open: "knxwin.why.open", lost: "knxwin.why.lost", secure: "knxwin.why.secure", busy: "knxwin.why.busy" };
const KNXWIN_APCI = { write: "knxwin.apci.write", read: "knxwin.apci.read", response: "knxwin.apci.response" };
const KNXWIN_BADWHY = { long: "knxwin.bad.long", crc: "knxwin.bad.crc", short: "knxwin.bad.short" };
const KNXWIN_ACK = { ack: "ACK", nak: "NAK", busy: "BUSY" };
// The table's filters (decision 230): telegrams by who sent and who heard them, then the board's bad frames and acknowledges.
// No 两边都收到 (the normal case, counted in the sentence above the table) and
// no 确认: an acknowledge is written in the note of the telegram it answers.
const KNXWIN_VIEWS = { all: "knxwin.view.all", board_tx: "knxwin.view.board_tx", pc_tx: "knxwin.view.pc_tx",
  board_only: "knxwin.view.board_only", pc_only: "knxwin.view.pc_only", noise: "knxwin.view.noise", bad: "knxwin.view.bad" };
// An acknowledge octet belongs to the board telegram just before it, this close.
const KNXWIN_ACK_MS = 500;
// The "from" words, written out for the dictionary check (decision 230).
const KNXWIN_FROM = { board: "knxwin.from.board", pc: "knxwin.from.pc", bus: "knxwin.from.bus" };
// A sent telegram's result, by its match state and who should have heard it.
const KNXWIN_RES = { ok: { pc: "knxwin.res.ok_pc", board: "knxwin.res.ok_board" },
  missing: { pc: "knxwin.res.missing_pc", board: "knxwin.res.missing_board" } };
// The board's receive line counts as noisy at this many pulses a second; a
// quiet bus with traffic every few seconds gives tens (decision 220).
const KNXWIN_NOISY_PPS = 1000;
const KNXWIN_SRC = "15.15.250"; // the board session's own source address (B.12)
// How long a press of 发送 / 停止连发 stands for the repeat state before the
// session's own state must have caught up.
const KNXWIN_PEND_MS = 3000;

// f: the send form as typed; view: the table's kind; merge: one row per
// source and address; fsrc / fdst: the address filters; v: the live state the
// table shows, held while paused.
let knxWin = { id: null, st: null, shown: false, paused: false, wasRunning: false, v: null, err: "", seq: 0,
  view: "all", merge: false, fsrc: "", fdst: "",
  f: { who: "board", ga: "1/2/3", type: "sw", sw: "1", num: "10", temp: "23.7", src: "", how: "once", every: "1000", secs: "60" } };

// ---- values ----

// knxDpt9 packs a KNX 2-octet float; null outside its range.
function knxDpt9(f) {
  if (!Number.isFinite(f) || f < -671088.64 || f > 670760.96) { return null; }
  let m = Math.round(f * 100), e = 0;
  while (m < -2048 || m > 2047) { m = Math.round(m / 2); e++; }
  if (e > 15) { return null; }
  const w = (m < 0 ? 0x8000 : 0) | (e << 11) | ((m < 0 ? m + 2048 : m) & 0x7ff);
  return [w >> 8, w & 0xff];
}

function knxDpt9Value(hi, lo) {
  const w = (hi << 8) | lo;
  let m = w & 0x7ff;
  if (w & 0x8000) { m -= 2048; }
  return Math.round(0.01 * m * (1 << ((w >> 11) & 15)) * 100) / 100;
}

// How a row's value reads: 开 / 关 for 0 / 1, data octets with their DPT 9 reading when two.
function knxValueText(r) {
  if (!r.value) { return "-"; }
  if (r.long) {
    const b = r.value.split(" ").map(x => parseInt(x, 16));
    return b.length === 2 ? r.value + " → " + knxDpt9Value(b[0], b[1]) : r.value;
  }
  return r.value === "1" ? T("knxwin.v.on") : r.value === "0" ? T("knxwin.v.off") : r.value;
}

function knxParseAddr(s, sep, bits) {
  const p = s.trim().split(sep);
  if (p.length !== bits.length || p.some(x => !/^\d+$/.test(x))) { return null; }
  let w = 0;
  for (let i = 0; i < bits.length; i++) {
    const n = Number(p[i]);
    if (n >= (1 << bits[i])) { return null; }
    w = (w << bits[i]) | n;
  }
  return w;
}

// The send form read: {ga, data, words} or {field, msg} when refused.
function knxFormRead(f) {
  const ga = knxParseAddr(f.ga, "/", [5, 3, 8]);
  if (ga === null) { return { field: "ga", msg: T("knxwin.err.ga") }; }
  let data, words, value;
  if (f.type === "sw") {
    value = f.sw;
    words = T(f.sw === "t" ? "knxwin.say.toggle" : f.sw === "1" ? "knxwin.say.on" : "knxwin.say.off");
    data = [0x80 | (f.sw === "0" ? 0 : 1)];
  } else if (f.type === "num") {
    const n = Number(f.num.trim());
    if (f.num.trim() === "" || !Number.isInteger(n) || n < 0 || n > 63) { return { field: "value", msg: T("knxwin.err.num") }; }
    value = String(n); words = String(n); data = [0x80 | n];
  } else {
    const t = Number(f.temp.trim().replace(",", "."));
    const d = f.temp.trim() === "" ? null : knxDpt9(t);
    if (!d) { return { field: "value", msg: T("knxwin.err.temp") }; }
    value = String(t); words = t + " °C"; data = [0x80, d[0], d[1]];
  }
  let src = null;
  if (f.who === "board") {
    src = knxParseAddr(f.src.trim() || KNXWIN_SRC, ".", [4, 4, 8]);
    if (src === null) { return { field: "src", msg: T("knxwin.err.src") }; }
  }
  let count = 1, every = 0;
  if (f.how === "rep") {
    every = Number(f.every);
    const secs = Number(f.secs);
    if (!Number.isInteger(every) || every < 100) { return { field: "every", msg: T("anawin.err.every", { min: 100 }) }; }
    if (!Number.isFinite(secs) || secs <= 0) { return { field: "secs", msg: T("knxwin.err.secs") }; }
    count = Math.max(1, Math.min(10000, Math.round(secs * 1000 / every)));
  }
  // The octets as they go on the bus; the PC's interface puts in its own source.
  let raw = "";
  if (src !== null) {
    const fr = [0xbc, src >> 8, src & 0xff, ga >> 8, ga & 0xff, 0xe0 | data.length, 0x00, ...data];
    fr.push(~fr.reduce((a, b) => a ^ b, 0) & 0xff);
    raw = fr.map(b => b.toString(16).toUpperCase().padStart(2, "0")).join(" ");
  }
  return { value, words, raw, count, every };
}

// ---- ① both ends ----

function knxBoardHealth(v, run) {
  const b = v.board || {};
  if (!run && !b.bus) { return { cls: "off", word: T("knxwin.b.idle"), line: T("knxwin.b.idle_d") }; }
  if (b.bus === "dead") { return { cls: "bad", word: T("knxwin.b.dead"), line: T("knxwin.b.dead_d") }; }
  const bad = v.bad_total || 0, good = v.good || 0;
  if ((b.pps || 0) >= KNXWIN_NOISY_PPS || (bad >= 20 && bad > good)) {
    return { cls: "bad", word: T("knxwin.b.noisy"), line: T("knxwin.b.noisy_d", { pps: b.pps || 0 }), noisy: true };
  }
  if (b.bus === "ok") { return { cls: "ok", word: T("knxwin.b.ok"), line: T("knxwin.b.ok_d") }; }
  return { cls: "off", word: T("knxwin.b.unknown"), line: "" };
}

function KnxEnds({ v, run }) {
  const b = v.board || {}, p = v.pc || {}, h = knxBoardHealth(v, run);
  const tipB = T("knxwin.b.tip", { pulses: b.pulses || 0, pps: b.pps || 0, dropped: b.dropped || 0, quiet: b.quiet_ms || 0,
    w: b.w_avg || 0, d: b.d_avg || 0, chars: b.bad_chars || 0, raw: b.crc_raw || 0, inv: b.crc_inv || 0,
    crcbad: b.crc_bad || 0, partial: b.partial || 0, tx: b.tx || 0 });
  const pcOK = !!p.open;
  const pcWord = pcOK ? T("knxwin.p.ok", { name: p.name || "-" }) : T(p.why === "none" || !p.why ? "knxwin.p.none" : "knxwin.p.closed");
  const pcLine = pcOK ? T("knxwin.p.ok_d", { emi: p.emi || "-" }) : T(KNXWIN_WHY[p.why] || "knxwin.why.none") + (p.detail ? " (" + p.detail + ")" : "");
  return html`<div class="kwends">
    <div class=${"kwend " + h.cls} data-kwend="board">
      <div class="kwt"><span class="kwdot"></span>${T("knxwin.b.title", { word: h.word })}</div>
      <div>${h.line}${Help(tipB)}</div>
      <div class="kwsub">${T("knxwin.b.counts", { good: v.good || 0, bad: v.bad_total || 0, ack: v.ack_total || 0 })}</div>
      ${/* Telegrams that pass only with every byte inverted: said aloud, not left in a note (decision 249). */ ""}
      ${(b.crc_inv || 0) > 0 ? html`<div class="kwinv" data-kwinv=${String(b.crc_inv)}>${T(h.noisy ? "knxwin.b.inv_noise" : "knxwin.b.inv", { n: b.crc_inv })}${
        Help(T("knxwin.b.inv_tip"))}</div>` : null}
    </div>
    <div class=${"kwend " + (pcOK ? "ok" : "off")} data-kwend="pc" data-kwpc-why=${pcOK ? "" : (p.why || "none")}>
      <div class="kwt"><span class="kwdot"></span>${T("knxwin.p.title", { word: pcWord })}</div>
      <div>${pcLine}${Help(pcOK ? T("knxwin.p.tip", { emi: p.emi || "-", tx: p.tx || 0, rx: p.rx || 0, ok: p.con_ok || 0, fail: p.con_fail || 0 }) : T("knxwin.p.none_tip"))}</div>
      <${KnxIfacePick} run=${run}/>
    </div>
  </div>`;
}

// ---- ② send ----

function KnxSeg({ k, opts, off, offOf }) {
  const f = knxWin.f;
  return html`<span class="kwseg" data-kwseg=${k}>${opts.map(([val, label]) => html`<button
    class=${f[k] === val ? "on" : undefined} data-v=${val} disabled=${off || (offOf && offOf(val))}
    onClick=${() => { f[k] = val; knxWinDraw(true); if (k !== "who") { knxLiveUpdate(); } }}>${T(label)}</button>`)}</span>`;
}

// knxLiveUpdate: while the shown sender repeats, an edit of its form goes to
// the running repeat a moment after the last keystroke - address, value,
// source, interval, length - without stopping it (decision 231). A field the
// form refuses keeps the old values running and says why in red.
let knxUpdTimer = null;
function knxLiveUpdate() {
  const live = (knxWin.st && knxWin.st.live && knxWin.st.live.knx) || {};
  const f = knxWin.f, mine = (f.who === "board" ? live.board : live.pc) || {};
  if (!mine.every) { return; }
  clearTimeout(knxUpdTimer);
  knxUpdTimer = setTimeout(() => {
    const x = knxFormRead(f);
    if (x.field) { knxWin.err = x.msg; knxWinDraw(true); return; }
    knxWin.err = "";
    anaWinAct(knxWin, knxWinDraw, { op: "knx_update", side: f.who, ga: f.ga, type: f.type, value: x.value,
      src: f.who === "board" ? f.src : "", every: x.every, count: x.count });
  }, 400);
}

function KnxSend({ v, run }) {
  const f = knxWin.f, b = v.board || {}, p = v.pc || {};
  if (f.who === "pc" && !p.open) { f.who = "board"; }
  if (f.type === "sw" && f.sw === "t" && f.how !== "rep") { f.sw = "1"; }
  const off = !run;
  const r = knxFormRead(f);
  const field = (name, size, ph, dis) => html`<input data-kw=${name} size=${size} placeholder=${ph} disabled=${off || dis}
    class=${r.field === name ? "bad" : undefined} value=${f[name]} onInput=${e => { f[name] = e.currentTarget.value; knxWinDraw(true); knxLiveUpdate(); }}/>`;
  const mine = f.who === "board" ? b : p;
  // repOn: this sender repeats. Taken from the session's state, and right
  // after a press from the press itself until the state says the same, so the
  // button turns into 停止连发 (and back) at once, not a refresh later (user
  // 2026-12-16: 「连续发送点发送，按钮没有变成停止发送」).
  const pend = knxWin.pend && knxWin.pend.side === f.who && Date.now() - knxWin.pend.at < KNXWIN_PEND_MS ? knxWin.pend : null;
  if (pend && pend.rep === !!mine.every) { knxWin.pend = null; }
  const repOn = pend ? pend.rep : !!mine.every;
  const act = async (body, rep) => {
    knxWin.busy = true; knxWinDraw(true);
    const ok = await anaWinAct(knxWin, knxWinDraw, body);
    knxWin.busy = false;
    knxWin.pend = ok ? { side: body.side, rep, at: Date.now() } : null;
    knxWinDraw(true);
  };
  const send = () => {
    const x = knxFormRead(f);
    if (x.field) { knxWin.err = x.msg; knxWinDraw(true); return; }
    act({ op: "knx_send", side: f.who, ga: f.ga, type: f.type, value: x.value,
      src: f.who === "board" ? f.src : "", every: x.every, count: x.count }, x.count > 1);
  };
  const val = f.type === "sw"
    ? html`<${KnxSeg} k="sw" opts=${[["1", "knxwin.sw.on"], ["0", "knxwin.sw.off"], ["t", "knxwin.sw.toggle"]]} off=${off}
        offOf=${x => x === "t" && f.how !== "rep"}/>`
    : f.type === "num" ? field("num", 4) : html`${field("temp", 6)} °C`;
  const who = f.who === "board" ? T("knxwin.say.board", { src: f.src.trim() || KNXWIN_SRC }) : T("knxwin.say.pc");
  const say = r.field ? html`<span class="kwbad">${r.msg}</span>`
    : html`${T("knxwin.say", { who, ga: f.ga.trim(), what: r.words })}${f.how === "rep"
        ? T("knxwin.say.rep", { every: f.every, secs: f.secs, n: r.count }) : ""}
      ${r.raw ? html` <span class="kwraw mono" data-kwraw="">${r.raw}</span>${Help(T("knxwin.say.raw_tip"))}` : null}`;
  // While this sender repeats, its button stops the repeat; the session stays up.
  const go = () => (repOn ? act({ op: "knx_stop", side: f.who }, false) : send());
  const rep = f.how === "rep";
  // Nothing appears or moves when a button is pressed (user 2026-12-16): the
  // source address stays for the PC's sends too, greyed (the interface puts in
  // its own); the interval and length stay for a single send, greyed; one "?"
  // left of the send button says how both modes work and how to stop.
  return html`<div class="kwsend" data-kwside=${f.who}><div class="kwrow">
    <span class="kwf">${T("knxwin.f.who")} <${KnxSeg} k="who" opts=${[["board", "knxwin.who.board"], ["pc", "knxwin.who.pc_send"]]} off=${off}
      offOf=${x => x === "pc" && !p.open}/></span>
    <span class="kwf">${T("knxwin.f.ga")} ${field("ga", 8)}${Help(T("knxwin.f.ga_tip"))}</span>
    <span class=${"kwf" + (f.who === "board" ? "" : " kwoff")}>${T("knxwin.f.src")} ${field("src", 9, KNXWIN_SRC, f.who !== "board")}${Help(T("knxwin.f.src_tip"))}</span>
    <span class="kwf">${T("knxwin.f.type")} <${KnxSeg} k="type" opts=${[["sw", "knxwin.t.sw"], ["num", "knxwin.t.num"], ["temp", "knxwin.t.temp"]]} off=${off}/></span>
    <span class="kwf">${T("knxwin.f.value")} ${val}</span>
  </div><div class="kwrow">
    <span class="kwf">${T("knxwin.f.how")} <${KnxSeg} k="how" opts=${[["once", "knxwin.how.once"], ["rep", "knxwin.how.rep"]]} off=${off}
      offOf=${x => x === "once" && repOn}/></span>
    <span class=${"kwf" + (rep ? "" : " kwoff")} data-kwrepf="">${T("knxwin.f.every")} ${field("every", 5, "", !rep)} ms ${T("knxwin.f.secs")} ${field("secs", 4, "", !rep)} ${T("knxwin.f.secs_unit")}</span>
    <span class="kwf">${Help(T("knxwin.send_tip"))}<button class=${repOn ? "stop" : "primary"} data-kwsend=${f.who} data-stop=${repOn ? "1" : "0"}
      disabled=${off || !!knxWin.busy} onClick=${go}>${T(repOn ? "knxwin.stop_rep" : "canwin.send")}</button></span>
    <span class="kwrep" data-kwrepeat=${f.who}>${mine.every ? T("knxwin.repeating", { every: mine.every, left: mine.left }) : ""}</span>
  </div>
    <div class="kwsay" data-kwsay="">${say}</div>
  </div>`;
}

// ---- ③ the telegrams on the bus (decision 230) ----

// A sent telegram's result, for the note column.
function knxMineResult(r) {
  let res = "", cls = "";
  const other = r.side === "board" ? "pc" : "board";
  switch (r.match) {
    case "ok": res = T(KNXWIN_RES.ok[other]); cls = "ok"; break;
    case "bad": res = T("knxwin.res.bad", { got: r.got || "-" }); cls = "bad"; break;
    case "missing": res = T(KNXWIN_RES.missing[other]); cls = "bad"; break;
    case "unsent": res = T("knxwin.res.unsent"); cls = "bad"; break;
    case "wait": res = T("canwin.match.wait"); break;
  }
  // A negative L_Data.con from the PC's interface means no device on the bus
  // acknowledged the telegram after its repeats - normal for a group address
  // nobody on the bus listens to (the board never acknowledges). It is not
  // "not sent": the board hearing it says it was on the bus (user 2026-12-16,
  // read as 「不能通过上位机发包」 while the board got every one).
  if (r.con === "fail" && r.match !== "ok" && cls !== "bad") { cls = "warn"; }
  return { res, cls };
}

// A row's time as a date and time of day on this PC's clock (decision 230).
function knxTime(began, ms) {
  const d = new Date((began || 0) + ms), p = (n, w) => String(n).padStart(w || 2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}.${p(d.getMilliseconds(), 3)}`;
}

// Two reports are one telegram when address, kind and value agree, the
// sources agree (or one side does not know its source) and they are this
// close in time.
const KNXWIN_SAME_MS = 1500;

// knxMsgs folds the board's and the PC's rows into one entry per telegram on
// the bus: who sent it and what each side made of it (decision 230). The
// board reading back its own telegram is not a second telegram.
function knxMsgs(rows) {
  const out = [];
  for (const r of rows.slice().sort((a, b) => a.ms - b.ms)) {
    if (r.side === "board" && r.dir === "rx" && r.match === "self") { continue; }
    const key = (r.dst || "") + "|" + (r.apci || "") + "|" + (r.value || "");
    let m = null;
    for (let i = out.length - 1; i >= 0 && r.ms - out[i].ms <= KNXWIN_SAME_MS; i--) {
      const x = out[i];
      if (x.key !== key || x[r.side] || (x.src && r.src && x.src !== r.src)) { continue; }
      m = x; break;
    }
    if (!m) {
      m = { key, ms: r.ms, src: "", dst: r.dst, apci: r.apci, value: r.value, long: r.long, raw: "", from: "bus", board: null, pc: null, rep: false };
      out.push(m);
    }
    if (!m.src && r.src) { m.src = r.src; }
    if (!m.raw && r.raw) { m.raw = r.raw; }
    if (r.dir === "tx") { m.from = r.side; }
    if (r.rep) { m.rep = true; }
    m[r.side] = r;
  }
  return out;
}

// knxAcks puts each acknowledge the board heard on the telegram it answers:
// the latest one the board sent or received before it, not yet answered.
function knxAcks(msgs, acks) {
  const mine = msgs.filter(m => m.board).sort((a, b) => a.board.ms - b.board.ms);
  for (const a of acks) {
    for (let i = mine.length - 1; i >= 0; i--) {
      const m = mine[i];
      if (m.board.ms > a.ms) { continue; }
      if (a.ms - m.board.ms <= KNXWIN_ACK_MS && !m.ack) { m.ack = a.kind; }
      break;
    }
  }
}

// The note of a telegram the board received or sent: what it was and whether
// a receiver acknowledged it (ACK / NAK / BUSY). "No acknowledge" only where
// the acknowledges kept still reach back that far.
function knxBoardNote(m, v) {
  if (!m.board) { return ""; }
  const acks = v.acks || [];
  const known = (v.ack_total || 0) <= acks.length || (acks.length && m.board.ms >= acks[0].ms);
  const ack = m.ack ? T("knxwin.note.ack", { k: KNXWIN_ACK[m.ack] || T("knxwin.ack.bad") }) : known ? T("knxwin.note.noack") : "";
  if (m.board.dir === "rx") {
    return T(m.board.crc === "inv" ? "knxwin.note.good_inv" : "knxwin.note.good") + ack;
  }
  return m.ack ? T("knxwin.note.ack1", { k: KNXWIN_ACK[m.ack] || T("knxwin.ack.bad") }) : known ? T("knxwin.note.noack1") : "";
}

// What one side made of a telegram, a word and its class.
function knxSideWord(m, side, v, now) {
  const r = m[side];
  if (r && r.dir === "tx") {
    if (r.match === "unsent") { return { w: T("knxwin.s.unsent"), cls: "bad" }; }
    if (side === "board") { return { w: T(r.heard ? "knxwin.s.sent_heard" : "knxwin.s.sent"), cls: "ok" }; }
    if (r.con === "fail") { return { w: T("knxwin.s.sent_fail"), cls: "warn" }; }
    return { w: T(r.con === "ok" ? "knxwin.s.sent_ok" : "knxwin.s.sent"), cls: "ok" };
  }
  if (r) { return { w: T("knxwin.s.got"), cls: "ok" }; }
  if (side === "pc" && !(v.pc || {}).open) { return { w: T("knxwin.s.noconn"), cls: "" }; }
  if (now - m.ms < 2000) { return { w: T("canwin.match.wait"), cls: "" }; }
  return { w: T("knxwin.s.miss"), cls: m.from === "bus" ? "warn" : "bad" };
}

// "a.b.c" -> "a.b.x", the line a source address is on.
const knxLine = src => src ? src.split(".").slice(0, 2).join(".") + ".x" : "";
function knxTopLine(list) {
  const n = new Map();
  for (const m of list) { const l = knxLine(m.src); if (l) { n.set(l, (n.get(l) || 0) + 1); } }
  return [...n.entries()].sort((a, b) => b[1] - a[1]).map(e => e[0]).slice(0, 2).join(" / ");
}

// knxLineSay: is the PC's interface on the same KNX line as the board?
// Only telegrams some other device sent count, 2 s old at least.
function knxLineSay(msgs, v, now) {
  if (!(v.pc || {}).open) { return null; }
  const bus = msgs.filter(m => m.from === "bus" && now - m.ms >= 2000);
  const both = bus.filter(m => m.board && m.pc).length;
  const pcOnly = bus.filter(m => m.pc && !m.board), boardOnly = bus.filter(m => m.board && !m.pc);
  if (pcOnly.length >= 5 && both === 0) {
    const pcLine = knxTopLine(pcOnly), boardLine = knxTopLine(msgs.filter(m => m.from === "bus" && m.board));
    return { cls: "bad", w: T(boardLine ? "knxwin.line.apart" : "knxwin.line.apart1", { n: pcOnly.length, pc: pcLine || "-", board: boardLine }) };
  }
  if (pcOnly.length >= 3 && pcOnly.length * 5 > both) { return { cls: "warn", w: T("knxwin.line.board_miss", { n: pcOnly.length, both }) }; }
  if (boardOnly.length >= 3 && boardOnly.length * 5 > both) { return { cls: "warn", w: T("knxwin.line.pc_miss", { n: boardOnly.length, both }) }; }
  if (both > 0) { return { cls: "ok", w: T("knxwin.line.same", { n: both }) }; }
  return null;
}

function KnxTable({ v, noisy }) {
  const now = Date.now() - (v.began || Date.now());
  const fs = knxWin.fsrc.trim(), fd = knxWin.fdst.trim();
  const keep = m => (!fs || (m.src || "").startsWith(fs)) && (!fd || (m.dst || "").startsWith(fd));
  const all = knxMsgs(v.rows || []);
  knxAcks(all, v.acks || []);
  // On a noisy receive line a "telegram" only the board heard, from no one the
  // PC hears, is most likely junk that passed the check by chance (random
  // sources such as 11.7.173): not listed as bus traffic, kept apart under
  // 疑似噪声 (decision 247; the user took them for another interface's data).
  const suspect = m => noisy && !!m.board && !m.pc && m.from === "bus";
  const msgs = all.filter(keep);
  const bads = v.bads || [], acks = v.acks || [];
  const pick = {
    all: m => !suspect(m), board_tx: m => m.from === "board", pc_tx: m => m.from === "pc",
    board_only: m => !!m.board && !m.pc && !suspect(m), pc_only: m => !!m.pc && !m.board, noise: suspect,
  };
  const counts = {};
  for (const k of Object.keys(pick)) { counts[k] = msgs.filter(pick[k]).length; }
  counts.bad = v.bad_total || 0;
  const view = knxWin.view in counts ? knxWin.view : "all";
  const chips = Object.keys(KNXWIN_VIEWS).filter(k => k !== "noise" || counts.noise > 0);
  const chip = k => html`<button class=${"kwchip" + (view === k ? " on" : "") + (k === "bad" ? " badc" : "")} data-kwview=${k}
    onClick=${() => { knxWin.view = k; knxWinDraw(true); }}>${T(KNXWIN_VIEWS[k])}<span class="n">${counts[k]}</span></button>`;
  const tm = ms => knxTime(v.began, ms);
  const kind = m => m.dst ? T(KNXWIN_APCI[m.apci] || "knxwin.apci.other") : "-";
  let head = [], body = [], note = "";
  if (view === "bad") {
    head = ["knxwin.col.time", "knxwin.col.n", "knxwin.col.raw", "knxwin.col.why"];
    body = bads.slice().reverse().map(r => html`<tr class="badr" data-kwrow="bad">
      <td class="mono">${tm(r.ms)}</td><td>${r.n}</td><td class="mono">${r.raw.replaceAll(".", " ")}</td><td>${T(KNXWIN_BADWHY[r.why] || "knxwin.bad.short")}</td></tr>`);
    if (counts.bad > bads.length) { note = T("knxwin.bad.more", { shown: bads.length, n: counts.bad - bads.length }); }
  } else {
    const list = msgs.filter(pick[view]);
    if (knxWin.merge) {
      const g = new Map();
      for (const m of list) {
        const k = m.src + ">" + m.dst, o = g.get(k);
        const rb = m.board && m.board.dir === "rx" ? 1 : 0, rp = m.pc && m.pc.dir === "rx" ? 1 : 0;   // received, not sent
        if (o) { o.n++; o.nb += rb; o.np += rp; o.reps += m.rep ? 1 : 0; if (m.ms >= o.m.ms) { o.m = m; } }
        else { g.set(k, { m, n: 1, nb: rb, np: rp, reps: m.rep ? 1 : 0 }); }
      }
      head = ["knxwin.col.last", "knxwin.col.src", "knxwin.col.dst", "knxwin.col.type", "knxwin.col.value_last", "knxwin.col.from",
        "knxwin.col.count", "knxwin.col.n_board", "knxwin.col.n_pc"];
      body = [...g.values()].sort((a, b) => b.m.ms - a.m.ms).map(({ m, n, nb, np, reps }) => html`<tr data-kwrow="msg" data-from=${m.from}>
        <td class="mono">${tm(m.ms)}</td><td class="mono">${m.src || "-"}</td><td class="mono">${m.dst || "-"}</td>
        <td>${kind(m)}</td><td title=${m.raw || undefined}>${knxValueText(m)}</td><td>${T(KNXWIN_FROM[m.from])}</td>
        <td>${n}${reps ? html`<span class="kwtag" title=${T("knxwin.tag.rep_tip")}>${T("knxwin.tag.reps", { n: reps })}</span>` : null}</td>
        <td data-kwn="board">${nb}</td><td data-kwn="pc">${(v.pc || {}).open || np ? np : "-"}</td></tr>`);
    } else {
      head = ["knxwin.col.time", "knxwin.col.src", "knxwin.col.dst", "knxwin.col.type", "knxwin.col.value", "knxwin.col.from",
        "knxwin.col.board", "knxwin.col.pc", "knxwin.col.note"];
      body = list.slice().reverse().map(m => {
        const b = knxSideWord(m, "board", v, now), p = knxSideWord(m, "pc", v, now);
        const tx = m.from === "board" ? m.board : m.from === "pc" ? m.pc : null;
        const res = tx ? knxMineResult(tx) : { res: "", cls: "" };
        const bn = knxBoardNote(m, v);
        if (bn) { res.res = res.res ? res.res + T("knxwin.note.sep") + bn : bn; }
        return html`<tr data-kwrow="msg" data-from=${m.from} data-board=${m.board ? "1" : "0"} data-pc=${m.pc ? "1" : "0"}>
          <td class="mono">${tm(m.ms)}</td><td class="mono">${m.src || "-"}</td><td class="mono">${m.dst || "-"}</td>
          <td>${kind(m)}</td><td title=${m.raw || undefined}>${knxValueText(m)}</td><td>${T(KNXWIN_FROM[m.from])}</td>
          <td class=${b.cls} data-kwside="board">${b.w}</td><td class=${p.cls} data-kwside="pc">${p.w}</td>
          <td class=${res.cls}>${res.res}${m.rep ? html`<span class="kwtag" title=${T("knxwin.tag.rep_tip")}>${T("knxwin.tag.rep")}</span>` : null}${
            noisy && m.board && m.board.dir === "rx" ? html`<span class="kwtag warn" title=${T("knxwin.tag.noise_tip")}>${T("knxwin.tag.noise")}</span>` : null}</td></tr>`;
      });
    }
  }
  // A noisy receive line is the first thing to say (decision 247).
  const nNoise = all.filter(suspect).length;
  const line = noisy ? { cls: "bad", w: T("knxwin.line.noisy", { pps: (v.board || {}).pps || 0, bad: v.bad_total || 0, n: nNoise }) }
    : knxLineSay(all.filter(m => !suspect(m)), v, now);
  const addr = (k, ph) => html`<input data-kwfilter=${k} size="9" placeholder=${T(ph)} value=${knxWin[k]}
    onInput=${e => { knxWin[k] = e.currentTarget.value; knxWinDraw(true); }}/>`;
  return [
    // The same-line sentence is folded into a "?" right of 坏帧 (decision 233):
    // red when something is wrong, green when the two ends agree.
    // Its place is kept while there is nothing to say yet, so the chips do not move.
    html`<div class="kwbar">${chips.map(chip)}${line
      ? html`<span class=${"kwlineq " + (line.cls === "ok" ? "ok" : "bad")} data-kwline=${line.cls}>${Help(line.w + "\n\n" + T("knxwin.line.tip"))}</span>` : HelpSlot("")}</div>`,
    html`<div class="kwbar">
      <label>${T("knxwin.col.src")} ${addr("fsrc", "knxwin.ph.src")}</label>
      <label>${T("knxwin.col.dst")} ${addr("fdst", "knxwin.ph.dst")}</label>
      ${view === "bad" ? null : html`<label><input type="checkbox" data-kwmerge="" checked=${knxWin.merge}
        onChange=${e => { knxWin.merge = e.currentTarget.checked; knxWinDraw(true); }}/> ${T("knxwin.merge")}</label>`}
      <span class="kwsp"></span>
      <button id="kwpause" onClick=${() => { knxWin.paused = !knxWin.paused; knxWinDraw(true); }}>${T(knxWin.paused ? "canwin.resume" : "canwin.pause")}</button>
      <button id="kwclear" disabled=${!(knxWin.st && knxWin.st.running)} onClick=${() => anaWinAct(knxWin, knxWinDraw, { op: "knx_clear" })}>${T("canwin.clear")}</button>
    </div>`,
    html`<div class="kwscroll" id="kwtable">${body.length
      ? html`<table class="kwtbl"><tbody><tr>${head.map(h => html`<th>${h ? T(h) : ""}</th>`)}</tr>${body}</tbody></table>`
      : html`<div class="kwempty">${T("knxwin.none")}</div>`}</div>`,
    note ? html`<div class="kwnote">${note}</div>` : null,
  ];
}

// The knx.live card is its name and this button only (decision 222).
const KnxWinOpen = ({ it }) => html`<${AnaWinOpenBtn} win=${knxWin} kind="knx" draw=${knxWinDraw} it=${it} st=${libState(it.id)}/>`;

// The window's 开始 / 重新开始 starts over like 打开高级窗口 (decision 228).
const knxWinFresh = id => anaWinFresh(knxWin, id, knxWinDraw);

// Called by libLive for the knx.live card on every redraw.
const KnxWinCard = ({ it, st }) => html`<${AnaWinCard} win=${knxWin} kind="knx" summary=${a => T("knxwin.summary", a)} draw=${knxWinDraw} it=${it} st=${st}/>`;

function knxWinDraw(force) {
  const w = anaWinHost("knxwin", knxWin, knxWinClose);
  // st is null before the item's first run: an empty window that says why it cannot send.
  const st = knxWin.st || { live: {}, running: false };
  w.hidden = !knxWin.shown;
  if (w.hidden) { return; }
  // A state with no live part (an item ended by the offline mode, decision 227)
  // must not throw: the window would freeze on its last frame (decision 229).
  const live = (st.live && st.live.knx) || {}, run = !!st.running;
  w.dataset.running = run ? "1" : "0";
  // Paused: the table keeps what it had, the rest follows.
  if (!knxWin.paused || !knxWin.v) { knxWin.v = live; }
  const why = anaWinWhy(knxWin, run);
  const noisy = !!knxBoardHealth(live, run).noisy;
  knxFollowIface(run, live.pc || {});
  // 开始 starts afresh; 暂停 ends the session - the board stops, the PC lets its
  // interface go - and the table stays as it was (decision 230).
  const go = () => run ? anaWinAct(knxWin, knxWinDraw, { op: "end" }) : knxWinFresh(knxWin.id || "knx.live");
  pvRender(html`
    <div class="kwhead"><b>${T("knxwin.title")}</b>
      <span class="kwerr" id="kwerr" hidden=${!why}>${why}</span><span class="kwsp"></span>
      <button class=${run ? "stop" : "primary"} id="kwstart" data-kwgo=${run ? "pause" : "start"} disabled=${!!knxWin.starting} onClick=${go}>${T(run ? "knxwin.pause" : "knxwin.start")}</button>
      <button id="kwclose" class="kwx" title=${T("knxwin.tip.close")} onClick=${knxWinClose}>×</button></div>
    <div class="kwsec"><h3>${T("knxwin.sec.ends")}</h3><${KnxEnds} v=${live} run=${run}/></div>
    <div class="kwsec"><h3>${T("knxwin.sec.send")}</h3><${KnxSend} v=${live} run=${run}/></div>
    <div class="kwsec kwgrow"><h3>${T("knxwin.sec.heard")}${Help(T("knxwin.sec.heard_tip"))}</h3><${KnxTable} v=${knxWin.v} noisy=${noisy}/></div>`, w);
}

// knxWinClose: closing the window (x or Esc) ends the session, so the board's
// KNX port and the PC's interface - a KNXnet/IP tunnel the interface has few
// of - are let go (decision 230).
function knxWinClose() {
  knxWin.seq++;
  knxWin.shown = false;
  const w = document.getElementById("knxwin");
  if (w) { w.hidden = true; }
  const id = knxWin.id;
  if (id && (libState(id) || {}).running) { api("/api/lib/live", { id, op: "end" }).then(() => libRefresh()); }
}

// Leaving or reloading the page ends a running KNX session too (decision 230).
window.addEventListener("pagehide", () => {
  const id = knxWin.id;
  if (id && (libState(id) || {}).running && navigator.sendBeacon) {
    navigator.sendBeacon(apiURL("/api/lib/live"), JSON.stringify({ id, op: "end" }));
  }
});

// ---- the KNX interface: the connection block's row and the window's picker (decision 221) ----

let knxUsbInfo = {};
let knxScanTimer = null;

// Reads the row; while the first search runs in the background, asks again.
async function knxUsbLoad(body) {
  try { knxUsbInfo = await api("/api/knxusb", body); } catch (e) { /* next refresh says so */ }
  refreshConnRows(true);
  knxWinDraw(true);
  clearTimeout(knxScanTimer);
  if (knxUsbInfo.scanning) { knxScanTimer = setTimeout(() => knxUsbLoad(), 1000); }
}

// Picks id; a running window drops the PC's interface and opens this one.
async function knxPick(id, run) {
  if (run) { knxWin.pcPick = id; }
  await knxUsbLoad({ pick: id });
  if (run && knxWin.id) { anaWinAct(knxWin, knxWinDraw, { op: "knx_reopen" }); }
}

// How often a running window whose PC end has no interface searches again,
// and whose picked interface would not open (or was lost) tries it again.
const KNXWIN_SEARCH_MS = 30000;
// Why the PC end is closed though an interface is picked: worth trying again.
const KNXWIN_RETRY_WHY = ["open", "busy", "lost"];

// knxFollowIface: a running window's PC end follows the interface list (user
// 2026-12-16: 「KNX 上电后一开始没找到 IP 网络接口，后来找到了，但电脑发送还是不能选」).
// The PC end is opened once when the session starts; an interface that turns
// up later - a KNX IP interface still booting when the bus got power, found by
// a later search (再查, 重新检测, the registration, the search below) - used
// to stay unused until the window was started again, so 电脑发 stayed grey.
// Now, while the PC end is not open: a newly picked interface opens it
// (knx_reopen, once per interface, pcPick), and with none usable the list is
// searched again every KNXWIN_SEARCH_MS. The picked interface that would not
// open (a KNX IP interface that answers the search before its tunnels are
// ready, one with no free tunnel yet, a tunnel that dropped) is tried again
// every KNXWIN_SEARCH_MS too: the pick does not change then, so the rule
// above alone left 电脑发 grey for good.
function knxFollowIface(run, pc) {
  if (!run || !knxWin.id) { knxWin.pcRun = false; return; }
  const k = knxUsbInfo || {}, now = Date.now();
  if (!knxWin.pcRun) {
    // The session just started: the server opened the PC end with the pick it had.
    knxWin.pcRun = true; knxWin.pcPick = k.pick || ""; knxWin.searchAt = now; knxWin.reopenAt = now;
  }
  if (pc.open || pc.why === "sim" || k.sim) { return; }
  const usable = !!k.pick && (k.ifaces || []).some(x => x.id === k.pick && !x.secure);
  const retry = usable && KNXWIN_RETRY_WHY.includes(pc.why) && now - (knxWin.reopenAt || 0) >= KNXWIN_SEARCH_MS;
  if (usable && (k.pick !== knxWin.pcPick || retry)) {
    knxWin.pcPick = k.pick; knxWin.reopenAt = now;
    anaWinAct(knxWin, knxWinDraw, { op: "knx_reopen" });
    return;
  }
  if (!usable && !k.scanning && now - (knxWin.searchAt || 0) >= KNXWIN_SEARCH_MS) {
    knxWin.searchAt = now;
    knxUsbLoad({ rescan: true });
  }
}

// A KNXnet/IP interface added by its IP (decision 248): kept and asked directly on every search.
let knxAddIP = "";
async function knxAdd(run) {
  const a = knxAddIP.trim();
  if (!a) { return; }
  const j = await api("/api/knxusb", { add: a });
  if (j && j.error) { knxWin.err = j.error; knxWinDraw(true); return; }
  knxAddIP = "";
  knxUsbInfo = Object.assign({}, j, { scanning: true });
  knxWinDraw(true); refreshConnRows(true);
  clearTimeout(knxScanTimer); knxScanTimer = setTimeout(() => knxUsbLoad(), 1000);
  if (run) { /* the list grows as it answers; picking it reopens the window's PC end */ }
}

// auto: the page's own check on opening - the server skips it within a minute
// of the last search (decision 250); 再查 always searches.
// A running window's PC end follows what the search finds (knxFollowIface):
// a search a person asked for may also retry the interface that failed to open.
async function knxRescan(run, auto) {
  if (!auto) {
    knxUsbInfo = Object.assign({}, knxUsbInfo, { scanning: true });
    const pc = ((knxWin.st && knxWin.st.live && knxWin.st.live.knx) || {}).pc || {};
    if (!pc.open) { knxWin.pcPick = ""; }
  }
  knxWinDraw(true); refreshConnRows(true);
  await knxUsbLoad(auto ? { rescan: true, auto: true } : { rescan: true });
}

const knxIfaceLabel = x => x.label;

// The window's interface picker: every KNX USB and KNXnet/IP interface found.
function KnxIfacePick({ run }) {
  const k = knxUsbInfo || {}, list = k.ifaces || [];
  return html`<div class="kwpick" data-kwpick="">
    <select data-kwiface="" disabled=${k.scanning || !list.length} value=${k.pick || ""}
      onChange=${e => knxPick(e.currentTarget.value, run)}>
      ${k.pick ? null : html`<option value="">${k.missing ? T("knxwin.iface.missing", { id: k.missing.replace(/^ip:|:3671$/g, "") })
        : T(list.length ? "knxwin.iface.choose" : "knxwin.iface.none")}</option>`}
      ${list.map(x => html`<option value=${x.id}>${knxIfaceLabel(x)}</option>`)}
    </select>
    <button data-kwrescan="" disabled=${k.scanning} onClick=${() => knxRescan(run)}>${T(k.scanning ? "knxwin.iface.scanning" : "knxwin.iface.rescan")}</button>
    <input data-kwaddip="" size="13" placeholder=${T("knxwin.iface.add_ph")} value=${knxAddIP}
      onInput=${e => { knxAddIP = e.currentTarget.value; }} onKeyDown=${e => { if (e.key === "Enter") { knxAdd(run); } }}/>
    <button data-kwadd="" disabled=${!knxAddIP.trim()} onClick=${() => knxAdd(run)}>${T("knxwin.iface.add")}</button>
    ${Help(T("knxwin.iface.tip") + "\n\n" + T("knxwin.iface.add_tip"))}
  </div>`;
}

function knxConnRow() {
  const k = knxUsbInfo || {}, d = { key: "knxusb", label: "conn.knxusb", title: "conn.knxusb_d", vals: [] };
  const list = k.ifaces || [];
  // The simulated board has no KNX bus: no interface is looked for (user 2026-12-16).
  if (k.sim && !k.scanning && !list.length) {
    d.vals.push({ text: T("line.set.sim") }, html`<${Qmark} tip=${T("knxwin.why.sim")}/>`);
    // 重试 still searches when a person asks for it (decision 170).
    return Object.assign(d, { ok: false, why: T("knxwin.why.sim"), retry: () => knxRescan(false) });
  }
  if (k.scanning) { return Object.assign(d, { why: T("knxwin.iface.scanning") }); }
  const cur = list.find(x => x.id === k.pick);
  if (cur) {
    // A long name ends in an ellipsis; the whole of it is on its hover.
    d.vals.push(html`<span class="mono" title=${cur.label} data-knxusb-pick=${cur.id}>${cur.label}</span>`);
  }
  if (list.length > 1 || (list.length && !cur)) {
    const choices = list.map(x => ({ name: x.id, label: x.label }));
    d.vals.push(html`<${ConnSelect} k="knxusb" choices=${choices} preferred=${k.pick}/>`,
      html`<button onClick=${() => knxPick(connPick.knxusb && choices.some(o => o.name === connPick.knxusb) ? connPick.knxusb : (cur ? cur.id : choices[0].name), false)}>${T("conn.knxusb_use")}</button>`);
  }
  // Green once an interface is chosen; 重试 searches again (decision 170).
  if (!cur && k.missing) { d.vals.push({ text: T("knxwin.iface.missing", { id: k.missing.replace(/^ip:|:3671$/g, "") }) }); }
  return Object.assign(d, { ok: !!cur && !cur.secure, why: cur && cur.secure ? T("knxwin.why.secure")
    : k.missing && !cur ? T("knxwin.iface.missing_d", { id: k.missing.replace(/^ip:|:3671$/g, "") }) : (list.length ? "" : (k.error || T("conn.knxusb_none"))),
    retry: () => knxRescan(false) });
}

// After every script has run: the reply redraws through connzone.js, loaded later.
document.addEventListener("DOMContentLoaded", () => knxUsbLoad());
