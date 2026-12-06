// The cast plugin's player: plays an asciinema recording in an xterm.js
// terminal, with play, pause, a scrubber and frame by frame stepping,
// in mdsh's sandboxed frame. Text on the screen can be selected and
// copied, as in a terminal; the camera copies the frame shown as text;
// a region the program offered to copy (OSC 1337 CopyToClipboard, or
// OSC 52) gets a copy button while it is on the screen. Where the head
// is left is written on the block as frame=N, so it opens there again.
//
// mdsh bundles it. Since mdsh made it, the window also gives it asks
// other players don't get: copy-gif, an animated GIF of the recording;
// on a tty block's output, replace, which swaps the recording in the
// file for the frame's text or a GIF; and, as the user allows each,
// menu, its right-click menu (Copy, Copy Frame as Text, Copy as GIF and
// the replaces), and focus, the focus back when a step it wrote on the
// block draws it again. init.actions says which the window takes here.
//
// It builds from the window's own frame finding (web/src/castframes.ts),
// so frame=N names the same screen as termrec does in a PDF, and from
// pluginabi/player.d.ts, the bridge's types. go generate in
// cmd/mdsh-gui builds it into player.js and player.css.

import { Terminal } from "@xterm/xterm";
import type { FromMdsh, Look, Rendering } from "../../pluginabi/player";
import { type Cast, parseCast } from "../../web/src/castparse";
import { type Frame, type Scan, clock, frames, ignoreMouseModes, lines, maxDelay, plain, screenText, write } from "../../web/src/castframes";
import { copyLabel, preview } from "../../web/src/copyable";
import { el, icons, svg } from "../../web/src/dom";

// Init is the rendering, with the asks the window takes from this
// player beyond the bridge's own.
type Init = Rendering & { actions?: ("gif" | "replace" | "menu" | "focus")[] };

type MenuItem = { id: string; label: string; disabled?: boolean } | { separator: true };

// The bridge's messages the player sends, with the two only mdsh's own
// players may send.
type Send =
  | { type: "ready" }
  | { type: "height"; px: number }
  | { type: "copy"; text: string }
  | { type: "set-attrs"; attrs: Record<string, string | number> }
  | { type: "announce"; text: string }
  | { type: "copy-gif" }
  | { type: "replace"; as: "text" | "gif"; frame: number }
  | { type: "menu"; x: number; y: number; items: MenuItem[] }
  | { type: "focus" };

const send = (m: Send) => parent.postMessage({ mdsh: 1, ...m }, "*");

// saveDelay is how long the head has to rest before where it was left
// is written on the block.
const saveDelay = 800;

let look: Look | null = null;
let started = false;
// picked does what the right-click menu's item id says.
let picked: (id: string) => void = () => {};

addEventListener("message", (e: MessageEvent<FromMdsh>) => {
  const m = e.data;
  if (e.source !== parent || !m || m.mdsh !== 1) return;
  if (m.type === "init") {
    look = m.look;
    if (!started) {
      started = true;
      start(m.init as Init);
    }
  } else if (m.type === "look") {
    look = m;
    restyle();
  } else if (m.type === "menu-pick") {
    picked(m.id);
  }
});

let term: Terminal | null = null;

// theme is the terminal's colours from the window's look: its terminal
// colours where the look sets them, as mdsh's own terminals do.
function theme() {
  const c = look?.colors ?? {};
  const bg = c["term-bg"] || "#1e1e1e";
  const fg = c["term-fg"] || "#d4d4d4";
  const sel = c.selection || "rgb(56 139 253 / 0.4)";
  return { background: bg, foreground: fg, cursor: fg, selectionBackground: sel, selectionInactiveBackground: sel };
}

// fontSize is the window's terminal size: 13px at its default 15px text.
const fontSize = () => Math.round((13 * (look?.size ?? 15)) / 15);
const fontFamily = () => look?.code || "ui-monospace, Menlo, Consolas, monospace";

function restyle() {
  if (!term) return;
  term.options.theme = theme();
  term.options.fontFamily = fontFamily();
  term.options.fontSize = fontSize();
  fit();
}

// fit tells the window how tall the player is, once laid out.
function fit() {
  requestAnimationFrame(() => send({ type: "height", px: Math.ceil(document.documentElement.getBoundingClientRect().height) }));
}

function iconButton(icon: keyof typeof icons, title: string, onclick: () => void): HTMLButtonElement {
  const b = el("button", { className: "icon", title }, svg(icons[icon]));
  b.setAttribute("aria-label", title);
  b.onclick = onclick;
  return b;
}

// copyKey reports whether e is the copy key: cmd+c on macOS, ctrl+c or
// ctrl+shift+c elsewhere.
function copyKey(e: KeyboardEvent): boolean {
  const mac = navigator.platform.startsWith("Mac");
  return e.key.toLowerCase() === "c" && !e.altKey && (mac ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey);
}

function start(init: Init) {
  const actions = new Set(init.actions ?? []);
  const screenHost = el("div", { className: "cast-screen" });
  const box = el("div", { className: "cast-player loading" }, screenHost);
  box.setAttribute("role", "group");
  box.setAttribute("aria-label", "Recording");
  const status = el("span", { className: "cast-status" }, "loading…");
  const note = el("span", { className: "cast-note", hidden: true });
  const scrub = el("input", { type: "range", min: "1", max: "1", value: "1", className: "cast-scrub", disabled: true });
  scrub.setAttribute("aria-label", "Frame");
  let fs: Frame[] = [];
  let cast: Cast | null = null;
  let frame = 0;
  let written = 0;
  let timer = 0;
  let noteTimer = 0;
  let saveTimer = 0;
  let drawing = Promise.resolve();
  const want = Number(init.attrs?.frame ?? 0) || 0;
  let saved = -1; // the frame the block says, from 0, or -1 for the last

  // What the GIF and replace buttons do, and their menu items.
  const doGIF = () => {
    send({ type: "copy-gif" });
    say("a GIF of the recording");
  };
  const replaceText = () => send({ type: "replace", as: "text", frame: frame + 1 });
  const replaceGIF = () => send({ type: "replace", as: "gif", frame: 0 });
  const playing = () => timer !== 0;
  const playBtn = iconButton("play", "Play", () => toggle());
  const back = iconButton("stepBack", "Previous frame", () => show(frame - 1));
  const fwd = iconButton("stepForward", "Next frame", () => show(frame + 1));
  const shotBtn = iconButton("camera", "Copy this frame as text", () => copyFrame());
  const buttons = [playBtn, back, fwd, shotBtn];
  const controls = el("div", { className: "cast-controls" }, back, playBtn, fwd, scrub, note);
  const offered = el("span", { className: "cast-offered", hidden: true });
  controls.append(offered, status, shotBtn);
  if (actions.has("gif")) {
    const gif = iconButton("copy", "Copy as an animated GIF", doGIF);
    buttons.push(gif);
    controls.append(gif);
  }
  if (actions.has("replace")) {
    const text = iconButton("text", "Replace the recording with this frame's text", replaceText);
    const image = iconButton("image", "Replace the recording with an animated GIF", replaceGIF);
    buttons.push(text, image);
    controls.append(el("span", { className: "cast-sep" }), text, image);
  }
  for (const b of buttons) b.disabled = true;
  // The right-click menu, where the window takes it: the app's own
  // menu, with what the buttons do.
  if (actions.has("menu")) {
    box.addEventListener("contextmenu", (e) => {
      e.preventDefault();
      const items: MenuItem[] = [
        { id: "copy", label: "Copy", disabled: !selected() },
        { id: "frame", label: "Copy Frame as Text", disabled: !fs.length },
      ];
      if (actions.has("gif")) items.push({ id: "gif", label: "Copy as GIF", disabled: !fs.length });
      if (actions.has("replace")) items.push({ separator: true }, { id: "replace-text", label: "Replace with This Frame's Text", disabled: !fs.length }, { id: "replace-gif", label: "Replace with an Animated GIF", disabled: !fs.length });
      send({ type: "menu", x: e.clientX, y: e.clientY, items });
    });
    picked = (id) => {
      const text = selected();
      const acts: Record<string, () => void> = { copy: () => copy(text, lines(text)), frame: copyFrame, gif: doGIF, "replace-text": replaceText, "replace-gif": replaceGIF };
      if (id === "gif" && !actions.has("gif")) return;
      if (id.startsWith("replace") && !actions.has("replace")) return;
      acts[id]?.();
    };
  }
  // The frame given the focus gives it to the terminal.
  addEventListener("focus", () => {
    if (document.activeElement === document.body) term?.focus();
  });
  const copyLayer = el("div", { className: "cast-copies" });
  box.append(controls);
  document.body.replaceChildren(box);
  fit();

  const selected = () => (term?.hasSelection() ? plain(term.getSelection()) : "");

  // say shows what was copied, for a moment, and says it.
  function say(what: string) {
    note.textContent = "Copied " + what;
    note.hidden = false;
    send({ type: "announce", text: note.textContent });
    clearTimeout(noteTimer);
    noteTimer = window.setTimeout(() => (note.hidden = true), 2000);
  }

  // copy copies text: straight away with the clipboard allowed, or from
  // a Copy button the window puts beside the player.
  function copy(text: string, what: string) {
    if (!text) return;
    send({ type: "copy", text });
    say(what);
  }

  function copyFrame() {
    if (!term) return;
    const text = screenText(term);
    copy(text, `frame ${frame + 1} as text, ${lines(text)}`);
  }

  // drawCopies puts a copy button just after the end of each region
  // frame f offers to copy, over the screen, and one in the controls
  // for its OSC 52 text.
  function drawCopies(f: Frame, cols: number, rows: number) {
    const scr = screenHost.querySelector<HTMLElement>(".xterm-screen");
    const host = screenHost.getBoundingClientRect();
    const at = scr?.getBoundingClientRect();
    const cw = at ? at.width / cols : 0;
    const rh = at ? at.height / rows : 0;
    const shown: HTMLElement[] = [];
    const hidden: HTMLElement[] = [];
    for (const c of f.copies) {
      const label = copyLabel(c.text, c.row < 0);
      const b = iconButton("copy", label, () => copy(c.text, label.replace(/^Copy /, "")));
      b.classList.add("cast-copy");
      if (c.row < 0) {
        b.dataset.label = `text to copy: “${preview(c.text)}”`;
        hidden.push(b);
        continue;
      }
      if (!at) continue;
      const col = Math.min(c.col, cols - 2);
      b.style.left = `${at.left - host.left + screenHost.scrollLeft + col * cw}px`;
      b.style.top = `${at.top - host.top + c.row * rh}px`;
      b.style.height = `${rh}px`;
      shown.push(b);
    }
    copyLayer.replaceChildren(...shown);
    offered.replaceChildren(...hidden);
    offered.hidden = !hidden.length;
  }

  // keep writes where the head was left on the block, once it rests:
  // frame=N, or none for the last frame.
  function keep() {
    clearTimeout(saveTimer);
    saveTimer = window.setTimeout(() => {
      if (playing() || !fs.length) return;
      const at = frame === fs.length - 1 ? -1 : frame;
      if (at === saved) return;
      saved = at;
      send({ type: "set-attrs", attrs: { frame: at < 0 ? "" : at + 1 } });
    }, saveDelay);
  }

  function show(n: number, fromPlay = false) {
    if (!cast || !term || !fs.length) return;
    if (!fromPlay) pause();
    const t = term;
    const c = cast;
    frame = Math.max(0, Math.min(n, fs.length - 1));
    const upto = fs[frame].upto;
    drawing = drawing.then(() => {
      if (upto < written) {
        t.reset();
        written = 0;
      }
      const chunk = c.events.slice(written, upto).map((e) => e[1]).join("");
      written = upto;
      return chunk ? write(t, chunk) : undefined;
    });
    drawCopies(fs[frame], c.cols, c.rows);
    const end = fs[fs.length - 1].at;
    status.textContent = `${frame + 1} / ${fs.length} · ${clock(fs[frame].at)} / ${clock(end)}`;
    scrub.value = String(frame + 1);
    scrub.setAttribute("aria-valuetext", `frame ${frame + 1} of ${fs.length}, ${clock(fs[frame].at)}`);
    back.disabled = frame === 0;
    fwd.disabled = frame === fs.length - 1;
    if (!fromPlay && !opening) keep();
  }

  function setPlayIcon(on: boolean) {
    const title = on ? "Pause" : "Play";
    playBtn.title = title;
    playBtn.setAttribute("aria-label", title);
    playBtn.replaceChildren(svg(on ? icons.pause : icons.play));
  }

  function pause() {
    if (!timer) return;
    clearTimeout(timer);
    timer = 0;
    setPlayIcon(false);
    keep();
  }

  function tick() {
    if (frame >= fs.length - 1) return pause();
    const wait = Math.min(fs[frame + 1].at - fs[frame].at, maxDelay);
    timer = window.setTimeout(() => {
      show(frame + 1, true);
      tick();
    }, wait * 1000);
  }

  function toggle() {
    if (!fs.length) return;
    if (playing()) return pause();
    // At the end, play starts again from the top.
    if (frame >= fs.length - 1) show(0);
    setPlayIcon(true);
    timer = -1;
    tick();
  }

  scrub.oninput = () => show(Number(scrub.value) - 1);
  box.onkeydown = (e) => {
    if (!fs.length || e.metaKey || e.ctrlKey || e.altKey) return;
    const keys: Record<string, () => void> = {
      " ": toggle,
      k: toggle,
      ArrowLeft: () => show(frame - 1),
      ",": () => show(frame - 1),
      ArrowRight: () => show(frame + 1),
      ".": () => show(frame + 1),
      Home: () => show(0),
      End: () => show(fs.length - 1),
    };
    const f = keys[e.key];
    if (!f || (e.target === scrub && e.key !== " ")) return;
    e.preventDefault();
    f();
  };
  // The screen has no scrollback: the wheel scrolls the window's page,
  // which the frame can't, so xterm mustn't take it.
  screenHost.addEventListener("wheel", (e) => e.stopPropagation(), { capture: true, passive: true });
  // Edit › Copy copies the selection, as in a terminal.
  document.addEventListener("copy", (e) => {
    const text = selected();
    if (!text || !e.clipboardData) return;
    e.preventDefault();
    e.clipboardData.setData("text/plain", text);
    say(lines(text));
  });

  function openTerm(c: Cast): Terminal {
    if (term) return term;
    box.classList.remove("loading");
    const t = new Terminal({ cols: c.cols, rows: c.rows, fontSize: fontSize(), fontFamily: fontFamily(), theme: theme(), scrollback: 0, disableStdin: true, cursorBlink: false, screenReaderMode: true, rightClickSelectsWord: false });
    term = t;
    t.open(screenHost);
    screenHost.append(copyLayer);
    ignoreMouseModes(t);
    t.attachCustomKeyEventHandler((e) => {
      if (e.type !== "keydown" || !copyKey(e) || !t.hasSelection()) return true;
      e.preventDefault();
      const text = selected();
      copy(text, lines(text));
      return false;
    });
    return t;
  }

  let opening = true;
  let parsed: Cast;
  try {
    parsed = parseCast(init.body);
  } catch (err) {
    failed(err);
    return;
  }
  cast = parsed;
  const scan: Scan = { frames: [], seen: new Set() };
  // Until all the frames are found, the frame the player opens at is
  // drawn as soon as it is known: the last, which is the whole
  // recording, at once, or frame N once it is found.
  if (parsed.events.length) {
    const draw = (upto: number) => {
      if (fs.length) return;
      const t = openTerm(parsed);
      const chunk = parsed.events.slice(written, upto).map((e) => e[1]).join("");
      written = upto;
      drawing = drawing.then(() => write(t, chunk));
      status.textContent = "reading frames…";
      fit();
    };
    if (want <= 0) draw(parsed.events.length);
    else {
      const check = () => {
        if (scan.frames.length >= want) {
          scan.seen.delete(check);
          draw(scan.frames[want - 1].upto);
        }
      };
      scan.seen.add(check);
    }
  }
  frames(parsed, scan).then(
    (d) => {
      if (!d.frames.length) {
        box.classList.remove("loading");
        status.textContent = "nothing was shown";
        return fit();
      }
      fs = d.frames;
      openTerm(parsed);
      // Rows no frame reaches are left off, as in the GIF; the padding
      // above the rows is the same below them.
      const row = screenHost.querySelector<HTMLElement>(".xterm-rows > div")?.offsetHeight;
      const rows = screenHost.querySelector(".xterm-screen");
      if (row && rows && d.used < parsed.rows) {
        const pad = rows.getBoundingClientRect().top - screenHost.getBoundingClientRect().top;
        screenHost.style.height = `${2 * pad + d.used * row}px`;
      }
      scrub.max = String(fs.length);
      scrub.disabled = false;
      for (const b of buttons) b.disabled = false;
      saved = want > 0 && want <= fs.length ? want - 1 : -1;
      show(saved < 0 ? fs.length - 1 : saved);
      opening = false;
      fit();
      // Drawn again after a step it wrote on the block, it asks for the
      // focus back; the window gives it only if its frame had it.
      if (actions.has("focus")) send({ type: "focus" });
    },
    (err) => failed(err),
  );

  function failed(err: unknown) {
    box.classList.remove("loading");
    box.classList.add("failed");
    status.textContent = "can't play the recording: " + (err instanceof Error ? err.message : String(err));
    fit();
  }
}

send({ type: "ready" });
