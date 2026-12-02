"use strict";

// The KNX analyser window's shell (knxwin.js): head with stop-all / end /
// close, the error line, status, the two send forms, the pause / clear /
// filter bar and the table. A Preact window outside the cards (decision 207).
// The CAN window draws its own (canwin.js, decision 172); the error line,
// opening, the repeat check and the card are shared.
//
// cfg: win (the window's state object), id (element id), p (id prefix),
// title, hint, filter, endTip (string keys), stop / clear (ops), draw.
// children: status, forms, table.
function AnaWinShell({ cfg, run, status, forms, table }) {
  const win = cfg.win, act = body => anaWinAct(win, cfg.draw, body);
  // Stops both sides' repeats; the session stays up (decision 151 #7).
  const stopAll = async () => { if (await act({ op: cfg.stop, side: "board" })) { await act({ op: cfg.stop, side: "pc" }); } };
  const close = () => { win.shown = false; $("#" + cfg.id).hidden = true; };
  const why = anaWinWhy(win, run);
  return [
    html`<div class="cwhead">
      <b>${T(cfg.title)}</b>
      <button id=${cfg.p + "stopall"} title=${T("anawin.tip.stop_all")} disabled=${!run} onClick=${stopAll}>${T("canwin.stop_all")}</button>
      <button class="stop" id=${cfg.p + "end"} title=${T(cfg.endTip)} disabled=${!run} onClick=${() => act({ op: "end" })}>${T("lib.live.end")}</button>
      <button id=${cfg.p + "close"} title=${T("anawin.tip.close")} onClick=${close}>${T("canwin.close")}</button>
    </div>`,
    // Why the last action failed or why nothing can be sent (decision 171):
    // the main page's message box is behind this window.
    html`<div class="cwerr" id=${cfg.p + "err"} hidden=${!why}>${why}</div>`,
    html`<div class="hint">${T(cfg.hint)}</div>`,
    html`<div class="cwstatus" id=${cfg.p + "status"}>${status}</div>`,
    html`<div class="cwforms">${forms}</div>`,
    html`<div class="cwbar">
      <span class="cwsum" id=${cfg.p + "sum"}>${cfg.sum}</span>
      <button id=${cfg.p + "pause"} onClick=${() => { win.paused = !win.paused; cfg.draw(); }}>${T(win.paused ? "canwin.resume" : "canwin.pause")}</button>
      <button id=${cfg.p + "clear"} disabled=${!run} onClick=${() => act({ op: cfg.clear })}>${T("canwin.clear")}</button>
      <input id=${cfg.p + "filter"} placeholder=${T(cfg.filter)} value=${win.filterText || ""}
        onInput=${e => { win.filterText = e.currentTarget.value; win.filter = win.filterText.trim(); cfg.draw(true); }}/>
    </div>`,
    html`<div class="cwtable" id=${cfg.p + "table"}>${table}</div>`,
  ];
}

// The window's host: made once, closed with Escape; the Preact tree draws into it.
function anaWinHost(id, win) {
  let w = document.getElementById(id);
  if (!w) {
    w = document.createElement("div"); w.id = id; w.hidden = true;
    document.addEventListener("keydown", e => { if (e.key === "Escape" && !w.hidden) { win.shown = false; w.hidden = true; } });
    document.body.appendChild(w);
  }
  return w;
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

// The same check, as the refusal alone: "" when fine.
function anaWinCheckRepeat(every, count, min) {
  const r = anaWinRepeatField(every, count, min);
  return r ? r.msg : "";
}

// A send press: the page's check first, then the server.
function anaWinSend(win, draw, act, bad, body) {
  if (bad) { win.err = bad; draw(true); return; }
  act(body);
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
    <div class="hint">${T("canwin.card_hint")}</div>
    ${st ? html`<div>${summary({ ok: v.matched || 0, miss: v.missing || 0, bad: v.bad || 0 })}</div>` : null}
    <button class="primary" ...${{ ["data-" + kind + "win-open"]: it.id }} onClick=${() => anaWinOpen(win, it.id, draw)}>${T("canwin.open")}</button>
    ${run ? html`<button data-liveend=${it.id} onClick=${() => liveAct(it.id, { op: "end" })}>${T("lib.live.end")}</button>` : null}
  </div>`;
}

// The analyser items whose card has the open button even before a first run.
const ANAWIN_CARDS = { "can.bus": props => CanWinCard(props), "knx.live": props => KnxWinCard(props) };
