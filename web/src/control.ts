// Controls a plugin draws (docs/plugins/controls.md): a fence someone
// fills in, as a textbox or a choice, whose language a plugin declares
// a control. Go keeps the value; the plugin's player draws the control
// in its frame and hands back what is typed or picked with set-value.
// The frame is kept while only its value changes, and told the new one
// with value, so typing in it isn't lost to a redraw.
//
// A grow control is sized by the window, in lines (docs/plugins/
// controls.md, "Size"): lines=N is as tall as a textbox of N lines, lines=fit
// is as tall as the player says with height, and a grip under it makes
// it taller, kept by file and block id until the window closes and
// never written to the file. The player hears size {height, lines}
// when the grip moves or the line height changes.

import type { ControlCell } from "./bindings/github.com/gdey/markdownshell/notebook/models.js";
import { el } from "./dom.js";
import { type ControlInit, type PlayerInfo, playerFrame, postFrame, setOnLook } from "./player.js";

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

// Sized is what sizes a grow control's frame.
interface Sized {
  frame: HTMLIFrameElement;
  grip: HTMLElement;
  key: string;
  lines: number | "fit";
  // fit is the height a fit control's player asked for, in px.
  fit: number;
}

const sized = new Set<Sized>();

// controlFrame is the frame for control c of file, which calls set with
// what the player hands over, and, for a grow control, the grip under
// it.
export function controlFrame(c: ControlCell, file: string, readonly: boolean, set: (value: string) => void): { frame: HTMLIFrameElement; grip?: HTMLElement } {
  const p = c.player!;
  const info: PlayerInfo = { plugin: p.plugin, path: p.path, clipboard: p.clipboard, attrs: p.attrs, bundled: p.bundled, menu: p.menu, focus: p.focus, settings: p.settings };
  const key = file + "\u0000" + c.id;
  const control: ControlInit = { lang: c.lang, value: c.value, options: c.options ?? null, nosave: !!c.nosave, readonly, edit: p.edit, problem: c.problem || undefined };
  const line = lineHeight();
  let s: Sized | undefined;
  const hooks = {
    setValue: set,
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
  const frame = playerFrame(info, c.lang, c.lang + " " + c.id + ", drawn by " + p.plugin, { type: "text/plain", data: c.value, id: c.id, body: c.body, attrs: (c.attrs ?? {}) as Record<string, string>, settings: p.settings ?? {}, control }, hooks);
  frame.dataset.control = "1";
  frame.dataset.block = String(c.block);
  if (p.edit) frame.dataset.edit = "1";
  frame.classList.add("control-frame");
  frame.setAttribute("aria-label", c.id);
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
  if (tell && was !== s.frame.style.height) postFrame(s.frame, { type: "size", height: h, lines });
}

// The line height can change with the look: every grow control is
// sized again, and told.
setOnLook(() => {
  for (const s of [...sized]) {
    if (!s.frame.isConnected) sized.delete(s);
    else size(s, true);
  }
});

// controlValue tells the control in card, kept while its value changed
// from outside (a copy, Undo, mdsh ctl set, the source pane), its new
// value.
export function controlValue(card: HTMLElement, c: ControlCell) {
  const frame = card.querySelector<HTMLIFrameElement>("iframe.control-frame");
  if (frame) postFrame(frame, { type: "value", value: c.value, options: c.options ?? null, body: c.body });
}
