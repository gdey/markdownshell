// The slider plugin's player: a slider fence as a range and a number
// box, and a chips fence as a row of toggles. mdsh keeps the value and
// binds var= to it; this hands back what the user sets with set-value,
// once they let go or stop typing, and draws again when mdsh says the
// value changed (a copy, Undo, the source pane). While a block runs it
// is read only. It runs in mdsh's sandboxed frame and talks to mdsh
// only by postMessage; see docs/plugins/controls.md.
"use strict";

const send = (msg) => parent.postMessage({ mdsh: 1, ...msg }, "*");
let init = null;
let control = null;

// Shortcuts the frame doesn't use, such as saving, go to the window.
addEventListener("keydown", (e) => {
  if (e.metaKey || e.ctrlKey || e.altKey || e.key === "Escape") {
    const mods = [e.metaKey && "meta", e.ctrlKey && "ctrl", e.altKey && "alt", e.shiftKey && "shift"].filter(Boolean);
    if ((e.metaKey || e.ctrlKey) && ["a", "c", "v", "x", "z"].includes(e.key.toLowerCase()) && e.target.tagName === "INPUT") return;
    send({ type: "key", key: e.key, code: e.code, mods });
  }
});

function num(v, d) {
  const n = Number(v);
  return v !== undefined && v !== "" && Number.isFinite(n) ? n : d;
}

function drawSlider() {
  const a = init.attrs;
  const min = num(a.min, 0);
  const max = num(a.max, 100);
  const step = num(a.step, 1);
  const root = document.createElement("div");
  root.className = "slider";
  const range = document.createElement("input");
  range.type = "range";
  range.min = String(min);
  range.max = String(max);
  range.step = String(step);
  range.value = String(num(control.value.trim(), min));
  range.setAttribute("aria-label", init.id || "slider");
  const box = document.createElement("input");
  box.type = "number";
  box.min = range.min;
  box.max = range.max;
  box.step = range.step;
  box.value = range.value;
  box.setAttribute("aria-label", (init.id || "slider") + ", value");
  for (const e of [range, box]) e.disabled = control.readonly || !control.edit;
  let timer = 0;
  const set = (v, now) => {
    clearTimeout(timer);
    const go = () => {
      if (v !== control.value) {
        control.value = v;
        send({ type: "set-value", value: v });
      }
    };
    if (now) go();
    else timer = setTimeout(go, 400);
  };
  range.oninput = () => {
    box.value = range.value;
    set(range.value, false);
  };
  range.onchange = () => set(range.value, true);
  box.oninput = () => {
    if (box.value !== "" && Number.isFinite(Number(box.value))) {
      range.value = box.value;
      set(box.value, false);
    }
  };
  box.onchange = () => set(box.value, true);
  root.append(range, box);
  return root;
}

function drawChips() {
  const root = document.createElement("div");
  root.className = "chips";
  root.setAttribute("role", "group");
  root.setAttribute("aria-label", init.id || "chips");
  for (const o of control.options ?? []) {
    const b = document.createElement("button");
    b.className = "chip" + (o.checked ? " on" : "");
    b.textContent = o.label;
    b.setAttribute("aria-pressed", String(o.checked));
    b.disabled = control.readonly || !control.edit;
    b.onclick = () => {
      o.checked = !o.checked;
      const value = (control.options ?? []).filter((x) => x.checked).map((x) => x.label).join("\n");
      control.value = value;
      send({ type: "set-value", value });
      draw();
      document.querySelectorAll(".chip")[[...(control.options ?? [])].indexOf(o)]?.focus();
    };
    root.append(b);
  }
  return root;
}

function draw() {
  const el = control.lang === "chips" ? drawChips() : drawSlider();
  document.body.replaceChildren(el);
  if (control.problem) {
    const p = document.createElement("p");
    p.className = "problem";
    p.textContent = control.problem;
    document.body.append(p);
  }
  // A chips fence with lines=fit is as tall as its chips; with lines=N
  // the window sizes it, and the chips scroll inside.
  fit();
}

// fit asks, for lines=fit, to be as tall as what is drawn: the body's
// own height, not the frame's, which the grip may have made taller.
function fit() {
  if (control?.lines === "fit") send({ type: "height", px: Math.ceil(document.body.getBoundingClientRect().height) });
}

addEventListener("message", (e) => {
  if (e.source !== parent || e.data?.mdsh !== 1) return;
  const m = e.data;
  switch (m.type) {
    case "init":
      init = m.init;
      control = init.control;
      draw();
      break;
    case "value":
      control.value = m.value;
      control.options = m.options;
      draw();
      break;
    case "readonly":
      control.readonly = m.on;
      draw();
      break;
    case "size":
      // The grip moved: the chips wrap to the width, and scroll past it.
      break;
  }
});

new ResizeObserver(fit).observe(document.body);

send({ type: "ready" });
