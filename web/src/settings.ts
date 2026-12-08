// Settings, in a tab of its own. Its changes save as they are made.

import "./tab.js";
import { App, type Settings, message } from "./api.js";
import { $, el } from "./dom.js";
import { applyTheme } from "./theme.js";
import { looks, lookFor } from "./looks.js";
import { Events } from "/wails/runtime.js";
import type { About, CLI, Tool } from "./bindings/github.com/gdey/markdownshell/ui/models.js";
import type { Info as PluginInfo, SettingInfo } from "./bindings/github.com/gdey/markdownshell/plugin/models.js";

let s: Settings = await App.Settings();
let zsh = await App.ZshWrapperState().catch(() => null);
let cli: CLI | null = await App.CLIState().catch(() => null);

const input = (id: string) => $<HTMLInputElement>(id);
const select = (id: string) => $<HTMLSelectElement>(id);

// The Look menu lists the looks in web/looks.
select("look").replaceChildren(...looks.map((l) => el("option", { value: l.id }, l.name)));

// The tabs across the top: one section shows at a time.
const tabs = Array.from(document.querySelectorAll<HTMLButtonElement>('[role="tab"]'));
function showTab(name: string, focus = false) {
  for (const t of tabs) {
    const on = t.dataset.tab === name;
    t.setAttribute("aria-selected", String(on));
    t.tabIndex = on ? 0 : -1;
    $(t.dataset.tab!).hidden = !on;
    if (on && focus) t.focus();
  }
  if (name === "about") void drawAbout();
  if (name === "plugins") void drawPlugins();
}
tabs.forEach((t, i) => {
  t.id = "tab-" + t.dataset.tab;
  t.setAttribute("aria-controls", t.dataset.tab!);
  $(t.dataset.tab!).setAttribute("aria-labelledby", t.id);
  t.onclick = () => showTab(t.dataset.tab!);
  // The arrow keys move between the tabs, as in a native tab bar.
  t.onkeydown = (e) => {
    const n = tabs.length;
    const to = e.key === "ArrowLeft" ? tabs[(i + n - 1) % n] : e.key === "ArrowRight" ? tabs[(i + 1) % n] : e.key === "Home" ? tabs[0] : e.key === "End" ? tabs[n - 1] : null;
    if (!to) return;
    e.preventDefault();
    showTab(to.dataset.tab!, true);
  };
});
// The window opens at the tab its address names, such as #about from
// the app menu's About item, and switches when asked while open.
const named = (name: string) => tabs.some((t) => t.dataset.tab === name);
const first = location.hash.slice(1);
showTab(named(first) ? first : "general");
Events.On("settings-tab", (ev: { data: string }) => {
  if (named(ev.data)) showTab(ev.data);
});
// Edit › Undo and Redo come to a tab's page as menu actions; here they
// are the text fields' own.
Events.On("menu", (ev: { data: string }) => {
  if (ev.data === "undo" || ev.data === "redo") document.execCommand(ev.data);
});

function draw() {
  input("autosave").checked = s.autosave;
  // A time set by hand in the file that the menu doesn't list shows as
  // the default.
  select("secret-show").value = String(s.secretShowSeconds || 0);
  if (select("secret-show").selectedIndex < 0) select("secret-show").value = "0";
  input("vim").checked = s.vim;
  input("spellcheck").checked = !s.noSpellCheck;
  input("neovim").checked = s.neovim;
  input("neovim").disabled = !s.vim;
  input("neovim-clean").checked = s.neovimClean;
  input("neovim-colors").checked = !s.neovimOwnColors;
  input("neovim-path").value = s.neovimPath;
  input("serve").checked = s.serve;
  select("theme").value = s.theme;
  select("look").value = s.look;
  drawLook();
  applyTheme(s);
  select("view").value = s.view;
  input("shell").value = s.shell;
  input("history-rc").value = s.historyRC;
  input("history-start-env").value = s.historyEnv ?? "";
  input("history-reuse").checked = s.historyReuse;
  input("interactive-shell").checked = s.interactiveShell;
  input("login-shell").checked = s.loginShell;
  input("login-shell").disabled = !s.interactiveShell;
  select("start-mode").value = s.startFolder ? "fixed" : "last";
  input("start-folder").value = s.startFolder;
  input("template-folder").value = s.templateFolder;
  $("clear-templates").hidden = !s.templateFolder;
  input("session-folder").value = s.sessionFolder;
  $("reset-sessions").hidden = !s.sessionFolder;
  input("session-template").value = s.sessionTemplate;
  input("open-types").value = (s.openTypes ?? []).join(", ");
  input("audit-log").checked = !!s.auditLog;
  input("audit-folder").value = s.auditFolder ?? "";
  $("reset-audit").hidden = !s.auditFolder;
  select("audit-keep").value = String(s.auditKeepDays || 0);
  // A number set by hand in the file that the menu doesn't list shows as is.
  if (select("audit-keep").selectedIndex < 0) {
    select("audit-keep").append(new Option(`${s.auditKeepDays} days`, String(s.auditKeepDays)));
    select("audit-keep").value = String(s.auditKeepDays);
  }
  $("clear-session-template").hidden = !s.sessionTemplate;
  $("fixed").hidden = !s.startFolder && select("start-mode").value !== "fixed";
  input("zsh-wrapper").checked = !!zsh?.on;
  input("zsh-wrapper").disabled = !zsh;
  if (zsh) $("zshrc").textContent = tilde(zsh.path, zsh.home);
  $("bashrc-note").hidden = !zsh?.bashPath;
  if (zsh?.bashPath) $("bashrc").textContent = tilde(zsh.bashPath, zsh.home);
  drawCLI();
}

// drawCLI shows where the mdsh this app carries stands: on PATH, not,
// or behind another mdsh. Builds without one show no row.
function drawCLI() {
  const c = cli;
  $("cli-row").hidden = !c?.bundled;
  if (!c?.bundled) return;
  const link = tilde(c.link, c.home);
  const status = $("cli-status");
  const code = (t: string) => el("code", { textContent: t });
  let install = true;
  let remove = false;
  if (c.linked) {
    status.replaceChildren(code(tilde(c.linked, c.home)), " runs this app's mdsh.");
    install = false;
  } else if (c.other) {
    status.replaceChildren("Another mdsh is on PATH at ", code(tilde(c.other, c.home)), ". Remove it to use this app's.");
    install = false;
  } else if (c.broken && c.otherApp) {
    status.replaceChildren(code(link), " runs another mdsh.app, at ", code(tilde(c.broken, c.home)), ". Install points it at this one.");
  } else if (c.broken) {
    status.replaceChildren(code(link), " is broken: it points at ", code(c.broken), ". Install points it here.");
  } else if (c.installed && !c.inPath) {
    status.replaceChildren("Installed at ", code(link), ", but that folder isn't on PATH. Add ", code(`export PATH="${tilde(c.link, c.home).replace(/\/mdsh$/, "").replace(/^~/, "$HOME")}:$PATH"`), " to your shell's startup file.");
    install = false;
    remove = true;
  } else if (c.installed) {
    status.replaceChildren("Installed at ", code(link), c.copy ? ", a copy from this AppImage, kept at the app's version." : ", a link to this app, so it updates with the app.");
    install = false;
    remove = true;
  } else {
    status.replaceChildren("Not on PATH. Install ", c.copy ? "copies mdsh to " : "links ", code(link), c.copy ? "." : " to the one inside this app.");
  }
  $("cli-install").hidden = !install;
  $("cli-remove").hidden = !remove;
}

// cliOnPath is whether a terminal would find an mdsh, this app's or
// another, or there's no bundled one to offer.
const cliOnPath = () => !cli?.bundled || cli.installed || !!cli.linked || !!cli.other;

async function setCLI(install: boolean): Promise<boolean> {
  try {
    cli = await (install ? App.InstallCLI() : App.UninstallCLI());
    $("error").hidden = true;
    return true;
  } catch (err) {
    if (message(err) !== "canceled") showError(err);
    cli = await App.CLIState().catch(() => cli);
    return false;
  } finally {
    draw();
  }
}

// tilde shows a path under home as ~/….
function tilde(path: string, home: string): string {
  return home && path.startsWith(home + "/") ? "~" + path.slice(home.length) : path;
}

function showError(err: unknown) {
  $("error").textContent = message(err);
  $("error").hidden = false;
}

// Changes save as they are made, as settings should.
async function save() {
  try {
    await App.SetSettings(s);
    $("error").hidden = true;
  } catch (err) {
    showError(err);
  }
}

async function choose() {
  const dir = await App.ChooseFolder("Choose the start folder", s.startFolder);
  if (dir) {
    s.startFolder = dir;
    await save();
  }
  draw();
}

input("autosave").onchange = () => ((s.autosave = input("autosave").checked), save());
select("secret-show").onchange = () => ((s.secretShowSeconds = Number(select("secret-show").value)), save());
input("vim").onchange = () => ((s.vim = input("vim").checked), save().then(draw));
input("spellcheck").onchange = () => ((s.noSpellCheck = !input("spellcheck").checked), save());
input("neovim").onchange = () => ((s.neovim = input("neovim").checked), save());
input("serve").onchange = () => ((s.serve = input("serve").checked), save());
input("neovim-clean").onchange = () => ((s.neovimClean = input("neovim-clean").checked), save());
input("neovim-colors").onchange = () => ((s.neovimOwnColors = !input("neovim-colors").checked), save());
input("neovim-path").onchange = async () => {
  s.neovimPath = input("neovim-path").value.trim();
  await save();
  await drawNeovim();
};

// drawNeovim says which Neovim the source pane would run, or why none.
async function drawNeovim() {
  const n = await App.Neovim();
  $("neovim-info").textContent = n.error ? n.error : `Found Neovim ${n.version} at ${n.path}.`;
}

select("theme").onchange = () => lookChange(() => (s.theme = select("theme").value));
select("look").onchange = () => lookChange(() => (s.look = select("look").value));

// The Look tab's options. Each change shows at once in every window.
// The font menus list the families installed on this computer, the
// code font's those of one width. Where the system can't say, they list
// those of these common faces that are installed.
const fonts = {
  ui: ["Inter", "SF Pro Text", "Helvetica Neue", "Helvetica", "Avenir Next", "Segoe UI", "Roboto", "Ubuntu", "Noto Sans", "DejaVu Sans", "Liberation Sans", "IBM Plex Sans", "Source Sans 3", "Georgia", "Charter", "Iowan Old Style"],
  code: ["SF Mono", "Menlo", "Monaco", "JetBrains Mono", "Fira Code", "Fira Mono", "Source Code Pro", "IBM Plex Mono", "Cascadia Code", "Consolas", "Hack", "Inconsolata", "Roboto Mono", "Ubuntu Mono", "DejaVu Sans Mono", "Liberation Mono", "Courier Prime", "Courier New"],
};

// installed says whether a font family is on this computer: text set
// in it measures differently from the same text in each fallback.
function installed(family: string): boolean {
  const ctx = document.createElement("canvas").getContext("2d");
  if (!ctx) return false;
  const text = "mmmmmmmmmmlli10WQ@";
  return ["monospace", "serif", "sans-serif"].some((base) => {
    ctx.font = `32px ${base}`;
    const without = ctx.measureText(text).width;
    ctx.font = `32px "${family}", ${base}`;
    return ctx.measureText(text).width !== without;
  });
}

function fillFonts(id: string, families: string[], chosen: string) {
  const sel = select(id);
  const names = [...families];
  if (chosen && !names.includes(chosen)) names.push(chosen);
  sel.replaceChildren(el("option", { value: "" }, "The look's own"), ...names.map((n) => el("option", { value: n }, n)));
  sel.value = chosen;
}
const system = await App.Fonts().catch(() => null);
fillFonts("ui-font", system?.all?.length ? system.all : fonts.ui.filter(installed), s.uiFont);
fillFonts("code-font", system?.mono?.length ? system.mono : fonts.code.filter(installed), s.codeFont);

const presets = ["", "#3fb950", "#d4a017", "#2f81f7", "#d1495b", "#8250df"];

function drawLook() {
  const look = lookFor(s.look);
  $("look-about").textContent = look.description;
  const own = look.textSize;
  input("text-size").value = String(s.textSize || own);
  $("text-size-value").textContent = `${s.textSize || own}%${s.textSize ? "" : ", the look's own"}.`;
  input("text-size").setAttribute("aria-valuetext", `${s.textSize || own} percent${s.textSize ? "" : ", the look's own"}`);
  $("text-size-reset").hidden = !s.textSize;
  select("ui-font").value = s.uiFont;
  select("code-font").value = s.codeFont;
  select("line-spacing").value = s.lineSpacing;
  const custom = !presets.includes(s.accent);
  select("accent").value = custom ? "custom" : s.accent;
  input("accent-custom").hidden = !custom;
  if (custom) input("accent-custom").value = s.accent;
  select("history-pane").value = s.historyPane;
  select("history-focus").value = s.historyFocus;
  // The texture switches the look draws, under its names for them.
  const texture = look.texture;
  $("paper").hidden = !texture;
  $("paper-label").textContent = texture?.label ?? "";
  for (const name of ["sprockets", "rules", "shadows"] as const) {
    $(`${name}-check`).hidden = !texture?.[name];
    $(`${name}-label`).textContent = texture?.[name] ?? "";
  }
  input("sprockets").checked = !s.noSprockets;
  input("rules").checked = !s.noRules;
  input("shadows").checked = !s.noShadows;
}

// lookChange makes a change to the look, shows it here, and saves it.
async function lookChange(change: () => void) {
  change();
  drawLook();
  applyTheme(s);
  await save();
}

input("text-size").oninput = () => {
  s.textSize = Number(input("text-size").value);
  drawLook();
  applyTheme(s);
};
input("text-size").onchange = () => lookChange(() => (s.textSize = Number(input("text-size").value)));
$("text-size-reset").onclick = () => lookChange(() => (s.textSize = 0));
select("ui-font").onchange = () => lookChange(() => (s.uiFont = select("ui-font").value));
select("code-font").onchange = () => lookChange(() => (s.codeFont = select("code-font").value));
select("line-spacing").onchange = () => lookChange(() => (s.lineSpacing = select("line-spacing").value));
select("accent").onchange = () => {
  const v = select("accent").value;
  if (v !== "custom") return void lookChange(() => (s.accent = v));
  input("accent-custom").hidden = false;
  input("accent-custom").click();
};
input("accent-custom").onchange = () => lookChange(() => (s.accent = input("accent-custom").value));
select("history-pane").onchange = () => lookChange(() => (s.historyPane = select("history-pane").value));
select("history-focus").onchange = () => lookChange(() => (s.historyFocus = select("history-focus").value));
input("sprockets").onchange = () => lookChange(() => (s.noSprockets = !input("sprockets").checked));
input("rules").onchange = () => lookChange(() => (s.noRules = !input("rules").checked));
input("shadows").onchange = () => lookChange(() => (s.noShadows = !input("shadows").checked));
select("view").onchange = () => ((s.view = select("view").value), save());
input("shell").onchange = () => ((s.shell = input("shell").value.trim()), save());
input("history-rc").onchange = () => ((s.historyRC = input("history-rc").value.trim()), save());
input("history-start-env").onchange = () => ((s.historyEnv = input("history-start-env").value.trim().replace(/^\/+|\/+$/g, "")), save());
input("history-reuse").onchange = () => ((s.historyReuse = input("history-reuse").checked), save());
input("interactive-shell").onchange = () => {
  s.interactiveShell = input("interactive-shell").checked;
  input("login-shell").disabled = !s.interactiveShell;
  save();
};
input("login-shell").onchange = () => ((s.loginShell = input("login-shell").checked), save());
input("open-types").onchange = async () => {
  s.openTypes = input("open-types").value.split(/[\s,]+/).filter((t) => t !== "");
  await save();
  draw();
};
select("start-mode").onchange = async () => {
  if (select("start-mode").value === "last") {
    s.startFolder = "";
    await save();
    draw();
  } else {
    $("fixed").hidden = false;
    if (!s.startFolder) await choose();
  }
};
$("choose").onclick = choose;
$("choose-templates").onclick = async () => {
  const dir = await App.ChooseFolder("Choose the templates folder", s.templateFolder);
  if (dir) {
    s.templateFolder = dir;
    await save();
  }
  draw();
};
$("clear-templates").onclick = async () => {
  s.templateFolder = "";
  await save();
  draw();
};
input("audit-log").onchange = () => ((s.auditLog = input("audit-log").checked), save());
select("audit-keep").onchange = () => ((s.auditKeepDays = Number(select("audit-keep").value)), save());
$("choose-audit").onclick = async () => {
  const dir = await App.ChooseFolder("Choose the audit log folder", s.auditFolder || (await App.AuditFolder()));
  if (dir) {
    s.auditFolder = dir;
    await save();
  }
  draw();
};
$("reset-audit").onclick = async () => {
  s.auditFolder = "";
  await save();
  draw();
};
$("choose-sessions").onclick = async () => {
  const dir = await App.ChooseFolder("Choose the sessions folder", s.sessionFolder);
  if (dir) {
    s.sessionFolder = dir;
    await save();
  }
  draw();
};
$("reset-sessions").onclick = async () => {
  s.sessionFolder = "";
  await save();
  draw();
};
$("choose-session-template").onclick = async () => {
  const file = await App.ChooseFile("Choose the session template", s.sessionTemplate.replace(/[\\/][^\\/]*$/, ""));
  if (file) {
    s.sessionTemplate = file;
    await save();
  }
  draw();
};
$("clear-session-template").onclick = async () => {
  s.sessionTemplate = "";
  await save();
  draw();
};
$("cli-install").onclick = () => setCLI(true);
$("cli-remove").onclick = () => setCLI(false);
// The app menu's item changes it too.
Events.On("cli", (ev: { data: CLI }) => {
  cli = ev.data;
  draw();
});

input("zsh-wrapper").onchange = async () => {
  // A function that calls an mdsh that isn't there would only fail:
  // offer the one in the app first.
  if (input("zsh-wrapper").checked && !cliOnPath()) {
    input("zsh-wrapper").checked = false;
    $("wrapper-needs-cli").hidden = false;
    $("wrapper-install").focus();
    return;
  }
  try {
    zsh = await App.SetZshWrapper(input("zsh-wrapper").checked);
    $("error").hidden = true;
  } catch (err) {
    showError(err);
  }
  draw();
};

$("wrapper-cancel").onclick = () => {
  $("wrapper-needs-cli").hidden = true;
  input("zsh-wrapper").focus();
};
$("wrapper-install").onclick = async () => {
  $("wrapper-needs-cli").hidden = true;
  if (!(await setCLI(true))) return;
  input("zsh-wrapper").checked = true;
  input("zsh-wrapper").dispatchEvent(new Event("change"));
};

// The About tab: the version and build, where things are, the programs
// mdsh-gui found, and where to read more. It's gathered when first
// shown, since finding the tools runs them.
let about: About | null = null;

async function drawAbout() {
  if (about) return;
  try {
    about = await App.About();
  } catch (err) {
    showError(err);
    return;
  }
  const a = about;
  $("version").textContent = a.version;
  $("build").textContent = buildLine(a);

  // A row of the info lists: a name, a value, and buttons after it.
  const row = (list: HTMLElement, name: string, value: string, ...extra: Node[]) => {
    list.append(el("dt", {}, name), el("dd", {}, el("span", { className: "value", textContent: value }), ...extra));
  };
  const show = (path: string) => {
    const b = el("button", { textContent: "Show" });
    b.onclick = () => App.Reveal(path).catch(showError);
    return b;
  };

  const paths = $("paths");
  row(paths, "Settings", tilde(a.settingsFile, a.home), show(a.settingsFile));
  if (a.zshrc) row(paths, "Shell startup", tilde(a.zshrc, a.home), show(a.zshrc));
  row(paths, "Start folder", s.startFolder ? tilde(s.startFolder, a.home) : "The last folder used", ...(s.startFolder ? [show(s.startFolder)] : []));
  row(paths, "Templates", s.templateFolder ? tilde(s.templateFolder, a.home) : "None", ...(s.templateFolder ? [show(s.templateFolder)] : []));
  row(paths, "Sessions", s.sessionFolder ? tilde(s.sessionFolder, a.home) : "~/.mdsh/sessions");

  const tools = $("tools");
  for (const t of a.tools ?? []) {
    const dd = el("dd", {});
    if (t.path) {
      dd.append(el("span", { className: "value", textContent: t.path }));
      if (t.bundled) dd.append(el("span", { className: "missing", textContent: "bundled, not on PATH" }));
      if (t.version) dd.append(el("span", { className: "muted", textContent: t.version }));
    } else {
      dd.append(el("span", { className: "missing", textContent: "Not found" }));
    }
    dd.append(el("span", { className: "muted note", textContent: t.note }));
    tools.append(el("dt", {}, t.name), dd);
  }

  // The cheat sheet and the changelog are built in: each opens in a
  // read-only tab of the document window, not on the website.
  const links = $("links");
  for (const [name, show] of [["Cheat sheet", App.ShowCheatsheet], ["Changelog", App.ShowChangelog]] as const) {
    const link = el("a", { href: "#", textContent: name });
    link.onclick = (e) => {
      e.preventDefault();
      show().catch(showError);
    };
    links.append(link);
  }
  for (const l of a.links ?? []) {
    const link = el("a", { href: l.url, textContent: l.name });
    link.onclick = (e) => {
      e.preventDefault();
      App.OpenURL(l.url).catch(showError);
    };
    links.append(link);
  }
}

// buildLine says what the build is, under the version.
function buildLine(a: About): string {
  const parts = [];
  if (a.commit) parts.push("commit " + a.commit + (a.modified ? " with uncommitted changes" : ""));
  if (a.buildTime) parts.push(a.buildTime.replace("T", " ").replace(/:\d\d(\.\d+)?Z$/, " UTC"));
  parts.push(`${a.goVersion} ${a.os}/${a.arch}`);
  return parts.join(" · ");
}

// aboutText is the About tab as text, to paste into a bug report.
function aboutText(a: About): string {
  const lines = [`mdsh-gui ${a.version}`];
  if (a.commit) lines.push(`commit: ${a.commit}${a.modified ? " (modified)" : ""}`);
  if (a.buildTime) lines.push(`built from: ${a.buildTime}`);
  lines.push(`go: ${a.goVersion} ${a.os}/${a.arch}`, `settings: ${a.settingsFile}`);
  if (s.shell) lines.push(`shell setting: ${s.shell}`);
  for (const t of a.tools ?? []) lines.push(toolLine(t));
  return lines.join("\n") + "\n";
}

function toolLine(t: Tool): string {
  if (!t.path) return `${t.name}: not found`;
  return `${t.name}: ${t.path}` + (t.version ? ` (${t.version})` : "");
}

$("copy").onclick = async () => {
  if (!about) return;
  try {
    await navigator.clipboard.writeText(aboutText(about));
    $("copy").textContent = "Copied";
    setTimeout(() => ($("copy").textContent = "Copy"), 1500);
  } catch (err) {
    showError(err);
  }
};

draw();
void drawNeovim();

// Settings › Plugins: the installed plugins, each with a checkbox per
// language it declares, which turns drawing it on; a language is drawn
// by one plugin, so checking it for one unchecks it for another.
const pluginStatus: Record<string, string> = { on: "On", off: "Off", changed: "Changed on disk", broken: "Can't load" };

async function drawPlugins() {
  let list: PluginInfo[];
  try {
    list = (await App.Plugins()) ?? [];
    input("plugin-printouts").checked = await App.PluginPrintouts();
  } catch (err) {
    showError(err);
    return;
  }
  const box = $("plugin-list");
  if (list.length === 0) {
    box.replaceChildren(el("p", { className: "muted empty" }, "No plugins installed."));
    return;
  }
  box.replaceChildren(...list.map(pluginRow));
}

// What a plugin may ask for, each the user's to allow, off until then.
const needLabel: Record<string, string> = {
  javascript: "Run its player",
  clipboard: "Copy without asking",
  attrs: "Write attributes on its block",
  menu: "Add to the right-click menu",
  focus: "Take the focus back when drawn again",
  control: "Fill in values that blocks run with",
  run: "Run code blocks",
};
const needHelp: Record<string, string> = {
  javascript: "Runs the plugin's script in a sandboxed frame that loads nothing and sees nothing of the window but the block it draws",
  clipboard: "Lets the player put text on the clipboard itself; otherwise it offers a Copy button for you to press",
  attrs: "Lets the player write the attributes it declares, such as the frame it was left on, on its own block; Undo takes each back",
  menu: "Lets the player put its own items, such as Copy, in the right-click menu over it. Only plugins mdsh comes with get this, for now",
  focus: "Lets the player have the focus back when its block is drawn again, as after a step it wrote on the block, if it had the focus. Only plugins mdsh comes with get this, for now",
  control: "Lets the player fill in the controls it draws, as typing in a textbox does: the value goes in the block's body, where blocks read it with var=. Without it, they are read only",
  run: "Lets the plugin run the blocks of the languages it runs, in a sandbox with no files, no network and no environment but what the block is given. What it prints is written into the file, and what it leaves is read by prose and run= conditions. Without it, those blocks fail without running",
};
// needs only a plugin mdsh vouches for, one it comes with or one signed
// by mdsh, is given, for now.
const bundledOnly = ["menu", "focus"];

// signedBadge says p is signed by a key mdsh carries. A plugin that
// isn't signed shows nothing: most won't be, and that is fine.
function signedBadge(p: PluginInfo): HTMLElement {
  return el("span", { className: "plugin-signed", title: "Its files are signed by mdsh's key " + p.key + " (" + p.fingerprint + "), so it is given what plugins mdsh comes with are" }, "Signed by mdsh (key " + p.key + ")");
}

function pluginRow(p: PluginInfo): HTMLElement {
  const head = el("div", { className: "plugin-head" },
    el("span", { className: "plugin-name" }, p.name),
    el("span", { className: "muted" }, p.version),
    el("span", { className: "plugin-status " + p.status }, pluginStatus[p.status] ?? p.status),
  );
  if (p.signer) head.insertBefore(signedBadge(p), head.lastChild);
  const row = el("div", { className: "plugin" }, head);
  if (p.summary) row.append(el("p", { className: "muted" }, p.summary));
  if (p.status === "changed" || p.status === "broken") {
    row.append(el("p", { className: "plugin-note" }, p.status === "changed" ? "Its files changed since you approved it, so it draws nothing. Approve it as it is now to use it again; it keeps its languages." : p.note));
  }
  const langs = el("div", { className: "plugin-langs", role: "group", ariaLabel: "Languages " + p.name + " draws" } as Partial<HTMLElement>);
  for (const lang of p.langs ?? []) {
    const box = el("input", { type: "checkbox", checked: (p.draws ?? []).includes(lang), disabled: p.status === "changed" || p.status === "broken" }) as HTMLInputElement;
    box.onchange = async () => {
      try {
        const took = await App.SetPluginLang(p.name, lang, box.checked);
        $("error").hidden = true;
        if (took) status(`${lang} was drawn by ${took}`);
      } catch (err) {
        showError(err);
      }
      void drawPlugins();
    };
    langs.append(el("label", { className: "check" }, box, " ", el("code", {}, lang)));
  }
  row.append(langs);
  if (p.asks?.length) {
    const allow = el("div", { className: "plugin-allow", role: "group", ariaLabel: "What " + p.name + " may do" } as Partial<HTMLElement>);
    for (const need of p.asks) {
      const box = el("input", { type: "checkbox", checked: (p.allowed ?? []).includes(need), disabled: p.status === "changed" || p.status === "broken" }) as HTMLInputElement;
      box.onchange = () => void act(() => App.AllowPlugin(p.name, need, box.checked));
      const label = el("label", { className: "check", title: needHelp[need] ?? "" }, box, " ", needLabel[need] ?? need);
      if (bundledOnly.includes(need) && !p.trusted) label.append(el("span", { className: "muted" }, " (only for plugins from mdsh)"));
      allow.append(label);
    }
    row.append(allow);
  }
  if (p.settings?.length) {
    const fixed = p.status === "changed" || p.status === "broken";
    const set = el("div", { className: "plugin-settings", role: "group", ariaLabel: p.name + "'s settings" } as Partial<HTMLElement>);
    for (const st of p.settings) set.append(settingRow(p.name, st, fixed));
    row.append(set);
  }
  const meta: string[] = [];
  if (p.runs?.length) meta.push("Runs " + p.runs.join(", ") + " blocks");
  if (p.outputs?.length) meta.push("Draws as " + p.outputs.join(", "));
  if (p.signNote) meta.push(p.signNote.charAt(0).toUpperCase() + p.signNote.slice(1));
  if (meta.length) row.append(el("p", { className: "muted plugin-meta" }, meta.join("; ") + "."));
  if (p.readme) {
    // The README: what it draws and why it asks for what it asks, drawn
    // by Go, cleaned, with only the plugin's own images. Read when
    // opened.
    const body = el("div", { className: "plugin-readme-body" });
    const readme = el("details", { className: "plugin-readme" }, el("summary", {}, "README", ...(p.signer ? [" ", signedBadge(p)] : [])), body);
    readme.ontoggle = async () => {
      if (!readme.open || body.childElementCount || body.textContent) return;
      try {
        body.innerHTML = await App.PluginReadme(p.name);
      } catch (err) {
        body.textContent = String(err);
      }
    };
    body.onclick = (e) => {
      const a = (e.target as Element).closest("a");
      if (!a) return;
      e.preventDefault();
      readmeLink(body, a);
    };
    row.append(readme);
  }
  const buttons = el("div", { className: "plugin-buttons" });
  if (p.status === "changed") {
    const approve = el("button", {}, "Approve as It Is Now");
    approve.onclick = () => void act(() => App.ApprovePlugin(p.name));
    buttons.append(approve);
  }
  const remove = el("button", {}, "Remove");
  remove.onclick = () => {
    if (remove.dataset.armed !== "1") {
      // Removing deletes its files: the first click asks.
      remove.dataset.armed = "1";
      remove.textContent = "Remove " + p.name + "?";
      return;
    }
    void act(() => App.RemovePlugin(p.name));
  };
  buttons.append(remove);
  row.append(buttons);
  return row;
}

// readmeLink asks, under the README, before a link in it opens: a web
// address in the browser, named in full, as the plugin wrote it.
// Nothing else is opened; a link within the README (#...) does nothing,
// as its headings have no ids once cleaned.
function readmeLink(body: HTMLElement, a: HTMLAnchorElement) {
  body.parentElement?.querySelector(".readme-ask")?.remove();
  const href = a.getAttribute("href") ?? "";
  if (href.startsWith("#")) return;
  const ask = el("div", { className: "readme-ask", role: "alertdialog", ariaLabel: "Open link" } as Partial<HTMLElement>);
  let url: URL | null = null;
  try {
    url = new URL(href);
  } catch {}
  if (!url || (url.protocol !== "https:" && url.protocol !== "http:")) {
    ask.append(el("span", {}, "mdsh opens only web links from a README. This one is "), el("code", {}, href || "empty"), el("span", {}, "."));
    const ok = el("button", {}, "OK");
    ok.onclick = () => ask.remove();
    ask.append(ok);
  } else {
    const target = url.href;
    const open = el("button", {}, "Open in Browser");
    const cancel = el("button", {}, "Cancel");
    open.onclick = () => {
      ask.remove();
      void App.OpenURL(target).catch(showError);
    };
    cancel.onclick = () => ask.remove();
    ask.append(el("span", {}, "Open this in your browser?"), el("code", { className: "readme-url" }, target), open, cancel);
  }
  ask.onkeydown = (e) => {
    if (e.key === "Escape") ask.remove();
  };
  body.after(ask);
  ask.querySelector("button")?.focus();
}

// settingRow is one of a plugin's settings, as a control for its
// kind, which sets it as it changes, and Default, which puts it back.
// fixed is a plugin that can't be changed until approved.
function settingRow(name: string, st: SettingInfo, fixed: boolean): HTMLElement {
  const save = (value: string) => void act(() => App.SetPluginSetting(name, st.name, value));
  let control: HTMLInputElement | HTMLSelectElement;
  switch (st.kind) {
    case "bool": {
      const box = el("input", { type: "checkbox", checked: st.value === true }) as HTMLInputElement;
      box.onchange = () => save(String(box.checked));
      control = box;
      break;
    }
    case "choice": {
      const sel = el("select", {}, ...(st.choices ?? []).map((c) => el("option", { value: c, selected: c === st.value }, c))) as HTMLSelectElement;
      sel.onchange = () => save(sel.value);
      control = sel;
      break;
    }
    default: {
      const box = el("input", { type: st.kind === "int" ? "number" : "text", value: String(st.value ?? "") }) as HTMLInputElement;
      if (st.kind === "int") {
        box.step = "1";
        if (st.min != null) box.min = String(st.min);
        if (st.max != null) box.max = String(st.max);
      } else {
        box.maxLength = 1024;
      }
      // Saved when left or on Enter, not on each key.
      box.onchange = () => save(box.value);
      box.onkeydown = (e) => {
        if (e.key === "Enter") box.blur();
      };
      control = box;
    }
  }
  control.disabled = fixed;
  const id = `setting-${name}-${st.name}`;
  control.id = id;
  const label = el("label", { htmlFor: id }, st.label || st.name);
  const row = el("div", { className: "plugin-setting" + (st.kind === "bool" ? " bool" : "") });
  if (st.kind === "bool") row.append(el("span", { className: "check" }, control, " ", label));
  else row.append(label, control);
  if (st.set && st.value !== st.default && !fixed) {
    const reset = el("button", { className: "link", title: "Put it back to " + String(st.default) }, "Default");
    reset.onclick = () => void act(() => App.ResetPluginSetting(name, st.name));
    row.append(reset);
  }
  if (st.help) {
    const help = el("span", { className: "muted plugin-setting-help", id: id + "-help" }, st.help);
    control.setAttribute("aria-describedby", help.id);
    row.append(help);
  }
  return row;
}

async function act(f: () => Promise<unknown>) {
  try {
    await f();
    $("error").hidden = true;
  } catch (err) {
    showError(err);
  }
  void drawPlugins();
}

// status says what just happened, under the list, until the next change.
function status(text: string) {
  const p = el("p", { className: "muted plugin-status-line", role: "status" }, text);
  $("plugin-list").append(p);
}

$("choose-plugin").onclick = async () => {
  const dir = await App.ChooseFolder("Choose a plugin folder", "");
  if (dir) input("plugin-src").value = dir;
};
$("install-plugin").onclick = async () => {
  const src = input("plugin-src").value.trim();
  if (!src) return;
  const btn = $<HTMLButtonElement>("install-plugin");
  btn.disabled = true;
  try {
    const p = await App.InstallPlugin(src);
    input("plugin-src").value = "";
    $("error").hidden = true;
    await drawPlugins();
    status(`Installed ${p.name} ${p.version}. Turn on a language to draw it.`);
  } catch (err) {
    showError(err);
  } finally {
    btn.disabled = false;
  }
};
input("plugin-src").onkeydown = (e) => {
  if (e.key === "Enter") $("install-plugin").click();
};
input("plugin-printouts").onchange = () => void act(() => App.SetPluginPrintouts(input("plugin-printouts").checked));
