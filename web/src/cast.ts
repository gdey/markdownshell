// Recordings. A tty block's output is an asciinema cast (asciicast v2),
// which Go links as an image, as it does a linked .cast file and a cast
// fence no plugin draws. enableCasts plays each in the player of the
// plugin that draws cast fences (the bundled cast plugin, unless the
// user put another in its place), in the same sandboxed frame as that
// plugin's fences: where its head is left is written to the file as
// frame=N, and on a tty block's output the player offers to swap the
// recording in the file for a frame's text or a GIF. With no player
// allowed to run, a recording shows a still frame, frame=N or the
// last, drawn by Go. The cast is read from the window's own asset
// server, or from its data: URI, never the network.

import { App } from "./api.js";
import { el } from "./dom.js";
import { type PlayerInfo, playerFrame, wirePlayers } from "./player.js";

const castMIME = "application/x-asciicast";

// isCast reports whether src, an image's src, is a cast.
export function isCast(src: string): boolean {
  if (src.startsWith("data:")) return src.startsWith("data:" + castMIME);
  try {
    return new URL(src, location.href).pathname.toLowerCase().endsWith(".cast");
  } catch {
    return false;
  }
}

async function readCast(src: string): Promise<string> {
  if (!src.startsWith("data:")) {
    const r = await fetch(src);
    if (!r.ok) throw new Error(r.status + " " + r.statusText);
    return r.text();
  }
  const comma = src.indexOf(",");
  const meta = src.slice(5, comma < 0 ? src.length : comma);
  const payload = comma < 0 ? "" : src.slice(comma + 1);
  if (!meta.endsWith(";base64")) return decodeURIComponent(payload);
  const raw = atob(payload);
  const bytes = new Uint8Array(raw.length);
  for (let i = 0; i < raw.length; i++) bytes[i] = raw.charCodeAt(i);
  return new TextDecoder().decode(bytes);
}

// texts keeps casts already read, by src, which carries the file's
// modification time, so drawing the cells again doesn't read them again.
const texts = new Map<string, Promise<string>>();

function load(src: string): Promise<string> {
  const key = src.split("#")[0];
  let p = texts.get(key);
  if (!p) {
    p = readCast(key);
    p.catch(() => texts.delete(key));
    texts.set(key, p);
  }
  return p;
}

// CastOptions says where e's players open and how they keep where they
// were left.
export type CastOptions = {
  // frame is the frame to open at, counting from 1, over the link's
  // #frame=N.
  frame?: number;
  // save writes where the player was left to the file: frame, counting
  // from 1, or 0 for the last. body is the recording, for a cast fence.
  save?: (frame: number, body: string) => void;
  // replace, for a tty block's output, swaps the recording in the file
  // for the text of frame, counting from 1, or for an animated GIF of it.
  // The player then offers both.
  replace?: (as: "text" | "gif", frame: number) => void;
};

// player is the player recordings play in, asked once a draw: the
// user's choices in Settings › Plugins change it.
let player: Promise<PlayerInfo | null> | null = null;
let asked = 0;

function castPlayer(): Promise<PlayerInfo | null> {
  // A draw asks once; a draw a moment later, after a change in
  // Settings, asks again.
  if (!player || Date.now() - asked > 1000) {
    asked = Date.now();
    player = App.CastPlayer().catch(() => null);
  }
  return player;
}

// enableCasts swaps each cast image in e for a player, or a still frame.
export function enableCasts(e: HTMLElement, opts: CastOptions = {}) {
  const imgs = [...e.querySelectorAll<HTMLImageElement>("img")].filter((img) => isCast(img.getAttribute("src") ?? ""));
  if (!imgs.length) return;
  const info = castPlayer();
  for (const img of imgs) void swap(img, info, opts, e);
}

async function swap(img: HTMLImageElement, info: Promise<PlayerInfo | null>, opts: CastOptions, root: HTMLElement) {
  const src = img.getAttribute("src") ?? "";
  // A cast fence's recording is its code.
  const fence = img.closest('figure.diagram[data-lang="cast"]')?.querySelector("pre")?.textContent ?? "";
  const frame = opts.frame ?? Number(/#frame=(\d+)/.exec(src)?.[1] ?? 0);
  const label = img.alt && img.alt !== "recording" ? "Recording: " + img.alt : "Recording";
  const box = el("div", { className: "cast-host" });
  box.setAttribute("aria-label", label);
  img.replaceWith(box);
  let body: string;
  try {
    body = fence || (await load(src));
  } catch (err) {
    box.append(el("p", { className: "diagram-note" }, "can't play the recording: " + (err instanceof Error ? err.message : String(err))));
    return;
  }
  const p = await info;
  if (!p) {
    try {
      box.append(el("img", { className: "cast-still", alt: label, src: await App.CastStill(body, frame) }));
    } catch (err) {
      box.append(el("p", { className: "diagram-note" }, "can't show the recording: " + (err instanceof Error ? err.message : String(err))));
    }
    return;
  }
  const attrs: Record<string, string> = frame > 0 ? { frame: String(frame) } : {};
  const f = playerFrame(p, "cast", label + ", played by " + p.plugin, { type: "", data: "", body, attrs, settings: p.settings ?? {} }, {
    setAttrs: (a) => {
      if (!("frame" in a)) return;
      const n = Number(a.frame) || 0;
      opts.save?.(n, fence);
    },
    replace: opts.replace,
  });
  box.append(f);
  wirePlayers(root);
}
