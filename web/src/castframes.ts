// The cast player's frames: a recording played through a terminal that
// isn't shown, to find termrec's frames and the text each offers to
// copy. It uses nothing of the window's, so the cast plugin's player
// (plugins/cast) builds from it too.

import { type IMarker, Terminal } from "@xterm/xterm";
import type { Cast } from "./castparse.js";
import { copyMark } from "./copyable.js";

// step is the shortest time between frames, and maxDelay caps how long
// playback waits on one, as the GIF does.
export const step = 0.1;
export const maxDelay = 2;

// A frame is the screen once events[0..upto) are written, at time at.
// copies are the texts it offers to copy (see copyable.ts).
export type Frame = { at: number; upto: number; copies: Copy[] };
// A Copy is text a frame offers to copy: a region the program bracketed
// with OSC 1337 CopyToClipboard and EndCopy, while it is on the screen,
// with the row and column it ends at; or, with row -1, the last text
// the program sent with OSC 52, which isn't shown.
export type Copy = { text: string; row: number; col: number };
// used is how many rows, from the top, any frame shows something on.
// A Scan is the frames found so far, and those to tell of each.
export type Scan = { frames: Frame[]; seen: Set<() => void> };
export type Loaded = { text: string; cast: Cast; frames: Frame[]; used: number };

// mouseModes are the DEC private modes that turn on mouse reporting,
// and the encodings that go with them.
const mouseModes = new Set([9, 1000, 1001, 1002, 1003, 1005, 1006, 1015, 1016]);

// ignoreMouseModes keeps a recording that turned on mouse reporting, as
// a full-screen program does, from taking the player's mouse: a drag
// over the screen selects text, as in any other recording.
export function ignoreMouseModes(t: Terminal) {
  t.parser.registerCsiHandler({ prefix: "?", final: "h" }, (params) => {
    const modes = params.map((p) => (Array.isArray(p) ? p[0] : p));
    if (!modes.some((m) => mouseModes.has(m))) return false;
    if (modes.every((m) => mouseModes.has(m))) return true;
    // Mixed with other modes: let them through, then turn reporting off.
    t.write("\x1b[?9l\x1b[?1000l\x1b[?1002l\x1b[?1003l");
    return false;
  });
}

export const write = (t: Terminal, data: string) => new Promise<void>((done) => t.write(data, done));

// cursorShown follows DECTCEM through data, as vt10x does, since xterm
// doesn't say whether the cursor is hidden.
export function cursorShown(data: string, shown: boolean): boolean {
  const on = data.lastIndexOf("\x1b[?25h");
  const off = data.lastIndexOf("\x1b[?25l");
  if (on < 0 && off < 0) return shown;
  return on > off;
}

// A Screens tells whether what t shows changed since it last looked:
// each cell as numbers (its character, colors, bold and inverse), and
// the cursor's place while it shows, compared with the last look. It
// keeps two arrays and swaps them, rather than a string per look, since
// a recording can be looked at tens of thousands of times as its frames
// are found.
export class Screens {
  private now: Int32Array;
  private before: Int32Array;
  private wideBefore = ""; // cells of more than one code unit, as text
  private any = false;

  constructor(private t: Terminal) {
    const n = t.cols * t.rows * 4 + 3;
    this.now = new Int32Array(n);
    this.before = new Int32Array(n);
  }

  // changed reports whether the screen differs from the last look.
  changed(cursor: boolean): boolean {
    const t = this.t;
    const b = t.buffer.active;
    const a = this.now;
    let cell = b.getNullCell();
    let k = 0;
    let wide = "";
    for (let y = 0; y < t.rows; y++) {
      const line = b.getLine(b.baseY + y);
      for (let x = 0; x < t.cols; x++) {
        if (!line) {
          a[k++] = -2;
          a[k++] = a[k++] = a[k++] = 0;
          continue;
        }
        cell = line.getCell(x, cell) ?? cell;
        const c = cell.getChars();
        a[k++] = c.length === 1 ? c.charCodeAt(0) : c ? -1 : 32;
        if (c.length > 1) wide += `${y},${x},${c}\u0000`;
        a[k++] = cell.getFgColorMode() | (cell.getBgColorMode() << 8) | (cell.isBold() ? 1 << 16 : 0) | (cell.isInverse() ? 1 << 17 : 0);
        a[k++] = cell.getFgColor();
        a[k++] = cell.getBgColor();
      }
    }
    a[k++] = cursor ? 1 : 0;
    a[k++] = cursor ? b.cursorX : 0;
    a[k++] = cursor ? b.cursorY : 0;
    let same = this.any && wide === this.wideBefore;
    for (let i = 0; same && i < a.length; i++) same = a[i] === this.before[i];
    this.now = this.before;
    this.before = a;
    this.wideBefore = wide;
    this.any = true;
    return !same;
  }
}

// usedRows is how many rows, from the top, t shows text or the cursor
// on.
export function usedRows(t: Terminal, cursor: boolean): number {
  const b = t.buffer.active;
  let used = cursor ? b.cursorY + 1 : 0;
  for (let y = t.rows - 1; y >= used; y--) {
    if (b.getLine(b.baseY + y)?.translateToString(true).trim()) return y + 1;
  }
  return used;
}

// rangeText is the text t shows from row y0, column x0, to row y1,
// column x1, buffer lines both: a wrapped line goes on without a line
// break, and spaces end no line but the last.
export function rangeText(t: Terminal, y0: number, x0: number, y1: number, x1: number): string {
  const b = t.buffer.active;
  let s = "";
  for (let y = y0; y <= y1; y++) {
    const line = b.getLine(y);
    if (!line) return "";
    if (y > y0 && !line.isWrapped) s += "\n";
    s += y < y1 ? line.translateToString(!b.getLine(y + 1)?.isWrapped, y === y0 ? x0 : 0) : line.translateToString(false, y === y0 ? x0 : 0, x1);
  }
  return s;
}

// A region is a copyable region the program wrote: where it starts, by
// a marker that follows its line as the screen scrolls, how many lines
// on it ends, and its text.
type Region = { marker: IMarker; x0: number; lines: number; x1: number; text: string };

// watchCopies follows the texts a recording offers to copy as t plays
// it, and returns what the screen offers now.
function watchCopies(t: Terminal): () => Copy[] {
  const regions: Region[] = [];
  let open: { marker: IMarker; x: number } | null = null;
  let offered = "";
  t.parser.registerOscHandler(1337, (data) => {
    const mark = copyMark("1337;" + data);
    if (!mark) return false;
    const b = t.buffer.active;
    if (mark.kind === "open") {
      open?.marker.dispose();
      const marker = t.registerMarker(0);
      open = marker ? { marker, x: b.cursorX } : null;
    } else if (mark.kind === "close" && open) {
      const y0 = open.marker.line;
      const y1 = b.baseY + b.cursorY;
      const text = y0 < 0 ? "" : rangeText(t, y0, open.x, y1, b.cursorX);
      if (text.trim()) regions.push({ marker: open.marker, x0: open.x, lines: y1 - y0, x1: b.cursorX, text });
      else open.marker.dispose();
      open = null;
    }
    return true;
  });
  t.parser.registerOscHandler(52, (data) => {
    const mark = copyMark("52;" + data);
    if (mark?.kind === "text") offered = mark.text;
    return true;
  });
  return () => {
    const b = t.buffer.active;
    const out: Copy[] = [];
    for (const r of regions) {
      if (r.marker.isDisposed) continue;
      const y0 = r.marker.line;
      // Shown while the screen still has its text where it was written.
      if (rangeText(t, y0, r.x0, y0 + r.lines, r.x1) === r.text) out.push({ text: r.text, row: y0 + r.lines - b.baseY, col: r.x1 });
    }
    if (offered) out.push({ text: offered, row: -1, col: 0 });
    return out;
  };
}

export const sameCopies = (a: Copy[], b: Copy[]) => a.length === b.length && a.every((c, i) => c.text === b[i].text && c.row === b[i].row && c.col === b[i].col);

// frames plays cast through a terminal that isn't shown, and returns its
// frames and how many rows they use. scan.frames grows as they are
// found, and scan.seen is told of each, so a player can show the frame
// it wants before the rest are found.
export async function frames(cast: Cast, scan: Scan): Promise<{ frames: Frame[]; used: number }> {
  const t = new Terminal({ cols: cast.cols, rows: cast.rows, scrollback: 0, allowProposedApi: true });
  const copies = watchCopies(t);
  const out = scan.frames;
  const ev = cast.events;
  const screens = new Screens(t);
  let cursor = true;
  let used = 1;
  // Every event is queued at once, and each is looked at in its write's
  // callback, which xterm calls as soon as that event is parsed and
  // before it parses the next. Awaiting each write instead costs a turn
  // of the event loop, a few ms, and a recording can hold tens of
  // thousands of tiny writes.
  const take = (i: number) => {
    cursor = cursorShown(ev[i][1], cursor);
    if (i + 1 < ev.length && out.length && ev[i + 1][0] - out[out.length - 1].at < step) return;
    if (!screens.changed(cursor) && out.length) {
      // Text offered to copy with nothing new shown, as OSC 52 is,
      // makes no frame of its own, so the frame numbers stay
      // termrec's; the frame shown offers it.
      const now = copies();
      const prev = out[out.length - 1];
      if (!sameCopies(now, prev.copies)) prev.copies = now;
      return;
    }
    out.push({ at: ev[i][0], upto: i + 1, copies: copies() });
    used = Math.max(used, usedRows(t, cursor));
    for (const f of scan.seen) f();
  };
  try {
    await new Promise<void>((done, fail) => {
      if (!ev.length) return done();
      for (let i = 0; i < ev.length; i++) {
        t.write(ev[i][1], () => {
          try {
            take(i);
          } catch (err) {
            fail(err);
          }
          if (i === ev.length - 1) done();
        });
      }
    });
  } finally {
    t.dispose();
  }
  return { frames: out, used };
}


export function clock(s: number): string {
  const m = Math.floor(s / 60);
  return m + ":" + (s - 60 * m).toFixed(1).padStart(4, "0");
}

// plain is terminal text as it goes on the clipboard: no trailing spaces
// on a line, and no blank lines at the end.
export const plain = (text: string) => text.replace(/[ \t]+$/gm, "").replace(/\n+$/, "");

// screenText is what t shows, as plain text.
export function screenText(t: Terminal): string {
  const b = t.buffer.active;
  const lines: string[] = [];
  for (let y = 0; y < t.rows; y++) lines.push(b.getLine(b.baseY + y)?.translateToString(true) ?? "");
  return plain(lines.join("\n"));
}

// lines says how many lines text is.
export function lines(text: string): string {
  const n = text.split("\n").length;
  return `${n} ${n === 1 ? "line" : "lines"}`;
}

