"use strict";

// A station's panel lives under /st/<n>/; its API calls carry the same prefix.
const API_BASE = (location.pathname.match(/^\/st\/\d+(?=\/)/) || [""])[0];
// The stations, the line and the templates are one per PortTool, not per station.
// /api/stlink/select is served once for the whole panel (stations.go), not per station.
const GLOBAL_API = /^\/api\/(stations|line|templates|stlink\/select)(\/|$)/;
function apiURL(p) { return p.startsWith("/api") && !GLOBAL_API.test(p) ? API_BASE + p : p; }
// The big screen's template window shows only the configuration (C.3.10 「模板」).
const EMBED = new URLSearchParams(location.search).get("embed") || "";
if (EMBED) { document.body.classList.add("embed-" + EMBED); }

function T(key, args) {
  const e = STRINGS[key];
  let s = e ? (e[LANG] || e.zh) : key;
  if (args) { s = s.replace(/\{([a-z0-9_]+)\}/g, (m, n) => (n in args ? String(args[n]) : m)); }
  return s;
}
// What f() builds, in language l. The exported log is English whatever the
// page shows, so log lines are kept as functions and rebuilt for it.
function inLang(l, f) { const was = LANG; LANG = l; try { return f(); } finally { LANG = was; } }
// Tables hold keys; the text is looked up on every read, so inLang() reaches it.
function tr(o) {
  return new Proxy(o, { get(t, k) {
    const v = t[k];
    if (typeof v === "string") { return T(v); }
    return (v && typeof v === "object") ? tr(v) : v;
  }});
}

const $ = s => document.querySelector(s);
const el = (tag, cls, txt) => { const n = document.createElement(tag);
  if (cls) n.className = cls; if (txt !== undefined) n.textContent = txt; return n; };

document.title = T("html.title");
for (const n of document.querySelectorAll("[data-t]")) { n.innerHTML = T(n.dataset.t); }
for (const n of document.querySelectorAll("[data-t-placeholder]")) { n.placeholder = T(n.dataset.tPlaceholder); }

// The connection column and the R&D log column are as wide as they were last
// dragged (decisions 112, 162, 190): kept in the page memo's "ui" section
// (memo.js), applied when it loads.
const COLW = {
  leftw: { v: "--leftw", min: 200, max: 640 },
  logw: { v: "--logw", min: 240, max: 900 },
};
function applyColWidth(key, w) {
  if (!w) { return; }
  const c = COLW[key];
  $("main.shell").style.setProperty(c.v, Math.max(c.min, Math.min(c.max, w)) + "px");
}
// width(e) is the column's width with the pointer at e.
function colGrip(key, sel, tip, width) {
  const shell = $("main.shell"), grip = $(sel);
  grip.title = T(tip);
  grip.onpointerdown = ev => {
    ev.preventDefault();
    grip.setPointerCapture(ev.pointerId);
    grip.classList.add("drag");
    const box = shell.getBoundingClientRect();
    grip.onpointermove = e => applyColWidth(key, width(e, box));
    grip.onpointerup = () => {
      grip.onpointermove = grip.onpointerup = null;
      grip.classList.remove("drag");
      const w = parseInt(getComputedStyle(shell).getPropertyValue(COLW[key].v), 10);
      if (w) { uiMemo[key] = String(w); memoSave(); }   // at once: a reload right after must keep it
    };
  };
}
colGrip("leftw", "#leftgrip", "html.leftgrip", (e, box) => e.clientX - box.left);
colGrip("logw", "#loggrip", "html.loggrip", (e, box) => box.right - e.clientX);

// The R&D log column folds to a strip (decision 217). It folds by itself while
// the window is too narrow for all four columns (LOG_FOLD_BELOW px) and opens
// again when it is wide enough; once the person presses 收起 or the strip,
// their choice holds until the page is reloaded.
const LOG_FOLD_BELOW = 1400;
let logFoldChosen = null;   // null: by window width; true / false: the person's choice
function applyLogFold() {
  const fold = logFoldChosen !== null ? logFoldChosen : innerWidth < LOG_FOLD_BELOW;
  $("main.shell").classList.toggle("logfolded", fold);
}
if ($("#logfold")) {
  $("#logopen").title = T("html.log_open");
  $("#logfold").onclick = () => { logFoldChosen = true; applyLogFold(); };
  $("#logopen").onclick = () => { logFoldChosen = false; applyLogFold(); };
  addEventListener("resize", applyLogFold);
  applyLogFold();
}

// The language menu's names, each in its own language (conn.js Header).
const LANG_NAMES = [["zh", "中文"], ["en", "English"], ["de", "Deutsch"]];

let state = { connected:false, ports:[], links:{} };
let reads = {};         // port name -> latest frame fields

let evtSource = null;

/* ---------------- log ---------------- */
const MAX_LOG = 20000;
let logBuf = [];        // every line, kept whether shown or not
let paused = false, pausedCount = 0;
// caps is off by default, see isCaps.
let filters = new Set(["ok","err","frame","log","tx","echo","panel","gloss"]);

function isEchoTraffic(kind, line) {
  return (kind === "ok" && line.startsWith("OK echo ")) ||
         (kind === "tx" && line.startsWith("> pt.echo "));
}

// The board describing itself (pt.caps): its own log kind, hidden by default but
// kept and exported, because the panel rereads caps after every command.
function isCaps(kind, line) {
  // OK rtc.read is the connection block's once-a-second board time (PORTTOOL-FLOW.md C.3.6);
  // the commands that ask for both fold with their replies.
  // The idle control port's pt.id every 3 s (decision 223) folds the same way.
  return (kind === "ok" && /^OK ((porttool|port|vals|limits|terms|run|uid)=|rtc\.read )/.test(line)) ||
         (kind === "tx" && /^> pt\.(caps|id|run rtc\.read)$/.test(line));
}

function addLog(kind, line, at) {
  if (typeof line === "string") {
    if (isEchoTraffic(kind, line)) kind = "echo";
    else if (isCaps(kind, line)) kind = "caps";
    // A timed R&D run logs one line per round; its frames and replies have their own filter, off by default (decision 151).
    else if ((kind === "frame" || kind === "ok") && typeof libTimedRun === "function" && libTimedRun()) kind = "timed";
  }
  // pg: the R&D page on screen, so leaving it can keep its own lines (rdvisit.js).
  logBuf.push({kind, line, at: at || nowStamp(), pg: typeof rdVisit !== "undefined" && rdVisit ? rdVisit.tag : ""});
  if (logBuf.length > MAX_LOG) logBuf.splice(0, logBuf.length - MAX_LOG);
  if (paused) { pausedCount++; $("#paused").textContent = T("ui.addLog.1", {paused_count: pausedCount}); return; }
  appendLine(logBuf[logBuf.length-1]);
}
function lineText(e) { return typeof e.line === "function" ? e.line() : e.line; }
// Sample frames get their words under them (PORTTOOL-FLOW.md C.4.1).
function glossOf(e) {
  const s = lineText(e);
  return (e.kind === "frame" || e.kind === "timed") && typeof s === "string" && s[0] === "!" ? frameGloss(s) : "";
}
function logNode(e) {
  const n = el("span", "l " + e.kind);
  n.appendChild(el("span", "ts", e.at + "  "));
  n.appendChild(document.createTextNode(lineText(e)));
  const g = filters.has("gloss") ? glossOf(e) : "";
  if (g) { n.appendChild(el("span", "gloss", "\n  ↳ " + g)); }
  return n;
}

// Lines are appended once per animation frame, all together: appending one at
// a time read the layout for every line, and a noisy port (KNX at ~50 frames
// a second) or the backlog a page replays when it opens (up to 20000 lines)
// then froze the page (user 2026-12-09: 「knx 这个高级窗口总死掉」).
let logPending = [], logFlushQueued = false;
function appendLine(e) {
  if (!filters.has(e.kind)) return;
  logPending.push(e);
  // A hidden tab runs no animation frames: keep only what the pane can show.
  if (logPending.length > 8000) { logPending.splice(0, logPending.length - 4000); }
  if (!logFlushQueued) { logFlushQueued = true; requestAnimationFrame(flushLog); }
}
// Reading scrollTop/scrollHeight once here keeps the view stuck to the bottom
// only while the person is already at the bottom.
function flushLog() {
  logFlushQueued = false;
  const batch = logPending.slice(-4000);
  logPending = [];
  if (!batch.length) { return; }
  const box = $("#log");
  const stick = box.scrollTop + box.clientHeight >= box.scrollHeight - 30;
  const frag = document.createDocumentFragment();
  for (const e of batch) { frag.appendChild(logNode(e)); }
  box.appendChild(frag);
  let extra = box.childElementCount - 4000;
  while (extra-- > 0) { box.removeChild(box.firstChild); }
  if (stick) { box.scrollTop = box.scrollHeight; }
}

// The whole pane through one fragment, not appendLine in a loop: each
// appendLine forces a layout, and 4000 of them freeze the page for seconds.
function redrawLog() {
  logPending = [];
  const box = $("#log");
  const frag = document.createDocumentFragment();
  for (const e of logBuf.slice(-4000)) {
    if (!filters.has(e.kind)) { continue; }
    frag.appendChild(logNode(e));
  }
  box.textContent = "";
  box.appendChild(frag);
  box.scrollTop = box.scrollHeight;
}
function nowStamp() {
  const d = new Date(), p = (n,w=2) => String(n).padStart(w,"0");
  return p(d.getHours())+":"+p(d.getMinutes())+":"+p(d.getSeconds())+"."+p(d.getMilliseconds(),3);
}

$("#pause").onclick = () => {
  paused = !paused;
  $("#pause").textContent = paused ? T("ui.top.1") : T("ui.top.2");
  $("#paused").hidden = !paused;
  if (!paused) { pausedCount = 0; redrawLog(); }
  else { pausedCount = 0; $("#paused").textContent = T("ui.top.3"); }
};
// Clearing leaves a visible separator line and keeps the stream running: new
// lines refill within milliseconds and look the same as the cleared ones.
$("#clear").onclick = () => {
  logBuf = [];
  const at = nowStamp();
  addLog("log", () => T("ui.top.4", {now_stamp: at}));
  redrawLog();
};
// The export is .txt (opens anywhere, attaches anywhere) and holds the whole
// buffer, not the filtered view, in English. Timestamps are
// YYYY-MM-DD HH:MM:SS local time in every language.
function fixedDateTime(d) {
  const p = n => String(n).padStart(2, "0");
  return d.getFullYear() + "-" + p(d.getMonth() + 1) + "-" + p(d.getDate()) + " " +
    p(d.getHours()) + ":" + p(d.getMinutes()) + ":" + p(d.getSeconds());
}
$("#save").onclick = () => {
  const stamp = new Date().toISOString().slice(0,19).replace(/[:T]/g,"");
  const head = [
    "PortTool log  " + fixedDateTime(new Date()),
    "control port: " + (state.port || "(not connected)") +
      "   firmware: " + (state.firmware || "?") + (state.knxTx ? " knx_tx=" + state.knxTx : ""),
    "lines: " + logBuf.length,
    "".padEnd(60, "-"),
  ].join("\r\n");
  const text = head + "\r\n" + logBuf.map(e => e.at + "  " + inLang("en", () => { const g = glossOf(e); return lineText(e) + (g ? "\r\n    -> " + g : ""); })).join("\r\n") + "\r\n";
  const a = el("a");
  a.href = URL.createObjectURL(new Blob([text], {type:"text/plain;charset=utf-8"}));
  a.download = "porttool-" + stamp + ".txt";
  a.click(); URL.revokeObjectURL(a.href);
};
document.querySelectorAll(".filt").forEach(c => c.onchange = () => {
  filters = new Set([...document.querySelectorAll(".filt:checked")].map(x=>x.value));
  filters.add("tx");
  redrawLog();
});

/* ---------------- send ---------------- */
// The command itself reaches the log from the server, like every command the panel sends.
async function run(cmd) {
  const j = await api("/api/command", {cmd});
  if (j.error) showMessage(j.error, true);
  else if (j.refused) showMessage(T("ui.run.1", {refused: j.refused}), true);
  else showMessage("", false);
  if (j.state) applyState(j);
  // Returned so a caller can judge the board's own reply.
  return j;
}

$("#send").onclick = () => {
  const v = $("#raw").value.trim();
  if (!v) return;
  $("#raw").value = "";
  // A typed pt.caps / pt.id / pt.run rtc.read turns the hidden caps kind on:
  // the person asked to see the reply (user 2026-12-16: a typed pt.id showed
  // nothing). The old test had a literal backspace for \b and never matched.
  if (/^pt\.(caps|id)\b|^pt\.run rtc\.read\b/.test(v) && !filters.has("caps")) {
    filters.add("caps");
    const box = document.querySelector('.filt[value="caps"]');
    if (box) { box.checked = true; }
    addLog("log", () => T("ui.top.13", { cmd: v }));
    redrawLog();
  }
  run(v);
};
$("#raw").addEventListener("keydown", e => { if (e.key === "Enter") $("#send").click(); });
