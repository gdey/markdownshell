// A plugin's player: its script, run in a frame with an opaque origin
// that loads nothing (Go serves it with a policy that says so; see
// plugin.Player). The window hands it the rendering by postMessage and
// does what it asks, which is only this:
//
//   ready                 send me init
//   height {px}           size the frame, up to maxHeight
//   copy {text}           with clipboard allowed, copy it; otherwise
//                         offer a Copy button beside the frame
//   set-attrs {attrs}     with attrs allowed, write those the manifest
//                         declares on its own block, as one undoable
//                         edit; Go checks the names again
//   event {name, fields}  log one of its own events
//   announce {text}       say it to a screen reader
//
// The player starts with ready, and the window answers with init
// {init, look}; then look when the window's changes. A look is {dark,
// font, code, size, colors}; plugin.Player's own script sets it on the
// frame as --mdsh-* variables before the player hears it.
// Anything else is dropped. Each message carries mdsh: 1, so the frame's
// own postMessage traffic, if any, isn't read as a request.
// docs/plugins/design.md, "JavaScript", is the design.

import { Clipboard } from "/wails/runtime.js";
import { App } from "./api.js";
import { announce, el } from "./dom.js";

const maxHeight = 2000;

// editWith makes the window's edits, so a player's set-attrs is drawn,
// marked unsaved and undone as any other edit; the app sets it.
let editWith: (call: () => Promise<void>) => Promise<unknown> = (call) => call();
export function setPlayerEdit(f: typeof editWith) {
  editWith = f;
}
// A player may ask this many times a minute for each of copy,
// set-attrs, event and announce; past it, its asks are dropped.
const perMinute = 30;

interface Init {
  type: string;
  data: string;
  dark?: string;
  copies?: string[];
  id?: string;
  body: string;
  attrs: Record<string, string>;
}

interface Frame {
  frame: HTMLIFrameElement;
  init: Init;
  lang: string;
  plugin: string;
  counts: Map<string, number[]>;
  dropped: number;
}

// frames are the wired frames, by element; a frame's window is looked
// up when it first writes, since its script may run before its load
// event.
const frames = new WeakMap<HTMLIFrameElement, Frame>();

function frameOf(w: Window): Frame | undefined {
  for (const el of document.querySelectorAll<HTMLIFrameElement>("iframe.plugin-player")) {
    if (el.contentWindow === w) return frames.get(el);
  }
  return undefined;
}

// lookColors are the theme's colours a player gets, by the names of
// the window's own variables; the frame has them as --mdsh-NAME. They
// are the supported set: docs/plugins/writing.md lists them.
const lookColors = [
  "bg", "fg", "muted", "border", "code-bg", "hover", "accent", "accent-fg", "link",
  "ok", "bad", "bad-fg", "warn-bg", "warn-border", "selection",
  "syn-keyword", "syn-string", "syn-number", "syn-comment", "syn-variable", "syn-function",
  "syn-type", "syn-punct", "syn-heading", "syn-link", "syn-meta",
  ...Array.from({ length: 16 }, (_, i) => `ansi-${i}`),
];

// look is what the player draws with: the window's scheme, fonts and
// colours.
function look() {
  const root = getComputedStyle(document.documentElement);
  const cs = getComputedStyle(document.body);
  const colors: Record<string, string> = {};
  for (const c of lookColors) {
    const v = root.getPropertyValue("--" + c).trim();
    if (v) colors[c] = v;
  }
  return {
    dark: document.documentElement.dataset.scheme === "dark",
    font: cs.fontFamily,
    code: root.getPropertyValue("--font-code").trim(),
    size: parseFloat(cs.fontSize) || 14,
    colors,
  };
}

function post(f: Frame, msg: object) {
  // An opaque origin can only be posted to with "*"; the frame is ours
  // and its window is the one we made.
  f.frame.contentWindow?.postMessage({ mdsh: 1, ...msg }, "*");
}

// wirePlayers starts the player frames Go drew in e.
export function wirePlayers(e: HTMLElement) {
  for (const frame of e.querySelectorAll<HTMLIFrameElement>("iframe.plugin-player")) {
    if (frame.dataset.wired) continue;
    frame.dataset.wired = "1";
    let init: Init;
    try {
      init = JSON.parse(new TextDecoder().decode(Uint8Array.from(atob(frame.dataset.init ?? ""), (c) => c.charCodeAt(0))));
    } catch {
      continue;
    }
    const fig = frame.closest<HTMLElement>("figure.diagram");
    const f: Frame = { frame, init, lang: fig?.dataset.lang ?? "", plugin: frame.dataset.plugin ?? "", counts: new Map(), dropped: 0 };
    // The player says ready when its script has run, and gets init
    // then.
    frames.set(frame, f);
    const offer = offered.get(fenceKey(f));
    if (offer && Date.now() - offer.at < 30_000) offerCopy(f, offer.text);
  }
}

// The system's light or dark changes the window's when it follows it.
window.matchMedia("(prefers-color-scheme: dark)").addEventListener("change", () => setTimeout(lookChanged));

// lookChanged tells every player the window's look changed.
export function lookChanged() {
  const l = look();
  for (const el of document.querySelectorAll<HTMLIFrameElement>("iframe.plugin-player")) {
    const f = frames.get(el);
    if (f) post(f, { type: "look", ...l });
  }
}

function allowed(f: Frame, kind: string): boolean {
  const now = Date.now();
  const times = (f.counts.get(kind) ?? []).filter((t) => now - t < 60_000);
  if (times.length >= perMinute) {
    f.dropped++;
    return false;
  }
  times.push(now);
  f.counts.set(kind, times);
  return true;
}

// offerCopy puts a Copy button beside the frame for text the player
// asked to copy without the clipboard allowed: the user's press copies.
// offered holds each frame's last offer for a while, by its fence, so a
// frame drawn again (as after its own set-attrs) offers it still.
const offered = new Map<string, { text: string; at: number }>();
const fenceKey = (f: Frame) => f.plugin + "\n" + f.lang + "\n" + f.init.body;

function offerCopy(f: Frame, text: string) {
  offered.set(fenceKey(f), { text, at: Date.now() });
  const fig = f.frame.closest("figure.diagram");
  if (!fig) return;
  fig.querySelector(".player-copy")?.remove();
  const preview = text.length > 40 ? text.slice(0, 40) + "…" : text;
  const b = el("button", { className: "player-copy", title: `Copy what ${f.plugin} offers: ${preview}` }, "Copy");
  b.onclick = async () => {
    offered.delete(fenceKey(f));
    await Clipboard.SetText(text);
    b.textContent = "Copied";
    setTimeout(() => b.remove(), 1500);
  };
  f.frame.after(b);
}

window.addEventListener("message", (e: MessageEvent) => {
  const f = e.source ? frameOf(e.source as Window) : undefined;
  // Only our frames, which have an opaque origin, and only mdsh's
  // messages.
  if (!f || e.origin !== "null") return;
  const m = e.data as Record<string, unknown> | null;
  if (!m || typeof m !== "object" || m.mdsh !== 1 || typeof m.type !== "string") return;
  switch (m.type) {
    case "ready":
      post(f, { type: "init", init: f.init, look: look() });
      return;
    case "height":
      if (typeof m.px === "number" && m.px > 0) f.frame.style.height = Math.min(Math.ceil(m.px), maxHeight) + "px";
      return;
    case "copy":
      if (typeof m.text !== "string" || !allowed(f, "copy")) return;
      if (f.frame.dataset.clipboard === "1") void Clipboard.SetText(m.text);
      else offerCopy(f, m.text);
      return;
    case "set-attrs": {
      const may = (f.frame.dataset.attrs ?? "").split(",").filter(Boolean);
      const attrs = m.attrs as Record<string, unknown> | null;
      if (!attrs || typeof attrs !== "object" || !allowed(f, "set-attrs")) return;
      const out: Record<string, string> = {};
      for (const [k, v] of Object.entries(attrs)) {
        if (!may.includes(k) || (typeof v !== "string" && typeof v !== "number")) return;
        out[k] = String(v);
      }
      // Go checks again, logs a refusal, and keeps the edit undoable.
      void editWith(() => App.SetPluginAttrs(f.plugin, f.lang, f.init.body, out)).catch(() => {});
      return;
    }
    case "event":
      if (typeof m.name !== "string" || !allowed(f, "event")) return;
      void App.PluginEvent(f.plugin, f.init.id ?? "", m.name, (m.fields ?? {}) as Record<string, unknown>).catch(() => {});
      return;
    case "announce":
      if (typeof m.text === "string" && allowed(f, "announce")) announce(m.text.slice(0, 200));
      return;
  }
  f.dropped++;
});
