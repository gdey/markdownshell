// Small helpers for building the page.

export const $ = <T extends HTMLElement = HTMLElement>(id: string): T => {
  const e = document.getElementById(id);
  if (!e) throw new Error("no #" + id);
  return e as T;
};

type Props<K extends keyof HTMLElementTagNameMap> = Partial<Omit<HTMLElementTagNameMap[K], "style">>;

export function el<K extends keyof HTMLElementTagNameMap>(tag: K, props: Props<K> = {}, ...children: (Node | string)[]): HTMLElementTagNameMap[K] {
  const e = Object.assign(document.createElement(tag), props);
  e.append(...children);
  return e;
}

export const icons = {
  play: '<path d="M4 2.5v11l9-5.5z"/>',
  // The cast player's pause and frame steps.
  pause: '<rect x="3.5" y="2.5" width="3" height="11"/><rect x="9.5" y="2.5" width="3" height="11"/>',
  stepBack: '<rect x="2.5" y="2.5" width="2" height="11"/><path d="M13 2.5v11L5.5 8z"/>',
  stepForward: '<path d="M3 2.5v11L10.5 8z"/><rect x="11.5" y="2.5" width="2" height="11"/>',
  runFrom: '<path d="M2.5 2.5v11l8-5.5z"/><rect x="11.5" y="2.5" width="2" height="11"/>',
  stop: '<rect x="3.5" y="3.5" width="9" height="9" rx="1"/>',
  pencil: '<path d="M11.1 1.9a1.5 1.5 0 0 1 2.1 0l.9.9a1.5 1.5 0 0 1 0 2.1L5.6 13.4 2 14l.6-3.6z"/>',
  sliders: '<rect x="2" y="3.3" width="12" height="1.4"/><rect x="2" y="7.3" width="12" height="1.4"/><rect x="2" y="11.3" width="12" height="1.4"/><circle cx="5" cy="4" r="1.8"/><circle cx="11" cy="8" r="1.8"/><circle cx="7" cy="12" r="1.8"/>',
  trash: '<path d="M6 1.5h4l.5 1H14v1.4H2V2.5h3.5zM3.2 5h9.6l-.7 9.5H3.9zm2.3 1.6.3 6.4h1.2l-.2-6.4zm3.8 0-.2 6.4h1.2l.3-6.4z"/>',
  // A folder's settings, on the start screen.
  gear:
    '<circle cx="8" cy="8" r="3.7" fill="none" stroke="currentColor" stroke-width="2.2"/>' +
    [0, 45, 90, 135, 180, 225, 270, 315].map((a) => `<rect x="6.9" y="0.8" width="2.2" height="3.4" rx="0.5" transform="rotate(${a} 8 8)"/>`).join(""),
  // Choose Folder…, on the start screen.
  folder: '<path d="M1.5 3h5l1.5 1.5h6.5v9h-13zm1.4 1.4v7.7h10.2V5.9H7.4L5.9 4.4z"/>',
  // Pins a file to the top of the start screen.
  pin: '<path d="M5.2 1.5h5.6v1.4l-1 .7v3.3l2.5 2.4v1.4H8.7v3.6L8 15.5l-.7-1.2v-3.6H3.7V9.3l2.5-2.4V3.6l-1-.7z"/>',
  info: '<circle cx="8" cy="8" r="6.5" fill="none" stroke="currentColor" stroke-width="1.3"/><rect x="7.3" y="7" width="1.4" height="4.5"/><rect x="7.3" y="4.4" width="1.4" height="1.4"/>',
  // The markdown bar, the outline drawer and the view switch.
  heading: '<path d="M3 2.5h1.6v4.7h6.8V2.5H13v11h-1.6V8.7H4.6v4.8H3z"/>',
  bold: '<path d="M4 2.5h4.6c2 0 3.2 1 3.2 2.7 0 1-.6 1.9-1.5 2.2 1.2.3 2 1.3 2 2.6 0 2-1.4 3.5-3.6 3.5H4zm1.8 1.5v3h2.6c1 0 1.6-.6 1.6-1.5S9.4 4 8.4 4zm0 4.5V12h2.9c1.1 0 1.8-.7 1.8-1.8s-.7-1.7-1.8-1.7z"/>',
  italic: '<path d="M6.5 2.5h6v1.5h-2.3l-2.4 8h2.2v1.5h-6V12h2.3l2.4-8H6.5z"/>',
  code: '<path d="M5.4 4.2 6.5 5.3 3.8 8l2.7 2.7-1.1 1.1L1.6 8zm5.2 0L14.4 8l-3.8 3.8-1.1-1.1L12.2 8 9.5 5.3z"/>',
  link: '<path d="M7.2 9.9 6.1 11a2.3 2.3 0 0 1-3.2-3.2l2-2a2.3 2.3 0 0 1 3.2 0l.5.5 1-1-.5-.5a3.7 3.7 0 0 0-5.2 0l-2 2A3.7 3.7 0 0 0 7.1 12l1.1-1.1zm1.6-3.8L9.9 5a2.3 2.3 0 0 1 3.2 3.2l-2 2a2.3 2.3 0 0 1-3.2 0l-.5-.5-1 1 .5.5a3.7 3.7 0 0 0 5.2 0l2-2A3.7 3.7 0 0 0 8.9 4l-1.1 1.1z"/>',
  text: '<path d="M2 3.5h12v1.4H2zm0 3.8h12v1.4H2zm0 3.8h8v1.4H2z"/>',
  image: '<path d="M2 3h12v10H2zm1.4 1.4v6.2l2.8-2.9 2.2 2.2 1.5-1.4 2.7 2.6V4.4zm7.1 1.1a1.2 1.2 0 1 1 0 2.4 1.2 1.2 0 0 1 0-2.4z"/>',
  ul: '<circle cx="2.8" cy="4" r="1.2"/><circle cx="2.8" cy="8" r="1.2"/><circle cx="2.8" cy="12" r="1.2"/><rect x="5.5" y="3.3" width="9" height="1.4"/><rect x="5.5" y="7.3" width="9" height="1.4"/><rect x="5.5" y="11.3" width="9" height="1.4"/>',
  ol: '<path d="M2.2 2.5h1.2v3.3h-1V3.6h-.6zm-.4 6.1c0-.8.6-1.3 1.3-1.3s1.3.5 1.3 1.2c0 .5-.3.8-.7 1.1l-.6.5h1.3v.9H1.8v-.8l1.3-1.1c.2-.2.3-.3.3-.5s-.1-.3-.3-.3-.3.1-.3.4z"/><rect x="5.5" y="3.3" width="9" height="1.4"/><rect x="5.5" y="7.3" width="9" height="1.4"/><rect x="5.5" y="11.3" width="9" height="1.4"/>',
  task: '<path d="M1.5 2.5h4v4h-4zm1.2 1.2v1.6h1.6V3.7zM1.5 9.5h4v4h-4zm.6 1.4.8-.8.7.7 1.4-1.4.8.8-2.2 2.2z"/><rect x="7" y="3.8" width="7.5" height="1.4"/><rect x="7" y="10.8" width="7.5" height="1.4"/>',
  quote: '<path d="M2 3h1.5v10H2zm3.5 1h8.5v1.4H5.5zm0 3.3h8.5v1.4H5.5zm0 3.3h6v1.4h-6z"/>',
  table: '<path d="M1.5 2.5h13v11h-13zm1.4 1.4v2.2h4.4V3.9zm5.8 0v2.2h4.4V3.9zM2.9 7.5v4.6h4.4V7.5zm5.8 0v4.6h4.4V7.5z"/>',
  fence: '<path d="M2 2.5h12v11H2zm1.4 1.4v8.2h9.2V3.9zm1.4 1.5 2.3 2.3-2.3 2.3-.9-.9 1.4-1.4-1.4-1.4zm3 3.7h3.4v1.2H7.8z"/>',
  // Copy as curl, on an http block: a prompt in a window.
  curl: '<path d="M1.5 2.5h13v11h-13zm1.4 1.4v8.2h10.2V3.9zM4.2 5.3l.9-.9 3 3-3 3-.9-.9 2.1-2.1zm4 4.5h3.6V11H8.2z"/>',
  mdsh: '<path d="M2 2.5h12v11H2zm1.4 1.4v8.2h9.2V3.9zM6 5.5l4.5 2.5L6 10.5z"/>',
  // The outline's marks for a textbox and a choice.
  textbox: '<path d="M1.5 4.5h13v7h-13zm1.4 1.4v4.2h10.2V5.9zM4 6.8h1.2v2.4H4z"/>',
  choice: '<circle cx="3.5" cy="4.5" r="2" fill="none" stroke="currentColor" stroke-width="1.2"/><circle cx="3.5" cy="11.5" r="2"/><rect x="7" y="3.8" width="7.5" height="1.4"/><rect x="7" y="10.8" width="7.5" height="1.4"/>',
  sidebar: '<path d="M1.5 2.5h13v11h-13zm1.4 1.4v8.2h3.2V3.9zm4.6 0v8.2h5.6V3.9z"/>',
  // A fold: open points down, and CSS turns it right when closed.
  lines: '<path d="M12.5 3H6.8a2.3 2.3 0 0 0-2.3 2.3v5.4A2.3 2.3 0 0 0 6.8 13h5.7" fill="none" stroke="currentColor" stroke-width="1.6"/><circle cx="12.5" cy="13" r="1.9"/>',
  chevron: '<path d="M3.7 5.6 8 9.9l4.3-4.3 1 1L8 11.9 2.7 6.6z"/>',
  rendered: '<path d="M3.5 1.5h6l3.5 3.5v9.5h-9.5zm1.4 1.4v10.2h6.7V6H8.5V2.9z"/>',
  // Two sheets, the front one copied from the back one.
  camera: '<path d="M5.6 2.5h4.8l1 1.8h2.6v9.2H2V4.3h2.6zM8 5.8a2.8 2.8 0 1 0 0 5.6 2.8 2.8 0 0 0 0-5.6zm0 1.4a1.4 1.4 0 1 1 0 2.8 1.4 1.4 0 0 1 0-2.8z"/>',
  // Show and hide a secret.
  eye: '<path d="M8 3.5c3.2 0 5.6 2.2 6.8 4.5-1.2 2.3-3.6 4.5-6.8 4.5S2.4 10.3 1.2 8C2.4 5.7 4.8 3.5 8 3.5zm0 1.4C5.7 4.9 3.9 6.3 2.8 8c1.1 1.7 2.9 3.1 5.2 3.1s4.1-1.4 5.2-3.1C12.1 6.3 10.3 4.9 8 4.9zm0 1.2a1.9 1.9 0 1 1 0 3.8 1.9 1.9 0 0 1 0-3.8z"/>',
  eyeOff: '<path d="M2.3 1.3 14.7 13.7l-1 1-2.3-2.3c-1 .5-2.2.8-3.4.8-3.2 0-5.6-2.2-6.8-4.5.6-1.2 1.6-2.4 2.8-3.3L1.3 2.3zm2.7 4.6C4 6.5 3.3 7.2 2.8 8c1.1 1.7 2.9 3.1 5.2 3.1.8 0 1.6-.2 2.3-.5L9.2 9.5A1.9 1.9 0 0 1 6.5 6.8zM8 3.5c3.2 0 5.6 2.2 6.8 4.5-.5 1-1.2 1.9-2 2.7l-1-1c.5-.5 1-1.1 1.4-1.7C12.1 6.3 10.3 4.9 8 4.9c-.4 0-.8 0-1.2.1L5.6 3.9c.8-.3 1.6-.4 2.4-.4z"/>',
  // Clear earlier runs: the sheets of earlier runs behind, crossed out.
  clearEarlier: '<path d="M1.5 2h8v1.4H2.9v7.1H1.5z"/><path d="M4 4.5h8v1.4H5.4v4.1H4z"/><path d="M8.2 8.3l1-1 2 2 2-2 1 1-2 2 2 2-1 1-2-2-2 2-1-1 2-2z"/>',
  copy: '<path d="M2 1.5h8v2H8.6v-.6H3.4v8.2H4v1.4H2z"/><path d="M5.5 5h8.5v9.5H5.5zm1.4 1.4v6.7h5.7V6.4z"/>',
};

export function svg(path: string): SVGSVGElement {
  const s = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  s.setAttribute("viewBox", "0 0 16 16");
  s.setAttribute("aria-hidden", "true");
  s.innerHTML = path;
  return s;
}

export function iconButton(icon: keyof typeof icons, title: string, onclick: (e: MouseEvent) => void): HTMLButtonElement {
  const b = el("button", { className: "icon", title }, svg(icons[icon]));
  b.onclick = (e) => {
    e.stopPropagation();
    onclick(e);
  };
  b.setAttribute("aria-label", title);
  return b;
}

// announce says text to a screen reader, through the page's live
// region, without showing it. The same text twice is said twice.
let announceTimer = 0;
export function announce(text: string) {
  const live = document.getElementById("announce");
  if (!live) return;
  clearTimeout(announceTimer);
  live.textContent = "";
  announceTimer = window.setTimeout(() => (live.textContent = text), 50);
}

// scrollBehavior is smooth, unless the system asks for less motion.
export function scrollBehavior(): ScrollBehavior {
  return matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth";
}

// keyActivates makes a key on an element that acts as a button, such as
// a fold summary, act as a click does: enter or space.
export function keyActivates(e: KeyboardEvent): boolean {
  if (e.key !== "Enter" && e.key !== " ") return false;
  e.preventDefault();
  return true;
}

// setOutput puts nodes in a block's output, out, and hides the output's
// part while that leaves it empty.
export function setOutput(out: HTMLElement, ...nodes: (Node | string)[]) {
  out.replaceChildren(...nodes);
  markOutput(out);
}

// markOutput hides the part holding a block's output, out, while out is
// empty. This was `.output-part:has(> .output:empty)`, but WebKitGTK
// doesn't look at that rule again as a running block's output comes in,
// so the output stayed hidden until the run ended and the card was drawn
// again.
export function markOutput(out: HTMLElement) {
  out.parentElement?.classList.toggle("empty", !out.hasChildNodes());
}
