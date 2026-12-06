// The controls plugin's drawing: a textbox as a box to type in, and a
// choice as a dropdown, radio buttons or checkboxes. mdsh keeps their
// values; this draws them and hands back what is typed or picked, with
// the bridge's messages (pluginabi/player.d.ts): set-value, set-checks
// and height out, value, readonly and size in.
//
// mdsh bundles this plugin, so the window draws it in the page itself,
// with no frame (docs/plugins/controls.md, decision 5): draw is called
// with the window's document and a send that goes straight to it, and
// the controls take the window's own styles. player.ts runs the same
// code in a frame, for a copy of the plugin installed as any other.

import type { Control, FromMdsh, ToMdsh } from "../../pluginabi/player";

// Init is what draw needs: the fence's id and attributes, its control
// state, and the id of the element saying why its var= binds nothing,
// for screen readers, where the window draws one.
export interface Init {
  id: string;
  attrs: Record<string, string>;
  control: Control;
  describedBy?: string;
}

// Drawn is a drawn control: its element, and take, which hears what
// mdsh tells it.
export interface Drawn {
  el: HTMLElement;
  take(m: FromMdsh): void;
}

export type Send = (m: ToMdsh) => void;

// draw draws init's control, a textbox or a choice, sending what is
// typed or picked with send.
export function draw(init: Init, send: Send): Drawn {
  return init.control.lang === "choice" ? drawChoice(init, send) : drawTextbox(init, send);
}

function h<K extends keyof HTMLElementTagNameMap>(tag: K, props: Partial<HTMLElementTagNameMap[K]> = {}): HTMLElementTagNameMap[K] {
  return Object.assign(document.createElement(tag), props);
}

// A textbox: lines=N is the most lines it takes, both typed and pasted,
// and the window makes it that tall; lines=fit takes any number, and
// asks for the height of its text. What is typed is handed over after a
// pause, or when it loses the focus; while a block runs it waits.
function drawTextbox(init: Init, send: Send): Drawn {
  const c = init.control;
  const fit = c.lines === "fit";
  const most = fit ? Infinity : Math.max(Number(c.lines) || 1, 1);
  const box = h("textarea", { className: "textbox", value: c.value, placeholder: init.attrs.placeholder ?? "", spellcheck: most > 1, readOnly: !c.edit });
  box.rows = fit ? 1 : most;
  box.setAttribute("aria-label", init.id);
  if (init.describedBy) box.setAttribute("aria-describedby", init.describedBy);
  // known is the value mdsh has; readonly, that a block runs.
  let known = c.value;
  let readonly = c.readonly;
  let timer = 0;
  const save = () => {
    clearTimeout(timer);
    if (readonly || box.value === known) return;
    known = box.value;
    send({ mdsh: 1, type: "set-value", value: box.value });
  };
  box.onkeydown = (e) => {
    if (e.key === "Enter" && !e.isComposing && box.value.split("\n").length >= most) e.preventDefault();
  };
  box.oninput = () => {
    const lines = box.value.split("\n");
    if (lines.length > most) {
      // A paste with too many lines keeps the first ones.
      const at = box.selectionStart;
      box.value = lines.slice(0, most - 1).join("\n") + (most > 1 ? "\n" : "") + lines.slice(most - 1).join(" ");
      box.selectionStart = box.selectionEnd = Math.min(at, box.value.length);
    }
    clearTimeout(timer);
    timer = window.setTimeout(save, 500);
    measure();
  };
  box.onblur = save;
  // A fit box asks to be as tall as its text, measured at its width.
  let width = 0;
  const measure = () => {
    if (!fit || !box.isConnected) return;
    const was = box.style.height;
    box.style.height = "0";
    const px = box.scrollHeight + box.offsetHeight - box.clientHeight;
    box.style.height = was;
    send({ mdsh: 1, type: "height", px });
  };
  if (fit) {
    new ResizeObserver(() => {
      if (box.clientWidth && box.clientWidth !== width) {
        width = box.clientWidth;
        measure();
      }
    }).observe(box);
  }
  return {
    el: box,
    take(m) {
      switch (m.type) {
        case "value":
          if (m.value !== box.value) box.value = m.value;
          known = m.value;
          measure();
          break;
        case "readonly":
          readonly = m.on;
          if (!m.on && box.value !== known) save();
          break;
      }
    },
  };
}

// A choice: mode=dropdown (the default) with its placeholder, mode=radio
// or mode=multi. A pick hands over which options are checked, by
// position.
function drawChoice(init: Init, send: Send): Drawn {
  const c = init.control;
  const mode = init.attrs.mode === "radio" || init.attrs.mode === "multi" ? init.attrs.mode : "dropdown";
  let options = c.options ?? [];
  // Picks go by position, so two options with the same label differ.
  const pick = (checked: boolean[]) => send({ mdsh: 1, type: "set-checks", checked });
  let el: HTMLElement;
  let show: () => void;
  if (mode === "dropdown") {
    const select = h("select", { className: "choice-select", disabled: !c.edit });
    show = () => {
      select.replaceChildren(h("option", { value: "-1", textContent: init.attrs.placeholder || "Choose…" }));
      options.forEach((o, i) => select.append(h("option", { value: String(i), selected: o.checked, textContent: o.label })));
      if (!options.some((o) => o.checked)) select.value = "-1";
    };
    select.onchange = () => {
      const at = Number(select.value);
      pick(options.map((_, i) => i === at));
    };
    el = select;
  } else {
    const radio = mode === "radio";
    // Its id names its radio group, as ids differ in a document.
    const name = "choice-" + init.id;
    const group = h("div", { className: "choice-options" });
    group.setAttribute("role", radio ? "radiogroup" : "group");
    show = () => {
      const focused = [...group.querySelectorAll("input")].indexOf(document.activeElement as HTMLInputElement);
      const inputs = options.map((o) => h("input", { type: radio ? "radio" : "checkbox", name, checked: o.checked, disabled: !c.edit }));
      inputs.forEach((input) => (input.onchange = () => pick(inputs.map((x) => x.checked))));
      group.replaceChildren(...options.map((o, i) => {
        const label = h("label");
        label.append(inputs[i], " " + o.label);
        return label;
      }));
      if (focused >= 0) inputs[focused]?.focus();
    };
    el = group;
  }
  el.setAttribute("aria-label", init.id);
  if (init.describedBy) el.setAttribute("aria-describedby", init.describedBy);
  show();
  return {
    el,
    take(m) {
      if (m.type !== "value") return;
      options = m.options ?? [];
      show();
    },
  };
}
