"use strict";

// The R&D DI / DO card: DI reads in one din.quad session, DO outputs one table at a
// time via dout.manual (decisions 119, 133, 137, 138; PORTTOOL-FLOW.md C.3.6 「DI / DO 卡片」).
// Sessions are rdvisit.js's; the server judges (live.go). A Preact window (decision 207).

let dioStd = {};      // "<table>|<ch>" -> standard value chosen / typed (level, load, blink, pwmok)
let dioPwm = { res: "8", rows: {} };   // ch -> {on, freq, duty}

const dioItem = id => itemsOf("rd", id.split(".")[0]).find(it => it.id === id);

// The one DO 输出 table's modes (decisions 206, 212): the block a row's value
// is judged in, and the word the firmware takes; only those whose item is on
// the page. PWM is mode=hold with the row's own duty and frequency.
const DIO_MODES = [{ block: "drop", id: "dout.load", word: "hold", name: "dio.mode.load" },
  // 输出低 (decision 239): the output held off, its terminal measured.
  { block: "low", id: "dout.load", word: "hold", name: "dio.mode.low" },
  { block: "blink", id: "dout.blink", word: "blink", name: "dio.mode.blink" },
  { block: "pwm", id: "dout.square", word: "hold", name: "dio.mode.pwm" }];
const dioModes = () => DIO_MODES.filter(m => dioItem(m.id));
function dioModeOf(ch) {
  const ms = dioModes(), m = ms.find(x => x.block === dioStd["mode|" + ch]);
  return m || ms[0];
}
// Where a row's typed value is kept, per mode (memo drop|ch, blk|ch, pwmok|ch).
const dioValKey = (m, ch) => ({ drop: "load|", low: "low|", blink: "blink|", pwm: "pwmok|" }[m.block] || "load|") + ch;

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
      dioModes().length ? html`<${DioDoOut} lv=${lv} info=${id}/>` : null,
    ]}
  </div>`;
}

/* ---------------- shared pieces ---------------- */

// A table's block: number and name, on DO its 输出 / 停止输出, then the block's own parts.
function DioBlk({ n, name, blk, out, help, children }) {
  return html`<div class="anablk" data-dioblk=${blk}>
    <div class="khead"><b>${n + "  " + name}</b>${Help(help)}${out ? html`<${DioOutBtn} block=${out}/>` : null}<span class="sp"></span></div>
    ${children}
  </div>`;
}

const dioTable = (heads, rows) => html`<table class="gtab diotab"><tbody>
  <tr>${heads.map(h => html`<th>${h}</th>`)}</tr>${rows}</tbody></table>`;

// A table's typed row as the server judged it: matched or not.
function dioCmp(rows, ch, words) {
  const r = (rows || []).find(x => x.ch === ch);
  const ok = r && (r.pass === true || r.pass === false) ? r.pass : null;
  // 是否符合: a green tick or a red cross, the words on hover (decision 237).
  return html`<td class=${ok === null ? "" : ok ? "ok" : "bad"} data-cmp=${String(ch)} data-pass=${ok === null ? "" : ok ? "1" : "0"}
    title=${ok === null ? undefined : T(ok ? words[0] : words[1])}>${ok === null ? "-" : ok ? "✅" : "❌"}</td>`;
}
const DIO_MATCH = ["lib.live.match", "lib.live.mismatch"];
const DIO_JUDGE = ["lib.live.pass", "lib.live.fail"];

const dioParamOf = (id, k) => (libEdits[id] || {})[k] ?? ((libData.defaults || {})[id] || {})[k];

// The table's results once its session ended (live.go liveTicked).
function DioResult({ id }) {
  const it = dioItem(id), st = libState(id);
  // Only judged rows: a row left at "—" is no result, not 停下了 (decision 237).
  if (!it || !st || st.running || !(st.chans || []).some(c => c.outcome === "PASS" || c.outcome === "FAIL")) { return null; }
  return html`<div class="anares" data-item=${id}><${LibPill} it=${it}/></div>`;
}

// A standard picked from a list; sent to the running session at once.
function DioPick({ k, opts, onPick }) {
  const pick = e => { const s = e.currentTarget; dioStd[k] = s.value; s.blur(); onPick(s.value); renderRight(); };
  // The choices are the expectation only (高 / 低 ...); "—" is nothing chosen: that row is not judged.
  return html`<select data-diostd=${k} data-liveref=${k} value=${dioStd[k] ?? ""} onChange=${pick}>
    <option value="">—</option>${opts.map(([v, t]) => html`<option value=${v}>${T(t)}</option>`)}</select>`;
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
  // One table (decision 212): each channel's typed value under its mode's block.
  for (let ch = 1; ch <= 8; ch++) { const m = dioModeOf(ch); put(m.block, ch, dioStd[dioValKey(m, ch)]); }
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
  return html`<${DioBlk} n="1" name=${T("dio.blk.level")} blk="level" help=${T("dio.level_hint_live")}>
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
  return html`<${DioBlk} n="2" name=${T("dio.blk.quad")} blk="quad" help=${T("dio.quad_what") + "\n\n" + T("dio.quad_hint_live")}>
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

function DioOutBtn() {
  const on = !!rdLive("dout");
  // One DO session drives every mode at once (decision 212).
  return html`<button class=${on ? "stop" : "primary"} data-rdout="dout:out"
    disabled=${rdBusy || libPageBusy || ((libRunning() || !!rdLive("dout")) && !on)}
    onClick=${() => rdOnce("dout", dioOut)}>${T(on ? "rd.out_stop" : "rd.out")}</button>`;
}

// The pt.set arguments of the one 输出 table (decision 212): per-channel mode,
// duty and frequency; only the ticked channels output (decision 151 item 9).
// 带负载 / 翻转 are full duty (2^res-1), PWM its own duty and frequency; res
// and the blink period are shared. Returns {args} or {why}.
function dioOutArgs(chs) {
  const res = Number(dioPwm.res), full = Math.pow(2, res) - 1;
  const why = dioPwmProblem(chs);
  if (why) { return { why }; }
  const mode = [], duty = [], freq = [];
  let anyBlink = false;
  for (let ch = 1; ch <= 8; ch++) {
    const on = chs.includes(ch), m = dioModeOf(ch);
    mode.push(ch + ":" + (on ? m.word : "hold"));
    if (!on) { duty.push(ch + ":0"); continue; }
    if (m.block === "pwm") { const r = dioPwmRow(ch); duty.push(ch + ":" + r.duty); freq.push(ch + ":" + r.freq); }
    else if (m.block === "low") { duty.push(ch + ":0"); }
    else { duty.push(ch + ":" + full); if (m.block === "blink") { anyBlink = true; } }
  }
  const args = { mode: mode.join(","), res: String(dioPwm.res), duty: duty.join(",") };
  if (freq.length) { args.freq = freq.join(","); }
  const per = anyBlink ? dioParamOf("dout.blink", "period") : null;
  if (per) { args.period = String(per); }
  return { args };
}

// A tick, mode, duty, frequency or the resolution changed while the table
// outputs: the board follows at once (decisions 210, 212).
async function dioRetick(table) {
  if (table !== "out" || !rdLive("dout") || rdDoBlock !== "out") { return; }
  const o = dioOutArgs(rdTickList("out", 8));
  if (o.why) { showMessage(o.why, true); return; }
  await rdSet("dout", o.args);
}

async function dioOut() {
  if (rdLive("dout")) { await rdEnd("dout"); renderRight(); return; }
  if (memoBlocked()) { return; }
  const chs = rdTickList("out", 8);
  if (!chs.length) { showMessage(T("rd.tick_first"), true); return; }
  const o = dioOutArgs(chs);
  if (o.why) { showMessage(o.why, true); return; }
  rdBusy = true; renderRight();
  try {
    rdDoBlock = "out";
    const why = await rdStart("dout", [...new Set(dioModes().map(m => m.id))]);
    if (why) { rdDoBlock = ""; showMessage(why, true); return; }
    await dioSendDropMax(true);
    // Refused by the board: nothing was output, so no row is judged.
    if (!await rdSet("dout", o.args)) { rdDoBlock = ""; await rdEnd("dout"); }
  } finally {
    rdBusy = false;
    libRefresh();
  }
}

// The board's side of a DO row: the duty it reports and whether it is on.
function dioDoState(lv, ch) {
  if (!lv || rdDoBlock !== "out" || !lv.duty) { return "-"; }
  const d = lv.duty[ch - 1];
  return T(d > 0 ? "lib.live.on" : "lib.live.off");
}

/* ---------------- DO 带负载输出 ---------------- */

// A changed limit goes to the running output at once, so typed rows are judged again.
async function dioSendDropMax(quiet) {
  if (!rdLive("dout") || rdDoBlock !== "out") { renderRight(); return; }
  const j = await api("/api/lib/live", { id: RD_SESSION.dout.id, op: "limit", block: "drop",
    value: String(dioParamOf("dout.load", "drop_max") ?? "") });
  if (j.error && !quiet) { showMessage(j.error, true); }
  // The supply a measured 输出高 voltage is taken from (decision 239).
  const k = await api("/api/lib/live", { id: RD_SESSION.dout.id, op: "limit", block: "supply", value: dioSupply() });
  if (k.error && !quiet) { showMessage(k.error, true); }
  libRefresh();
}
const dioSupply = () => String(dioStd.supply ?? "24");

// One row's mode changed: a running output follows at once, and the row's
// typed value moves to the new mode's block (decisions 206, 212).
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

function dioPwmRow(ch) { return dioPwm.rows[ch] = dioPwm.rows[ch] || { on: ch === 1, freq: "1000", duty: "128" }; }

// Checked on the page before anything is sent (decision 212): every ticked PWM
// row's duty fits the resolution and its frequency fits the timer
// (porttool_dout.c: up to 256000 >> res Hz). Only PWM rows are checked.
function dioPwmProblem(chs) {
  const res = Number(dioPwm.res), maxDuty = Math.pow(2, res) - 1, maxF = Math.floor(256000 / Math.pow(2, res));
  for (const ch of chs) {
    if (dioModeOf(ch).block !== "pwm") { continue; }
    const r = dioPwmRow(ch), d = Number(r.duty), f = Number(r.freq);
    if (!Number.isInteger(d) || d < 0 || d > maxDuty) { return T("dio.pwm_duty_bad", { ch: "DO" + ch, max: maxDuty, res }); }
    if (!Number.isInteger(f) || f < 1 || f > maxF) { return T("dio.pwm_freq_bad", { ch: "DO" + ch, max: maxF, res }); }
  }
  return "";
}

// Changing the shared resolution re-sends the running output (decisions 210, 212).
function dioResChange(v) { dioPwm.res = v; renderRight(); dioRetick("out"); }

// The one 输出 table (decision 212): every channel picks 带负载 / 翻转 / PWM;
// PWM rows carry their own frequency and duty; one 输出 drives them all.
function DioDoOut({ lv, info }) {
  const modes = dioModes(), hasPwm = modes.some(m => m.block === "pwm");
  const mine = rdDoBlock === "out" && lv;
  const blocks = mine ? (lv.blocks || {}) : {};
  const full = Math.pow(2, Number(dioPwm.res)) - 1;
  const scope = [["1", "dio.scope.ok"], ["0", "dio.scope.bad"]];
  const heads = ["", T("lib.live.col.ch"), T("dio.col.mode"), T("dio.col.freq"), T("dio.col.duty_short"),
    T("dio.col.board_out"), T("dio.col.std_judge"), T("dio.col.result")];
  const row = ch => {
    const m = dioModeOf(ch), key = dioValKey(m, ch), pwm = m.block === "pwm", drop = m.block === "drop" || m.block === "low";
    const pick = e => { const s = e.currentTarget; s.blur(); dioSetMode(ch, s.value); };
    const r = dioPwmRow(ch), d = Number(r.duty);
    // The duty and frequency cells (decision 210): a good value re-sends at once.
    const pcell = k => html`<${MemoInput} mkey=${"pwm|" + ch + "|" + k} get=${() => r[k]} set=${x => { r[k] = x; }}
      onGood=${() => dioRetick("out")} type="number" step="1" cls="pt" ...${{ ["data-diopwm" + k]: String(ch) }}/>`;
    // The 标准值 / 判据 cell follows the mode: 带负载 a drop, 翻转 a count, PWM the scope.
    let judgeCell;
    if (pwm) { judgeCell = html`<${DioPick} k=${"pwmok|" + ch} opts=${scope} onPick=${x => { if (rdDoBlock === "out") { rdRef("dout", "pwm", ch, x); } }}/>`; }
    else {
      const typing = drop ? { type: "text", inputMode: "decimal" } : { type: "number", step: "1" };
      judgeCell = html`<${MemoInput} key=${m.block} mkey=${(m.block === "low" ? "low|" : drop ? "drop|" : "blk|") + ch} get=${() => dioStd[key]} set=${x => { dioStd[key] = x; }}
        onGood=${x => { if (rdDoBlock === "out") { rdRef("dout", m.block, ch, x); } }}
        ...${typing} cls="pt" data-diostd=${key} title=${T(drop ? "dio.col.std_drop" : "dio.col.std_count")}/>${drop ? html`<span class="hint"> V</span>` : null}`;
    }
    return html`<tr data-ch=${String(ch)}>
      <td><${RdTick} table="out" ch=${ch}/></td>
      <td class="mono">${"DO" + ch}</td>
      <td><select data-diomode=${String(ch)} value=${m.block} onChange=${pick}>${
        modes.map(x => html`<option value=${x.block}>${T(x.name)}</option>`)}</select></td>
      <td>${pwm ? pcell("freq") : html`<span class="mono">—</span>`}</td>
      <td>${pwm ? html`${pcell("duty")}<span class="hint" data-diopct=${String(ch)}>${
        isFinite(d) && full > 0 ? " " + (d / full * 100).toFixed(1) + " %" : ""}</span>` : html`<span class="mono">—</span>`}</td>
      <td class="mono">${dioDoState(lv, ch)}</td>
      <td>${judgeCell}</td>
      ${dioCmp(blocks[m.block], ch, pwm ? DIO_MATCH : DIO_JUDGE)}
    </tr>`;
  };
  return html`<${DioBlk} n="1" name=${T("dio.blk.out")} blk="out" out="out" help=${T("dio.out_hint_live")}>
    ${/* One label column, one control column for all four (decision 242): they did not line up. */ ""}
    <div class="dioparams">
    ${hasPwm ? [html`<span class="pl">${T("dio.pwm_res")}</span>`, html`<span><select data-diores="1" value=${dioPwm.res}
      onChange=${e => dioResChange(e.currentTarget.value)}>${
      ["8", "10", "12", "16"].map(r => html`<option value=${r}>${T("dio.bits", { n: r })}</option>`)}</select>${Help(T("dio.pwm_res_hint"))}</span>`] : null}
    ${dioItem("dout.load") ? html`<${LibParams} it=${dioItem("dout.load")} keys=${["drop_max"]} onSet=${() => dioSendDropMax(false)}/>` : null}
    ${dioItem("dout.load") ? [html`<span class="pl">${T("dio.supply")}</span>`, html`<span data-dosupply="1"><${MemoInput} mkey="do|supply" get=${dioSupply}
      set=${x => { dioStd.supply = x; }} onGood=${() => dioSendDropMax(false)} type="text" inputMode="decimal" cls="pt"/>${Help(T("dio.supply_hint"))}</span>`] : null}
    ${dioItem("dout.blink") ? html`<${LibParams} it=${dioItem("dout.blink")} keys=${["period"]}/>` : null}
    </div>
    ${mine && lv.blink_of ? html`<div class="hint" data-blinknow=${String(lv.blink || 0)}>${
      T("dio.blink_now", { n: lv.blink || 0, of: lv.blink_of || 0 })}</div>` : null}
    ${dioTable(heads, DIO_CHS.map(row))}
    ${modes.map(x => html`<${DioResult} id=${x.id}/>`)}
  </${DioBlk}>`;
}
