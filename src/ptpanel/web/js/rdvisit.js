"use strict";

// R&D port pages (decision 137, PORTTOOL-FLOW.md C.3.6 「研发四张卡的会话」
// 「离开端口页」). Inputs read only between their start and stop buttons, outputs
// go on by button; the AI / AO card has one per block (decision 151). Leaving a page
// ends its session (the ticked rows are judged) and keeps the round's
// results, log and time in the page memo; coming back shows them.

// Each card's session item and the items its other tables record on.
const RD_SESSION = {
  ain:  { id: "ain.live",    input: true },
  din:  { id: "din.quad",    input: true, also: ["din.level"] },
  aout: { id: "aout.manual", input: false },
  dout: { id: "dout.manual", input: false },
};
const RD_SESSION_IDS = new Set(Object.values(RD_SESSION).map(s => s.id));
// The DO table each 输出 records on.
const RD_DO_ITEM = { out: ["dout.load", "dout.blink"], pwm: ["dout.square"] };

let rdTicks = {};       // "<table>|<ch>" -> ticked (memo chk|<table>|<ch>)
let rdSnap = {};        // "<UID>|<port>" -> {at, res, log}: the last round per board, kept on leaving
let rdUid = "";         // the connected board's UID (/api/uid); "" until known
let rdUidAsking = false;
let rdVisit = null;     // {port, tag, at, uid}: the R&D page on screen, when it last tested, on which board
let rdVisits = 0;
let rdBusy = false;     // a session being ended on leaving, or an output being set up
let rdStarting = null;  // an input session being opened (rdRead)
let rdReadWhy = "";     // why the last 开始读取 failed, said on the card
let rdDoBlock = "";     // the DO table whose 输出 is on
let rdOpenTag = {};     // port -> the page visit its session opened on, for that page's log
let rdLeaving = Promise.resolve();   // the last page's session ending; starts wait for it

/* ---------------- ticks ---------------- */

// Rows start unticked: nothing is judged that nobody chose.
function rdTicked(table, ch) {
  if (table === "pwm") { return !!dioPwmRow(ch).on; }
  return !!rdTicks[table + "|" + ch];
}

function rdTickList(table, n) {
  const out = [];
  for (let ch = 1; ch <= n; ch++) { if (rdTicked(table, ch)) { out.push(ch); } }
  return out;
}

// A row's tick (Preact); extra is more attributes for the box.
function RdTick({ table, ch, extra }) {
  const pick = e => {
    const on = e.currentTarget.checked;
    if (table === "pwm") { dioPwmRow(ch).on = on; } else { rdTicks[table + "|" + ch] = on; }
    dioRetick(table);
    renderRight();
  };
  return html`<input type="checkbox" ...${extra || {}} data-rdtick=${table + "|" + ch} checked=${rdTicked(table, ch)} onChange=${pick}/>`;
}

/* ---------------- the card's session ---------------- */

const rdState = port => libState(RD_SESSION[port].id) || null;
const rdLive = port => { const s = rdState(port); return s && s.running && s.live ? s.live : null; };

// True while the only thing running is an R&D card's session: the card's own
// settings stay editable then.
function rdOnlyCard() {
  if (!libRunning()) { return false; }
  return Object.entries(libData.states || {}).every(([id, s]) => !s.running || RD_SESSION_IDS.has(id));
}

// Opens the card's session; also are the items its tables record on, sent
// unticked beside it (live.go liveTicked). Resolves once frames come.
async function rdStart(port, also) {
  const s = RD_SESSION[port];
  const items = [{ id: s.id, on: true, params: {}, peer: "human" }]
    .concat((also || []).map(id => ({ id, on: false })));
  const j = await api("/api/lib/start", { stage: "rd", duration: "once", items });
  if (j.error) { return j.error; }
  for (let i = 0; i < 25; i++) {
    await libRefresh();
    if (rdLive(port)) { break; }
    await new Promise(r => setTimeout(r, 200));
  }
  if (!rdLive(port)) { return T("ana.no_frames"); }
  rdOpenTag[port] = rdVisit ? rdVisit.tag : "";
  if (!s.input) { rdTouch(); }
  for (const r of rdRefsOf(port)) { await rdRef(port, r.block, r.ch, r.value, true); }
  return "";
}

// What the person typed on the card, sent once a session opens.
function rdRefsOf(port) {
  if (port === "ain" || port === "aout") { return anaRefs(port); }
  return dioRefs(port);
}

// Typed values still on their way; rdEnd waits for them so the end judges the latest.
let rdRefsSent = Promise.resolve();

// One typed value to the running session; quiet when none runs.
async function rdRef(port, block, ch, value, quiet) {
  if (!rdLive(port)) { return; }
  const req = api("/api/lib/live", { id: RD_SESSION[port].id, op: "ref", block, ch, value: String(value ?? "") });
  rdRefsSent = Promise.all([rdRefsSent, req.catch(() => {})]);
  const j = await req;
  if (j.error && !quiet) { showMessage(j.error, true); }
  if (!quiet) { libRefresh(); }
}

async function rdSet(port, args) {
  if (!rdLive(port)) { return true; }
  const j = await api("/api/lib/live", { id: RD_SESSION[port].id, op: "set", args });
  if (j.error) { showMessage(j.error, true); return false; }
  return true;
}

// The rows to judge when the session ends, per table.
function rdTickedOf(port) {
  if (port === "ain" || port === "aout") { return anaTickedOf(port); }
  if (port === "din") { return { level: dioLevelJudged(), "": rdTickList("quad", 4) }; }
  if (rdDoBlock === "out") {   // each ticked row on its own mode's table (decision 206)
    const t = { drop: [], blink: [] };
    for (const ch of rdTickList("out", 8)) { t[dioModeOf(ch).block].push(ch); }
    return t;
  }
  return rdDoBlock ? { [rdDoBlock]: rdTickList(rdDoBlock, 8) } : {};
}

// Ends the card's session: the ticked rows are judged and recorded. True
// when some row was ticked, which makes it a test.
async function rdEnd(port) {
  const st = rdState(port);
  if (!(st && st.running)) { return false; }
  const ticked = rdTickedOf(port);
  const tested = Object.values(ticked).some(l => l.length);
  const here = !!rdVisit && rdVisit.port === port;
  if (tested && here) { rdTouch(); }
  await rdRefsSent;
  await api("/api/lib/live", { id: RD_SESSION[port].id, op: "end", ticked });
  if (port === "dout") { rdDoBlock = ""; }
  for (let i = 0; i < 25 && (rdState(port) || {}).running; i++) {
    await libRefresh();
    if ((rdState(port) || {}).running) { await new Promise(r => setTimeout(r, 200)); }
  }
  // Ended from another page: its port page keeps this round (decision 204).
  if (tested && !here && rdUid) {
    rdSnap[rdSnapKey(rdUid, port)] = rdRound({ port, tag: rdOpenTag[port] || "", at: new Date() });
    memoSoon();
  }
  return tested;
}

// One press at a time per card: a second press while the first still starts
// or ends the session is dropped, or a quick double press would end and reopen it.
const rdHeld = {};
async function rdOnce(port, f) {
  if (rdHeld[port]) { return; }
  rdHeld[port] = true;
  try { await f(); await rdStarting; } finally { delete rdHeld[port]; }
}

// The card sessions open now, held across port pages (decision 204).
const rdOpenPorts = () => Object.keys(RD_SESSION).filter(p => (rdState(p) || {}).running);
// Every port page with something running, sessions included (decision 205).
const rdRunPorts = () => Object.keys(libData.runs || {});

// The port list's status cell: 输出中 / 读取中 while the card session is open,
// 测试中 (with the time left) while another test runs, else the verdict.
function RdPortStatus({ port }) {
  const r = libRunOn(port);
  if (!r && !rdOpenPorts().includes(port)) { return html`<${LibPortBadge} port=${port}/>`; }
  if (RD_SESSION[port] && (!r || r.live)) {
    const input = RD_SESSION[port].input;
    return html`<span class=${"pst " + (input ? "read" : "out")} data-portopen=${port}>${T(input ? "shell.port.st_read" : "shell.port.st_out")}</span>`;
  }
  return html`<span class="pst test" data-portopen=${port}>${
    r.left_s === undefined ? T("shell.port.st_test") : T("shell.port.st_test_left", { left: fmtSecs(r.left_s) })}</span>`;
}

// Stops every port page's test that is not a card session.
const rdStopRuns = () => api("/api/lib/stop", {});

// 全部停止: ends every open card session, judging its ticked rows.
async function rdStopAll() {
  if (rdBusy) { return; }
  rdBusy = true; renderShell();
  try {
    await rdLeaving;
    for (const p of rdOpenPorts()) { await rdEnd(p); }
    await rdStopRuns();
    await libRefresh();
  } finally { rdBusy = false; renderShell(); }
}

// 开始读取 / 停止读取 on top of an input card: nothing reads until pressed.
function RdReadBtn({ port }) {
  const on = !!rdLive(port);
  return html`<button class=${on ? "stop" : "primary"} data-rdread=${port}
    disabled=${rdBusy || !!rdStarting || libPageBusy || !!anaCardBusy || !state.connected || (libRunning() && !on)}
    onClick=${() => rdOnce(port, () => rdRead(port))}>${T(on ? "rd.read_stop" : "rd.read")}</button>`;
}

// Stopping judges the ticked rows (rdEnd), as leaving does.
async function rdRead(port) {
  if (rdLive(port)) {
    rdBusy = true; renderRight();
    try { await rdEnd(port); } finally { rdBusy = false; renderRight(); }
    return;
  }
  if (memoBlocked()) { return; }
  rdReadWhy = "";
  rdStarting = (async () => {
    await rdLeaving;
    const why = await rdStart(port, RD_SESSION[port].also);
    rdReadWhy = why || "";
    if (!why && port === "din") { dioPeriodSet(); }
    // The R&D view was left while the session opened: nobody looks at it.
    if (!why && view !== "rd") { await rdEnd(port); }
  })().finally(() => { rdStarting = null; renderRight(); });
  renderRight();
}

// Said on an input card while its reading is not running.
function RdReadNote({ port }) {
  if (rdLive(port) || rdStarting) { return null; }
  return html`<div class="hint" data-rdnote=${port}>${rdReadWhy ? T("rd.read_failed", { why: rdReadWhy }) : T("rd.read_idle")}</div>`;
}

/* ---------------- leaving and coming back ---------------- */

// Called by renderRight for an R&D port page.
function rdEnter(port) {
  if (rdVisit && rdVisit.port === port) { if (!rdVisit.uid) { rdAskUid(); } return; }
  rdVisit = { port, tag: "v" + (++rdVisits), at: null, uid: rdUid };
  if (!rdUid) { rdAskUid(); }
}

// Snapshots are kept per board: without a UID nothing is kept or shown.
async function rdAskUid() {
  if (rdUidAsking || !state.connected) { return; }
  rdUidAsking = true;
  try {
    const j = await api("/api/uid");
    if (j && j.uid && state.connected) {
      rdUid = j.uid;
      if (rdVisit && !rdVisit.uid) { rdVisit.uid = rdUid; renderRight(); }
    }
  } catch (e) { /* asked again on the next page */ }
  rdUidAsking = false;
}

// Disconnected: the round so far stays with its board, and the next board's
// UID is asked afresh.
function rdForgetUid() {
  if (!rdUid && !(rdVisit && rdVisit.uid)) { return; }
  rdUid = "";
  if (rdVisit) { rdKeep(rdVisit); rdVisit = { port: rdVisit.port, tag: "v" + (++rdVisits), at: null, uid: "" }; }
}

const rdSnapKey = (uid, port) => uid + "|" + port;

// Something on this page was measured: its time becomes the last test time.
function rdTouch() { if (rdVisit) { rdVisit.at = new Date(); } }

// Polled with /api/lib: a running item of this page is a test going on; an
// input card's reading alone is not, its ticked rows are (rdEnd).
function rdOnRefresh() {
  if (!rdVisit || view !== "rd") { return; }
  const ids = new Set(itemsOf("rd", rdVisit.port).map(it => it.id).filter(id => id !== "ain.live" && id !== "din.quad"));
  if (Object.entries(libData.states || {}).some(([id, s]) => s.running && ids.has(id))) { rdTouch(); }
}

// The round as it stands: each item's ending and its channels, and the log
// lines written while the page was on screen (no sample frames).
function rdRound(v) {
  const res = [];
  for (const it of itemsOf("rd", v.port)) {
    const st = libState(it.id);
    if (!st || st.running || !st.outcome || st.outcome === "SKIPPED") { continue; }
    res.push({ id: it.id, o: st.outcome, ch: (st.chans || []).map(c => [c.name, c.outcome]) });
  }
  const log = logBuf.filter(e => e.pg === v.tag && e.kind !== "frame").slice(-200)
    .map(e => e.at + "  " + lineText(e));
  return { at: v.at.toISOString(), res, log };
}

function rdKeep(v) {
  if (!v || !v.at || !v.uid) { return; }
  rdSnap[rdSnapKey(v.uid, v.port)] = rdRound(v);
  memoSoon();
}

// Leaving R&D: every card session ends (results recorded), outputs go off,
// then the round is kept. Sends nothing when no R&D page was shown.
function rdLeave() { rdGo(true); }

// Another port page: the card sessions stay open (decision 204); the AO
// calibration's single point still goes off, it is not a session.
function rdSwitch() { rdGo(false); }

function rdGo(endAll) {
  const v = rdVisit;
  rdVisit = null;
  if (!v) { return; }
  rdBusy = true;
  rdLeaving = (async () => {
    try {
      if (rdStarting) { await rdStarting; }
      if (v.port === "aout") { await anaAoOff(1); await anaAoOff(2); }
      if (endAll) {
        if (RD_SESSION[v.port] && await rdEnd(v.port)) { v.at = new Date(); }
        for (const p of rdOpenPorts()) { await rdEnd(p); }
        await rdStopRuns();
      }
      await libRefresh();
      rdKeep(v);
    } finally {
      rdBusy = false; rdReadWhy = "";
      renderShell();
    }
  })();
}

// Best effort when the page closes: the requests may not finish.
function rdUnload() {
  const v = rdVisit;
  if (!v) { return; }
  const post = (url, body) => fetch(apiURL(url), { method: "POST", keepalive: true,
    headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }).catch(() => {});
  if (v.port === "aout" && (anaAoOn[1] || anaAoOn[2])) { post("/api/command", { cmd: "pt.stop aout" }); }
  post("/api/lib/stop", {});
  for (const p of rdOpenPorts()) {
    const ticked = rdTickedOf(p);
    post("/api/lib/live", { id: RD_SESSION[p].id, op: "end", ticked });
    if (p === v.port && Object.values(ticked).some(l => l.length)) { v.at = new Date(); }
  }
  if (v.at && v.uid) {
    rdSnap[rdSnapKey(v.uid, v.port)] = rdRound(v);
    post("/api/memo", { section: "rd", cells: memoCollect().rd });
  }
}

function rdTimeText(iso) {
  const d = new Date(iso);
  if (isNaN(d)) { return iso; }
  const p = n => String(n).padStart(2, "0");
  return d.getFullYear() + "-" + p(d.getMonth() + 1) + "-" + p(d.getDate()) + " " + p(d.getHours()) + ":" + p(d.getMinutes()) + ":" + p(d.getSeconds());
}

// The right half of an R&D port page's header: the run's stats, the last test
// time, what that round left and its log; only "not tested yet" for a port
// with no round kept (decision 139, PORTTOOL-FLOW.md C.3.6 「页头和日志」).
function RdLastBox({ port }) {
  const s = rdVisit && rdVisit.uid ? rdSnap[rdSnapKey(rdVisit.uid, port)] : null;
  if (!s && !libRunning()) {
    return html`<div class="lasttest" data-lasttest=${port}><div class="never" data-never=${port}>${T("rd.never_tested")}</div></div>`;
  }
  const pill = (o, text) => html`<span class=${"pill " + (LIB_PILL[o] || "")}>${text + " " + T(LIB_OUTCOME[o] || "lib.o.error")}</span>`;
  const name = r => { const it = (catalog.items || []).find(x => x.id === r.id); return it ? it.name : r.id; };
  return html`<div class="lasttest" data-lasttest=${port}>
    <${LibRunNote}/>
    ${s ? [
      html`<div><b>${T("rd.last_time") + " "}</b><span class="mono" data-lasttime=${port}>${rdTimeText(s.at)}</span></div>`,
      (s.res || []).length ? html`<div class="chpills" data-lastres=${port}>${s.res.map(r => r.ch && r.ch.length
          ? r.ch.map(([cn, o]) => pill(o, name(r) + " · " + cn)) : pill(r.o, name(r)))}</div>`
        : html`<div class="hint">${T("rd.no_results")}</div>`,
      (s.log || []).length ? html`<details><summary>${T("rd.last_log", { n: s.log.length })}</summary>
        <pre class="mono events" data-lastlog=${port}>${s.log.join(String.fromCharCode(10))}</pre></details>` : null] : null}
  </div>`;
}
