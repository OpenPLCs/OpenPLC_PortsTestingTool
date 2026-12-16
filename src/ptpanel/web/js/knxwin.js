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
// The table's filters (decisions 230, 260): everything, the rows whose
// conclusion is a ✗, by who sent the telegram, the board's bad frames, and on
// a noisy receive line the telegrams that are likely noise.
const KNXWIN_VIEWS = { all: "knxwin.tv.all", problem: "knxwin.tv.problem", board_tx: "knxwin.view.board_tx", pc_tx: "knxwin.tv.pc_tx",
  bus: "knxwin.tv.bus", bad: "knxwin.view.bad", noise: "knxwin.view.noise" };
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
      <div class="kwsub">${T("knxwin.b.counts", { good: v.good || 0, bad: v.bad_total || 0, ack: v.ack_total || 0 })}${
        (b.hidden || 0) > 0 ? Help(T("knxwin.b.hidden", { n: b.hidden })) : null}</div>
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

// ---- ③ the telegrams on the bus (decisions 230, 260) ----

// The server pairs (ptlib/knxlog.go): one entry per telegram on the bus and
// one per bad frame, each with four cells - the board received / sent, the PC
// received / sent - and a one-sentence conclusion drawn from those cells. The
// page draws them as they are and matches nothing itself.

// A row's time as a date and time of day on this PC's clock (decision 230).
function knxTime(began, ms) {
  const d = new Date((began || 0) + ms), p = (n, w) => String(n).padStart(w || 2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}.${p(d.getMilliseconds(), 3)}`;
}

const knxMs = d => d === undefined || d === null ? null : html`<span class="kwms">${T("knxwin.c.ms", { n: d })}</span>`;
const knxTag = (text, cls, tip) => html`<span class=${"kwtag" + (cls ? " " + cls : "")} title=${tip || undefined}>${text}</span>`;
// The acknowledge octet the board heard right after the telegram, or none.
function knxAckTag(e) {
  if (!e.ack) { return null; }
  if (e.ack === "none") { return knxTag(T("knxwin.tag.noack"), "", T("knxwin.tag.noack_tip")); }
  return knxTag(KNXWIN_ACK[e.ack] || T("knxwin.ack.bad"), e.ack === "ack" ? "" : "warn");
}
const knxRepTag = e => e.reps ? knxTag(T("knxwin.tag.reps", { n: e.reps }), "", T("knxwin.tag.rep_tip")) : null;
// A cell that does not apply: a dash, maybe a short grey word why.
const knxNA = w => ["na", html`—${w ? html`<span class="kwms">${w}</span>` : null}`];

// knxCells: the four cells of an entry, each [class, content], one line each.
function knxCells(e, noisy) {
  if (e.from === "bad") {
    return [["bad", html`${T("knxwin.c.bad")}<span class="kwms">${T("knxwin.c.bad_d", { n: e.n || 0, why: T(KNXWIN_BADWHY[e.why] || "knxwin.bad.short") })}</span>`],
      knxNA(), knxNA(T("knxwin.c.nofwd")), knxNA()];
  }
  const rx = (s, dt, tags) => {
    switch (s) {
      case "got": return ["ok", html`${T("knxwin.c.got")}${knxMs(dt)}${tags}`];
      case "self": return ["wait", html`${T("knxwin.c.self")}${knxMs(dt)}`];
      case "noself": return ["bad", T("knxwin.c.noself")];
      case "miss": return ["bad", T("knxwin.c.miss")];
      case "wait": return ["wait", T("knxwin.c.wait")];
      case "noconn": return knxNA(T("knxwin.c.noconn"));
    }
    return knxNA();
  };
  // What the board heard after another's telegram and how it passed, beside its ✓.
  const bTags = html`${knxAckTag(e)}${e.inv ? knxTag(T("knxwin.tag.inv"), "warn", T("knxwin.tag.inv_tip")) : null}${
    noisy && e.from === "bus" ? knxTag(T("knxwin.tag.noise"), "warn", T("knxwin.tag.noise_tip")) : null}`;
  const bRx = rx(e.b_rx, e.b_dt, e.from === "board" ? null : bTags);
  let bTx = knxNA(), pTx = knxNA();
  if (e.from === "board") {
    bTx = e.b_tx === "sent" ? ["ok", html`${T("knxwin.c.sent")}${knxAckTag(e)}${knxRepTag(e)}`] : ["bad", T("knxwin.c.unsent")];
  }
  if (e.from === "pc") {
    // A negative L_Data.con is no device acknowledging after the repeats, not a
    // failed send (the board never acknowledges): an amber tag, the board's cell tells.
    const con = e.con === "ok" ? knxTag(T("knxwin.tag.con_ok"))
      : e.con === "fail" ? knxTag(T("knxwin.tag.con_fail"), "warn", T("knxwin.tag.con_fail_tip")) : null;
    pTx = e.p_tx === "sent" ? ["ok", html`${T("knxwin.c.sent")}${con}${knxRepTag(e)}`] : ["bad", T("knxwin.c.unsent_pc")];
  }
  return [bRx, bTx, rx(e.p_rx, e.p_dt, null), pTx];
}

// The conclusions, each with its colour: green, red, or grey for "cannot say yet".
const KNXWIN_SAY = {
  board_ok: ["knxwin.vd.board_ok", "ok"], board_pcmiss: ["knxwin.vd.board_pcmiss", "bad"], board_nobus: ["knxwin.vd.board_nobus", "bad"],
  pc_ok: ["knxwin.vd.pc_ok", "ok"], pc_unsent: ["knxwin.vd.pc_unsent", "bad"], pc_boardmiss: ["knxwin.vd.pc_boardmiss", "bad"],
  bus_both: ["knxwin.vd.bus_both", "ok"], bus_pconly: ["knxwin.vd.bus_pconly", "bad"], bus_boardonly: ["knxwin.vd.bus_boardonly", "bad"],
  wait: ["knxwin.vd.wait", "wait"], nopc: ["knxwin.vd.nopc", "wait"],
  bad_crc: ["knxwin.vd.bad_crc", "bad"], bad_short: ["knxwin.vd.bad_short", "bad"], bad_long: ["knxwin.vd.bad_long", "bad"],
};
const knxSay = e => KNXWIN_SAY[e.say] || KNXWIN_SAY.wait;

// "a.b.c" -> "a.b.x", the line a source address is on.
const knxLine = src => src ? src.split(".").slice(0, 2).join(".") + ".x" : "";
function knxTopLine(list) {
  const n = new Map();
  for (const m of list) { const l = knxLine(m.src); if (l) { n.set(l, (n.get(l) || 0) + 1); } }
  return [...n.entries()].sort((a, b) => b[1] - a[1]).map(e => e[0]).slice(0, 2).join(" / ");
}

// knxLineSay: is the PC's interface on the same KNX line as the board? Only
// other devices' telegrams whose 2 s are over count, read off their cells.
function knxLineSay(ents, v) {
  if (!(v.pc || {}).open) { return null; }
  const bus = ents.filter(e => e.from === "bus" && e.b_rx !== "wait" && e.p_rx !== "wait");
  const both = bus.filter(e => e.b_rx === "got" && e.p_rx === "got").length;
  const pcOnly = bus.filter(e => e.p_rx === "got" && e.b_rx === "miss"), boardOnly = bus.filter(e => e.b_rx === "got" && e.p_rx === "miss");
  if (pcOnly.length >= 5 && both === 0) {
    const pcLine = knxTopLine(pcOnly), boardLine = knxTopLine(ents.filter(e => e.from === "bus" && e.b_rx === "got"));
    return { cls: "bad", w: T(boardLine ? "knxwin.line.apart" : "knxwin.line.apart1", { n: pcOnly.length, pc: pcLine || "-", board: boardLine }) };
  }
  if (pcOnly.length >= 3 && pcOnly.length * 5 > both) { return { cls: "warn", w: T("knxwin.line.board_miss", { n: pcOnly.length, both }) }; }
  if (boardOnly.length >= 3 && boardOnly.length * 5 > both) { return { cls: "warn", w: T("knxwin.line.pc_miss", { n: boardOnly.length, both }) }; }
  if (both > 0) { return { cls: "ok", w: T("knxwin.line.same", { n: both }) }; }
  return null;
}

// The two-row header: the board's and the PC's received / sent under their
// names. Classes are kw* only: the page's log lines own ".l" (display:block),
// which once stacked these headers into one column.
// The columns are fixed shares of the table (table-layout: fixed), so rows as
// they arrive never move a column or widen the table; a cell too long for its
// column ends in "…" and says the whole of it on hover (knxCutTitles).
const KNXWIN_COLS = { log: [15, 7, 6.5, 5.5, 9, 10, 10, 10, 10, 17], merged: [15, 8, 8, 7, 14, 8, 10, 10, 10, 10] };
function knxHead(first, last, cols) {
  return [html`<colgroup>${cols.map((w, i) => html`<col data-kwcol=${i} style=${"width:" + w + "%"}/>`)}</colgroup>`,
    html`<thead><tr>${first.map(h => html`<th rowspan="2">${T(h)}</th>`)}
    <th class="kwg kwl" colspan="2">${T("knxwin.col.g_board")}</th><th class="kwg kwl" colspan="2">${T("knxwin.col.g_pc")}</th>
    ${last ? html`<th class="kwl" rowspan="2">${T(last)}</th>` : null}</tr>
    <tr><th class="kwl">${T("knxwin.col.rx")}</th><th>${T("knxwin.col.tx")}</th><th class="kwl">${T("knxwin.col.rx")}</th><th>${T("knxwin.col.tx")}</th></tr></thead>`];
}

// A bad frame's octets in the value column: the first three, and when there
// are more, "…" and a "?" holding all of them, so a long frame does not widen
// anything.
function knxBadOctets(raw) {
  const o = (raw || "").split(/[. ]+/).filter(Boolean);
  if (o.length <= 3) { return html`<span class="kwcut mono">${o.join(" ")}</span>`; }
  return html`<span class="kwcut mono">${o.slice(0, 3).join(" ")}</span><span class="kwmore">…</span>${Help(T("knxwin.bad.octets", { n: o.length, raw: o.join(" ") }))}`;
}

// The value cell: its text cut to the column, tags after it.
const knxValCell = (text, tags, title) => html`<td class="kwv" data-kwcell="value" title=${title || undefined}><div class="kwvb"><span class="kwcut">${text}</span>${tags}</div></td>`;

// knxCutTitles: a cell cut short by its column says its whole text on hover.
// Read every width first, then write, so the table is laid out once.
function knxCutTitles(w) {
  const els = [...w.querySelectorAll(".kwtbl th, .kwtbl td:not(.kwv), .kwtbl .kwcut")];
  const over = els.map(el => el.scrollWidth > el.clientWidth + 1);
  els.forEach((el, i) => {
    if (over[i] && (!el.title || el.dataset.kwauto)) { el.title = el.textContent.trim(); el.dataset.kwauto = "1"; }
    else if (!over[i] && el.dataset.kwauto) { el.removeAttribute("title"); delete el.dataset.kwauto; }
  });
}

function KnxTable({ v, noisy }) {
  const fs = knxWin.fsrc.trim(), fd = knxWin.fdst.trim();
  const keep = e => (!fs || (e.src || "").startsWith(fs)) && (!fd || (e.dst || "").startsWith(fd));
  const all = v.entries || [];
  // On a noisy receive line a "telegram" only the board heard, from no one the
  // PC hears, is most likely junk that passed the check by chance (random
  // sources such as 11.7.173): not listed as bus traffic, kept apart under
  // 疑似噪声 (decision 247; the user took them for another interface's data).
  const suspect = e => noisy && e.from === "bus" && e.b_rx === "got" && e.p_rx !== "got";
  const ents = all.filter(keep);
  const pick = {
    all: e => !suspect(e), problem: e => !suspect(e) && knxSay(e)[1] === "bad",
    board_tx: e => e.from === "board", pc_tx: e => e.from === "pc", bus: e => e.from === "bus" && !suspect(e),
    bad: e => e.from === "bad", noise: suspect,
  };
  const counts = {};
  for (const k of Object.keys(pick)) { counts[k] = ents.filter(pick[k]).length; }
  // Every bad frame is counted; the table keeps the last ones.
  const badKept = all.filter(e => e.from === "bad").length;
  if (!fs && !fd) { counts.bad = Math.max(counts.bad, v.bad_total || 0); }
  const view = knxWin.view in counts ? knxWin.view : "all";
  const chips = Object.keys(KNXWIN_VIEWS).filter(k => k !== "noise" || counts.noise > 0);
  const chip = k => html`<button class=${"kwchip" + (view === k ? " on" : "") + (k === "bad" || k === "problem" ? " badc" : "")} data-kwview=${k}
    onClick=${() => { knxWin.view = k; knxWinDraw(true); }}>${T(KNXWIN_VIEWS[k])}<span class="n">${counts[k]}</span></button>`;
  const tm = ms => knxTime(v.began, ms);
  const kind = e => e.from === "bad" ? T("knxwin.view.bad") : e.dst ? T(KNXWIN_APCI[e.apci] || "knxwin.apci.other") : "-";
  const list = ents.filter(pick[view]);
  const merge = knxWin.merge && view !== "bad";
  let table;
  if (merge) {
    // One row per source and address: how often each of the four cells said
    // received / sent.
    const g = new Map();
    for (const e of list) {
      if (e.from === "bad") { continue; }
      const k = (e.src || "") + ">" + e.dst;
      const o = g.get(k) || { e, n: 0, br: 0, bt: 0, pr: 0, pt: 0, reps: 0 };
      o.n++; o.reps += e.reps || 0;
      o.br += e.b_rx === "got" ? 1 : 0; o.bt += e.b_tx === "sent" ? 1 : 0;
      o.pr += e.p_rx === "got" ? 1 : 0; o.pt += e.p_tx === "sent" ? 1 : 0;
      if (e.ms >= o.e.ms) { o.e = e; }
      g.set(k, o);
    }
    const pcOn = (v.pc || {}).open;
    const rows = [...g.values()].sort((a, b) => b.e.ms - a.e.ms).map(({ e, n, br, bt, pr, pt, reps }) => html`<tr data-kwrow="msg" data-from=${e.from}>
      <td class="mono">${tm(e.ms)}</td><td class="mono">${e.src || "-"}</td><td class="mono">${e.dst || "-"}</td>
      <td>${kind(e)}</td>${knxValCell(knxValueText(e), null, e.raw)}
      <td>${n}${reps ? knxTag(T("knxwin.tag.reps", { n: reps }), "", T("knxwin.tag.rep_tip")) : null}</td>
      <td class="kwl" data-kwn="b_rx">${br}</td><td data-kwn="b_tx">${bt}</td>
      <td class="kwl" data-kwn="p_rx">${pcOn || pr ? pr : "-"}</td><td data-kwn="p_tx">${pt}</td></tr>`);
    table = rows.length ? html`<table class="kwtbl">${knxHead(["knxwin.col.last", "knxwin.col.src", "knxwin.col.dst", "knxwin.col.type",
      "knxwin.col.value_last", "knxwin.col.count"], "", KNXWIN_COLS.merged)}<tbody>${rows}</tbody></table>` : null;
  } else {
    const rows = list.slice().reverse().map(e => {
      const c = knxCells(e, noisy), s = knxSay(e), bad = e.from === "bad";
      const val = bad ? html`<td class="kwv" data-kwcell="value"><div class="kwvb">${knxBadOctets(e.raw)}</div></td>`
        : knxValCell(knxValueText(e), e.from === "bus" ? knxRepTag(e) : null, e.raw);
      return html`<tr data-kwrow=${bad ? "bad" : "msg"} data-from=${e.from} data-say=${e.say} class=${bad ? "badr" : undefined}>
        <td class="mono">${tm(e.ms)}</td><td class="mono">${bad ? "?" : e.src || "-"}</td><td class="mono">${bad ? "?" : e.dst || "-"}</td>
        <td>${kind(e)}</td>${val}
        <td class=${"kwl " + c[0][0]} data-kwcell="b_rx">${c[0][1]}</td><td class=${c[1][0]} data-kwcell="b_tx">${c[1][1]}</td>
        <td class=${"kwl " + c[2][0]} data-kwcell="p_rx">${c[2][1]}</td><td class=${c[3][0]} data-kwcell="p_tx">${c[3][1]}</td>
        <td class=${"kwl say " + s[1]} data-kwsay=${s[1]}>${T(s[0])}</td></tr>`;
    });
    table = rows.length ? html`<table class="kwtbl">${knxHead(["knxwin.col.time", "knxwin.col.src", "knxwin.col.dst", "knxwin.col.type",
      "knxwin.col.value"], "knxwin.col.say", KNXWIN_COLS.log)}<tbody>${rows}</tbody></table>` : null;
  }
  const note = view === "bad" && (v.bad_total || 0) > badKept ? T("knxwin.bad.more", { shown: badKept, n: (v.bad_total || 0) - badKept }) : "";
  // A noisy receive line is the first thing to say (decision 247).
  const nNoise = all.filter(suspect).length;
  const line = noisy ? { cls: "bad", w: T("knxwin.line.noisy", { pps: (v.board || {}).pps || 0, bad: v.bad_total || 0, n: nNoise }) }
    : knxLineSay(all.filter(e => !suspect(e)), v);
  const addr = (k, ph) => html`<input data-kwfilter=${k} size="9" placeholder=${T(ph)} value=${knxWin[k]}
    onInput=${e => { knxWin[k] = e.currentTarget.value; knxWinDraw(true); }}/>`;
  return [
    // The same-line sentence is folded into a "?" right of the chips (decision 233):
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
    html`<div class="kwscroll" id="kwtable">${table || html`<div class="kwempty">${T("knxwin.none")}</div>`}</div>`,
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
  knxCutTitles(w);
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
