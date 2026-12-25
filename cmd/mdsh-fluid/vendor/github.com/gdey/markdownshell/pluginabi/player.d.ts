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
  /** Set when the fence is a control the plugin draws: see Control. */
  control?: Control;
}

/**
 * A control's state, for a plugin that declares [[control]] in
 * plugin.toml: a fence someone fills in, whose value blocks run with
 * (docs/plugins/controls.md). mdsh keeps the value; the player draws it
 * and hands back what is typed or picked with set-value.
 */
export interface Control {
  /** The fence's language, as a plugin may draw more than one. */
  lang: string;
  /** The value: a body control's text, or a checked one's checked labels, one per line. */
  value: string;
  /** A checked control's options, parsed from its task list. */
  options?: { label: string; checked: boolean }[] | null;
  /** Marked nosave: the value lives in the session, not the file. */
  nosave: boolean;
  /** A block is running: set-value is refused until readonly {on: false}. */
  readonly: boolean;
  /** The user allowed control: without it, set-value is refused, so draw it read only. */
  edit: boolean;
  /** Why its var= binds nothing, if it doesn't. */
  problem?: string;
  /** A grow control's lines=: a number of lines, or "fit". */
  lines?: number | "fit";
  /** A grow control's line height, in px: lines= counts in it. */
  line?: number;
  /** The height its grip was dragged to, in lines, or 0. */
  height?: number;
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
  | { mdsh: 1; type: "menu-pick"; id: string }
  /** A control's value changed from outside: a copy of it, Undo, the source. */
  | { mdsh: 1; type: "value"; value: string; options: { label: string; checked: boolean }[] | null; body: string }
  /** A block started (on) or stopped running: a control can't be set while one runs. */
  | { mdsh: 1; type: "readonly"; on: boolean }
  /** A grow control's frame changed height: its grip moved, or the line height changed. */
  | { mdsh: 1; type: "size"; height: number; lines: number };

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
  | { mdsh: 1; type: "focus" }
  /**
   * Set this control's value, as typed or picked: its text, or the
   * labels checked, one per line, each one of its options. A control's
   * player only, with control allowed. On a grow control, height is
   * heard only with lines=fit.
   */
  | { mdsh: 1; type: "set-value"; value: string }
  /**
   * Check a checked control's options by position: one boolean for
   * each of its options, in order. Unlike set-value's labels, it tells
   * apart two options with the same label. A control's player only,
   * with control allowed.
   */
  | { mdsh: 1; type: "set-checks"; checked: boolean[] }
  /**
   * A shortcut the frame doesn't use, with ctrl, meta or alt, or
   * Escape: the window takes it as its own. A control's player only.
   */
  | { mdsh: 1; type: "key"; key: string; code?: string; mods: ("ctrl" | "meta" | "alt" | "shift")[] };
