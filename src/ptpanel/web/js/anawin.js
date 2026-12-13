"use strict";

// What the CAN and KNX analyser windows share (canwin.js, knxwin.js; each
// draws its own body, decisions 172, 220): the window host, its actions and
// error line, opening it, the repeat check and the card.

// The window's host: made once, closed with Escape; the Preact tree draws into it.
function anaWinHost(id, win, onClose) {
  let w = document.getElementById(id);
  if (!w) {
    w = document.createElement("div"); w.id = id; w.hidden = true;
    document.addEventListener("keydown", e => {
      if (e.key !== "Escape" || w.hidden) { return; }
      if (onClose) { onClose(); return; }
      win.seq = (win.seq || 0) + 1; win.shown = false; w.hidden = true;
    });
    document.body.appendChild(w);
  }
  return w;
}

// anaWinsSync: an open analyser window follows its item's state on every
// refresh of the library state, not only while its card is drawn - the card is
// gone when the port page is (the offline mode, another port), and the window
// then froze on its last frame: 「KNX 高级不刷新」 (decision 229, found by the
// simulated world).
function anaWinsSync() {
  const pairs = [];
  if (typeof knxWin !== "undefined") { pairs.push([knxWin, knxWinDraw]); }
  if (typeof canWin !== "undefined") { pairs.push([canWin, canWinDraw]); }
  for (const [win, draw] of pairs) {
    if (!win.shown || !win.id) { continue; }
    const st = libState(win.id);
    if (st) { win.st = st; }
    else if (win.st && win.st.running) { win.st = Object.assign({}, win.st, { running: false }); }
    win.wasRunning = !!(win.st && win.st.running);
    draw();
  }
}

// One window action: its error goes on the window's error line. True when taken.
async function anaWinAct(win, draw, body) {
  const j = await api("/api/lib/live", Object.assign({ id: win.id }, body));
  win.err = j.error || "";
  draw(true);
  libRefresh();
  return !j.error;
}

// The window's error line: the last refusal, else why nothing can be sent now.
function anaWinWhy(win, run) {
  if (run) { win.starting = false; }
  return win.err || (win.starting ? T("anawin.starting")
    : run ? "" : T(libRunning() || libPageBusy ? "anawin.busy" : "anawin.not_running"));
}

// 打开高级窗口 (decision 171): opens the window and, when nothing else runs,
// starts just this item first, so the window is ready to send.
async function anaWinOpen(win, id, draw) {
  win.id = id; win.shown = true; win.err = "";
  const st = libState(id);
  if ((st && st.running) || libRunning() || libPageBusy) { draw(true); return; }
  win.starting = true;
  draw(true);
  const j = await libStartOnly([id]);
  win.starting = false;
  if (j && j.error) { win.err = j.error; }
  draw(true);
}

// anaWinFresh: 打开高级窗口 (and the KNX window's 开始) always start over
// (decision 228), for CAN and KNX alike: a running session is ended first and
// waited for, the table cleared, then the item starts again and checks the
// board, the bus and the PC's side. A close or 结束 pressed meanwhile wins
// (win.seq): the start-over is dropped.
async function anaWinFresh(win, id, draw) {
  const my = win.seq = (win.seq || 0) + 1;
  win.id = id; win.shown = true; win.err = ""; win.v = null; win.paused = false;
  win.starting = true; draw(true);
  if ((libState(id) || {}).running) {
    await api("/api/lib/live", { id, op: "end" });
    for (let i = 0; i < 30 && (libState(id) || {}).running; i++) { await new Promise(r => setTimeout(r, 200)); await libRefresh(); }
  }
  // The old session's table is not shown again: the window waits for the new one.
  win.st = null; win.v = null;
  win.starting = false;
  if (my !== win.seq) { draw(true); return; }
  await anaWinOpen(win, id, draw);
  await libRefresh();
}

// The send form's own check before anything is sent (decision 171): a count
// of 1 sends once and ignores the interval; more needs at least min ms.
// Returns the refused field and why, null when fine.
function anaWinRepeatField(every, count, min) {
  const c = count.trim() === "" ? 1 : Number(count);
  if (!Number.isInteger(c) || c < 1 || c > 10000) { return { field: "count", msg: T("anawin.err.count", { max: 10000 }) }; }
  const e = every.trim() === "" ? 0 : Number(every);
  if (c > 1 && (!Number.isFinite(e) || e < min)) { return { field: "every", msg: T("anawin.err.every", { min }) }; }
  return null;
}

// The card LibLive draws for an analyser item, and LibResult before the item
// has ever run (st null): the summary and the button that opens the window.
// summary(counts) is the card's line; kind is "can" or "knx"; the open button's data attribute is data-<kind>win-open.
// The window follows the card's state after each draw of it.
function AnaWinCard({ win, kind, summary, draw, it, st }) {
  const v = (st && st.live && st.live[kind]) || {}, run = !!(st && st.running);
  useLayoutEffect(() => {
    win.id = it.id;
    win.st = st;
    // Opens by itself when the session comes up.
    if (run && !win.wasRunning) { win.shown = true; }
    win.wasRunning = run;
    draw();
  });
  return html`<div class="live" data-live=${it.id}>
    ${st ? html`<div>${summary({ ok: v.matched || 0, miss: v.missing || 0, bad: v.bad || 0 })}</div>` : null}
    <button class="primary" ...${{ ["data-" + kind + "win-open"]: it.id }} onClick=${() => anaWinOpen(win, it.id, draw)}>${T("canwin.open")}</button>${Help(T("canwin.card_hint"))}
    ${run ? html`<button data-liveend=${it.id} onClick=${() => liveAct(it.id, { op: "end" })}>${T("lib.live.end")}</button>` : null}
  </div>`;
}

// The bare open button an analyser card may be reduced to (decision 222): it
// keeps the window following the item's state as AnaWinCard does.
function AnaWinOpenBtn({ win, kind, draw, it, st }) {
  const run = !!(st && st.running);
  useLayoutEffect(() => {
    win.id = it.id;
    win.st = st;
    if (run && !win.wasRunning) { win.shown = true; }
    win.wasRunning = run;
    draw();
  });
  const open = () => anaWinFresh(win, it.id, draw);
  return html`<button class="primary" ...${{ ["data-" + kind + "win-open"]: it.id }} onClick=${open}>${T("canwin.open")}</button>`;
}

// The analyser items whose card has the open button even before a first run.
const ANAWIN_CARDS = { "can.bus": props => CanWinCard(props), "knx.live": props => KnxWinCard(props) };
