// Controls a plugin draws (docs/plugins/controls.md): a fence someone
// fills in, as a textbox or a choice, whose language a plugin declares
// a control. Go keeps the value; the plugin draws the control and hands
// back what is typed or picked with set-value. A plugin mdsh carries
// that the window knows, the controls plugin that draws textbox and
// choice, is drawn in the page itself, with the window's styles; any
// other in its player's frame (decision 5). Both hear the same
// messages. A control is kept while only its value changes, and told
// the new one with value, so typing in it isn't lost to a redraw.
//
// A grow control is sized by the window, in lines (docs/plugins/
// controls.md, "Size"): lines=N is as tall as a textbox of N lines, lines=fit
// is as tall as the control says with height, and a grip under it makes
// it taller, kept by file and block id until the window closes and
// never written to the file. The control hears size {height, lines}
// when the grip moves or the line height changes.

import { draw as drawControls } from "../../plugins/controls/page.js";
import type { FromMdsh, ToMdsh } from "../../pluginabi/player.js";
import type { ControlCell } from "./bindings/github.com/gdey/markdownshell/notebook/models.js";
import { el } from "./dom.js";
import { type ControlInit, type PlayerInfo, controlsReadonly, playerFrame, postFrame, setOnLook } from "./player.js";

// inPage are the plugins mdsh carries whose controls the window draws
// in the page, by name, with their drawing.
const inPage: Record<string, typeof drawControls> = { controls: drawControls };

// posts tell a drawn control, a frame or one in the page, a message.
const posts = new WeakMap<HTMLElement, (msg: object) => void>();

// readonlys are the controls drawn in the page, told when a block
// starts or stops running, as the frames are.
const readonlys = new Set<{ el: HTMLElement; post: (msg: object) => void }>();

// tall is the height a grip was dragged to, in lines, by file and id.
const tall = new Map<string, number>();

// pad is the frame's height past its lines: a textbox's padding and
// border, so a control of N lines is as tall as a textbox of N lines.
const pad = 14;

// lineHeight is the height of one line of a textbox's text in the
// window, in px, which lines= counts in.
export function lineHeight(): number {
  const probe = el("div", { className: "control-probe" }, "x");
  document.body.append(probe);
  const h = probe.getBoundingClientRect().height || 21;
  probe.remove();
  return Math.round(h * 100) / 100;
}

// Sized is what sizes a grow control.
interface Sized {
  frame: HTMLElement;
  grip: HTMLElement;
  key: string;
  lines: number | "fit";
  // fit is the height a fit control's player asked for, in px.
  fit: number;
}

const sized = new Set<Sized>();

// controlFrame is the element for control c of file, a frame or, for a
// plugin the window draws in the page, the control itself, which calls
// set with a value handed over and setChecks with a checked control's
// checks; and, for a grow control, the grip
// under it.
export function controlFrame(c: ControlCell, file: string, readonly: boolean, set: (value: string) => void, setChecks: (checked: boolean[]) => void): { frame: HTMLElement; grip?: HTMLElement } {
  const p = c.player!;
  const key = file + "\u0000" + c.id;
  const control: ControlInit = { lang: c.lang, value: c.value, options: c.options ?? null, nosave: !!c.nosave, readonly, edit: p.edit, problem: c.problem || undefined };
  const line = lineHeight();
  let s: Sized | undefined;
  const hooks = {
    setValue: set,
    setChecks,
    height: (px: number) => {
      if (!s) return false;
      // A fit control is as tall as it asks, or its grip; N lines are
      // the window's to say.
      if (s.lines === "fit") {
        s.fit = px;
        size(s, false);
      }
      return true;
    },
  };
  if (c.grow) {
    control.lines = c.fit ? "fit" : Math.max(c.lines ?? 1, 1);
    control.line = line;
    control.height = tall.get(key) ?? 0;
  }
  const page = p.bundled ? inPage[p.plugin] : undefined;
  let frame: HTMLElement;
  if (page) {
    // Drawn in the page: what it sends goes straight to the hooks, as
    // a frame's messages would.
    frame = el("div", { className: "control-page" });
    const drawn = page({ id: c.id, attrs: (c.attrs ?? {}) as Record<string, string>, control, describedBy: c.problem ? "problem-" + c.block : undefined }, (m: ToMdsh) => {
      if (m.type === "set-value" && p.edit && typeof m.value === "string") hooks.setValue(m.value);
      else if (m.type === "set-checks" && p.edit && Array.isArray(m.checked)) hooks.setChecks(m.checked);
      else if (m.type === "height" && Number.isFinite(m.px)) hooks.height(Math.min(Math.ceil(m.px), 2000));
    });
    frame.append(drawn.el);
    const post = (msg: object) => drawn.take({ mdsh: 1, ...msg } as FromMdsh);
    posts.set(frame, post);
    readonlys.add({ el: frame, post });
  } else {
    const info: PlayerInfo = { plugin: p.plugin, path: p.path, clipboard: p.clipboard, attrs: p.attrs, trusted: p.trusted, menu: p.menu, focus: p.focus, settings: p.settings };
    const f = playerFrame(info, c.lang, c.lang + " " + c.id + ", drawn by " + p.plugin, { type: "text/plain", data: c.value, id: c.id, body: c.body, attrs: (c.attrs ?? {}) as Record<string, string>, settings: p.settings ?? {}, control }, hooks);
    f.dataset.control = "1";
    f.classList.add("control-frame");
    f.setAttribute("aria-label", c.id);
    posts.set(f, (msg) => postFrame(f, msg));
    frame = f;
  }
  frame.dataset.block = String(c.block);
  if (p.edit) frame.dataset.edit = "1";
  if (!c.grow) return { frame };
  const grip = el("div", { className: "textbox-grip control-grip", title: "Drag to make it taller; double-click for its own height", tabIndex: 0 });
  grip.setAttribute("role", "separator");
  grip.setAttribute("aria-orientation", "horizontal");
  grip.setAttribute("aria-label", `Height of ${c.id}, in lines: drag, or press up and down`);
  grip.setAttribute("aria-valuemin", "1");
  s = { frame, grip, key, lines: control.lines!, fit: 0 };
  sized.add(s);
  const me = s;
  // set keeps a height of rows lines, or none when that is no taller
  // than the frame would be anyway.
  const setRows = (rows: number) => {
    const l = lineHeight();
    if (rows * l + pad <= natural(me, l) + l / 4) tall.delete(key);
    else tall.set(key, Math.round(rows * 4) / 4);
    size(me, true);
  };
  grip.onpointerdown = (e) => {
    if (e.button !== 0) return;
    e.preventDefault();
    grip.setPointerCapture(e.pointerId);
    const y0 = e.clientY;
    const h0 = frame.offsetHeight;
    document.body.classList.add("resizing-rows");
    // The frame would take the pointer from the grip as it grows under
    // it.
    frame.style.pointerEvents = "none";
    grip.onpointermove = (m) => setRows((h0 + m.clientY - y0 - pad) / lineHeight());
    grip.onpointerup = grip.onpointercancel = () => {
      grip.onpointermove = grip.onpointerup = grip.onpointercancel = null;
      document.body.classList.remove("resizing-rows");
      frame.style.pointerEvents = "";
    };
  };
  grip.onkeydown = (e) => {
    const dir = e.key === "ArrowDown" ? 1 : e.key === "ArrowUp" ? -1 : 0;
    if (!dir) return;
    e.preventDefault();
    setRows(Math.round((frame.offsetHeight - pad) / lineHeight()) + dir);
  };
  grip.ondblclick = () => {
    tall.delete(key);
    size(me, true);
  };
  size(s, false);
  return { frame, grip };
}

// natural is s's frame's height without its grip's, in px: its lines,
// or what a fit player asked for, at least one line.
function natural(s: Sized, line: number): number {
  if (s.lines === "fit") return Math.max(s.fit, line + pad);
  return s.lines * line + pad;
}

// size sets s's frame's height: its natural height, or the grip's if
// that is taller. tell posts the player size, as after the grip moved.
function size(s: Sized, tell: boolean) {
  if (!s.frame.isConnected && tell) {
    sized.delete(s);
    return;
  }
  const line = lineHeight();
  const rows = tall.get(s.key) ?? 0;
  const h = Math.min(Math.max(natural(s, line), Math.round(rows * line + pad)), 2000);
  const was = s.frame.style.height;
  s.frame.style.height = h + "px";
  const lines = Math.round(((h - pad) / line) * 4) / 4;
  s.grip.setAttribute("aria-valuenow", String(Math.round(lines)));
  if (tell && was !== s.frame.style.height) posts.get(s.frame)?.({ type: "size", height: h, lines });
}

// The line height can change with the look: every grow control is
// sized again, and told.
setOnLook(() => {
  for (const s of [...sized]) {
    if (!s.frame.isConnected) sized.delete(s);
    else size(s, true);
  }
});

// postControl tells e, a control's frame or one drawn in the page, msg.
export function postControl(e: HTMLElement, msg: object) {
  posts.get(e)?.(msg);
}

// controlValue tells the control in card, kept while its value changed
// from outside (a copy, Undo, mdsh ctl set, the source pane), its new
// value.
export function controlValue(card: HTMLElement, c: ControlCell) {
  const e = card.querySelector<HTMLElement>(".control-frame, .control-page");
  if (e) posts.get(e)?.({ type: "value", value: c.value, options: c.options ?? null, body: c.body });
}

// allReadonly tells every control, in a frame or in the page, a block
// started or stopped running, when it may not, or may again, set its
// value.
export function allReadonly(on: boolean) {
  controlsReadonly(on);
  for (const r of [...readonlys]) {
    if (!r.el.isConnected) readonlys.delete(r);
    else r.post({ type: "readonly", on });
  }
}
