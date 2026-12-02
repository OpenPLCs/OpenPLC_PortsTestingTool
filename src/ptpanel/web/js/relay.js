"use strict";

// The relay card (decision 123, PORTTOOL-FLOW.md C.3.6 「继电器开合」): one row
// per relay with its own holds and count, 按间隔 or 按时长, parallel or serial.
// R&D edits it any time and starts it here; the configurations keep only its
// parameters and the full test runs them. Values live in the item's params as
// relay:value pairs (ptlib/relay.go); 按时长 is turned into close / open ms here.

const RELAY_ID = "relay.cycle";
const RELAY_N = 6;
const RELAY_MIN_MS = 1000;      // the board's floor (PORTTOOL-FLOW.md B.2)
const RELAY_WARN_ABOVE = 100;   // decision 123: red hint, never a block
let relayText = {};             // "<view>|<ch>|<field>" -> what is typed, as typed
let relayStartErr = "";

const relayItemIn = v => catalog.items.find(it => it.id === RELAY_ID && it.stages.includes(v));
const relayParams = v => (isCfgView(v) ? cfgItem(v, RELAY_ID).params : libEdits[RELAY_ID]) || {};

// "2000" (every relay) or "1:2000,2:1500" -> {1: "2000", ...}
function relayPairs(s) {
  const out = {};
  if (!s) { return out; }
  if (!String(s).includes(":")) { for (let c = 1; c <= RELAY_N; c++) { out[c] = String(s); } return out; }
  for (const part of String(s).split(",")) { const [c, x] = part.split(":"); if (c && x !== undefined) { out[c] = x; } }
  return out;
}
function relayJoin(m) {
  return Object.keys(m).map(Number).sort((a, b) => a - b).filter(c => m[c] !== "" && m[c] !== undefined)
    .map(c => c + ":" + m[c]).join(",");
}

// A sub-test with a duration runs its relays by that duration: only the count
// is typed (decision 123; ptlib.RelayForDuration works out the holds again at run time).
const relayTimed = v => isCfgView(v) && cfgDuration(v) !== "once";
const relayBy = v => relayTimed(v) ? "time" : (relayParams(v).by || "gap");
const relayNum = v => (String(v ?? "").trim() === "" ? NaN : Number(v));

// The minutes one relay's count takes in a timed sub-test: the whole duration,
// or an even share of it when the relays run one after another.
function relayTestMinutes(v, P) {
  const n = (P.ch || "").split(",").filter(x => x).length;
  return String(cfgSeconds(v) / 60 / ((P.order || "par") === "ser" && n ? n : 1));
}

// One relay's row as the card shows it: holds in s, count, minutes.
function relayRow(v, ch, P = relayParams(v)) {
  const get = (k, f, field = k) => {
    const t = relayText[v + "|" + ch + "|" + field];
    if (t !== undefined) { return t; }
    const x = relayPairs(P[k])[ch];
    return x === undefined ? "" : f ? f(x) : x;
  };
  const ms = x => String(Number(x) / 1000);
  return {
    ch, on: (P.ch || "").split(",").includes(String(ch)),
    closeS: get("close", ms, "closeS"), openS: get("open", ms, "openS"), count: get("count"),
    minutes: relayTimed(v) ? relayTestMinutes(v, P) : get("minutes"),
  };
}

// Holds in ms, the count, the total time in s and what is wrong with the row.
function relayPlan(r, by) {
  const n = relayNum(r.count);
  let close, open;
  if (by === "gap") {
    close = Math.round(relayNum(r.closeS) * 1000); open = Math.round(relayNum(r.openS) * 1000);
  } else {
    // 按时长: each cycle is time ÷ count, closed and open half each (decision 123).
    const half = Math.round(relayNum(r.minutes) * 60000 / n / 2);
    close = half; open = half;
  }
  const missing = (by === "gap" ? [r.closeS, r.openS, r.count] : [r.minutes, r.count])
    .some(x => !isFinite(relayNum(x))) || !(Number.isInteger(n) && n >= 1);
  const tooFast = !missing && !(close >= RELAY_MIN_MS && open >= RELAY_MIN_MS);
  return { n, close, open, total: n * (close + open) / 1000, missing, tooFast, over: n > RELAY_WARN_ABOVE };
}

// Writes the card's state into the item's params: typed values, and the holds
// the board takes (worked out here for 按时长, rounded to ms).
function relayStore(v, change) {
  const apply = P => {
    change(P);
    const keep = { close: {}, open: {}, count: {}, minutes: {} };
    for (let c = 1; c <= RELAY_N; c++) {
      const r = relayRow(v, c, P), p = relayPlan(r, P.by || "gap");
      if (isFinite(p.close) && p.close > 0) { keep.close[c] = p.close; }
      if (isFinite(p.open) && p.open > 0) { keep.open[c] = p.open; }
      // Only what ptlib.RelayHostParamOK and the board accept is kept.
      const x = { count: relayNum(r.count), minutes: relayNum(r.minutes) };
      if (Number.isInteger(x.count) && x.count >= 1) { keep.count[c] = String(x.count); }
      if (x.minutes > 0 && !relayTimed(v)) { keep.minutes[c] = String(x.minutes); }
    }
    for (const k of Object.keys(keep)) { const s = relayJoin(keep[k]); if (s) { P[k] = s; } else { delete P[k]; } }
    delete P.ratio;   // retired (decision 123); old saved cards may still carry it
  };
  if (isCfgView(v)) {
    cfgChange(v, c => { const ic = c.items[RELAY_ID] = c.items[RELAY_ID] || {}; ic.params = ic.params || {}; apply(ic.params); });
  } else {
    apply(libEdits[RELAY_ID] = libEdits[RELAY_ID] || {});
  }
}

// Typed text of one view's cells: dropped when 按间隔 / 按时长 changes, since
// the holds then come from the other columns.
function relayForget(v) { for (const k of Object.keys(relayText)) { if (k.startsWith(v + "|")) { delete relayText[k]; } } }

function relaySetKey(v, k, val) { relayStore(v, P => { if (val === "") { delete P[k]; } else { P[k] = val; } }); }

function relayTick(v, ch, on) {
  relayStore(v, P => {
    const s = new Set((P.ch || "").split(",").filter(x => x));
    if (on) { s.add(String(ch)); } else { s.delete(String(ch)); }
    const list = [...s].map(Number).sort((a, b) => a - b).join(",");
    if (list) { P.ch = list; } else { delete P.ch; }
  });
}

// The header's select-all: half-ticked when only some relays are (decision 151 item 10).
function RelayAll({ v, locked }) {
  const n = Array.from({ length: RELAY_N }, (_, i) => relayRow(v, i + 1)).filter(r => r.on).length;
  const pick = e => {
    const on = e.currentTarget.checked;
    relayStore(v, P => { if (on) { P.ch = Array.from({ length: RELAY_N }, (_, i) => i + 1).join(","); } else { delete P.ch; } });
    // A configuration redraws once its save is back (cfgChange); before that the old ticks would come back.
    if (!isCfgView(v)) { renderRight(); }
  };
  return html`<th><input type="checkbox" data-relayall="1" disabled=${locked} title=${T("relay.all")}
    checked=${n === RELAY_N} indeterminate=${n > 0 && n < RELAY_N} onChange=${pick}/></th>`;
}

function relayFmt(s) {
  if (!isFinite(s)) { return "—"; }
  s = Math.round(s);
  const h = Math.floor(s / 3600), m = Math.floor(s % 3600 / 60), x = s % 60;
  return (h ? T("relay.t.h", { n: h }) + " " : "") + (h || m ? T("relay.t.m", { n: m }) + " " : "") + T("relay.t.s", { n: x });
}

function RelaySeg({ name, cur, opts, onPick, disabled }) {
  return html`<span class="seg" data-relayseg=${name}>${opts.map(([val, key]) => html`
    <label class=${cur === val ? "cur" : ""}><input type="radio" name=${"relay-" + name} value=${val}
      checked=${cur === val} disabled=${disabled} onChange=${() => onPick(val)}/>${T(key)}</label>`)}</span>`;
}

// One cycle of the first ticked relay, so people see which hold is which.
function RelayWave({ v }) {
  const r = Array.from({ length: RELAY_N }, (_, i) => relayRow(v, i + 1)).find(x => x.on);
  const p = r && relayPlan(r, relayBy(v));
  const ok = p && !p.missing && p.close > 0 && p.open > 0;
  const c = ok ? p.close / 1000 : 1, o = ok ? p.open / 1000 : 1, W = 520, k = W / 2.5 / (c + o);
  const xs = [0, o * k, (o + c) * k, (2 * o + c) * k, (2 * o + 2 * c) * k].map(x => 70 + x);
  const hi = 12, lo = 40;
  const secs = x => ok ? " " + T("relay.secs", { n: x.toFixed(1) }) : "";
  const text = (x, y, t, mid) => html`<text x=${x} y=${y} text-anchor=${mid ? "middle" : undefined}>${t}</text>`;
  return html`<div class="rlwave">
    <svg width=${W + 140} height="62">
      ${text(0, hi + 4, T("relay.wave.closed"))}${text(0, lo + 4, T("relay.wave.open"))}
      <path d=${`M${xs[0]},${lo} H${xs[1]} V${hi} H${xs[2]} V${lo} H${xs[3]} V${hi} H${Math.min(xs[4], 70 + W)}`}
        fill="none" stroke="var(--accent)" stroke-width="2"/>
      ${text((xs[0] + xs[1]) / 2, 56, T("relay.wave.open_hold") + secs(o), true)}
      ${text((xs[1] + xs[2]) / 2, 8, T("relay.wave.close_hold") + secs(c), true)}
      ${text((xs[2] + xs[3]) / 2, 56, T("relay.wave.one"), true)}
    </svg>
    <div class="hint">${r ? T("relay.wave.note", { n: r.ch }) : ""}</div>
  </div>`;
}

// Why Start would be refused; "" when it can start.
function relayWhyNot(v) {
  const on = Array.from({ length: RELAY_N }, (_, i) => relayRow(v, i + 1)).filter(r => r.on).map(r => relayPlan(r, relayBy(v)));
  if (!on.length) { return T("relay.err.none"); }
  if (on.some(p => p.missing)) { return T("relay.err.missing"); }
  if (on.some(p => p.tooFast)) { return T("relay.err.fast"); }
  return "";
}

// The ticked relays' total time in s: the longest when together, the sum one
// after another; NaN while a value is missing.
function relayTotal(v) {
  const on = Array.from({ length: RELAY_N }, (_, i) => relayRow(v, i + 1)).filter(r => r.on).map(r => relayPlan(r, relayBy(v)));
  if (!on.length || on.some(p => p.missing)) { return NaN; }
  return (relayParams(v).order || "par") === "par" ? Math.max(...on.map(p => p.total)) : on.reduce((a, p) => a + p.total, 0);
}

function relaySummary(v) {
  const order = relayParams(v).order || "par";
  const on = Array.from({ length: RELAY_N }, (_, i) => relayRow(v, i + 1)).filter(r => r.on);
  if (!on.length) { return T("relay.sum.none"); }
  const t = relayTotal(v);
  if (!isFinite(t)) { return T("relay.sum.missing"); }
  return T("relay.sum", { n: on.length, order: T(order === "par" ? "relay.order.par" : "relay.order.ser"), t: relayFmt(t) });
}

// One relay's cell: what is typed is kept as typed (relayText) and stored at once
// in R&D; a configuration saves on leaving the cell.
function RelayInput({ v, r, k, step, locked }) {
  const cfg = isCfgView(v);
  const typed = e => {
    relayText[v + "|" + r.ch + "|" + k] = e.currentTarget.value;
    if (!cfg) { relayStore(v, () => {}); }
    renderRight();
  };
  return html`<input type="number" min="0" step=${step} value=${r[k]} placeholder=${T("relay.required")}
    disabled=${locked} data-relay=${r.ch + "|" + k} onInput=${typed}
    onChange=${cfg ? () => relayStore(v, () => {}) : undefined}/>`;
}

const RELAY_CRIT = { human: "relay.crit.rd", self: "relay.crit.self", ref: "relay.crit.ref", ext: "relay.crit.ext" };

// One relay's row: its tick, holds, count, and while it runs k / N and its state.
function RelayRow({ v, c, by, timed, cfg, locked, lc }) {
  const r = relayRow(v, c), p = relayPlan(r, by);
  const cell = (k, step, unit, extra) => html`<td><${RelayInput} v=${v} r=${r} k=${k} step=${step} locked=${locked}/>${unit ? html`<span class="unit">${T(unit)}</span>` : null}${extra}</td>`;
  const fast = html`<div class="rlerr" data-relayfast=${c} hidden=${!p.tooFast}>${T("relay.too_fast")}</div>`;
  const warn = html`<span class="rlwarn" data-relaywarn=${c} hidden=${!p.over}>${T("relay.warn100")}</span>`;
  const derivedText = p.missing ? "—" : by === "gap" ? relayFmt(p.total)
    : T("relay.derived", { c: (p.close / 1000).toFixed(1), o: (p.open / 1000).toFixed(1) });
  const tick = e => { relayTick(v, c, e.currentTarget.checked); if (!cfg) { renderRight(); } };
  const n = lc.count || p.n;
  const phase = lc.phase === "run" ? (lc.closed ? "relay.state.closed" : "relay.state.open")
    : { queue: "relay.state.queue", done: "relay.state.done", stopped: "relay.state.stopped" }[lc.phase];
  return html`<tr class=${r.on ? "" : "off"} data-relayrow=${c}>
    <td><input type="checkbox" checked=${r.on} disabled=${locked} data-relaytick=${c} onChange=${tick}/></td>
    <td>${T("relay.row", { n: c })}</td>
    ${by === "gap" ? [
      cell("closeS", "0.1", "relay.unit.s"),
      cell("openS", "0.1", "relay.unit.s", fast),
      cell("count", "1", null, warn),
      html`<td class="mono" data-relayderived=${c}>${derivedText}</td>`] : [
      timed ? null : cell("minutes", "1", "relay.unit.min"),
      cell("count", "1", null, warn),
      html`<td class="mono" data-relayderived=${c}>${derivedText}${fast}</td>`]}
    ${cfg ? null : html`<td class="rlrun">
      <span class=${"rllamp" + (lc.closed ? " on" : "")}></span>
      <span class="mono rlcnt" data-relaycnt=${c}>${String(lc.n || 0)}</span>
      <span class="hint" data-relayof=${c}>${" / " + (isFinite(p.n) ? p.n : "—")}</span>
      <span class="rlbar"><i style=${"width:" + (n > 0 ? Math.min(100, (lc.n || 0) * 100 / n) : 0) + "%"}></i></span>
      <span class="hint" data-relayphase=${c}>${phase ? T(phase) : ""}</span></td>`}
  </tr>`;
}

// The relay card in every test type (decision 123), a Preact window (decision 207).
function RelayCard() {
  const v = view, it = relayItemIn(v);
  if (!it) { return null; }
  const cfg = isCfgView(v), locked = cfgLocked(v);
  const P = relayParams(v), by = relayBy(v), order = P.order || "par", timed = relayTimed(v);
  const st = libState(RELAY_ID) || {};
  const live = {};
  for (const c of (st.relay || {}).chans || []) { live[c.ch] = c; }
  const cols = by === "gap"
    ? ["", "relay.col.relay", "relay.col.close", "relay.col.open", "relay.col.count", "relay.col.est", "relay.col.run"]
    : ["", "relay.col.relay", "relay.col.minutes", "relay.col.count", "relay.col.derived", "relay.col.run"];
  if (timed) { cols.splice(2, 1); } // the minutes are the test's own
  if (cfg) { cols.pop(); } // no run column in a sub-test (decision 125)
  const copy = () => {
    const on = Array.from({ length: RELAY_N }, (_, i) => relayRow(v, i + 1)).filter(r => r.on);
    if (on.length < 2) { return; }
    for (const r of on.slice(1)) {
      for (const k of ["closeS", "openS", "count", "minutes"]) { relayText[v + "|" + r.ch + "|" + k] = on[0][k]; }
    }
    relayStore(v, () => {});
    renderRight();
  };
  const start = () => {
    relayStartErr = relayWhyNot(v);
    if (relayStartErr) { renderRight(); return; }
    // Loop-back judges the relays through this board's DO and DI: those first (decision 191).
    if (wireOf("relay") === "self" && !confirm(T("relay.confirm_dio"))) { return; }
    libStartOnly([RELAY_ID]);
  };
  if (!cfg && !relayWhyNot(v)) { relayStartErr = ""; }
  const ans = st.answer === "yes" ? T("lib.res.yes") : st.answer === "no" ? T("lib.res.no") : st.answer;
  return html`<div class=${"item relaycard" + (cfg && !itemOnIn(v, it) ? " off" : "")} data-item=${RELAY_ID}>
    <div class="ih">
      ${cfg ? html`<input type="checkbox" checked=${itemOnIn(v, it)} data-pick=${RELAY_ID} disabled=${locked}
        onChange=${e => cfgTick(v, it, e.currentTarget.checked)}/>` : null}
      <b>${it.name}</b>
      <span class="hint">${T("relay.card.hint")}</span>
      <span class="sp"></span>
      ${cfg ? html`<${CfgMethodHead} v=${v} port="relay" locked=${locked}/>` : html`<${LibPill} it=${it}/>`}
      <${InfoBtn} id=${RELAY_ID} redraw=${renderRight}/>
    </div>
    ${cfg && cfgMethod(v, "relay") === "self" ? html`<div class="hint" data-relayloop="1">${T("cfg.relay_loop")}</div>` : null}
    <div class="rlbody">
      <div class="rlopts">
        <span class="lb">${T("relay.by")}</span>
        <span>${timed ? html`<span class="hint" data-relaybytest="1">${T("relay.by.test", { d: durLabel(cfgDuration(v)) })}</span>` : [
          html`<${RelaySeg} name="by" cur=${by} opts=${[["gap", "relay.by.gap"], ["time", "relay.by.time"]]} disabled=${locked}
            onPick=${x => { relayForget(v); relaySetKey(v, "by", x); renderRight(); }}/>`,
          html`<span class="hint">${T(by === "gap" ? "relay.by.gap_d" : "relay.by.time_d")}</span>`]}</span>
        <span class="lb">${T("relay.order")}</span>
        <span><${RelaySeg} name="order" cur=${order} opts=${[["par", "relay.order.par"], ["ser", "relay.order.ser"]]} disabled=${locked}
            onPick=${x => { relaySetKey(v, "order", x); renderRight(); }}/>
          <span class="hint">${T(order === "par" ? "relay.order.par_d" : "relay.order.ser_d")}</span></span>
      </div>
      <${RelayWave} v=${v}/>
      <table class="gtab rltab"><tbody>
        <tr>${cols.map(k => k ? html`<th>${T(k)}</th>` : html`<${RelayAll} v=${v} locked=${locked}/>`)}</tr>
        ${Array.from({ length: RELAY_N }, (_, i) => html`<${RelayRow} key=${i + 1} v=${v} c=${i + 1} by=${by}
          timed=${timed} cfg=${cfg} locked=${locked} lc=${live[i + 1] || {}}/>`)}
      </tbody></table>
      ${cfg ? null : html`<div class=${explCls(RELAY_ID, "hint")}>${T(RELAY_CRIT[wireOf("relay")])}</div>`}
      <div class="rlfoot">
        <button data-relaycopy="1" disabled=${locked} onClick=${copy}>${T("relay.copy")}</button>
        <span class="hint" data-relaysum="1">${relaySummary(v)}</span>
        <span class="sp"></span>
        ${cfg ? null : html`<${LibItemStart} ids=${[RELAY_ID]} onStart=${start}/>`}
      </div>
      <div class="rlerr" data-relayerr="1">${cfg ? "" : relayStartErr}</div>
      ${st.answer && !cfg ? html`<div>${T("lib.res.answer", { a: ans })}</div>` : null}
      ${st.reason && !cfg ? html`<div class="hint">${st.reason}</div>` : null}
      ${st.detail && !cfg ? html`<div class="hint mono">${T("lib.res.detail", { detail: st.detail })}</div>` : null}
    </div>
    ${cfg ? html`<${CfgItemInfo} v=${v} it=${it} xid=${RELAY_ID} keep=${true}/>` : null}
  </div>`;
}
