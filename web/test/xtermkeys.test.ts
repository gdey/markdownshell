// A terminal's textarea is emptied as each key goes down, so an input
// method's key can't have xterm send the line typed so far again, and
// left be in the midst of a composition.

import { emptyAtKeys } from "../src/xtermkeys.js";

function fail(msg: string): never {
  console.error(msg);
  (globalThis as unknown as { process: { exit(n: number): void } }).process.exit(1);
  throw new Error(msg);
}

function key(composing: boolean): Event {
  const e = new Event("keydown");
  Object.defineProperty(e, "isComposing", { value: composing });
  return e;
}

const host = new EventTarget();
const box = { value: "echo hi" };
emptyAtKeys(host, box);

host.dispatchEvent(key(true));
if (box.value !== "echo hi") fail(`a key in a composition emptied the textarea: ${JSON.stringify(box.value)}`);

host.dispatchEvent(key(false));
if (box.value !== "") fail(`a key left the textarea holding ${JSON.stringify(box.value)}`);

// Other events leave it be.
box.value = "x";
host.dispatchEvent(new Event("keyup"));
if (box.value !== "x") fail(`keyup emptied the textarea`);
