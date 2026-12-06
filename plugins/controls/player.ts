// The controls plugin's player, for a frame: page.ts's drawing, wired
// to the bridge with postMessage. mdsh draws its own copy in the page,
// with no frame; this is for a copy installed as any other plugin is,
// and so that the plugin is a whole one. go generate in cmd/mdsh-gui
// builds it into player.js.

import type { FromMdsh, ToMdsh } from "../../pluginabi/player";
import { type Drawn, draw } from "./page";

const send = (m: ToMdsh) => parent.postMessage(m, "*");

let drawn: Drawn | null = null;

// The window's shortcuts, which a frame would keep, go to it.
addEventListener("keydown", (e) => {
  if (!(e.metaKey || e.ctrlKey || e.altKey || e.key === "Escape")) return;
  const t = e.target as HTMLElement;
  if ((e.metaKey || e.ctrlKey) && ["a", "c", "v", "x", "z"].includes(e.key.toLowerCase()) && /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName)) return;
  const mods = (["meta", "ctrl", "alt", "shift"] as const).filter((m) => e[(m + "Key") as "metaKey"]);
  send({ mdsh: 1, type: "key", key: e.key, code: e.code, mods });
});

addEventListener("message", (e: MessageEvent<FromMdsh>) => {
  if (e.source !== parent || e.data?.mdsh !== 1) return;
  const m = e.data;
  switch (m.type) {
    case "init": {
      const c = m.init.control;
      if (!c) return;
      drawn = draw({ id: m.init.id ?? "", attrs: m.init.attrs ?? {}, control: c }, send);
      document.body.replaceChildren(drawn.el);
      if (c.problem) document.body.append(Object.assign(document.createElement("p"), { className: "problem", textContent: c.problem }));
      return;
    }
    case "look":
      return;
    default:
      drawn?.take(m);
  }
});

send({ mdsh: 1, type: "ready" });
