"use strict";

// AI / AO as two cards each, one row per channel (decision 114,
// PORTTOOL-FLOW.md C.3.2 / C.3.6 「AI / AO 卡片」). The members stay separate
// catalogue items - each runs and is judged on its own, configurations keep
// their ids - the card only draws them together.

// A port's cards: single items, and groups gathered under their first member.
function cardsOf(v, port) {
  const out = [], seen = {};
  for (const it of itemsOf(v, port)) {
    if (!it.group) { out.push({ items: [it] }); continue; }
    if (!seen[it.group]) { seen[it.group] = { group: it.group, items: [] }; out.push(seen[it.group]); }
    seen[it.group].items.push(it);
  }
  return out;
}

// What a group's tick switches: the channels, and in aging the load hold.
const groupRuns = (v, c) => c.items.filter(it => !it.live && (!it.load || v !== "rd"));
const cardOn = (v, c) => (c.group ? groupRuns(v, c) : c.items).some(it => itemOnIn(v, it));

// In R&D a group's live card and load row start unticked: they wait for a
// person and are started from their own row.
function groupDefaultOff(v, it) { return !!it.group && v === "rd" && (it.live || !!it.load); }

let anaPeek = null;      // /api/analog/peek: the AI channels before anything runs
let anaPeekTimer = null;

// solo: an R&D 「只测一次」 card, started from its own button (decision 116). A Preact window (decision 207).
function GroupCard({ c, solo }) {
  const v = view, first = c.items[0], on = solo || cardOn(v, c), locked = cardLocked(v);
  const id = "group:" + c.group;
  const tick = e => {
    const x = e.currentTarget.checked;
    for (const it of groupRuns(v, c)) {
      if (isCfgView(v)) { cfgTick(v, it, x); } else { itemOff[v + "|" + it.id] = !x; }
    }
    renderRight();
  };
  const chans = c.items.filter(it => it.channel > 0);
  if (c.group === "ain.read") { anaPeekStart(); }
  return html`<div class=${"item grp" + (on ? "" : " off")} data-group=${c.group}>
    <div class="ih">
      ${solo ? null : html`<input type="checkbox" checked=${on} data-pickgroup=${c.group} disabled=${locked} onChange=${tick}/>`}
      <b>${first.group_name}</b>
      ${solo ? html`<${LibItemStart} ids=${groupRuns(v, c).filter(it => itemOnIn(v, it)).map(it => it.id)}/>` : null}
      <span class="sp"></span>
      <${GroupPill} c=${c}/>
      <${InfoBtn} id=${id} redraw=${renderRight}/>
    </div>
    <div class="gb">
      <div class=${explCls(id, "")}><${GoalHow} goal=${first.group_goal} how=${first.group_how} headings=${true}/></div>
      ${chans.length && ITEM_BODIES[chans[0].id] ? html`<div class=${explCls(id, "hint")}>${ITEM_BODIES[chans[0].id].crit(chans[0], v)}</div>` : null}
      <table class="gtab"><tbody>
        <tr>${["ana.col.ch", "ana.col.setup", "ana.col.peer", "ana.col.want_got"].map(k => html`<th>${T(k)}</th>`)}</tr>
        ${chans.concat(c.items.filter(x => x.load)).map(it => html`<${GroupRow} key=${it.id} it=${it} c=${c} locked=${locked}/>`)}
      </tbody></table>
      ${c.items.filter(x => x.live).map(it => html`<div class="glive" data-item=${it.id} key=${it.id}>
        <div class="ih">
          ${solo ? null : html`<${ItemTick} it=${it} on=${itemOnIn(v, it)} locked=${locked}/>`}
          <b>${it.name}</b>
          ${solo ? html`<${LibItemStart} ids=${[it.id]}/>` : null}
          <span class="sp"></span>
          <${LibPill} it=${it}/>
        </div>
        ${libState(it.id) ? html`<${LibResult} it=${it}/>` : null}
      </div>`)}
    </div>
  </div>`;
}

function GroupRow({ it, c, locked }) {
  const v = view, ib = ITEM_BODIES[it.id];
  return html`<tr data-item=${it.id}>
    <td class="ih"><${ItemTick} it=${it} on=${itemOnIn(v, it)} locked=${locked}/><b>${it.channel ? anaChannel(it) : T("ana.load_row")}</b><${LibPill} it=${it}/></td>
    <td>
      ${(it.params || []).length ? (isCfgView(v) ? html`<${CfgParams} v=${v} it=${it} locked=${locked}/>` : html`<${LibParams} it=${it}/>`) : null}
      ${ib ? html`<${AnaParams} it=${it} v=${v} locked=${isCfgView(v) && locked}/>` : null}
    </td>
    <td><${PeerPick} it=${it} locked=${isCfgView(v) && locked}/></td>
    <td>
      ${c.group === "ain.read" && it.channel ? html`<div class="hint" data-peek=${it.channel}>${anaPeekText(it.channel)}</div>` : null}
      ${it.load && v !== "rd" ? html`<div class="hint">${T("ana.load_with_repeat")}</div>` : null}
      ${ib ? html`<${ib.result} it=${it} v=${v}/>` : html`<${LibResult} it=${it}/>`}
    </td>
  </tr>`;
}

// The worst of the members' states, so the header says whether the card passed.
function GroupPill({ c }) {
  const ms = c.items.filter(it => !it.live);
  const rank = { FAIL: 6, ERROR: 5, TIMEOUT: 5, STOPPED: 3, PASS: 2, RECORDED: 1, SKIPPED: 0 };
  let pick = null, best = -1;
  for (const it of ms) {
    const st = libState(it.id);
    if (st && st.running) { return html`<${LibPill} it=${it}/>`; }
    const r = st && st.outcome in rank ? rank[st.outcome] : -1;
    if (r > best) { best = r; pick = it; }
  }
  return html`<${LibPill} it=${pick || ms[0] || c.items[0]}/>`;
}

/* ---------------- AI: the present reading before a run ---------------- */

function anaPeekText(ch) {
  const a = anaPeek && (anaPeek.analog || []).find(x => x.ch === ch);
  if (!a || a.value == null) { return T("ana.now_none"); }
  return T("ana.now", { value: anaFmt(a.value, a.unit) + " " + (a.unit || "") });
}

// Polled while the AI reading card is on screen and nothing runs.
function anaPeekStart() {
  if (anaPeekTimer) { return; }
  const tick = async () => {
    const card = document.querySelector('#itemcards [data-group="ain.read"]');
    if (!card || view !== "rd" || !state.connected) { clearInterval(anaPeekTimer); anaPeekTimer = null; anaPeek = null; return; }
    if (libRunning() || libPageBusy) { return; }
    const j = await api("/api/analog/peek");
    if (!j || j.busy || j.error) { return; }
    anaPeek = j;
    renderRight();
  };
  anaPeekTimer = setInterval(tick, 1500);
  tick();
}
