"use strict";

// Every window of the panel and the big screen is drawn with Preact + htm (decision 207,
// PORTTOOL-FLOW.md C.3.6 「页面怎么更新」): a redraw renders into a fixed mount point and
// patches only what changed, so a field being typed in keeps its focus and text.

const { html, render: pvRender, useRef, useLayoutEffect, useState } = htmPreact;

// The 说明 button of a card (decision 195): toggles its .expl parts.
function InfoBtn({ id, redraw }) {
  const k = view + "|" + id;
  return html`<button class=${"infobtn" + (infoOpen[k] ? " on" : "")} data-info=${id}
    onClick=${() => { infoOpen[k] = !infoOpen[k]; redraw(); }}>${T("shell.info")}</button>`;
}
const explCls = (id, cls) => cls + " expl" + (infoOpen[view + "|" + id] ? "" : " xhide");
