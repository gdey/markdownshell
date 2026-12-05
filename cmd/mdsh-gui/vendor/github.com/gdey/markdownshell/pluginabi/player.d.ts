// Types for a plugin's player: the messages between player.js and mdsh,
// for a player written in TypeScript. Compile it to player.js yourself
// (tsc, esbuild, anything); mdsh runs only the player.js you ship, by
// the hash it recorded at install. docs/plugins/writing.md, "A player",
// says what each message does.
//
// Every message, both ways, carries mdsh: 1. Post to mdsh with
//
//   parent.postMessage({ mdsh: 1, type: "ready" } satisfies ToMdsh, "*");
//
// and read what it sends with
//
//   addEventListener("message", (e: MessageEvent<FromMdsh>) => {
//     if (e.source !== parent || e.data?.mdsh !== 1) return;
//     ...
//   });

/** What render.wasm answered, and the block it drew. */
export interface Rendering {
  /** The type render.wasm answered with, such as "image/svg+xml". */
  type: string;
  /** The drawing: text for a text type, base64 for a PNG. */
  data: string;
  /** The same drawing for a dark look, if render.wasm gave one. */
  dark?: string;
  /** Texts the drawing offers to copy. */
  copies?: string[];
  /** The block's id, if it has one. */
  id?: string;
  /** The block's body: the fence's text. */
  body: string;
  /** The block's attributes, as written, less its id. */
  attrs: Record<string, string>;
  /**
   * The user's settings for the plugin, by name: every one its
   * plugin.toml declares, as the user set it or its default. A bool
   * setting is a boolean, an int one a number, a string or choice one
   * a string.
   */
  settings: Record<string, string | number | boolean>;
}

/**
 * The window's look. mdsh also sets it on the frame's root as CSS
 * variables, --mdsh-NAME for each colour and --mdsh-font,
 * --mdsh-font-code and --mdsh-size, before the player hears it.
 */
export interface Look {
  dark: boolean;
  /** The text face, as a CSS font-family. */
  font: string;
  /** The code face, as a CSS font-family. */
  code: string;
  /** The text size in px. */
  size: number;
  /**
   * The theme's colours, by name: bg, fg, muted, border, code-bg,
   * hover, accent, accent-fg, link, ok, bad, bad-fg, warn-bg,
   * warn-border, selection, term-bg, term-fg, syn-* and ansi-0 to
   * ansi-15. A name the theme doesn't set is missing.
   */
  colors: Record<string, string>;
}

/** What mdsh sends the player. */
export type FromMdsh =
  | { mdsh: 1; type: "init"; init: Rendering; look: Look }
  | ({ mdsh: 1; type: "look" } & Look)
  /** The item picked from the menu the player opened (mdsh's own players only). */
  | { mdsh: 1; type: "menu-pick"; id: string };

/** An item of a right-click menu: one the player acts on by id, or a line between. */
export type MenuItem = { id: string; label: string; disabled?: boolean } | { separator: true };

/** What the player may send mdsh. Anything else is dropped. */
export type ToMdsh =
  /** Send me init. Send it once the script is ready to hear it. */
  | { mdsh: 1; type: "ready" }
  /** Size the frame to px, up to 2000. */
  | { mdsh: 1; type: "height"; px: number }
  /** Copy text: straight away with clipboard allowed, else from a Copy button of mdsh's. */
  | { mdsh: 1; type: "copy"; text: string }
  /** Write these attributes on the block, those the manifest declares, with attrs allowed. "" takes one out. */
  | { mdsh: 1; type: "set-attrs"; attrs: Record<string, string | number> }
  /** Log one of the plugin's own events. */
  | { mdsh: 1; type: "event"; name: string; fields?: Record<string, string | number | boolean> }
  /** Say text to a screen reader. */
  | { mdsh: 1; type: "announce"; text: string }
  /**
   * Open a right-click menu of items at x, y in the frame, from the
   * player's contextmenu event; the pick comes back as menu-pick. Only
   * a player mdsh carries, with menu allowed, gets it, for now.
   */
  | { mdsh: 1; type: "menu"; x: number; y: number; items: MenuItem[] }
  /**
   * Take the focus back: honoured only when this frame is the same
   * fence drawn again in place of a frame that had the focus. Only a
   * player mdsh carries, with focus allowed, gets it, for now.
   */
  | { mdsh: 1; type: "focus" };
