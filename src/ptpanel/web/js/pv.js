"use strict";

// Every window of the panel and the big screen is drawn with Preact + htm (decision 207,
// PORTTOOL-FLOW.md C.3.6 「页面怎么更新」): a redraw renders into a fixed mount point and
// patches only what changed, so a field being typed in keeps its focus and text.

const { html, render: pvRender, useRef, useLayoutEffect, useState } = htmPreact;

// A card's explanations (what it tests, how, what is expected) are a "?" in
// its head (decision 237; once a 说明 button, decision 195). The .expl parts
// stay in the card, hidden; the "?" shows a copy of them when the pointer is on
// it or it is clicked, placed like every tip (qtipPlace).
function InfoBtn({ id }) {
  const ref = useRef(null);
  const fill = () => {
    const q = ref.current;
    if (!q) { return; }
    const tip = q.querySelector(".qtip");
    let box = q.parentElement;
    while (box && box !== document.body && !box.querySelector(".expl")) { box = box.parentElement; }
    tip.textContent = "";
    for (const e of (box && box !== document.body ? box.querySelectorAll(".expl") : [])) {
      const c = e.cloneNode(true);
      c.classList.remove("xhide", "expl");
      c.querySelectorAll("button, input, select").forEach(x => x.remove());
      if (c.textContent.trim()) { tip.appendChild(c); }
    }
    if (!tip.childNodes.length) { tip.textContent = T("shell.info_none"); }
    qtipPlace(tip);
  };
  const leave = () => { const q = ref.current; if (q && !q.classList.contains("open")) { q.querySelector(".qtip").style.display = ""; } };
  const toggle = e => {
    e.stopPropagation();
    const q = ref.current, on = q.classList.contains("open");
    closeAllQtips();
    if (!on) { q.classList.add("open"); fill(); }
  };
  return html`<span class="qmark infoq" ref=${ref} tabindex="0" role="button" data-info=${id} aria-label=${T("shell.info")}
    onMouseEnter=${fill} onMouseLeave=${leave} onFocus=${fill} onBlur=${leave} onClick=${toggle}>?<span class="qtip wide"></span></span>`;
}
const explCls = (id, cls) => cls + " expl xhide";
