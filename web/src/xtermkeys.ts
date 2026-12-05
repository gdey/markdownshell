// xterm.js keeps what is typed in a terminal in its hidden textarea
// while screenReaderMode is on, as the GUI's terminals have it, so a
// screen reader can read it out: Enter and ctrl+c empty it, and nothing
// else does. A key an input method takes (keyCode 229: macOS's press
// and hold, a dead key, a text replacement) has xterm send what the
// textarea gained, found by taking its old text out of its new. With
// the textarea's caret moved, as the arrow keys move it, or a letter
// replaced, the old text isn't in the new, and xterm sends the whole
// line typed so far again, in place of the key.
//
// forgetTyped empties the textarea as each key goes down, before xterm
// looks at it, so it holds at most the key just typed: what an input
// method makes of it is all that can be sent. Keys in the midst of a
// composition leave it be, since the composition is in it.

import type { Terminal } from "@xterm/xterm";

// forgetTyped has term's textarea emptied at each key, from now on.
// term must be open.
export function forgetTyped(term: Terminal) {
  const host = term.element;
  const box = term.textarea;
  if (host && box) emptyAtKeys(host, box);
}

// emptyAtKeys empties box as a key goes down in host, which holds it,
// unless the key is part of a composition. It listens on host as the
// event comes down to box, before xterm's own listener on box.
export function emptyAtKeys(host: EventTarget, box: { value: string }) {
  host.addEventListener(
    "keydown",
    (e) => {
      if (!(e as KeyboardEvent).isComposing) box.value = "";
    },
    true,
  );
}
