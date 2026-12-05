// The bars plugin's player: the same chart, live. Hover a bar to see its
// value; click one to mark it (written on the block as highlight=, when
// you allowed the plugin attrs) and to copy "label value" (straight to
// the clipboard when you allowed it clipboard, else from a Copy button
// mdsh puts beside the chart). It runs in mdsh's sandboxed frame and
// talks to mdsh only by postMessage; see docs/plugins/writing.md.
"use strict";

const send = (msg) => parent.postMessage({ mdsh: 1, ...msg }, "*");
let state = null;

function bars(body) {
  const out = [];
  for (const line of body.split("\n")) {
    const m = line.trim().match(/^(.*\S)\s+(-?[0-9.]+)$/);
    if (m) out.push({ label: m[1], value: Number(m[2]) });
  }
  return out;
}

function draw() {
  // mdsh sets the window's look on the frame as --mdsh-* variables,
  // which player.css draws with, so nothing here needs it.
  const { init } = state;
  // The user's settings for bars, as render.wasm gets them.
  const list = bars(init.body);
  const sort = init.settings?.sort;
  if (sort === "largest first") list.sort((a, b) => b.value - a.value);
  if (sort === "smallest first") list.sort((a, b) => a.value - b.value);
  const top = init.settings?.top ?? 0;
  if (top > 0) list.splice(top);
  const max = Math.max(1, ...list.map((b) => Math.abs(b.value)));
  const chart = document.createElement("div");
  chart.className = "chart";
  chart.setAttribute("role", "list");
  list.forEach((b) => {
    const row = document.createElement("button");
    row.className = "bar" + (init.attrs.highlight === b.label ? " on" : "");
    row.setAttribute("role", "listitem");
    row.title = `${b.label}: ${b.value}`;
    row.style.setProperty("--w", (Math.abs(b.value) / max) * 100 + "%");
    const label = document.createElement("span");
    label.className = "label";
    label.textContent = b.label;
    const fill = document.createElement("span");
    fill.className = "fill";
    const value = document.createElement("span");
    value.className = "value";
    value.textContent = String(b.value);
    row.append(label, fill, value);
    row.onclick = () => {
      const on = init.attrs.highlight !== b.label;
      init.attrs.highlight = on ? b.label : "";
      send({ type: "set-attrs", attrs: { highlight: init.attrs.highlight } });
      send({ type: "copy", text: `${b.label} ${b.value}` });
      send({ type: "announce", text: on ? `${b.label} marked, ${b.value}` : `${b.label} unmarked` });
      send({ type: "event", name: "mark", fields: { label: b.label, on } });
      draw();
    };
    chart.append(row);
  });
  document.body.replaceChildren(chart);
  send({ type: "height", px: Math.ceil(chart.getBoundingClientRect().height) + 2 });
}

addEventListener("message", (e) => {
  const m = e.data;
  if (e.source !== parent || !m || m.mdsh !== 1) return;
  if (m.type === "init") state = { init: m.init };
  // A new look changes the variables under the chart, and a new font
  // its height, so draw again to measure it.
  else if (m.type !== "look" || !state) return;
  draw();
});

send({ type: "ready" });
