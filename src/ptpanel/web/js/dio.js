"use strict";

// The R&D DI / DO card: DI reads in one din.quad session, DO outputs one table at a
// time via dout.manual (decisions 119, 133, 137, 138; PORTTOOL-FLOW.md C.3.6 「DI / DO 卡片」).
// Sessions are rdvisit.js's; the server judges (live.go). A Preact window (decision 207).

let dioStd = {};      // "<table>|<ch>" -> standard value chosen / typed (level, load, blink, pwmok)
let dioPwm = { res: "8", rows: {} };   // ch -> {on, freq, duty}

const dioItem = id => itemsOf("rd", id.split(".")[0]).find(it => it.id === id);

// The DO 输出 table's modes (decision 206): the block a row's value is judged
// in, and the word the firmware takes; only those whose item is on the page.
const DIO_MODES = [{ block: "drop", id: "dout.load", word: "hold", name: "dio.mode.load" },
  { block: "blink", id: "dout.blink", word: "blink", name: "dio.mode.blink" }];
const dioModes = () => DIO_MODES.filter(m => dioItem(m.id));
function dioModeOf(ch) {
  const ms = dioModes(), m = ms.find(x => x.block === dioStd["mode|" + ch]);
  return m || ms[0];
}
// Where a row's typed value is kept, per mode (memo drop|ch, blk|ch).
const dioValKey = (m, ch) => (m.block === "drop" ? "load|" : "blink|") + ch;

function DioCard({ port }) {
  const p = port.port, lv = rdLive(p), id = "port:" + p;
  // 说明 only when the card hides something: the encoder note on DI, the resolution note on DO.
  const info = p === "din" ? !!dioItem("din.quad") : !!dioItem("dout.square");
  return html`<div class="item anacard diocard" data-diocard=${p}>
    <div class="ih">
      <b>${port.label}</b>
      ${p === "din" || info ? html`<span class="sp"></span>` : null}
      ${p === "din" ? html`<${RdReadBtn} port="din"/>` : null}
      ${info ? html`<${InfoBtn} id=${id} redraw=${renderRight}/>` : null}
    </div>
    ${p === "din" ? [
      html`<${RdReadNote} port="din"/>`,
      lv ? html`<div class="hint" data-frames=${String(lv.frames)}>${T("lib.live.frames", { n: lv.frames })}</div>` : null,
      dioItem("din.level") ? html`<${DioDiLevel} lv=${lv}/>` : null,
      dioItem("din.quad") ? html`<${DioDiQuad} lv=${lv} info=${id}/>` : null,
    ] : [
      dioModes().length ? html`<${DioDoOut} lv=${lv}/>` : null,
      dioItem("dout.square") ? html`<${DioDoPwm} lv=${lv} info=${id}/>` : null,
    ]}
  </div>`;
}

/* ---------------- shared pieces ---------------- */

// A table's block: number and name, on DO its 输出 / 停止输出, then the block's own parts.
function DioBlk({ n, name, blk, out, children }) {
  return html`<div class="anablk" data-dioblk=${blk}>
    <div class="khead"><b>${n + "  " + name}</b>${out ? html`<${DioOutBtn} block=${out}/>` : null}<span class="sp"></span></div>
    ${children}
  </div>`;
}

const dioTable = (heads, rows) => html`<table class="gtab diotab"><tbody>
  <tr>${heads.map(h => html`<th>${h}</th>`)}</tr>${rows}</tbody></table>`;

// A table's typed row as the server judged it: matched or not.
function dioCmp(rows, ch, words) {
  const r = (rows || []).find(x => x.ch === ch);
  const ok = r && (r.pass === true || r.pass === false) ? r.pass : null;
  return html`<td class=${ok === null ? "" : ok ? "ok" : "bad"} data-cmp=${String(ch)} data-pass=${ok === null ? "" : ok ? "1" : "0"}>${
    ok === null ? "-" : (ok ? "✅ " : "❌ ") + T(ok ? words[0] : words[1])}</td>`;
}
const DIO_MATCH = ["lib.live.match", "lib.live.mismatch"];
const DIO_JUDGE = ["lib.live.pass", "lib.live.fail"];

const dioParamOf = (id, k) => (libEdits[id] || {})[k] ?? ((libData.defaults || {})[id] || {})[k];

// The table's results once its session ended (live.go liveTicked).
function DioResult({ id }) {
  const it = dioItem(id), st = libState(id);
  if (!it || !st || st.running || !(st.chans || []).length) { return null; }
  return html`<div class="anares" data-item=${id}><${LibPill} it=${it}/></div>`;
}

// A standard picked from a list; sent to the running session at once.
function DioPick({ k, opts, onPick }) {
  const pick = e => { const s = e.currentTarget; dioStd[k] = s.value; s.blur(); onPick(s.value); renderRight(); };
  return html`<select data-diostd=${k} data-liveref=${k} value=${dioStd[k] ?? ""} onChange=${pick}>
    ${[["", "lib.live.ref_unset"]].concat(opts).map(([v, t]) => html`<option value=${v}>${T(t)}</option>`)}</select>`;
}

// What the person typed, sent to a session as it opens (rdvisit.js).
function dioRefs(port) {
  const out = [];
  const put = (block, ch, v) => { if (v !== undefined && v !== "") { out.push({ block, ch, value: v }); } };
  if (port === "din") {
    for (let ch = 1; ch <= 8; ch++) { put("level", ch, dioStd["level|" + ch]); }
    for (let g = 1; g <= 4; g++) { put("", g, liveRefTyped["din.quad|" + g]); }
    return out;
  }
  if (rdDoBlock === "out") {
    for (let ch = 1; ch <= 8; ch++) { const m = dioModeOf(ch); put(m.block, ch, dioStd[dioValKey(m, ch)]); }
    return out;
  }
  for (let ch = 1; rdDoBlock === "pwm" && ch <= 8; ch++) { put("pwm", ch, dioStd["pwmok|" + ch]); }
  return out;
}

const DIO_CHS = [1, 2, 3, 4, 5, 6, 7, 8];

/* ---------------- DI 逐路电平 ---------------- */

// All eight are always judged; a row with no standard level is stopped, so
// none chosen records eight stopped (decision 151 item 4).
function dioLevelJudged() { return DIO_CHS.slice(); }

// The sample period is the session's, shared by all eight in the firmware.
function dioPeriodSet() {
  const v = dioParamOf("din.level", "period");
  if (v !== undefined && v !== "") { rdSet("din", { period: String(v) }); }
}

function DioDiLevel({ lv }) {
  const rows = (lv && lv.blocks || {}).level;
  const levels = [["1", "lib.live.level.hi"], ["0", "lib.live.level.lo"]];
  // No ticks: all eight are read and judged (decision 151 item 4).
  return html`<${DioBlk} n="1" name=${T("dio.blk.level")} blk="level">
    <div class="hint">${T("dio.level_hint_live")}</div>
    <${LibParams} it=${dioItem("din.level")} keys=${["period"]} onSet=${dioPeriodSet}/>
    ${dioTable([T("lib.live.col.ch"), T("dio.col.board_level"), T("dio.col.std_level"), T("lib.live.col.match")], DIO_CHS.map(ch => {
      const on = lv && lv.bits ? lv.bits[ch - 1] : 0;
      return html`<tr data-ch=${String(ch)}>
        <td class="mono">${"DI" + ch}</td>
        <td>${lv && lv.bits ? html`<span class=${on ? "lamp on" : "lamp"} data-di=${String(ch)} data-on=${on ? "1" : "0"}>${
          T(on ? "lib.live.level.hi" : "lib.live.level.lo")}</span>` : "-"}</td>
        <td><${DioPick} k=${"level|" + ch} opts=${levels} onPick=${x => rdRef("din", "level", ch, x)}/></td>
        ${dioCmp(rows, ch, DIO_MATCH)}
      </tr>`;
    }))}
    <${DioResult} id="din.level"/>
  </${DioBlk}>`;
}

/* ---------------- DI 编码器计数 ---------------- */

function DioDiQuad({ lv, info }) {
  const reset = async () => { await liveAct("din.quad", { op: "reset" }); dioPeriodSet(); };
  return html`<${DioBlk} n="2" name=${T("dio.blk.quad")} blk="quad">
    <div class=${explCls(info, "hint")} data-quadwhat="1">${T("dio.quad_what")}</div>
    <div class="hint">${T("dio.quad_hint_live")}</div>
    ${dioTable(["", T("lib.quad.col.group"), T("lib.quad.col.pins"), T("dio.col.counted"), T("lib.live.col.dir"), T("dio.col.std_steps"), T("lib.live.col.match")],
      [1, 2, 3, 4].map(g => {
        const q = lv && (lv.groups || [])[g - 1], key = "din.quad|" + g;
        return html`<tr data-group=${String(g)}>
          <td><${RdTick} table="quad" ch=${g}/></td>
          <td class="mono">${String(g)}</td>
          <td class="mono">${"DI" + (2 * g - 1) + " / DI" + 2 * g}</td>
          <td class="mono">${q ? String(q.count) : "-"}</td>
          <td>${!q ? "-" : T(q.dir > 0 ? "lib.live.dir.up" : q.dir < 0 ? "lib.live.dir.down" : "lib.live.dir.still")}</td>
          <td><${MemoInput} mkey=${"quad|" + g} get=${() => liveRefTyped[key]} set=${x => { liveRefTyped[key] = x; }}
            onGood=${x => rdRef("din", "", g, x)} type="number" step="1" cls="pt" data-liveref=${key}/></td>
          ${dioCmp(lv && lv.ref, g, DIO_MATCH)}
        </tr>`;
      }))}
    ${lv ? [html`<div class=${"chk " + (lv.err ? "bad" : "ok")}>${T("lib.quad.err", { n: lv.err })}</div>`,
      html`<button data-livereset="din.quad" onClick=${reset}>${T("lib.live.reset")}</button>`] : null}
    <${DioResult} id="din.quad"/>
  </${DioBlk}>`;
}

/* ---------------- DO: one 输出 at a time ---------------- */

function DioOutBtn({ block }) {
  const on = !!rdLive("dout") && rdDoBlock === block;
  // One DO session: while one table outputs, the others wait.
  return html`<button class=${on ? "stop" : "primary"} data-rdout=${"dout:" + block}
    disabled=${rdBusy || libPageBusy || ((libRunning() || !!rdLive("dout")) && !on)}
    onClick=${() => rdOnce("dout", () => dioOut(block))}>${T(on ? "rd.out_stop" : "rd.out")}</button>`;
}

// The duty list for all eight: the ticked at their own, the rest off.
function dioDuties(chs, duty) {
  const out = [];
  for (let ch = 1; ch <= 8; ch++) { out.push(ch + ":" + (chs.includes(ch) ? duty(ch) : 0)); }
  return out.join(",");
}

// The pt.set arguments of a table's 输出: only the ticked channels output
// (decision 151 item 9). Returns {args} or {why}.
function dioOutArgs(block, chs) {
  if (block === "out") {
    const mode = [];
    for (let ch = 1; ch <= 8; ch++) { mode.push(ch + ":" + (chs.includes(ch) ? dioModeOf(ch).word : "hold")); }
    const args = { mode: mode.join(","), res: "8", duty: dioDuties(chs, () => 255) };
    const per = chs.some(ch => dioModeOf(ch).block === "blink") ? dioParamOf("dout.blink", "period") : null;
    if (per) { args.period = String(per); }
    return { args };
  }
  if (!chs.length) { return { args: { mode: "hold", res: dioPwm.res, duty: dioDuties(chs, () => 0) } }; }
  const why = dioPwmProblem();
  if (why) { return { why }; }
  return { args: { mode: "hold", res: dioPwm.res, duty: dioDuties(chs, ch => dioPwm.rows[ch].duty),
    freq: chs.map(ch => ch + ":" + dioPwm.rows[ch].freq).join(",") } };
}

// A tick changed while its table outputs: the board follows the ticks at once.
async function dioRetick(table) {
  if (!rdLive("dout") || rdDoBlock !== table) { return; }
  const o = dioOutArgs(table, rdTickList(table, 8));
  if (o.why) { showMessage(o.why, true); return; }
  await rdSet("dout", o.args);
}

async function dioOut(block) {
  if (rdLive("dout")) { await rdEnd("dout"); renderRight(); return; }
  if (memoBlocked()) { return; }
  const chs = rdTickList(block, 8);
  if (!chs.length) { showMessage(T("rd.tick_first"), true); return; }
  const o = dioOutArgs(block, chs);
  if (o.why) { showMessage(o.why, true); return; }
  const args = o.args;
  rdBusy = true; renderRight();
  try {
    rdDoBlock = block;
    const why = await rdStart("dout", RD_DO_ITEM[block]);
    if (why) { rdDoBlock = ""; showMessage(why, true); return; }
    if (block === "out") { await dioSendDropMax(true); }
    // Refused by the board: nothing was output, so no row is judged.
    if (!await rdSet("dout", args)) { rdDoBlock = ""; await rdEnd("dout"); }
  } finally {
    rdBusy = false;
    libRefresh();
  }
}

// The board's side of a DO row: the duty it reports and whether it is on.
function dioDoState(lv, block, ch) {
  if (!lv || rdDoBlock !== block || !lv.duty) { return "-"; }
  const d = lv.duty[ch - 1];
  return T(d > 0 ? "lib.live.on" : "lib.live.off");
}

/* ---------------- DO 带负载输出 ---------------- */

// The card's drop limit (decision 164); undefined when cleared: record only.
function dioDropMax() {
  const v = dioParamOf("dout.load", "drop_max");
  return v === undefined || v === "" ? undefined : v;
}

// A changed limit goes to the running output at once, so typed rows are judged again.
async function dioSendDropMax(quiet) {
  if (!rdLive("dout") || rdDoBlock !== "out") { renderRight(); return; }
  const j = await api("/api/lib/live", { id: RD_SESSION.dout.id, op: "limit", block: "drop",
    value: String(dioParamOf("dout.load", "drop_max") ?? "") });
  if (j.error && !quiet) { showMessage(j.error, true); }
  libRefresh();
}

// One row's mode changed: a running output follows at once, and the row's
// typed value moves to the other mode's table.
async function dioSetMode(ch, block) {
  const was = dioModeOf(ch);
  dioStd["mode|" + ch] = block;
  if (rdLive("dout") && rdDoBlock === "out") {
    const now = dioModeOf(ch);
    await rdRef("dout", was.block, ch, "", true);
    await rdRef("dout", now.block, ch, dioStd[dioValKey(now, ch)] ?? "", true);
    await dioRetick("out");
  }
  renderRight();
}

function DioDoOut({ lv }) {
  const max = dioDropMax(), modes = dioModes();
  const mine = rdDoBlock === "out" && lv;
  const blocks = mine ? (lv.blocks || {}) : {};
  const heads = ["", T("lib.live.col.ch"), T("dio.col.mode"), T("dio.col.board_out"), T("dio.col.std_out"),
    max === undefined ? T("dio.col.result") : T("dio.col.result_max", { max })];
  const row = ch => {
    const m = dioModeOf(ch), key = dioValKey(m, ch), drop = m.block === "drop";
    const pick = e => { const s = e.currentTarget; s.blur(); dioSetMode(ch, s.value); };
    const typing = drop ? { type: "text", inputMode: "decimal" } : { type: "number", step: "1" };
    return html`<tr data-ch=${String(ch)}>
      <td><${RdTick} table="out" ch=${ch}/></td>
      <td class="mono">${"DO" + ch}</td>
      <td><select data-diomode=${String(ch)} value=${m.block} onChange=${pick}>${
        modes.map(x => html`<option value=${x.block}>${T(x.name)}</option>`)}</select></td>
      <td class="mono">${dioDoState(lv, "out", ch)}</td>
      <td><${MemoInput} key=${m.block} mkey=${(drop ? "drop|" : "blk|") + ch} get=${() => dioStd[key]} set=${x => { dioStd[key] = x; }}
        onGood=${x => { if (rdDoBlock === "out") { rdRef("dout", m.block, ch, x); } }}
        ...${typing} cls="pt" data-diostd=${key} title=${T(drop ? "dio.col.std_drop" : "dio.col.std_count")}/></td>
      ${dioCmp(blocks[m.block], ch, DIO_JUDGE)}
    </tr>`;
  };
  return html`<${DioBlk} n="1" name=${T("dio.blk.out")} blk="out" out="out">
    ${T("dio.out_hint_live").split(String.fromCharCode(10)).map(l => html`<div class="hint">${l}</div>`)}
    ${dioItem("dout.load") ? html`<${LibParams} it=${dioItem("dout.load")} keys=${["drop_max"]} onSet=${() => dioSendDropMax(false)}/>` : null}
    ${dioItem("dout.blink") ? html`<${LibParams} it=${dioItem("dout.blink")} keys=${["period"]}/>` : null}
    ${mine && lv.blink_of ? html`<div class="hint" data-blinknow=${String(lv.blink || 0)}>${
      T("dio.blink_now", { n: lv.blink || 0, of: lv.blink_of || 0 })}</div>` : null}
    ${dioTable(heads, DIO_CHS.map(row))}
    ${modes.map(x => html`<${DioResult} id=${x.id}/>`)}
  </${DioBlk}>`;
}

/* ---------------- DO PWM 方波 ---------------- */

function dioPwmRow(ch) { return dioPwm.rows[ch] = dioPwm.rows[ch] || { on: ch === 1, freq: "1000", duty: "128" }; }

// Checked on the page before anything is sent: duty fits the resolution and
// the frequency fits the timer (porttool_dout.c: up to 256000 >> res Hz).
function dioPwmProblem() {
  const res = Number(dioPwm.res), maxDuty = Math.pow(2, res) - 1, maxF = Math.floor(256000 / Math.pow(2, res));
  const on = Object.keys(dioPwm.rows).map(Number).filter(ch => dioPwm.rows[ch].on).sort();
  if (!on.length) { return T("dio.pwm_none"); }
  for (const ch of on) {
    const r = dioPwm.rows[ch], d = Number(r.duty), f = Number(r.freq);
    if (!Number.isInteger(d) || d < 0 || d > maxDuty) { return T("dio.pwm_duty_bad", { ch: "DO" + ch, max: maxDuty, res }); }
    if (!Number.isInteger(f) || f < 1 || f > maxF) { return T("dio.pwm_freq_bad", { ch: "DO" + ch, max: maxF, res }); }
  }
  return "";
}

function DioDoPwm({ lv, info }) {
  for (const ch of DIO_CHS) { dioPwmRow(ch); }
  const rows = rdDoBlock === "pwm" && lv ? (lv.blocks || {}).pwm : null;
  const full = Math.pow(2, Number(dioPwm.res)) - 1;
  const why = dioPwmProblem();
  const scope = [["1", "dio.scope.ok"], ["0", "dio.scope.bad"]];
  const row = ch => {
    const r = dioPwmRow(ch), d = Number(r.duty);
    const cell = k => html`<td><${MemoInput} mkey=${"pwm|" + ch + "|" + k} get=${() => r[k]} set=${x => { r[k] = x; }}
      onGood=${() => renderRight()} type="number" step="1" cls="pt" ...${{ ["data-diopwm" + k]: String(ch) }}/></td>`;
    return html`<tr data-ch=${String(ch)}>
      <td><${RdTick} table="pwm" ch=${ch} extra=${{ "data-diopwm": String(ch) }}/></td>
      <td class="mono">${"DO" + ch}</td>
      ${cell("freq")}${cell("duty")}
      <td class="mono">${isFinite(d) && full > 0 ? (d / full * 100).toFixed(1) + " %" : "-"}</td>
      <td><${DioPick} k=${"pwmok|" + ch} opts=${scope} onPick=${x => { if (rdDoBlock === "pwm") { rdRef("dout", "pwm", ch, x); } }}/></td>
      ${dioCmp(rows, ch, DIO_MATCH)}
    </tr>`;
  };
  return html`<${DioBlk} n="3" name=${T("dio.blk.pwm")} blk="pwm" out="pwm">
    <div class="hint">${T("dio.pwm_hint_live")}</div>
    <label class="row">${T("dio.pwm_res") + " "}<select data-diores="1" value=${dioPwm.res}
      onChange=${e => { dioPwm.res = e.currentTarget.value; renderRight(); }}>${
      ["8", "10", "12", "16"].map(r => html`<option value=${r}>${T("dio.bits", { n: r })}</option>`)}</select><span
      class=${explCls(info, "hint")}>${" " + T("dio.pwm_res_hint")}</span></label>
    ${dioTable(["", T("lib.live.col.ch"), T("dio.col.freq"), T("dio.col.duty", { max: full }), T("dio.col.pct"), T("dio.col.scope"), T("dio.col.result")],
      DIO_CHS.map(row))}
    ${why ? html`<div class="chk bad" data-diopwmbad="1">${why}</div>` : null}
    <${DioResult} id="dout.square"/>
  </${DioBlk}>`;
}
