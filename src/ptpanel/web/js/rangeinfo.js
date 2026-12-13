"use strict";

// The range block: one channel's range, jumpers, formula, full scale and k, b, used on the
// R&D card, the reference board page and configuration cards (decision 136, PORTTOOL-FLOW.md C.3.2 「档位与换算」).
// Formulas come from the server (calstore.SpecsFor); none is restated here.

// The spec of channel info c on range r (default: the registered one).
function rngSpec(c, r) { return ((c && c.specs) || []).find(s => s.id === (r || c.range)) || null; }

// The range's linear formula: AI nominal = raw × gain + offset; AO DAC mV = nominal × gain + offset.
const rngAINominal = (raw, s) => raw * s.gain + s.offset;
const rngAODAC = (v, s) => Math.max(0, Math.round(v * s.gain + s.offset));
const rngAONominal = (mv, s) => (mv - s.offset) / s.gain;

const rngNum = (v, d) => Number(v).toFixed(d);

// Which blocks are expanded, this page session only (decision 137): key is
// "rd|AO1" for the R&D card, "ref|AO1" for the reference-board page.
const rngOpen = {};

// opts: {range: the range to show (default registered), select: true when the
// caller places a range picker (RngBlock), else read-only, toggle: false to always show the details
// (the configuration summary opens to it), kb: {k, b} on the board or null, calRange:
// the range the local archive was calibrated on, why: why there is no k, b,
// cannot: why the reference board cannot test this channel, the gate's words}.
// The block; select is the caller's range picker (a vnode) in its header, else the range name.
function RngBlock({ ch, c, opts, select }) {
  const [, bump] = useState(0);
  const s = rngSpec(c, opts.range), p = rngParts(ch, c, Object.assign({}, opts, { select: !!select }), () => bump(n => n + 1));
  return html`<div class="rngblk" data-rng=${ch}>
    <div class="row">${p.head}${select || html`<b>${s ? anaRangeName(s.id) : "-"}</b>`}${p.tail}</div>
    ${p.body}
  </div>`;
}

// The block's pieces: header before the range, header after it, and the body.
function rngParts(ch, c, opts, redraw) {
  const s = rngSpec(c, opts.range);
  const head = [html`<b class="mono">${ch}</b>`, html`<span class="sub">${T("rng.range")}</span>`], tail = [], body = [];
  const out = { head, tail, body };
  if (s && s.default) { tail.push(html`<span class="pill">${T("rng.default")}</span>`); }
  if (opts.cannot) { body.push(html`<div class="hint warn" data-rngcannot=${ch}>${opts.cannot}</div>`); }
  if (!s) { return out; }
  const kb = opts.kb, other = !!(kb && opts.calRange && opts.calRange !== s.id);
  const k = kb ? rngNum(kb.k, 5) : "1", b = kb ? rngNum(kb.b, 4) : "0", ao = ch.startsWith("AO");
  // Collapsed by default; the problem marks stay in the header so collapsing hides no problem.
  const key = (opts.select ? "rd|" : "ref|") + ch, open = opts.toggle === false || (opts.oneToggle ? !!opts.open : !!rngOpen[key]);
  const row = (k2, node) => html`<tr><th>${T(k2)}</th><td>${node}</td></tr>`;
  body.push(html`<table class="gtab rngtab" hidden=${!open}><tbody>
    ${row("rng.jumpers", html`<div>${s.jumpers.map(j => html`<span class=${"rngjp " + (j.closed ? "on" : "off")}>${j.name + " " + j.state}</span>`)}</div>`)}
    ${row("rng.formula", html`<div class="rngf">${s.formula.map(l => html`<div class="mono">${l}</div>`)}<div class="sub">${s.note}</div></div>`)}
    ${row("rng.fs", html`<span>${T("rng.fs_v", { fs: s.fs, unit: s.unit })}</span>`)}
    ${row("rng.cal", html`<div>
      <span class="mono">${T("ana.kb", { k, b, unit: s.unit }) + " "}</span>
      <span class=${"pill " + (kb ? "pass" : "fail")}>${T(kb ? "rng.kb_board" : "rng.kb_none")}</span>
      ${other ? html`<span class="pill fail">${T("rng.kb_other_range", { r: anaRangeName(opts.calRange) })}</span>` : null}
      ${!kb && opts.why ? html`<div class="hint">${opts.why}</div>` : null}</div>`)}
    ${row("rng.final", html`<div class="rngf">
      <div class="mono">${ao ? T("rng.final_ao", { k, b }) : T("rng.final_ai", { k, b, unit: s.unit })}</div>
      ${ao ? html`<div class="mono">${T("rng.final_ao_dac")}</div>` : null}
      ${!kb ? html`<div class="hint">${T(!ao ? "rng.uncal_ai" : s.id === "v" ? "rng.uncal_ao_v" : "rng.uncal_ao_i")}</div>` : null}</div>`)}
    ${s.warn ? row("rng.warn", html`<span class="pill rngwarn">${s.warn}</span>`) : null}
  </tbody></table>`);
  if (opts.toggle === false) { return out; }
  tail.push(opts.oneToggle ? null : html`<button class="rngtgl" type="button" data-rngtoggle=${ch} onClick=${() => { rngOpen[key] = !rngOpen[key]; redraw(); }}>${T(open ? "rng.less" : "rng.more")}</button>`,
    html`<span class="rngmarks" hidden=${open}>
      ${!kb ? html`<span class="pill fail">${T("rng.kb_none")}</span>` : null}
      ${other ? html`<span class="pill fail" title=${T("rng.kb_other_range", { r: anaRangeName(opts.calRange) })}>${T("rng.kb_other_short")}</span>` : null}
    </span>`);
  return out;
}

// A configuration's read-only line: range, k, b and where they come from,
// with the same flags as the block; opening it shows the whole block.
function RngSummary({ ch, c, opts }) {
  const s = rngSpec(c), kb = opts.kb;
  return html`<details class="rngsum" data-rngsum=${ch}>
    <summary>
      <span>${s ? anaRangeName(s.id) + " (" + s.unit + ")" : "-"}</span>
      ${kb ? [html`<span class="mono">${"  " + T("ana.kb", { k: rngNum(kb.k, 5), b: rngNum(kb.b, 4), unit: s ? s.unit : "" }) + " "}</span>`,
        html`<span class="pill pass">${T("rng.kb_board")}</span>`,
        // With a gate reason the mark is that reason, one sentence (Server.refCannot).
        s && opts.calRange && opts.calRange !== s.id && !opts.cannot ? html`<span class="pill fail">${T("rng.kb_other_range", { r: anaRangeName(opts.calRange) })}</span>` : null]
        : html`<span class="pill fail">${T("rng.kb_none")}</span>`}
      ${opts.cannot ? html`<span class="pill fail" data-rngcannot=${ch}>${opts.cannot}</span>` : null}
    </summary>
    <${RngBlock} ch=${ch} c=${c} opts=${Object.assign({}, opts, { toggle: false })}/>
  </details>`;
}
