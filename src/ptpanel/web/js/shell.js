"use strict";

// The shell (decisions 97, 125, 128; PORTTOOL-FLOW.md C.3.6). The port list
// only chooses what is shown; R&D's group Starts start tests. The test type is
// the top bar's chip (gear.js); the fixture test is the big screen.

// The template window's five steps (PORTTOOL-FLOW.md C.3.10 「模板」); ③ has no configuration yet.
const TPL_SUBS = [
  { k: "func", step: 2, name: "line.step.1" }, { k: "aging", name: "line.step.2" }, { k: "check", name: "line.step.3" },
  { k: "safety", step: 5, name: "line.step.4" }, { k: "user", step: 6, name: "line.step.5" },
];
const PEER_NAME = { none: "lib.peer.none", pc: "lib.peer.pc", ref: "lib.peer.ref", human: "lib.peer.human", ext: "lib.peer.ext", self: "wire.self" };

// R&D's wiring (decision 191, PORTTOOL-FLOW.md C.3.8): DI / DO / relays share
// one, AI / AO another; it is the peer of every item on those pages.
const WIRE_PAIR = { din: "dio", dout: "dio", relay: "dio", ain: "aio", aout: "aio" };
const WIRES = ["self", "ref", "ext", "human"];
const WIRE_NAME = { self: "wire.self", ref: "wire.ref", ext: "wire.ext", human: "wire.human" };
const WIRE_SHARED = { dio: "wire.shared.dio", aio: "wire.shared.aio" };
const WIRE_HOW = {
  dio: { self: "wire.how.dio.self", ref: "wire.how.dio.ref", ext: "wire.how.dio.ext", human: "wire.how.dio.human" },
  aio: { self: "wire.how.aio.self", ref: "wire.how.aio.ref", ext: "wire.how.aio.ext", human: "wire.how.aio.human" },
};
let rdWire = { dio: "human", aio: "human" };
try { Object.assign(rdWire, JSON.parse(localStorage.getItem("pt.rdwire") || "{}")); } catch (e) { /* defaults */ }
function setWire(pair, w) {
  rdWire[pair] = w;
  try { localStorage.setItem("pt.rdwire", JSON.stringify(rdWire)); } catch (e) { /* kept for this page only */ }
}
const wireOf = port => WIRE_PAIR[port] ? rdWire[WIRE_PAIR[port]] : "";
function WirePicker({ port }) {
  const pair = WIRE_PAIR[port];
  return html`<span class="wirebox"><span class="hint">${T("wire.label")}</span>
    <select data-wire=${pair} title=${T(WIRE_SHARED[pair])} value=${rdWire[pair]} disabled=${libRunning()}
      onChange=${e => { setWire(pair, e.currentTarget.value); renderRight(); }}>${
      WIRES.map(w => html`<option value=${w}>${T(WIRE_NAME[w])}</option>`)}</select><span data-wirehow=${pair}>${
      Help(T(WIRE_HOW[pair][rdWire[pair]]) + T("wire.shared_note", { who: T(WIRE_SHARED[pair]) }))}</span></span>`;
}
const DURATIONS = ["once", "1", "2", "3", "4", "forever"];   // R&D's repeatable group

// view is "rd" or one of the full test's sub-tests: the sub-test on screen is
// the configuration its cards edit.
let view = EMBED ? "func" : "rd";
let lport = null;         // the port picked in the middle
let catalog = { ports: [], items: [] };
let catalogKey = "";      // what the catalogue was fetched for
let itemOff = {};         // `${view}|${item}` -> true unticked, false ticked
let itemPeer = {};        // `${view}|${item}` -> chosen peer

// R&D's wired ports take the page's wiring, other R&D items their R&D peers
// (decision 191, ptitems.RDPeers); a configuration offers every peer of the item.
const peersIn = (v, it) => isCfgView(v) ? it.peers
  : WIRE_PAIR[it.port] ? [wireOf(it.port)] : (it.rd_peers || it.peers);
// An R&D item's default peer: its first R&D peer (Engine.withDefaultPeers).
function defaultPeer(it) { return peersIn("rd", it)[0]; }
let duration = { rd: "once", func: "once", aging: "4", user: "once" };

// Same rule as ptitems.Excludes: one exclusive group and both once-only or both
// repeatable (decision 128); in R&D by card group, which runs on its own Start.
function excludes(v, a, b) {
  return a.id !== b.id && !!a.exclusive && a.exclusive === b.exclusive
    && (v === "rd" ? itemKind(a, v) === itemKind(b, v) : !!a.once === !!b.once);
}

// Ticked unless changed; of items excluding each other only the first starts ticked.
function itemOnIn(v, it) {
  if (isCfgView(v)) { return cfgPortOn(v, it.port) && cfgOn(v, it); } // remembered: stagecfg.js
  const k = v + "|" + it.id;
  if (k in itemOff) { return !itemOff[k]; }
  if (groupDefaultOff(v, it)) { return false; } // group.js
  // In R&D the 「只测一次」 cards carry no tick (decision 116), so only the
  // repeatable ones compete for the first place.
  return !it.exclusive || itemsOf(v, it.port).find(o => o === it || excludes(v, o, it)) === it;
}

// A step of the template window (embed=template).
const isFullSub = v => EMBED && TPL_SUBS.some(s => s.k === v);
const hasPorts = v => v === "rd" || (isCfgView(v) && !(EMBED && v === "aging"));
// R&D's wired ports list only the items the page's wiring can run (decision 191).
const itemsOf = (v, port) => catalog.items.filter(it => it.port === port && it.stages.includes(v)
  && (v !== "rd" || !WIRE_PAIR[port] || (it.rd_peers || []).includes(wireOf(port)))
  && (!isCfgView(v) || cfgInMethod(v, it)));   // the chosen test method only (stagecfg.js, decision 196)

// Called from applyState: the catalogue depends on the board's caps and on
// which plan supplies the criteria.
function shellOnState(st) {
  // The template window configures every port, board or not (?all=1).
  const key = EMBED ? "embed" : st.connected ? [st.port, st.firmware, st.criteriaPlan].join("|") : "";
  if (key !== catalogKey) {
    catalogKey = key;
    if (!key) { catalog = { ports: [], items: [] }; renderShell(); return; }
    api(EMBED ? "/api/items?all=1" : "/api/items").then(j => {
      catalog = { ports: j.ports || [], items: j.items || [] };
      if (!catalog.ports.some(p => p.port === lport)) { lport = catalog.ports.length ? catalog.ports[0].port : null; }
      renderShell();
      libRefresh(); // results and parameter defaults (library.js)
    });
    return;
  }
  renderShell();
}

function renderShell() {
  if (!stageCfgs) { loadStageCfgs(); }
  renderLports();
  renderRight();
}

// Leaving an R&D port page ends what runs on it and keeps the round
// (decision 137, rdvisit.js): nobody is looking at that page any more.
function outputsOff() { rdLeave(); }

window.addEventListener("beforeunload", rdUnload);

// Menus only: picking one sends nothing to the board (decision 97), apart
// from turning off what a card left on.
function pickView(v) {
  if (v !== view) { outputsOff(); }
  view = v;
  if (hasPorts(v) && lport && !itemsOf(v, lport).length) {
    const first = catalog.ports.find(p => itemsOf(v, p.port).length);
    lport = first ? first.port : lport;
  }
  renderShell();
}

// The middle column: its title, 全部停止 (R&D only) and the port list.
function renderLports() { pvRender(html`<${MidColumn}/>`, $("#mid")); }

function MidColumn() {
  const sub = isFullSub(view) ? TPL_SUBS.find(s => s.k === view) : null;
  const n = rdRunPorts().length;
  return [
    html`<div class="step" id="midtitle">${sub ? T("full.ports_of", { sub: T(sub.name) }) : T("shell.ports")}</div>`,
    // 全部停止 ends every open card session and every run (rdvisit.js).
    html`<button class="stop" id="stopall" hidden=${view !== "rd"} title=${T("shell.stop_all_tip")} disabled=${!n || rdBusy}
      onClick=${rdStopAll}>${n ? T("shell.stop_all_n", { n }) : T("shell.stop_all")}</button>`,
    html`<div id="lports"><${PortList} sub=${sub}/></div>`,
  ];
}

function PortList({ sub }) {
  if (view === "safety" || (EMBED && !hasPorts(view))) {
    return EMBED ? null : html`<div class="hint">${T("shell.safety.noports")}</div>`;
  }
  const order = ["bridge", "upper", "lower", "junction", "whole"];
  const boards = [...new Set(catalog.ports.map(p => p.board || "other"))]
    .sort((a, b) => (order.indexOf(a) + 1 || 99) - (order.indexOf(b) + 1 || 99));
  return boards.map(b => [html`<div class="boardhd" key=${"b:" + b}>${BOARD_LABEL[b] || b}</div>`,
    catalog.ports.filter(x => (x.board || "other") === b).map(p => html`<${PortRow} key=${p.port} p=${p} sub=${sub}/>`)]);
}

function PortRow({ p, sub }) {
  const n = cardsOf(view, p.port).length;
  let cells;
  if (sub && n) {
    // Ticked of all this sub-test's items on the port (decision 128).
    const all = itemsOf(view, p.port);
    const on = cfgPortOn(view, p.port) ? all.filter(it => cfgOn(view, it)).length : 0;
    cells = html`<span class="cnt" data-ticked=${p.port}>${T("full.port_ticked", { n: on, of: all.length })}</span>`;
  } else if (view === "rd") {
    // One cell: the card session held open, else this round's verdict (decision 204).
    cells = html`<${RdPortStatus} port=${p.port}/>`;
  } else {
    cells = [html`<span class="cnt">${n ? T("shell.port.count", { n }) : "—"}</span>`, html`<${LibPortBadge} port=${p.port}/>`];
  }
  const title = !n ? T("shell.port.none") : [T("shell.port.term", { term: p.term }), T("shell.port.count", { n })]
    .concat(view === "rd" && rdRunPorts().includes(p.port) ? [T("shell.port.keep")] : []).join(T("shell.list_sep"));
  const pick = () => {
    if (p.port !== lport) { rdSwitch(); }
    lport = p.port;
    renderShell();
  };
  return html`<div class=${"lport" + (n ? "" : " dim") + (p.port === lport ? " cur" : "")} data-lport=${p.port} title=${title}
    onClick=${n ? pick : undefined}>
    ${n && isCfgView(view) ? html`<input type="checkbox" data-cfgport=${p.port} checked=${cfgPortOn(view, p.port)}
      disabled=${view === "user"} onClick=${e => e.stopPropagation()}
      onChange=${e => cfgSetPort(view, p.port, e.currentTarget.checked)}/>` : null}
    <span class="nm">${p.label}</span>
    ${cells}
  </div>`;
}

// The right pane: header, the template window's step blocks and the cards.
function renderRight() {
  const port = EMBED ? null : catalog.ports.find(p => p.port === lport);
  if (port) { rdEnter(port.port); }
  pvRender(html`<${RightTop} port=${port}/>`, $("#rtop"));
  pvRender(EMBED ? html`<${TplTiles}/>` : null, $("#subtiles"));
  pvRender(EMBED ? html`<${TplCards}/>` : port ? html`<${PortPage} port=${port}/>` : null, $("#itemcards"));
}

// One header block (decision 139 item 1): name and terminals on the left,
// stats, last test and its log on the right (PORTTOOL-FLOW.md C.3.6 「页头和日志」).
function RightTop({ port }) {
  if (EMBED) { return null; }
  if (!port) { return [html`<h2>${T("shell.pick_port")}</h2>`, html`<span class="sp"></span>`, html`<${LibRunNote}/>`]; }
  return [html`<div class="phl"><${PortHead} port=${port}/></div>`, html`<div class="phr"><${RdLastBox} port=${port.port}/></div>`];
}

// An R&D or configuration port page: the shared wiring note, then the cards.
function PortPage({ port }) {
  return [
    html`<${PortCardsOf} port=${port}/>`,
  ];
}

// The header's left block: name, terminals and, on wired ports, the wiring.
const PortHead = ({ port }) => [html`<h2>${port.label}</h2>`,
  html`<span class="sub">${T("shell.port.term", { term: port.term })}</span>`,
  WIRE_PAIR[port.port] ? html`<${WirePicker} port=${port.port}/>` : null];

// One port's cards, in R&D or in a sub-test's configuration. Keyed per port, so a
// card's own state starts afresh on another port.
function PortCardsOf({ port }) {
  const p = port.port;
  // Always there in R&D, whatever runs: tests release their ports when they
  // end, this is for when one did not (decision 168).
  const bar = view === "rd" ? html`<${ReleaseBar} key="release"/>` : null;
  // A configuration's AI / AO / DI / DO card: the same shape, settings only (decision 121, cfgcard.js).
  if (isCfgView(view) && ["ain", "aout", "din", "dout"].includes(p)) { return [bar, html`<${CfgPortCard} key=${"cfg:" + p} port=${port}/>`]; }
  // R&D's AI / AO is one card of its own (decision 117, anacard.js).
  const byHand = wireOf(p) === "human"; // other wirings run as plain item cards (decision 191)
  if (view === "rd" && byHand && (p === "ain" || p === "aout")) { return [bar, html`<${AnaCard} key=${"ana:" + p} port=${port}/>`]; }
  // DI / DO the same way (decision 119, dio.js).
  if (view === "rd" && byHand && (p === "din" || p === "dout")) { return [bar, html`<${DioCard} key=${"dio:" + p} port=${port}/>`]; }
  // Relays: one card in every test type, per-relay rows (decision 123, relay.js).
  if (p === "relay") { return [bar, html`<${RelayCard} key="relay"/>`]; }
  return [bar, html`<${PortCards} key=${"cards:" + p} port=${port}/>`];
}

// A port's item cards in two groups (decision 115): checked once on top, repeatable
// for a duration below. In R&D each has its own Start (library.js); in a sub-test they are
// headings only, its time sits on layer 2 (decision 125). A Preact window (decision 207).
function PortCards({ port }) {
  const v = view, all = cardsOf(v, port.port);
  return ["once", "repeat"].map(kind => {
    const cs = all.filter(c => cardKind(c, v) === kind);
    const runs = itemsOf(v, port.port).filter(it => itemKind(it, v) === kind && itemOnIn(v, it));
    // R&D's SD file transfer is a one-off, so it heads the 「只测一次」 group (decision 120, sdfile.js).
    const sdf = kind === "once" && v === "rd" && port.port === "sd";
    if (!cs.length && !runs.length && !sdf) { return null; }
    // R&D runs a 「只测一次」 card from its own Start, no ticks (decision 116);
    // in a configuration the ticks choose what the full test runs.
    const solo = kind === "once" && v === "rd";
    const ticked = kind === "once" ? cs.filter(c => cardOn(v, c)).length : runs.length;
    // The top group has no heading: nothing on the panel says 「只测一次」 (decision 151).
    return html`<div class="kgroup" data-kind=${kind} key=${kind}>
      ${kind !== "once" ? html`<div class="khead">
        <b>${T(isCfgView(v) ? "cfg.kind.repeat" : "shell.kind.repeat")}</b>${Help(T(isCfgView(v) ? "cfg.kind.repeat_help" : "shell.kind.repeat_help"))}<span class="sp"></span>
        ${kind === "repeat" && v === "rd" ? html`<${DurationPicker}/>` : null}
        ${v === "rd" && !solo ? html`<${LibGroupStart} kind=${kind} ticked=${ticked}/>` : null}
      </div>` : null}
      ${sdf ? html`<${SdfPanel}/>` : null}
      ${cs.map(c => c.group ? html`<${GroupCard} key=${"g:" + c.group} c=${c} solo=${solo}/>`
        : html`<${ItemCard} key=${c.items[0].id} it=${c.items[0]} solo=${solo}/>`)}
    </div>`;
  });
}

// R&D's repeatable group: how long it runs.
function DurationPicker() {
  return html`<label>${T("shell.duration") + " "}<select data-shell="duration" value=${duration[view]}
    onChange=${e => { duration[view] = e.currentTarget.value; }}>${DURATIONS.map(d => html`<option value=${d}>${durLabel(d)}</option>`)}</select></label>`;
}

// The peer an item runs with: a choice when it has several.
function PeerPick({ it, locked, redraw }) {
  const v = view, key = v + "|" + it.id, peers = peersIn(v, it);
  if (peers.length < 2) { return html`<div>${T(PEER_NAME[peers[0]])}</div>`; }
  const cur = isCfgView(v) ? cfgPeer(v, it) : (itemPeer[key] || defaultPeer(it));
  const pick = e => {
    const p = e.currentTarget.value;
    if (isCfgView(v)) { cfgSetPeer(v, it, p); return; }
    itemPeer[key] = p;
    if (redraw) { renderRight(); }
  };
  return html`<select data-peer=${it.id} disabled=${locked} value=${cur} onChange=${pick}>${
    peers.map(p => html`<option value=${p}>${T(PEER_NAME[p])}</option>`)}</select>`;
}

// An item's own tick: R&D keeps it on the page, a configuration saves it.
function ItemTick({ it, on, locked, attr }) {
  const v = view;
  const tick = e => {
    const c = e.currentTarget.checked;
    if (isCfgView(v)) { cfgTick(v, it, c); return; }
    itemOff[v + "|" + it.id] = !c;
    // One session cannot run in two modes at once (decision 102).
    if (c && it.exclusive && attr === "pick") {
      for (const o of itemsOf(v, it.port)) { if (excludes(v, o, it)) { itemOff[v + "|" + o.id] = true; } }
    }
    renderRight();
  };
  return html`<input type="checkbox" checked=${on} data-pick=${it.id} disabled=${locked} onChange=${tick}/>`;
}

// What a configuration's settings are locked by; R&D's by a run of this page.
const cardLocked = v => isCfgView(v) ? cfgLocked(v) : libRunning();

// Cards that are only a name and a button in R&D (decision 222): the KNX
// analyser does everything in its window.
const BARE_CARDS = { "knx.live": props => KnxWinOpen(props) };

function ItemCard({ it, solo }) {
  const v = view, cfg = isCfgView(v), on = solo || itemOnIn(v, it), ib = ITEM_BODIES[it.id];
  const locked = cardLocked(v);
  const Bare = cfg ? null : BARE_CARDS[it.id];
  if (Bare) {
    return html`<div class=${"item bare" + (on ? "" : " off")} data-item=${it.id}>
      <div class="ih">
        <b>${it.name}</b><${Bare} it=${it}/>
      </div>
    </div>`;
  }
  const peers = peersIn(v, it);
  const others = it.exclusive && !solo ? itemsOf(v, it.port).filter(o => excludes(v, o, it)) : [];
  const params = (it.params || []).length || ib;
  const left = html`<div>
    <div class=${explCls(it.id, "")}><${GoalHow} goal=${it.goal} how=${it.how} headings=${true}/></div>
    <h3>${T("shell.item.peer")}${peers.includes("ref") ? Help(T("shell.item.ref_note")) : null}${
      it.human && !cfg ? Help(T(it.human === "number" ? "shell.item.human_number" : "shell.item.human_yesno")) : null}</h3>
    <${PeerPick} it=${it} locked=${cfg && locked} redraw=${true}/>
    ${cfg ? html`<${CfgSubstNote} v=${v} it=${it}/>` : null}
    ${params ? [html`<h3>${T("shell.item.params")}</h3>`,
      (it.params || []).length ? (cfg ? html`<${CfgParams} v=${v} it=${it} locked=${locked}/>` : html`<${LibParams} it=${it}/>`) : null,
      ib ? html`<${AnaParams} it=${it} v=${v} locked=${cfg && locked}/>` : null] : null}
    ${others.length ? html`<div class="hint">${T("shell.item.excl", { list: others.map(o => o.name).join(T("shell.list_sep")) })}</div>` : null}
    ${cfg ? html`<${CfgItemNotes} v=${v} it=${it} xid=${it.id}/>` : null}
  </div>`;
  // Criteria and the board's readings sit in the result table (decisions 113, 116);
  // a sub-test's card shows criteria only, of the picked peer (decision 125).
  const right = cfg
    ? html`<div class=${explCls(it.id, "")}><h3>${T("full.crit")}</h3>${ib ? html`<div class="hint">${ib.crit(it, v)}</div>`
        : html`<${LibCritTable} it=${it} plain=${true} peer=${cfgEffPeer(v, it)}/>`}</div>`
    : html`<div><h3>${T("shell.item.result")}</h3>
        ${ib ? html`<div class=${explCls(it.id, "hint")}>${ib.crit(it, v)}</div>` : null}
        ${ib ? html`<${ib.result} it=${it} v=${v}/>` : html`<${LibResult} it=${it}/>`}</div>`;
  return html`<div class=${"item" + (on ? "" : " off")} data-item=${it.id}>
    <div class="ih">
      ${solo ? null : html`<${ItemTick} it=${it} on=${on} locked=${locked} attr="pick"/>`}
      <b>${it.name}</b>
      ${solo && !INLINE_START[it.id] && it.id !== "can.bus" ? html`<${LibItemStart} ids=${[it.id]}/>` : null}
      ${it.pending ? html`<span class="todo">${it.pending}</span>` : null}
      <span class="sp"></span>
      ${cfg ? null : html`<${LibPill} it=${it}/>`}
      <${InfoBtn} id=${it.id} redraw=${renderRight}/>
    </div>
    <div class="ib">${left}${right}</div>
  </div>`;
}

// 「强制释放端口」: stop every test and close every far end the panel holds.
function ReleaseBar() {
  const [busy, setBusy] = useState(false);
  const release = async () => {
    setBusy(true);
    const j = await api("/api/release", {});
    setBusy(false);
    if (j && j.error) { showMessage(j.error, true); }
    refreshConnRows(true);
  };
  return html`<div class="khead"><span class="sp"></span>
    <button title=${T("lib.release_d")} data-release="1" disabled=${busy} onClick=${release}>${T("lib.release")}</button></div>`;
}

// A duration key in words: once, 10m / 30m, forever, else hours.
function durLabel(d) {
  if (d === "once") { return T("shell.dur.once"); }
  if (d === "forever") { return T("shell.dur.forever"); }
  if (/^[0-9]+m$/.test(d)) { return T("shell.dur.min", { n: d.slice(0, -1) }); }
  return T("shell.dur.hours", { n: d });
}

// An item's 目标 and 测试方法 (decision 174): how is one step per line; a
// line starting with "• " is a note under the steps. Headings only when asked.
function GoalHow({ goal, how, headings }) {
  const lines = String(how || "").split(String.fromCharCode(10)).filter(l => l.trim());
  const steps = lines.filter(l => !l.startsWith("• ")), notes = lines.filter(l => l.startsWith("• "));
  return [
    headings ? html`<h3>${T("shell.item.goal")}</h3>` : null,
    html`<div>${goal}</div>`,
    headings ? html`<h3>${T("shell.item.how")}</h3>` : null,
    steps.length > 1 ? html`<ol class="steps">${steps.map(s => html`<li>${s}</li>`)}</ol>` : steps.length ? html`<div>${steps[0]}</div>` : null,
    notes.map(n => html`<div class="hint">${n.slice(2)}</div>`),
  ];
}

// A card's explanations (what it tests, what is expected) stay closed until its
// 「说明」 is opened (decision 195); the state outlives renderRight's redraws.
let infoOpen = {};       // `${view}|${card}` -> true when open

