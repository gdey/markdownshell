// The MCP server of a tab's file (Run › Start MCP Server…): while it
// runs an assistant may attach through mdsh mcp, after asking, to read
// the session. The toolbar's plug says so, naming who is attached, and
// opens the dialog that tells how to add the server to an assistant.
import { Clipboard } from "/wails/runtime.js";
import { App, message } from "./api.js";
import { $ } from "./dom.js";
import type { MCPInfo } from "./bindings/github.com/gdey/markdownshell/ui/models.js";

let say: (text: string) => void = () => {};

// initMCP wires the toolbar's plug and the dialog; status shows what
// happened in the status line.
export function initMCP(status: (text: string) => void) {
  say = status;
  $("mcp").onclick = () => void openMCP();
  $("mcp-copy-command").onclick = () => void copy($("mcp-command").textContent ?? "", "command");
  $("mcp-copy-config").onclick = () => void copy($("mcp-config").textContent ?? "", "configuration");
  $("mcp-disconnect").onclick = () => void disconnectMCP();
}

async function copy(text: string, what: string) {
  await Clipboard.SetText(text);
  say(what + " copied");
}

// clientsText names who is attached, for the toolbar and the dialog.
function clientsText(clients: string[]): string {
  if (clients.length === 0) return "";
  if (clients.length === 1) return clients[0];
  return clients.slice(0, -1).join(", ") + " and " + clients[clients.length - 1];
}

// mcpButton shows the plug while the file is live, with who is attached.
export async function mcpButton() {
  let info: MCPInfo | null = null;
  try {
    info = await App.MCPStatus();
  } catch {
    // No notebook, as on the start screen: nothing is live.
  }
  draw(info);
}

function draw(info: MCPInfo | null) {
  const b = $<HTMLButtonElement>("mcp");
  b.hidden = !info;
  const clients = info?.clients ?? [];
  const who = clientsText(clients);
  $("mcp-clients").textContent = who;
  const label = who ? `MCP server: ${who} attached` : "MCP server: running, nothing attached";
  b.title = label;
  b.ariaLabel = label;
  const dialog = $<HTMLDialogElement>("mcp-dialog");
  if (dialog.open && info) fill(info);
}

function fill(info: MCPInfo) {
  $("mcp-command").textContent = info.command;
  $("mcp-config").textContent = info.config;
  const who = clientsText(info.clients ?? []);
  const attached = $("mcp-attached");
  attached.hidden = !who;
  attached.textContent = who ? `Attached now: ${who}.` : "";
  $("mcp-disconnect").hidden = !who;
}

// startMCP makes the file live, if it isn't, and shows the dialog.
export async function startMCP() {
  let info: MCPInfo;
  try {
    info = await App.StartMCP();
  } catch (err) {
    return say(message(err));
  }
  draw(info);
  await show(info);
}

// openMCP shows the dialog for a file that is live.
async function openMCP() {
  let info: MCPInfo | null;
  try {
    info = await App.MCPStatus();
  } catch (err) {
    return say(message(err));
  }
  if (!info) return draw(null);
  await show(info);
}

async function show(info: MCPInfo) {
  const dialog = $<HTMLDialogElement>("mcp-dialog");
  if (dialog.open) return;
  fill(info);
  dialog.returnValue = "";
  dialog.showModal();
  $("mcp-done").focus();
  const how = await new Promise<string>((resolve) => (dialog.onclose = () => resolve(dialog.returnValue)));
  if (how === "stop") await stopMCP();
}

// stopMCP ends the server: whoever is attached is disconnected, and the
// file doesn't start live when it opens again.
export async function stopMCP() {
  try {
    await App.StopMCP();
    say("MCP server stopped");
  } catch (err) {
    say(message(err));
  }
  await mcpButton();
}

// disconnectMCP disconnects the attached assistants; the server keeps
// running, so one may attach again, after asking.
export async function disconnectMCP() {
  try {
    await App.DisconnectMCP();
    say("assistants disconnected");
  } catch (err) {
    say(message(err));
  }
  await mcpButton();
}
