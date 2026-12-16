"use strict";

/* ---------------- api ---------------- */
async function api(path, body) {
  const opt = body ? {method:"POST", headers:{"Content-Type":"application/json"},
                      body:JSON.stringify(body)} : {};
  // A request cut off (the page reloading, the panel gone) is an error reply, not a throw.
  let r;
  try { r = await fetch(apiURL(path), opt); } catch (e) { return {error:T("ui.api.unreachable")}; }
  const j = await r.json().catch(() => ({error:T("ui.api.1")}));
  return localize(j);
}

// Go's sentences arrive as {"$t": key, "args": {...}} and are worded here, in
// the page's language (decision 82).
function localize(v) {
  if (Array.isArray(v)) { return v.map(localize); }
  if (v && typeof v === "object") {
    if ("$t" in v) { return T(v.$t, localize(v.args || {})); }
    const o = {};
    for (const k of Object.keys(v)) { o[k] = localize(v[k]); }
    return o;
  }
  return v;
}

let allPorts = [];

// The serial ports this PC has, for the connection rows (connzone.js). The
// control port itself comes from station 1's wiring registration (C.3.6).
async function loadPorts() {
  const j = await api("/api/ports");
  allPorts = j.ports || [];
}

// Closed when the page is left: a browser keeps six connections per host,
// and log streams of pages already left would stall every request (C.3.6 「连接区」).
window.addEventListener("pagehide", () => { if (evtSource) { evtSource.close(); evtSource = null; } });

function startEvents() {
  if (evtSource) evtSource.close();
  evtSource = new EventSource(apiURL("/api/events"));
  evtSource.onmessage = e => {
    const d = JSON.parse(e.data);
    addLog(d.kind, d.msg ? () => localize(d.msg) : d.line, d.at);
    // Faults, resets and disconnects go on top, not only into the log, and refresh the state (decision 77).
    if (d.kind === "panel" && d.alert) {
      refreshState().then(() => showMessage(localize(d.msg), true));
      return;
    }
    if (d.kind === "frame" && d.port) {
      reads[d.port] = d;
      if (d.port === "ain" && typeof anaNoiseFrame === "function") { anaNoiseFrame(d); }
    }
  };
  evtSource.onerror = () => { /* EventSource retries by itself */ };
}

/* ---------------- state ---------------- */
function applyState(j) {
  const st = j.state || j;
  if (!st.connected && typeof rdForgetUid === "function") { rdForgetUid(); }
  const was = state && state.connected;
  state = st;
  // Station 1 connects by itself (line.go rdAttach): the log stream follows it.
  // The template window shows no log (embed=template).
  if (st.connected && !was && !EMBED) { startEvents(); }
  if (!st.connected && evtSource) { evtSource.close(); evtSource = null; }

  // Readings belong to one board: a switch straight to another control port
  // must not leave the last board's frames on screen (C.3.6 「网口」).
  if (st.port !== readsPort) { reads = {}; readsPort = st.port; }
  // One gate for the rest of the page: all of it comes over the control port.
  $("#afterconn").classList.toggle("live", !!st.connected);

  renderHeader();

  showMessage(st.linkError || st.capsError || (st.echoNote ? T("ui.applyState.7", {echo_note: st.echoNote}) : ""), true);
  shellOnState(st);
  refreshConnRows(false);   // the wiring column shows the same state at once (connzone.js)
}

// Above the right-hand area, so a fault is seen whatever the menus show.
let readsPort = "";  // the control port the frames in reads came from

function showMessage(text, bad) {
  pvRender(text ? html`<div class=${"msg" + (bad ? " bad" : "")}>${text}</div>` : null, $("#msgbox"));
}

async function refreshState() { applyState(await api("/api/state")); }

/* ---------------- the top bar ---------------- */
// The plan list is fetched once and cached; it only changes when somebody adds
// a file next to the exe.
let critPlans = null;

function renderHeader() {
  if (state.connected && critPlans === null) {
    critPlans = [];
    api("/api/plans").then(r => { critPlans = (r.plans || []).map(p => p.name || p); renderHeader(); }).catch(() => {});
  }
  pvRender(html`<${Header}/>`, $("header"));
}

async function critPick(e) {
  const j = await api("/api/criteria", {plan: e.currentTarget.value});
  if (j.error) { showMessage(j.error, true); refreshState(); return; }
  // The server has cleared every result judged by the old limits (decision 30).
  addLog("panel", () => T("ui.top.crit_changed", {plan: j.plan, limits: j.limitVersion || "?"}));
  applyState(await api("/api/state"));
  libRefresh();
}

// Changing language reloads the page, so first say what a reload would lose:
// parameters typed on the R&D cards live only in this page.
async function langPick(e) {
  const sel = e.currentTarget;
  if (Object.keys(libEdits).length && !confirm(T("html.lang_confirm"))) { sel.value = LANG; return; }
  await api("/api/settings", {lang: sel.value});
  location.reload();
}

// An older PortTool left a port-specs.json beside the exe; this build judges by
// it until someone puts the initial values back (decision 258). Never replaced
// on its own (decision 255).
async function specReset() {
  applyState(await api("/api/specs/reset", {}));
}

// Test type, versions, status, guide, the criteria plan and the language (decision 82).
function Header() {
  const st = state;
  // The first two numbers name one set of panel and firmware (decision 120).
  const mm = v => String(v || "").split(".").slice(0, 2).join(".");
  // The fixture this package ships (line.go fixtureImage); the simulated board has none.
  const pkgFw = st.port === "sim" || typeof rdTile === "undefined" ? "" : (rdTile || {}).want || "";
  const status = !st.connected ? html`<span id="status" class="bad">${T("ui.applyState.6")}</span>`
    : st.linkError ? html`<span id="status" class="bad">${T("ui.applyState.3")}</span>`
    : html`<span id="status"><span dangerouslySetInnerHTML=${{ __html: T("ui.applyState.connected", {port: st.port, firmware: st.firmware || "?"}) }}></span><${KnxTxTag} v=${st.knxTx}/>${
      pkgFw && st.firmware && st.firmware !== pkgFw ? html`<span class="bad">${T(verCmp(st.firmware, pkgFw) > 0 ? "html.bd_newer" : "html.bd_older", {want: pkgFw})}</span>` : null}${
      st.tool && st.firmware && mm(st.tool) !== mm(st.firmware) ? html`<b class="verbad">${" " + T("html.ver_mismatch", {tool: st.tool, firmware: st.firmware})}</b>` : null}</span>`;
  // The plan in use stays selectable even when the list came back empty.
  const want = st.criteriaPlan || "", names = (critPlans || []).slice();
  if (want && names.indexOf(want) < 0) { names.unshift(want); }
  // A limit set that is not the default is worth noticing, since a board can
  // pass under it and fail under the strict one.
  const ver = st.criteriaProblem ? T("ui.renderCriteria.1", {criteria_problem: st.criteriaProblem})
    : st.criteriaLimits ? T("ui.renderCriteria.2", {criteria_limits: st.criteriaLimits}) : "";
  const verColor = st.criteriaProblem ? "var(--err)" : /relax|宽/i.test(st.criteriaPlan || "") ? "var(--warn)" : "";
  return [
    // R&D or the fixture test; the fixture test is the big screen (C.3.6 「顶栏」, gear.js).
    html`<span class="tchip" id="typechip" onClick=${e => !EMBED && typeMenu(e.currentTarget, "rd")}>${EMBED ? null : html`<${TypeChip} cur="rd"/>`}</span>`,
    // This panel's own version, beside the firmware's in #status (decision 112).
    html`<span id="toolver" class="sub">${st.tool ? T("html.toolver", {version: st.tool}) : ""}</span>`,
    status,
    // The user guide in this page's language; German reads the English one (decision 175).
    html`<a id="guidelink" target="_blank" href=${"guide/" + (LANG === "zh" ? "zh" : "en") + ".html"}>${T("html.guide")}</a>`,
    // R&D: a firmware that is not this package's is handled here (decision 225).
    typeof FwHeadAction === "function" && !EMBED ? html`<${FwHeadAction}/>` : null,
    // The pass limits beside the exe are older than this build's (decision 258):
    // judged by the old file, which can fail a new fixture, until put back.
    st.specStale ? html`<span id="specstale" class="verbad" style="display:inline-flex;gap:6px;align-items:center">${
      T("html.spec_stale", { file_version: st.specStale.fileVersion, initial_version: st.specStale.initialVersion })
      }<button id="specstalereset" onClick=${specReset}>${T("html.spec_stale_reset")}</button></span>` : null,
    html`<span class="sp"></span>`,
    // Which limits produced the verdicts on screen; in the header because it qualifies every one.
    // The plan is chosen in the test template (decision 241); here only which one judges, in a "?".
    html`<span id="critbox" hidden=${!st.connected} class=${"critq" + (st.criteriaProblem ? " bad" : verColor ? " warn" : "")}
      data-critplan=${want}>${Help(T("html.crit_tip", { plan: want || "-", ver: ver || "-" }))}</span>`,
    // Language of this page only; logs and files stay English (decision 82).
    // German is offered before review, marked as such (decision 82, 2026-10-13).
    html`<select id="lang" title=${T("html.lang")} value=${LANG} onChange=${langPick}>${LANG_NAMES.map(([code, name]) =>
      html`<option value=${code}>${code === "de" && !DE_REVIEWED ? name + T("html.lang_de_draft") : name}</option>`)}</select>`,
  ];
}
