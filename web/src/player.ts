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
// and, from a player mdsh vouches for, bundled or signed by mdsh
// (data-trusted), two asks of a recording's player that no other player
// gets (docs/plugins/design.md, "cast as a plugin"), which init.actions
// offers it:
//
//   copy-gif              copy the recording, init.body, as a GIF
//   replace {as, frame}   on a tty block's output, swap the recording
//                         in the file for frame's text or a GIF
//
// and, from such a player the user allowed each (data-menu,
// data-focus; docs/plugins/design.md, "Menus and focus"):
//
//   menu {x, y, items}    open a right-click menu of items at x, y in
//                         the frame: the app's own where it has menus,
//                         else one the window draws; the item picked
//                         comes back as menu-pick {id}
//   focus                 take the focus back, only when this frame is
//                         the same fence drawn again in place of a frame
//                         that had it, and nothing else has it since
//
// and, from a control's frame (data-control; docs/plugins/controls.md):
//
//   set-value {value}     with control allowed (data-edit), set the
//                         control's value, as typing in a textbox does
//   set-checks {checked}  the same for a checked control, by position:
//                         one boolean for each of its options
//   key {key, code, mods} a shortcut the frame doesn't use: the window
//                         takes it as its own, if it has a modifier or
//                         is Escape
//
// and the window tells a control's frame value {value, options, body}
// when its value changed from outside, readonly {on} when a block
// starts or stops running, and, for a grow control, size {height,
// lines} when its grip moved or the line height changed.
//
// The player starts with ready, and the window answers with init
// {init, look}; then look when the window's changes. A look is {dark,
// font, code, size, colors}; plugin.Player's own script sets it on the
// frame as --mdsh-* variables before the player hears it.
// Anything else is dropped. Each message carries mdsh: 1, so the frame's
// own postMessage traffic, if any, isn't read as a request.
// docs/plugins/design.md, "JavaScript", is the design.

import { Clipboard, Events } from "/wails/runtime.js";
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
  // settings are the user's settings for the plugin.
  settings?: Record<string, unknown>;
  // actions are the asks beyond the bridge's that the window takes
  // from this frame: only a trusted player's.
  actions?: string[];
  // control is set for a control's frame: see ControlInit.
  control?: ControlInit;
}

// ControlInit is what a control's frame starts with
// (docs/plugins/controls.md, "The bridge" and "Size").
export interface ControlInit {
  // lang is the fence's language: a plugin may draw more than one.
  lang: string;
  value: string;
  options?: { label: string; checked: boolean }[] | null;
  nosave: boolean;
  readonly: boolean;
  // edit says set-value is taken: the user allowed the plugin control.
  edit: boolean;
  problem?: string;
  // lines, line and height are a grow control's: its lines= (a number,
  // or "fit"), a line's height in px, and the height its grip was
  // dragged to, in lines, or 0.
  lines?: number | "fit";
  line?: number;
  height?: number;
}

// FrameHooks take a frame's asks where the window, not a plugin's own
// fence, has what it plays: a tty block's recording, or a linked .cast
// file. setAttrs takes set-attrs; replace takes a trusted player's
// replace.
export type FrameHooks = {
  setAttrs?: (attrs: Record<string, string>) => void;
  replace?: (as: "text" | "gif", frame: number) => void;
  // A control's: setValue takes set-value; height takes height, and
  // says it did, as a grow control's frame is sized by the window.
  setValue?: (value: string) => void;
  setChecks?: (checked: boolean[]) => void;
  height?: (px: number) => boolean;
};
const hooksOf = new WeakMap<HTMLIFrameElement, FrameHooks>();

// PlayerInfo is a plugin's player, as App.CastPlayer gives it.
export type PlayerInfo = { plugin: string; path: string; clipboard: boolean; attrs: string[] | null; trusted: boolean; menu?: boolean; focus?: boolean; settings?: Record<string, unknown> | null };

// playerFrame is a frame for info's player, to play init.body, as Go
// draws one for a fence the plugin draws, with hooks for its asks.
// wirePlayers starts it once it is in the page.
export function playerFrame(info: PlayerInfo, lang: string, title: string, init: Omit<Init, "actions">, hooks: FrameHooks): HTMLIFrameElement {
  const f = document.createElement("iframe");
  f.className = "plugin-player";
  f.setAttribute("sandbox", "allow-scripts");
  f.src = info.path;
  f.title = title;
  f.dataset.plugin = info.plugin;
  f.dataset.lang = lang;
  if (info.clipboard) f.dataset.clipboard = "1";
  if (info.attrs?.length) f.dataset.attrs = info.attrs.join(",");
  if (info.trusted) f.dataset.trusted = "1";
  if (info.menu) f.dataset.menu = "1";
  if (info.focus) f.dataset.focus = "1";
  const bytes = new TextEncoder().encode(JSON.stringify(init));
  let bin = "";
  for (let i = 0; i < bytes.length; i += 0x8000) bin += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  f.dataset.init = btoa(bin);
  hooksOf.set(f, hooks);
  return f;
}

interface Frame {
  frame: HTMLIFrameElement;
  init: Init;
  lang: string;
  plugin: string;
  counts: Map<string, number[]>;
  dropped: number;
  hooks: FrameHooks;
  // token names the frame's menus, so a pick finds it.
  token: string;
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
  "ok", "bad", "bad-fg", "warn-bg", "warn-border", "selection", "term-bg", "term-fg",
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

// postFrame posts msg to frame, a wired player's.
export function postFrame(frame: HTMLIFrameElement, msg: object) {
  const f = frames.get(frame);
  if (f) post(f, msg);
}

// controlsReadonly tells every control's frame a block started or
// stopped running, when it may not, or may again, set its value.
export function controlsReadonly(on: boolean) {
  for (const el of document.querySelectorAll<HTMLIFrameElement>("iframe.plugin-player[data-control]")) {
    const f = frames.get(el);
    if (f) {
      if (f.init.control) f.init.control.readonly = on;
      post(f, { type: "readonly", on });
    }
  }
}

// onLook is told after the look changed, for controls sized in lines.
let onLook = () => {};
export function setOnLook(f: () => void) {
  onLook = f;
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
    const hooks = hooksOf.get(frame) ?? {};
    if (frame.dataset.trusted === "1") {
      init.actions = ["gif", ...(hooks.replace ? ["replace"] : [])];
      if (frame.dataset.menu === "1") init.actions.push("menu");
      if (frame.dataset.focus === "1") init.actions.push("focus");
    }
    const token = Array.from(crypto.getRandomValues(new Uint8Array(12)), (b) => b.toString(16).padStart(2, "0")).join("");
    const f: Frame = { frame, init, lang: frame.dataset.lang ?? fig?.dataset.lang ?? "", plugin: frame.dataset.plugin ?? "", counts: new Map(), dropped: 0, hooks, token };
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
  onLook();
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
  const holder = f.frame.parentElement;
  if (!holder) return;
  holder.querySelector(":scope > .player-copy")?.remove();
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

// The focus a frame had, kept so the same fence drawn again can take it
// back: set when the window's page loses the focus to a player's frame,
// cleared when anything else in the page takes it.
let hadFocus: { key: string; frame: HTMLIFrameElement } | null = null;
window.addEventListener("blur", () =>
  setTimeout(() => {
    const a = document.activeElement;
    const f = a instanceof HTMLIFrameElement ? frames.get(a) : undefined;
    if (f) hadFocus = { key: fenceKey(f), frame: f.frame };
  }),
);
document.addEventListener("focusin", (e) => {
  if (!(e.target instanceof HTMLIFrameElement && e.target.classList.contains("plugin-player"))) hadFocus = null;
});

// takeFocus gives f the focus, if it is the same fence drawn again in
// place of the frame that had it, and nothing has had it since.
function takeFocus(f: Frame) {
  const a = document.activeElement;
  if (!hadFocus || hadFocus.key !== fenceKey(f) || hadFocus.frame === f.frame || hadFocus.frame.isConnected || (a && a !== document.body)) return;
  hadFocus = null;
  f.frame.focus();
}

// A pick from the app's own menu: the frame its token names hears it.
Events.On("plugin-menu", (ev: { data: { token: string; id: string } }) => {
  for (const el of document.querySelectorAll<HTMLIFrameElement>("iframe.plugin-player")) {
    const f = frames.get(el);
    if (f && f.token === ev.data?.token) post(f, { type: "menu-pick", id: ev.data.id });
  }
});

type MenuItem = { id: string; label: string; disabled?: boolean; separator?: boolean };

// openMenu opens the player's right-click menu at x, y in its frame:
// the app's own, or, where there is none (the browser), one drawn here.
function openMenu(f: Frame, x: number, y: number, raw: unknown[]) {
  const items: MenuItem[] = [];
  for (const r of raw.slice(0, 40)) {
    if (!r || typeof r !== "object") continue;
    const it = r as Record<string, unknown>;
    if (it.separator === true) items.push({ id: "", label: "", separator: true });
    else if (typeof it.id === "string" && typeof it.label === "string") items.push({ id: it.id, label: it.label, disabled: it.disabled === true });
  }
  const box = f.frame.getBoundingClientRect();
  const at = { x: Math.round(box.left + Math.max(0, Math.min(x, box.width))), y: Math.round(box.top + Math.max(0, Math.min(y, box.height))) };
  App.OpenPluginMenu({ token: f.token, items: items.map((it) => ({ id: it.id, label: it.label, disabled: !!it.disabled, separator: !!it.separator })), ...at }).catch(() => drawMenu(f, items, at.x, at.y));
}

// drawMenu is a player's right-click menu drawn in the page, for where
// the app has no menus of its own.
function drawMenu(f: Frame, items: MenuItem[], x: number, y: number) {
  document.querySelector(".player-menu")?.remove();
  const menu = el("div", { className: "player-menu", role: "menu" });
  menu.setAttribute("aria-label", f.plugin + " menu");
  const close = () => {
    menu.remove();
    removeEventListener("pointerdown", outside, true);
    removeEventListener("blur", close);
  };
  const outside = (e: Event) => {
    if (!menu.contains(e.target as Node)) close();
  };
  for (const it of items.slice(0, 20)) {
    if (it.separator) {
      menu.append(el("div", { className: "player-menu-sep", role: "separator" }));
      continue;
    }
    const b = el("button", { role: "menuitem", disabled: !!it.disabled }, it.label.slice(0, 80));
    b.onclick = () => {
      close();
      post(f, { type: "menu-pick", id: it.id });
      f.frame.focus();
    };
    menu.append(b);
  }
  menu.onkeydown = (e) => {
    // The menu's keys are its own, not the window's shortcuts.
    e.stopPropagation();
    const bs = [...menu.querySelectorAll<HTMLButtonElement>("button:not(:disabled)")];
    const i = bs.indexOf(document.activeElement as HTMLButtonElement);
    if (e.key === "Enter" || e.key === " ") {
      e.preventDefault();
      bs[i]?.click();
    } else if (e.key === "Escape") {
      close();
      f.frame.focus();
    } else if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      bs[(i + (e.key === "ArrowDown" ? 1 : bs.length - 1)) % bs.length]?.focus();
    }
  };
  document.body.append(menu);
  const r = menu.getBoundingClientRect();
  menu.style.left = Math.max(0, Math.min(x, innerWidth - r.width - 4)) + "px";
  menu.style.top = Math.max(0, Math.min(y, innerHeight - r.height - 4)) + "px";
  addEventListener("pointerdown", outside, true);
  addEventListener("blur", close);
  menu.querySelector<HTMLButtonElement>("button:not(:disabled)")?.focus();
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
      if (typeof m.px !== "number" || !(m.px > 0)) return;
      if (f.hooks.height?.(Math.min(Math.ceil(m.px), maxHeight))) return;
      f.frame.style.height = Math.min(Math.ceil(m.px), maxHeight) + "px";
      return;
    case "set-value":
      if (f.frame.dataset.control !== "1" || typeof m.value !== "string" || !f.hooks.setValue) break;
      // Without control allowed, Go refuses it and logs that.
      f.hooks.setValue(m.value);
      return;
    case "set-checks":
      if (f.frame.dataset.control !== "1" || !Array.isArray(m.checked) || !m.checked.every((x: unknown) => typeof x === "boolean") || !f.hooks.setChecks) break;
      f.hooks.setChecks(m.checked);
      return;
    case "key": {
      if (f.frame.dataset.control !== "1" || typeof m.key !== "string" || !allowed(f, "key")) break;
      const mods = (Array.isArray(m.mods) ? m.mods : []).filter((x): x is string => typeof x === "string");
      const ev = { ctrlKey: mods.includes("ctrl"), metaKey: mods.includes("meta"), altKey: mods.includes("alt"), shiftKey: mods.includes("shift") };
      if (!ev.ctrlKey && !ev.metaKey && !ev.altKey && m.key !== "Escape") break;
      document.dispatchEvent(new KeyboardEvent("keydown", { key: m.key, code: typeof m.code === "string" ? m.code : "", bubbles: true, cancelable: true, ...ev }));
      return;
    }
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
      if (f.hooks.setAttrs) return f.hooks.setAttrs(out);
      // Go checks again, logs a refusal, and keeps the edit undoable.
      void editWith(() => App.SetPluginAttrs(f.plugin, f.lang, f.init.body, out)).catch(() => {});
      return;
    }
    case "copy-gif":
      if (!f.init.actions?.includes("gif") || !allowed(f, "copy")) break;
      void App.CopyCastGIF(f.init.body).catch((err) => announce("couldn't copy the GIF: " + (err instanceof Error ? err.message : String(err))));
      return;
    case "replace":
      if (!f.init.actions?.includes("replace") || (m.as !== "text" && m.as !== "gif") || typeof m.frame !== "number" || !allowed(f, "set-attrs")) break;
      f.hooks.replace?.(m.as, m.frame);
      return;
    case "menu":
      if (f.frame.dataset.menu !== "1" || typeof m.x !== "number" || typeof m.y !== "number" || !Array.isArray(m.items) || !allowed(f, "menu")) break;
      openMenu(f, m.x, m.y, m.items);
      return;
    case "focus":
      if (f.frame.dataset.focus !== "1") break;
      takeFocus(f);
      return;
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
