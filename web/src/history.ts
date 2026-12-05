// The History pane, at the bottom of the window, works like a paper
// tape: a command typed there runs in the document's shell and is added
// to the end of the document with its output, and a line starting with
// # is added as prose. The pane's terminal keeps a transcript, and is
// where a command runs, so what you type while it runs goes to it.
//
// With Settings › Run › Interactive shell on, the pane is live instead:
// a terminal on the document's shell, which draws its own prompt and
// reads every key, as any terminal's shell does. What is typed at that
// prompt still becomes notes and History blocks as it runs (see
// notebook.Live), and the foot shows the shell's jobs.

import { type IMarker, Terminal } from "@xterm/xterm";
import { aboveSequence } from "./above.js";
import { Clipboard } from "/wails/runtime.js";
import { App, message, type HistoryEnv, type ProgramStatus } from "./api.js";
import { confirmShells, lostWarning } from "./confirm.js";
import { $, el } from "./dom.js";
import { Ansi } from "./highlight.js";
import { hinted, keyHint } from "./keys.js";
import { terminalLinks } from "./links.js";
import { readlineKey } from "./readline.js";
import { copyOsc52 } from "./osc52.js";
import { forgetTyped } from "./xtermkeys.js";
import { typeKeys, wanted } from "./terminal.js";
import { codeFont, textSize } from "./theme.js";
import { blockPrompt, inBlock, isBlock, openBlock } from "./typedblock.js";

// rows is how many lines the transcript shows, which dragging the pane's
// top edge changes, from one to most of the window. Commands run at this
// height. The front matter can set the width.
let rows = 12;
const rowsKey = "mdsh.historyRows";

let term: Terminal | null = null;
let block = -1; // the command running in the pane, or -1; -2 is one not recorded
let last = -1; // the last command that ran in the pane
let ctrlCSent = -1; // the command Stop sent ctrl+c to, or -1
let entering = false; // a command entered here is running
let typed: string[] = []; // what was entered, for up and down
let ps1 = ""; // the shell's prompts, expanded, or "" for none
let ps2 = "";
let asking = false; // a prompt is being asked for
let at = 0; // where up and down are in typed
let promptCols = 0; // the width the prompt was last asked at
let full = false; // the pane fills the tab, up to the tab bar
let record = true; // commands typed here are added to the file
let live = false; // the pane is a terminal on the shell (see HistoryLive)
let liveRunning = false; // a command typed at the live shell's prompt runs

// ShellJob is a job of the live pane's shell, as notebook.ShellJob.
export interface ShellJob {
  n: number;
  state: string;
  command: string;
  block: number;
}

let jobs: ShellJob[] = [];

// shellJobs are the live shell's jobs, as it last listed them.
export const shellJobs = () => jobs;

export interface HistoryHooks {
  // canRun says whether a run may start, which it can't while one goes.
  canRun: () => boolean;
  // enter runs the call that takes what was typed, as a run of the page.
  // added says the call adds to the end of the file, so the view goes
  // there after; a command run while recording is off adds nothing, and
  // the view stays where it is.
  enter: (call: () => Promise<void>, added: boolean) => Promise<void>;
  // status is the exit status of block i, once the page has drawn it
  // again after the run.
  status: (i: number) => number | undefined;
  // toggle opens or closes the pane, as View › History does.
  toggle: () => void;
  // stop stops what runs, as Run › Stop does.
  stop: () => void;
  // restart starts the shells again, once the user says so, and
  // reports whether it did.
  restart: () => Promise<boolean>;
  // say shows text in the status line.
  say: (text: string) => void;
  // jobs is told the live shell's jobs changed, for the cards' badges.
  jobs: () => void;
}

let hooks: HistoryHooks;

const input = () => $<HTMLTextAreaElement>("history-input");

// colors are the pane's own, which can be the window's, the opposite
// or always dark (Settings › Look › History pane).
function colors(): Record<string, string> {
  const css = getComputedStyle($("history"));
  const v = (name: string, or: string) => css.getPropertyValue(name).trim() || or;
  // Selected lines take the look's selection color, as text does
  // elsewhere in the window.
  const sel = cssColor(v("--selection", "rgb(56 139 253 / 0.4)"));
  return { background: v("--bg", "#0d1117"), foreground: v("--fg", "#e6edf3"), cursor: v("--fg", "#e6edf3"), selectionBackground: sel, selectionInactiveBackground: sel };
}

// cssColor is color as rgba(r, g, b, a) or #rrggbb, which xterm reads,
// rather than the space-separated rgb() the looks write.
function cssColor(color: string): string {
  const ctx = document.createElement("canvas").getContext("2d");
  if (!ctx) return color;
  ctx.fillStyle = color;
  return ctx.fillStyle;
}

// The look changed: the transcript takes the pane's new colors and font.
window.addEventListener("mdsh-look", () => {
  if (!term) return;
  term.options.theme = colors();
  term.options.fontFamily = codeFont();
  term.options.fontSize = textSize(13);
});

// cols is the front matter's width, or how many cells fit across the
// pane.
function cols(): number {
  if (wanted.cols) return wanted.cols;
  const host = $("history-term");
  const ctx = document.createElement("canvas").getContext("2d");
  if (!ctx || !host.clientWidth) return 80;
  ctx.font = `${textSize(13)}px ${codeFont()}`;
  const cell = ctx.measureText("W").width || 8;
  return Math.max(20, Math.floor((host.clientWidth - 2 * 8 - cell) / cell));
}

function ensureTerm(): Terminal {
  if (term) return term;
  try {
    const saved = Number(localStorage.getItem(rowsKey));
    if (saved >= 1) rows = Math.min(saved, maxRows());
  } catch {
    // No storage: the default it is.
  }
  // screenReaderMode has xterm read out what arrives.
  term = new Terminal({ cols: cols(), rows, fontSize: textSize(13), fontFamily: codeFont(), theme: colors(), scrollback: 5000, disableStdin: true, convertEol: true, cursorInactiveStyle: "none", screenReaderMode: true });
  term.open($("history-term"));
  // What is typed isn't kept in xterm's textarea, where an input
  // method's key could have it sent again.
  forgetTyped(term);
  // What commands typed here print comes with links, as their blocks do.
  terminalLinks(term, (msg) => say(`\x1b[31m${msg}\x1b[0m`));
  markPrompts(term);
  // A program run here copies as one in a block's terminal does; at the
  // live shell, the copy is no block's.
  copyOsc52(term, () => (live || block < 0 ? -1 : block));
  term.onData((keys) => {
    if (live) sendKeys(keys);
    else if (block !== -1) typeKeys(keys);
  });
  // With lines selected, cmd/ctrl+c copies them rather than reaching a
  // command that runs, as in most terminals.
  term.attachCustomKeyEventHandler((e) => {
    if (e.type !== "keydown" || !copyKey(e) || !term?.hasSelection()) return true;
    e.preventDefault();
    void copyHistory();
    return false;
  });
  return term;
}

// copyKey reports whether e is the copy key: cmd+c on macOS, ctrl+c or
// ctrl+shift+c elsewhere.
function copyKey(e: KeyboardEvent): boolean {
  const mac = navigator.platform.startsWith("Mac");
  return e.key.toLowerCase() === "c" && !e.altKey && (mac ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey);
}

// selected is the transcript's selection as plain text, its colors and
// links left out, or "" for none.
function selected(): string {
  return term?.hasSelection() ? term.getSelection().replace(/[ \t]+$/gm, "").replace(/\n+$/, "") : "";
}

// copyHistory puts the lines selected in the transcript on the
// clipboard, as text, and says so in the status line.
export async function copyHistory() {
  const text = selected();
  if (!text) return hooks.say("Nothing selected in History: drag over its lines first");
  try {
    await Clipboard.SetText(text);
  } catch (err) {
    return hooks.say("couldn't copy: " + message(err));
  }
  const n = text.split("\n").length;
  hooks.say(`Copied ${n} ${n === 1 ? "line" : "lines"} from History`);
}

// selectAllHistory selects the whole transcript, scrollback included.
export function selectAllHistory() {
  term?.selectAll();
}

// isOpen reports whether the pane is open, rather than only its bar.
const isOpen = () => !$("history").hidden && !$("history").classList.contains("closed");

// fit sizes the pane's terminal to its width, and tells Go, so a command
// runs at the size it is shown at.
export function fitHistory() {
  if (!term || !isOpen()) return;
  const c = cols();
  if (rows > maxRows()) rows = maxRows();
  const r = full ? fullRows() : rows;
  if (c !== term.cols || r !== term.rows) term.resize(c, r);
  if (live) {
    App.ShellSize(c, r).catch(() => {});
    return;
  }
  App.SetTerminalSize(c, r).catch(() => {});
  // A prompt drawn to fit the width is asked for again at the new one.
  // While a block runs the shell can't answer; the prompt is asked for
  // when it ends.
  if (c !== promptCols && block === -1) void updatePrompt();
}

// cellHeight is the height of a line of the transcript, in pixels.
function cellHeight(): number {
  const screen = term?.element?.querySelector<HTMLElement>(".xterm-screen");
  if (term && screen?.clientHeight) return screen.clientHeight / term.rows;
  return Math.ceil(textSize(13) * 1.2);
}

// maxRows is the most lines the transcript can have and leave some of
// the window above it.
function maxRows(): number {
  return Math.max(1, Math.floor((window.innerHeight - 160) / cellHeight()));
}

// fullRows is how many lines fit in the transcript while the pane fills
// the tab: as many as its height takes, under its padding.
function fullRows(): number {
  const body = $("history-term");
  const css = getComputedStyle(body);
  const room = $("history-body").clientHeight - parseFloat(css.paddingTop) - parseFloat(css.paddingBottom);
  return Math.max(1, Math.floor(room / cellHeight()));
}

// setFull has the pane fill the tab, up to the tab bar, or gives the
// document its place back. The height dragged to stays for after.
function setFull(on: boolean) {
  if (on === full) return;
  full = on;
  document.body.classList.toggle("history-full", on);
  const button = $("history-full");
  button.setAttribute("aria-pressed", String(on));
  button.title = hinted(on ? "Give the document its place back" : "Fill the tab with History, up to the tab bar", "Mod-Shift-F");
  button.setAttribute("aria-label", on ? "Give the document its place back" : "Fill the tab with History");
  fitHistory();
}

// setRows sizes the transcript to n lines.
function setRows(n: number) {
  n = Math.max(1, Math.min(Math.round(n), maxRows()));
  if (n === rows) return;
  rows = n;
  $("history-grip").setAttribute("aria-valuenow", String(n));
  try {
    localStorage.setItem(rowsKey, String(n));
  } catch {
    // Not remembered, then.
  }
  fitHistory();
}

// dragGrip sizes the pane as its top edge is dragged.
function dragGrip(e: PointerEvent) {
  if (e.button !== 0) return;
  e.preventDefault();
  const grip = e.currentTarget as HTMLElement;
  grip.setPointerCapture(e.pointerId);
  const y0 = e.clientY;
  const rows0 = rows;
  const cell = cellHeight();
  document.body.classList.add("resizing-rows");
  grip.onpointermove = (m) => setRows(rows0 + (y0 - m.clientY) / cell);
  grip.onpointerup = grip.onpointercancel = () => {
    grip.onpointermove = grip.onpointerup = grip.onpointercancel = null;
    document.body.classList.remove("resizing-rows");
  };
}

// slide opens or closes the pane: the transcript slides up out of the
// bar, or back down into it.
function slide(open: boolean) {
  const pane = $("history");
  const body = $("history-body");
  if (open === !pane.classList.contains("closed")) return;
  if (!open) setFull(false);
  // Closing it records again.
  if (!open && !record) setRecord(true);
  $("history-toggle").setAttribute("aria-expanded", String(open));
  const from = open ? 0 : body.offsetHeight;
  pane.classList.toggle("closed", !open);
  if (open) fitHistory();
  body.style.height = "auto";
  const to = open ? body.offsetHeight : 0;
  body.style.height = `${from}px`;
  void body.offsetHeight; // start from there
  body.style.height = `${to}px`;
  body.ontransitionend = () => {
    body.ontransitionend = null;
    // Open, it follows its content again, as when dragged.
    if (open) body.style.height = "auto";
  };
}

// showBar shows the History bar along the bottom while a file is open.
// It asks the shell for its prompt unless told not to, as when
// showHistory is about to start the shells again and ask itself.
export function showBar(on: boolean, prompt = true) {
  if (!on) setFull(false);
  if (!on && !record) setRecord(true);
  $("history").hidden = !on;
  if (on && prompt) void updatePrompt();
}

// showHistory opens or closes the pane. Opening may start the shells
// again; the transcript says so.
export async function showHistory(on: boolean, docHas: boolean) {
  if (!on) {
    slide(false);
    if (docHas) await App.SetHistory(false, false).catch(() => {});
    return;
  }
  const t = ensureTerm();
  t.options.theme = colors();
  slide(true);
  fitHistory();
  if (!docHas) {
    try {
      await setHistoryOn();
    } catch (err) {
      say(`\x1b[31m${message(err)}\x1b[0m`);
    }
  }
  if (await goLive()) return;
  await updatePrompt();
  input().focus();
}

// goLive makes the pane a terminal on the shell, if the file's shell is
// interactive, and reports whether it is.
async function goLive(): Promise<boolean> {
  const was = live;
  live = await App.HistoryLive().catch(() => false);
  setLive(live);
  if (!live) return false;
  if (!was) {
    term?.reset();
    forgetPrompt();
  }
  fitHistory();
  try {
    // A pane new to the page, as when the tab moved to another window,
    // shows nothing of a shell that has been running: it is sent the
    // shell's screen so far, and a program such as nvim draws again.
    await (was ? App.AttachShell() : App.ShowShell());
  } catch (err) {
    say(`\x1b[31m${message(err)}\x1b[0m`);
  }
  void drawEnvs();
  term?.focus();
  return true;
}

// setLive shows the pane as a terminal on the shell, or as a transcript
// with the line editor under it.
function setLive(on: boolean) {
  live = on;
  $("history").classList.toggle("live", on);
  if (!term) return;
  // The shell's terminal moves the cursor down a line with a newline,
  // as full-screen programs do, so it is taken as it comes.
  term.options.convertEol = !on;
  term.options.disableStdin = !on && block === -1;
  term.options.cursorBlink = on && !matchMedia("(prefers-reduced-motion: reduce)").matches;
  if (!on) {
    jobs = [];
    drawJobs();
    $("history-env").hidden = true;
  }
}

// Keys typed in the live pane go to the shell in order, those typed
// while a call is on its way going together in the next.
let pending = "";
let sending = false;

async function sendKeys(keys: string) {
  pending += keys;
  if (sending) return;
  sending = true;
  try {
    while (pending) {
      const k = pending;
      pending = "";
      try {
        await App.TypeShell(k);
      } catch (err) {
        hooks.say(message(err));
      }
    }
  } finally {
    sending = false;
  }
}

// historyLive takes an event of the live pane's shell (see
// notebook.Event), and reports whether it was one.
export function historyLive(kind: string, data: string | undefined, bytes: string | undefined): boolean {
  switch (kind) {
    case "shell":
      if (live && term && bytes) term.write(decode(bytes));
      return true;
    case "shell-exit":
      liveRunning = false;
      stopClock();
      historyBusy(false);
      jobs = [];
      drawJobs();
      // With the shell gone nothing else draws on the screen, so this
      // goes at the cursor, where the next shell's prompt follows it.
      atPrompt = false;
      if (live && term) term.write(`${term.buffer.active.cursorX > 0 ? "\r\n" : ""}\x1b[2m(the shell ended: type to start a new one)\x1b[0m\r\n`);
      return true;
    case "live":
      liveRunning = data === "running";
      if (liveRunning) startClock();
      else {
        stopClock();
        // A block typed here may have named a new env, or stopped a job.
        void drawEnvs();
      }
      historyBusy(false);
      return true;
    case "shell-env":
      // Moved to another env's shell: its screen so far, then what it
      // shows from now on.
      if (live && term) {
        term.reset();
        forgetPrompt();
        if (bytes) term.write(decode(bytes));
        term.focus();
      }
      liveRunning = false;
      jobs = [];
      drawJobs();
      void drawEnvs();
      return true;
    case "jobs":
      try {
        jobs = (JSON.parse(data ?? "[]") as ShellJob[] | null) ?? [];
      } catch {
        jobs = [];
      }
      drawJobs();
      // A job stopped or brought back changes the picker's counts.
      void drawEnvs();
      return true;
    case "status": {
      // What the program at the prompt reports it is doing, in the
      // foot by the jobs (see notebook.ProgramStatus).
      let p: ProgramStatus | null = null;
      try {
        if (data) p = JSON.parse(data) as ProgramStatus;
      } catch {
        p = null;
      }
      const box = $("history-program");
      box.replaceChildren(...(p ? [programChip(p)] : []));
      box.hidden = !p;
      return true;
    }
  }
  return false;
}

// programChip is what a program reports it is doing (the OSC 7501
// program status protocol), as a chip: a spinner and the percentage
// while it works, amber while it waits for someone, red for an error,
// a check once done. "" with nothing reported.
export function programChip(p: ProgramStatus | null | undefined): HTMLElement | "" {
  if (!p?.text) return "";
  const titles: Record<string, string> = {
    working: "The program is working",
    blocked: "The program waits for " + (p.kind === "permission" ? "a permission" : p.kind === "auth" ? "a sign-in" : "an answer") + ": type in its terminal",
    done: "The program finished",
    error: "The program hit an error",
    idle: "The program is idle",
  };
  let bar: HTMLElement | "" = "";
  if (p.state === "working" && p.progress >= 0) {
    const fill = el("span");
    fill.style.width = `${Math.min(100, Math.max(0, p.progress))}%`;
    bar = el("span", { className: "progress", ariaHidden: "true" }, fill);
  }
  return el("span", { className: "program " + p.state, title: titles[p.state] ?? "", role: "status" }, bar, el("span", { className: "words" }, p.text));
}

// envLabel names an env for the picker.
function envLabel(e: HistoryEnv): string {
  const name = e.name === "" ? "top level" : `env=${e.name}`;
  const notes: string[] = [];
  if (e.stopped) notes.push(`${e.stopped} stopped`);
  if (e.scripted) notes.push("scripted");
  return notes.length ? `${name} (${notes.join(", ")})` : name;
}

// drawEnvs fills the env picker with the envs the file names, the one
// the pane is on picked, and shows it only while the pane is live and
// the file has an env besides the top level.
export async function drawEnvs() {
  const pick = $<HTMLSelectElement>("history-env");
  const envs = live ? ((await App.HistoryEnvs().catch(() => null)) ?? []) : [];
  pick.hidden = envs.length < 2;
  pick.replaceChildren(
    ...envs.map((e) => {
      const opt = document.createElement("option");
      opt.value = e.name;
      opt.textContent = envLabel(e);
      opt.selected = e.current;
      return opt;
    }),
  );
}

// pickEnv moves the pane to the env picked, asking first when its shell
// runs scripted, which moving there ends.
async function pickEnv() {
  const name = $<HTMLSelectElement>("history-env").value;
  try {
    await App.SetHistoryEnv(name, false);
    return;
  } catch (err) {
    if (!message(err).startsWith("scripted:")) {
      say(`\x1b[31m${message(err)}\x1b[0m`);
      await drawEnvs();
      return;
    }
  }
  const ok = await confirmShells(
    `Move History to env=${name}?`,
    `Blocks have started env=${name}'s shell without a terminal. Moving History there starts it again, interactively, from its parent. What blocks set in it will be gone.`,
    "Start It Again",
  );
  if (!ok) {
    await drawEnvs();
    return;
  }
  try {
    await App.SetHistoryEnv(name, true);
  } catch (err) {
    say(`\x1b[31m${message(err)}\x1b[0m`);
    await drawEnvs();
  }
}

// decode turns base64 into the bytes it holds.
function decode(bytes: string): Uint8Array {
  const raw = atob(bytes);
  const data = new Uint8Array(raw.length);
  for (let k = 0; k < raw.length; k++) data[k] = raw.charCodeAt(k);
  return data;
}

// jobLabel names a job: its number, as %1, and its command.
export const jobLabel = (j: ShellJob) => (j.n ? `%${j.n} ` : "") + j.command;

// drawJobs shows the live shell's jobs in the foot, a stopped one
// marked, each bringing its block into view when clicked.
function drawJobs() {
  const box = $("history-jobs");
  box.hidden = jobs.length === 0;
  box.replaceChildren(
    ...jobs.map((j) => {
      const stopped = j.state.toLowerCase().startsWith("stopped") || j.state.toLowerCase().startsWith("suspended");
      const chip = document.createElement("button");
      chip.className = "job" + (stopped ? " stopped" : "");
      chip.setAttribute("role", "listitem");
      chip.title = `${jobLabel(j)}: ${j.state}. ${stopped ? "fg brings it back" : "It runs in the background"}${j.block >= 0 ? "; click to show its block" : ""}`;
      const cmd = document.createElement("span");
      cmd.className = "cmd";
      cmd.textContent = jobLabel(j);
      const state = document.createElement("span");
      state.className = "state";
      state.textContent = stopped ? "stopped" : j.state.toLowerCase();
      chip.append(cmd, state);
      chip.onclick = () => document.getElementById("block-" + j.block)?.scrollIntoView({ block: "center", behavior: "smooth" });
      return chip;
    }),
  );
  hooks.jobs();
}

// setHistoryOn turns the History pane on for the file. If that needs the
// shells started again, on a terminal, after blocks have run in them, it
// asks first; told no, the shells stay as they are and the pane says it
// can't run commands until they are restarted.
async function setHistoryOn() {
  try {
    if (await App.SetHistory(true, false)) say("\x1b[2m(The shells started on a terminal, for the History pane. No block had run in them yet.)\x1b[0m");
    return;
  } catch (err) {
    if (!message(err).includes("need to start again")) throw err;
  }
  const ok = await confirmShells(
    "Start the shells again?",
    "Commands typed in the History pane run on a terminal, and this file's shells were started without one. Starting them again, on a terminal, lets the pane run commands. " + lostWarning,
    "Restart Shells",
  );
  if (!ok) {
    say("\x1b[2m(The shells were kept. Commands typed here need shells on a terminal: press Restart Shells, the ↻ in the bar, when you're ready to lose what blocks set.)\x1b[0m");
    return;
  }
  await App.SetHistory(true, true);
  say("\x1b[2m(The shells started again, on a terminal, so what blocks set in them is gone.)\x1b[0m");
}

// focusHistory puts the keyboard in the pane's input, if it is open.
export function focusHistory() {
  if ($("history").hidden || $("history").classList.contains("closed")) return;
  if (live) term?.focus();
  else input().focus();
}

// updatePrompt asks the shell for its prompts, PS1 and PS2, and shows
// PS1 before the input: all its lines but the last above it. A shell
// with none gets a $. While a block runs the prompt stays as it was.
export async function updatePrompt() {
  // Live, the shell draws its own.
  if ($("history").hidden || asking || live) return;
  asking = true;
  // At the pane's size, not the terminal's, which a block's card sets
  // too, so the prompt fits the pane however the calls cross.
  const cols = term?.cols ?? 0;
  try {
    const p = await App.HistoryPrompt(cols, term?.rows ?? 0);
    ps1 = p.ps1;
    ps2 = p.ps2;
    promptCols = cols;
    showDir(p.dir ?? "");
  } catch {
    return;
  } finally {
    asking = false;
  }
  // Resized while asking: ask again at the size it is now.
  if (term && term.cols !== cols) fitHistory();
  const at = ps1.lastIndexOf("\n");
  const head = $("history-prompt-head");
  const prompt = $("history-prompt");
  // The head's colors carry on into the last line, as on a terminal.
  const ansi = new Ansi();
  head.replaceChildren(...(at >= 0 ? ansi.write(ps1.slice(0, at)) : []));
  head.hidden = at < 0;
  prompt.classList.toggle("custom", ps1 !== "");
  if (ps1) prompt.replaceChildren(...ansi.write(ps1.slice(at + 1)));
  else prompt.textContent = "$";
}

// showDir puts the shell's directory on the separator, over the input.
function showDir(dir: string) {
  $("history-dir-text").textContent = dir;
  $("history-dir").hidden = dir === "";
}

// say writes a line to the transcript, on a line of its own even after
// output that didn't end one, as ^C or printf leave. Live, the screen
// is the shell's, so sayLive writes it.
function say(text: string) {
  if (live) {
    sayLive(text);
    return;
  }
  const t = ensureTerm();
  t.write((t.buffer.active.cursorX > 0 ? "\n" : "") + text + "\n");
}

// sayLive writes text on the live pane's screen, which is the shell's:
// written at the cursor, behind the line editor's back, it would leave
// the editor's idea of where its cursor is out of step with the screen,
// and the cursor in the wrong place. At the prompt, the text goes above
// it, the prompt and the cursor moving down together (see above.ts).
// While a command runs, or the shell is gone, or the prompt can't be
// found, it goes to the status line.
function sayLive(text: string) {
  const seq = term && atPrompt && !liveRunning ? aboveSequence(text.split("\n"), screen(term)) : null;
  if (term && seq !== null) term.write(seq);
  else hooks.say(plain(text));
}

// The shell marks its prompt's start with OSC 133;A, where the input
// starts with B, where a command starts with C and where it ended with
// D. promptMark is the line of the last A, and atPrompt says whether
// the shell sits at it.
let promptMark: IMarker | null = null;
let atPrompt = false;

// markPrompts follows the shell's marks.
function markPrompts(t: Terminal) {
  t.parser.registerOscHandler(133, (data) => {
    switch (data[0]) {
      case "A":
        promptMark?.dispose();
        promptMark = t.buffer.active.type === "normal" ? t.registerMarker(0) : null;
        atPrompt = promptMark !== null;
        break;
      case "C":
      case "D":
        atPrompt = false;
        break;
    }
    return true;
  });
}

// forgetPrompt drops the prompt's mark, as when the screen is reset.
function forgetPrompt() {
  promptMark?.dispose();
  promptMark = null;
  atPrompt = false;
}

// screen says where the prompt and the cursor are on t's screen, for
// aboveSequence. Without the prompt's mark, it is taken to start on
// the cursor's line, as wrapped.
function screen(t: Terminal) {
  const b = t.buffer.active;
  const y = b.cursorY;
  const line = (row: number) => b.getLine(b.baseY + row);
  let top = y;
  if (promptMark && !promptMark.isDisposed && promptMark.line >= b.baseY) top = promptMark.line - b.baseY;
  else while (top > 0 && line(top)?.isWrapped) top--;
  let last = y;
  while (last + 1 < t.rows && line(last + 1)?.isWrapped) last++;
  let free = 0;
  while (t.rows - 1 - free > last && (line(t.rows - 1 - free)?.translateToString(true) ?? "") === "") free++;
  return { rows: t.rows, cols: t.cols, x: b.cursorX, y, top, last, free };
}

// plain is text without its colors, for the status line.
const plain = (text: string) => text.replace(/\x1b\[[0-9;]*m/g, "").replace(/\s*\n\s*/g, " ").trim();

// isNote reports whether text is a note, every line starting with #,
// which is added as prose rather than run.
const isNote = (text: string) => text.split("\n").every((l) => l.trimStart().startsWith("#"));

// echo writes what was entered to the transcript: a command after a
// prompt, a note dimmed, a block's lines after its prompt.
function echo(text: string) {
  const lines = text.split("\n");
  if (isNote(text)) {
    say(lines.map((l) => `\x1b[2;3m${l}\x1b[0m`).join("\n"));
    return;
  }
  const first = ps1 ? `${ps1}\x1b[0m` : "\x1b[1;32m$\x1b[0m ";
  const open = openBlock(lines[0]);
  const more = open ? `\x1b[1;34m${blockPrompt(open.info)}\x1b[0m` : ps2 ? `${ps2}\x1b[0m` : "\x1b[1;32m>\x1b[0m ";
  say(lines.map((l, i) => `${i ? more : first}${l}`).join("\n"));
}

// elapsed says how long a command has run for: tenths of a second for
// the first minute, then minutes and seconds, then hours. Whole seconds
// only when the system asks for less motion, as the clock ticks less.
export function elapsed(ms: number, tenths = true): string {
  const s = Math.floor(ms / 1000);
  if (s < 60) return tenths ? `${(Math.floor(ms / 100) / 10).toFixed(1)}s` : `${s}s`;
  const pad = (n: number) => String(n).padStart(2, "0");
  if (s < 3600) return `${Math.floor(s / 60)}m ${pad(s % 60)}s`;
  return `${Math.floor(s / 3600)}h ${pad(Math.floor(s / 60) % 60)}m ${pad(s % 60)}s`;
}

// While a command typed here runs, the prompt dims and the input gives
// its place to a clock of how long it has run, until it ends.
let clock = 0;

function startClock() {
  stopClock();
  const pane = $("history");
  const time = $("history-time");
  const start = performance.now();
  const calm = matchMedia("(prefers-reduced-motion: reduce)").matches;
  const tick = () => (time.textContent = elapsed(performance.now() - start, !calm));
  tick();
  pane.classList.add("running");
  $("history-timer").hidden = false;
  placeCursor();
  clock = window.setInterval(tick, calm ? 1000 : 100);
}

function stopClock() {
  clearInterval(clock);
  clock = 0;
  $("history").classList.remove("running");
  $("history-timer").hidden = true;
  placeCursor();
}

// submit runs entered, what the input held when enter was pressed. What
// was typed since stays in the input.
// here, as alt+enter sets, keeps a command with the directory the
// shell is in, as wd=, so running its block again runs it there.
async function submit(entered: string, here = false) {
  const text = entered.replace(/\n+$/, "");
  if (!text.trim() || !hooks.canRun()) return;
  if (typed[typed.length - 1] !== text) typed.push(text);
  at = typed.length;
  const box = input();
  box.value = box.value.startsWith(entered) ? box.value.slice(entered.length) : "";
  grow();
  echo(text);
  fitHistory();
  last = -1;
  const block = isBlock(text);
  if (!isNote(text) && !block) startClock();
  entering = true;
  try {
    await hooks.enter(async () => {
      try {
        await App.HistoryEnter(text, record, here);
        if (block) say("\x1b[2m(added to the end of the file; it hasn't run)\x1b[0m");
      } catch (err) {
        say(`\x1b[31m${message(err)}\x1b[0m`);
      }
    }, record || isNote(text) || block);
  } finally {
    entering = false;
    stopClock();
  }
  // A lone & at the end runs it as a background block, as Go decides.
  if (record && last < 0 && /(^|[^&|<>\\])&\s*$/.test(text)) say("\x1b[2m(running in the background; its output goes to its block when it ends)\x1b[0m");
  if (here && record && last >= 0) say("\x1b[2m(kept with this directory: run again, it runs here)\x1b[0m");
  const status = last >= 0 && record ? hooks.status(last) : undefined;
  // 128 + SIGTSTP, 20 on Linux and 18 on macOS, is the status of a
  // command ctrl+z stopped.
  if (status === 148 || status === 146) say("\x1b[2m(stopped: fg brings it back, bg runs it in the background, jobs lists them)\x1b[0m");
  else if (status) say(`\x1b[31m[exit ${status}]\x1b[0m`);
  await updatePrompt();
  input().focus();
}

// toggleRecord turns recording off or on, as the record button and
// View › Record History Commands do, and says which it is now.
export function toggleRecord() {
  setRecord(!record);
  hooks.say(record ? "History is recording: commands typed there are added to the file." : "History isn't recording: commands typed there run but aren't added to the file.");
}

// toggleFull has the pane fill the tab, or gives the document its
// place back, as its fill button and View › Fill Tab with History do.
export function toggleFull() {
  setFull(!full);
}

// pickEnvKey opens the env picker on the pane's bar, as View › Move
// History to Env… does, or says why there is none.
export function pickEnvKey() {
  const pick = $<HTMLSelectElement>("history-env");
  if (pick.hidden) {
    hooks.say(live ? "History has no other env to move to: the file names none." : "History moves between envs with Settings › Run › Interactive shell on.");
    return;
  }
  pick.focus();
  try {
    pick.showPicker();
  } catch {
    // Focused, the arrows pick one.
  }
}

// setRecord turns recording on or off: off, a command typed here runs,
// in the shell blocks run in, but isn't added to the file. A note or a
// block still is. It starts on, and closing the pane turns it on
// again. The button, the pane's tint and the input's placeholder show
// which it is, so the transcript isn't told.
function setRecord(on: boolean) {
  record = on;
  App.SetRecording(on).catch(() => {});
  const button = $("history-record");
  button.setAttribute("aria-pressed", String(on));
  button.title = on ? recordOnTitle : recordOffTitle;
  $("history").classList.toggle("unrecorded", !on);
  const box = input();
  box.placeholder = on ? "A command to run and add to the file, or # a note" : "A command to run, not added to the file, or # a note";
  if (inBlock(box.value) === null) box.setAttribute("aria-label", commandLabel());
}

const recordOnTitle = `Recording: commands typed here are added to the file. Click, or press ${keyHint("Mod-Shift-R")}, to stop recording`;
const recordOffTitle = `Not recording: commands typed here run but aren't added to the file. Click, or press ${keyHint("Mod-Shift-R")}, to record`;

// grow fits the input to its lines, up to a few. While they are a block
// being typed, its prompt takes PS1's place, so it is plain they are
// kept, not run.
function grow() {
  const box = input();
  box.rows = Math.min(6, Math.max(1, box.value.split("\n").length));
  const info = inBlock(box.value);
  const pane = $("history");
  if ((info !== null) !== pane.classList.contains("block")) {
    pane.classList.toggle("block", info !== null);
    box.setAttribute("aria-label", info !== null ? blockLabel : commandLabel());
  }
  if (info !== null) $("history-block-prompt").textContent = blockPrompt(info);
  placeCursor();
}

const commandLabel = () => (record ? "Command to run and add to the file, or a note starting with #" : "Command to run without adding it to the file, or a note starting with #");
const blockLabel = "Block to add to the file, without running it: a line of ``` ends it, ctrl+c drops it";

// The block cursor, for Settings › Look › History prompt focus set to
// the cursor, sits over the character at the caret, as a terminal's
// does, and blinks. A hidden copy of the input's text, laid out as the
// input lays it out, says where that character is.
let mirror: HTMLDivElement | null = null;
let composing = false;
let placed = "";

function placeCursor() {
  const box = input();
  const cursor = $("history-cursor");
  const show =
    document.documentElement.dataset.historyFocus === "cursor" &&
    document.activeElement === box &&
    document.hasFocus() &&
    !box.disabled &&
    !composing &&
    box.selectionStart === box.selectionEnd &&
    box.offsetParent !== null;
  cursor.hidden = !show;
  if (!show) {
    placed = "";
    return;
  }
  const css = getComputedStyle(box);
  if (!mirror) {
    mirror = document.createElement("div");
    mirror.setAttribute("aria-hidden", "true");
    mirror.style.cssText = "position:absolute;top:0;left:0;visibility:hidden;white-space:pre-wrap;overflow-wrap:break-word;padding:0;border:0";
    document.body.append(mirror);
  }
  mirror.style.font = css.font;
  mirror.style.lineHeight = css.lineHeight;
  mirror.style.letterSpacing = css.letterSpacing;
  mirror.style.tabSize = css.tabSize;
  mirror.style.width = `${box.clientWidth}px`;
  // The input's padding above its text moves the caret's line down.
  mirror.style.paddingTop = css.paddingTop;
  const at = box.selectionStart;
  const next = box.value.codePointAt(at);
  // The character under the block: the one at the caret, the
  // placeholder's first while the input is empty, or a space.
  let under = " ";
  if (next !== undefined && next !== 10) under = String.fromCodePoint(next);
  else if (!box.value && box.placeholder) under = String.fromCodePoint(box.placeholder.codePointAt(0)!);
  const mark = document.createElement("span");
  mark.style.display = "inline-block";
  mark.textContent = under === "\t" ? " " : under;
  mirror.replaceChildren(box.value.slice(0, at), mark);
  const left = box.offsetLeft + mark.offsetLeft - box.scrollLeft;
  const top = box.offsetTop + mark.offsetTop - box.scrollTop;
  cursor.style.font = css.font;
  cursor.style.left = `${left}px`;
  cursor.style.top = `${top}px`;
  cursor.style.width = `${mark.offsetWidth}px`;
  cursor.textContent = mark.textContent;
  // It stays solid while it moves, as a terminal's does, and blinks
  // once it stops.
  const where = `${left},${top},${under}`;
  if (where !== placed) {
    placed = where;
    cursor.style.animation = "none";
    void cursor.offsetWidth;
    cursor.style.animation = "";
  }
}

// recall puts entry at of typed in the input, or empties it past the end.
function recall(to: number) {
  at = Math.max(0, Math.min(typed.length, to));
  input().value = typed[at] ?? "";
  grow();
}

// commonPrefix is the longest start all of items share.
function commonPrefix(items: string[]): string {
  let p = items[0] ?? "";
  for (const it of items) {
    while (!it.startsWith(p)) p = p.slice(0, -1);
  }
  return p;
}

// list shows items in the transcript in columns, as a shell does when
// Tab can't pick one.
function list(items: string[]) {
  const most = 200;
  const shown = items.slice(0, most);
  const width = Math.max(...shown.map((s) => s.length)) + 2;
  const across = Math.max(1, Math.floor(ensureTerm().cols / width));
  const lines: string[] = [];
  for (let i = 0; i < shown.length; i += across) {
    lines.push(shown.slice(i, i + across).map((s) => s.padEnd(width)).join("").trimEnd());
  }
  if (items.length > most) lines.push(`\x1b[2m… and ${items.length - most} more\x1b[0m`);
  say(lines.join("\n"));
}

// complete completes the word before the cursor, as Tab does in a
// shell: it fills in as much as every choice shares, and lists the
// choices when that is nothing more.
async function complete() {
  const box = input();
  const before = box.value.slice(0, box.selectionStart);
  const line = before.slice(before.lastIndexOf("\n") + 1);
  if (line.trimStart().startsWith("#")) return;
  let c;
  try {
    c = await App.HistoryCompletions(before);
  } catch {
    return;
  }
  // Typing went on while the shell was asked.
  if (!box.value.startsWith(before) || box.selectionStart !== before.length) return;
  const items = c.items ?? [];
  if (!items.length) return;
  const start = before.length - c.word.length;
  if (items.length === 1) {
    const text = items[0].endsWith("/") ? items[0] : items[0] + " ";
    box.setRangeText(text, start, before.length, "end");
  } else {
    const common = commonPrefix(items);
    if (common.length > c.word.length) box.setRangeText(common, start, before.length, "end");
    else list(items);
  }
  grow();
}

async function onKey(e: KeyboardEvent) {
  const box = input();
  // The input keeps the keys, but with nothing of its own selected the
  // copy key copies what is selected in the transcript.
  if (copyKey(e) && box.selectionStart === box.selectionEnd && term?.hasSelection()) {
    e.preventDefault();
    return copyHistory();
  }
  // ctrl+c drops what is typed, as at a shell's prompt: a block partway
  // through, or a command not yet entered. On Linux it is the copy key
  // too, so text selected in the input is copied instead.
  if (e.ctrlKey && !e.metaKey && !e.altKey && !e.shiftKey && e.code === "KeyC" && box.selectionStart === box.selectionEnd && box.value) {
    e.preventDefault();
    echo(box.value + "^C");
    box.value = "";
    grow();
    return;
  }
  if (e.key === "Tab" && !e.shiftKey && !e.ctrlKey && !e.metaKey && !e.altKey) {
    // Tab completes, as in a shell, rather than leaving the input.
    e.preventDefault();
    return complete();
  }
  // enter runs a command where the shell is; alt+enter, as in mdsh -i,
  // runs it too and keeps it with that directory, so it runs there when
  // run again. shift+enter starts another line, whatever is typed.
  if (e.key === "Enter" && !e.shiftKey && !e.ctrlKey && !e.metaKey && !e.isComposing) {
    e.preventDefault();
    // An unfinished command, such as one ending in \ or inside quotes,
    // carries on to the next line.
    const entered = box.value;
    if (await App.HistoryComplete(entered).catch(() => true)) return submit(entered, e.altKey);
    box.setRangeText("\n", box.selectionStart, box.selectionEnd, "end");
    grow();
    return;
  }
  // The emacs keys of a shell's prompt: ctrl+a, ctrl+w, alt+b and the
  // rest, ctrl+p and ctrl+n for earlier commands.
  if (readlineKey(box, e, lineHooks)) {
    e.preventDefault();
    return;
  }
  const first = !box.value.slice(0, box.selectionStart).includes("\n");
  const last = !box.value.slice(box.selectionEnd).includes("\n");
  if (e.key === "ArrowUp" && first && earlier()) e.preventDefault();
  else if (e.key === "ArrowDown" && last && later()) e.preventDefault();
}

// earlier and later recall the command before or after the one shown,
// and report whether there was one.
function earlier(): boolean {
  if (at <= 0) return false;
  recall(at - 1);
  return true;
}
function later(): boolean {
  if (at >= typed.length) return false;
  recall(at + 1);
  return true;
}

const lineHooks = {
  prev: earlier,
  next: later,
  // ctrl+l clears the transcript, as it clears a terminal.
  clear: () => term?.clear(),
  // ctrl+d with nothing typed closes the pane, as it ends a shell.
  eof: () => hooks.toggle(),
};

// historyTerminal takes block i's terminal if it was typed here: what
// it shows goes to the transcript and what you type there goes to it.
// It returns false for a block that runs in its card.
export function historyTerminal(i: number, pane: string | undefined): boolean {
  if (pane !== "history") return false;
  const t = ensureTerm();
  block = last = i;
  t.options.disableStdin = false;
  t.options.cursorBlink = !matchMedia("(prefers-reduced-motion: reduce)").matches;
  t.focus();
  return true;
}

// historyWrite shows what block i wrote, if it runs here.
export function historyWrite(i: number, bytes: string | undefined): boolean {
  if (!term || i !== block) return false;
  if (!bytes) return true;
  term.write(decode(bytes));
  return true;
}

// historyEnd gives the input back once block i is done.
export function historyEnd(i: number): boolean {
  if (!term || i !== block) return false;
  block = -1;
  ctrlCSent = -1;
  term.options.disableStdin = !live;
  term.options.cursorBlink = live;
  // The keys come back to the input, not to the page: blurring the
  // transcript would leave them with the rendered view.
  if (term.element?.contains(document.activeElement)) input().focus();
  else term.blur();
  return true;
}

// historyStatus shows text in the bar while the pane is closed, as the
// toolbar does; with none, the bar says how to open the pane.
let said = "";
export function historyStatus(text: string) {
  said = text;
  const idle = "History: " + keyHint("Mod-Shift-H");
  $("history-status").textContent = text || ($<HTMLButtonElement>("history-stop").disabled ? idle : "running…");
}

// historyBusy disables the input while a run goes that the pane didn't
// start. A command entered here keeps it: disabling the focused input
// would drop the keys onto the page, and the rendered view, until the
// command ended.
export function historyBusy(on: boolean) {
  input().disabled = on && block === -1 && !entering;
  placeCursor();
  // A command typed at the live shell's prompt can be stopped too.
  if (live && liveRunning) on = true;
  $<HTMLButtonElement>("history-stop").disabled = !on;
  $<HTMLButtonElement>("history-restart").disabled = on;
  historyStatus(said);
  // A block may have changed the directory, or the prompt.
  if (!on) void updatePrompt();
}

export function initHistory(h: HistoryHooks) {
  hooks = h;
  const box = input();
  box.onkeydown = (e) => void onKey(e);
  box.oninput = grow;
  box.onfocus = box.onblur = box.onscroll = placeCursor;
  box.addEventListener("compositionstart", () => ((composing = true), placeCursor()));
  box.addEventListener("compositionend", () => ((composing = false), placeCursor()));
  document.addEventListener("selectionchange", placeCursor);
  window.addEventListener("focus", placeCursor);
  window.addEventListener("blur", placeCursor);
  window.addEventListener("resize", placeCursor);
  window.addEventListener("mdsh-look", placeCursor);
  $("history-grip").onpointerdown = dragGrip;
  $("history-grip").onkeydown = (e) => {
    const dir = e.key === "ArrowUp" ? 1 : e.key === "ArrowDown" ? -1 : 0;
    if (!dir) return;
    e.preventDefault();
    setRows(rows + dir);
  };
  $("history-toggle").onclick = () => hooks.toggle();
  $("history-full").onclick = () => setFull(!full);
  $("history-record").onclick = () => setRecord(!record);
  $("history-env").onchange = () => void pickEnv();
  // A command typed here gets ctrl+c, as in a terminal, so the shell
  // and what blocks set in it live on; anything else stops as Run ›
  // Stop does. So does pressing Stop again on the same command, for one
  // that ctrl+c doesn't end, or a shell that never says it ended: Run ›
  // Stop then offers to kill the shell.
  $("history-stop").onclick = () => {
    // Live, Stop sends the shell ctrl+c (see notebook.Stop).
    if (live || block === -1 || ctrlCSent === block) {
      ctrlCSent = -1;
      hooks.stop();
      return;
    }
    typeKeys("\x03");
    ctrlCSent = block;
    hooks.say("Sent ctrl+c. If the command doesn't stop, press Stop again.");
  };
  $("history-restart").onclick = async () => {
    if (!(await hooks.restart())) return;
    if (live) {
      // The shell's ending says so; the new one shows its prompt.
      await goLive();
      return;
    }
    if (term) say("\x1b[2m(The shells started again, so variables that blocks set are gone.)\x1b[0m");
    await updatePrompt();
  };
  // Clicking the closed bar opens it.
  $("history-status").onclick = () => hooks.toggle();
  historyStatus("");
  // A click anywhere in the open pane puts the keyboard in it: the
  // transcript, the lines of a prompt above the input, and the padding
  // around them, not only the transcript's lines. While a command typed
  // here runs, the keys go to the transcript, which sends them on.
  $("history").addEventListener("click", (e) => {
    if ($("history").classList.contains("closed")) return;
    const at = e.target as Element;
    if (at.closest("button, textarea, a, #history-grip")) return;
    // Dragging over the prompt's lines selects them; leave that be.
    if (!$("history-term").contains(at) && !document.getSelection()?.isCollapsed) return;
    if (block === -1 && !live) input().focus();
    else if (!$("history-term").contains(at)) term?.focus();
  });
  // Edit › Copy, or the copy key where the menu takes it first, copies
  // the transcript's selection while the keys are in the pane and the
  // input has none of its own.
  document.addEventListener("copy", (e) => {
    const box = input();
    const at = document.activeElement;
    if (!at || !$("history").contains(at) || (at === box && box.selectionStart !== box.selectionEnd)) return;
    const text = selected();
    if (!text || !e.clipboardData) return;
    e.preventDefault();
    e.clipboardData.setData("text/plain", text);
    const n = text.split("\n").length;
    hooks.say(`Copied ${n} ${n === 1 ? "line" : "lines"} from History`);
  });
}
