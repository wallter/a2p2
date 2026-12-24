"use strict";
// A small stand-in for the DOM: the parts the page's scripts use, built from
// index.html. An id the HTML does not define is null from getElementById, as in a
// browser. It keeps what a script draws as text; it lays nothing out, runs no CSS
// and fires no event by itself. offscreen puts every element but the stream
// below the window.

module.exports = (html, offscreen) => {
  class Text {
    constructor(s) { this.nodeType = 3; this.data = s; this.parentNode = null; }
    get textContent() { return this.data; }
  }
  // As in a browser, an element taken out of the tree, also only to be moved,
  // loses the focus.
  const blur = (node) => {
    if (node.parentNode && node.contains && node.contains(document.activeElement)) document.activeElement = null;
  };
  class Element {
    constructor(tag) {
      this.nodeType = 1; this.tagName = String(tag).toUpperCase(); this.children = [];
      this.parentNode = null; this.dataset = {}; this.attrs = {}; this.listeners = {};
      this.className = ""; this.hidden = false; this.disabled = false; this.open = false;
      this.title = ""; this.type = ""; this.id = ""; this.scrollTop = 0; this.scrollHeight = 0;
      this.placeholder = ""; this.style = {};
      this._value = "";
      const flags = new Set();
      this.classList = { add: k => flags.add(k), remove: k => flags.delete(k),
        toggle: (k, on) => on ? flags.add(k) : flags.delete(k), contains: k => flags.has(k) };
    }
    getBoundingClientRect() {
      if (offscreen && this.id !== "stream") return {top: 5000, bottom: 5100, height: 100};
      return {top: 0, bottom: 100, height: 100};
    }
    get value() { return this._value; }
    set value(v) { this._value = v; }
    _adopt(k) {
      if (!k.nodeType) return new Text(String(k));
      blur(k);
      if (k.parentNode) k.parentNode.children = k.parentNode.children.filter((c) => c !== k);
      k.parentNode = this;
      return k;
    }
    append(...kids) { for (const k of kids) { const a = this._adopt(k); this.children.push(a); } this._changed(); }
    insertBefore(k, ref) {
      if (!ref) return this.appendChild(k);
      const child = this._adopt(k);
      this.children.splice(this.children.indexOf(ref), 0, child);
      return child;
    }
    appendChild(k) { this.append(k); return k; }
    replaceChildren(...kids) {
      for (const child of this.children) { blur(child); child.parentNode = null; }
      this.children = [];
      this.append(...kids);
    }
    _changed() {}
    remove() { if (this.parentNode) this.parentNode.children = this.parentNode.children.filter((c) => c !== this); this.parentNode = null; }
    replaceWith(n) {
      const p = this.parentNode;
      if (!p) return;
      const i = p.children.indexOf(this);
      const k = p._adopt(n); // adopting detaches n from where it was
      p.children.splice(p.children.indexOf(this), 1, k);
      this.parentNode = null;
    }
    get firstChild() { return this.children[0] || null; }
    get textContent() { return this.children.map((c) => c.textContent).join(""); }
    set textContent(s) { this.children = s === "" ? [] : [new Text(String(s))]; this._changed(); }
    contains(o) { for (let n = o; n; n = n.parentNode) if (n === this) return true; return false; }
    setAttribute(k, v) { this.attrs[k] = String(v); }
    getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; }
    removeAttribute(k) { delete this.attrs[k]; }
    addEventListener(ev, fn) { (this.listeners[ev] = this.listeners[ev] || []).push(fn); }
    removeEventListener() {}
    click() { this.dispatch("click"); }
    focus() {} blur() {} scrollIntoView() {} showModal() { this.open = true; } close() { this.open = false; }
    _all(f, out = []) { for (const c of this.children) if (c.nodeType === 1) { if (f(c)) out.push(c); c._all(f, out); } return out; }
    querySelectorAll(sel) {
      // tag, .class, tag.class or tag[attr=value]: all the script uses. Anything else is an error.
      const m = /^([a-z0-9]*)(?:\.([\w-]+))?(?:\[(\w+)=([^\]]+)\])?$/.exec(sel);
      if (!m) throw new Error("harness: unsupported selector " + sel);
      return this._all((c) => (!m[1] || c.tagName === m[1].toUpperCase()) &&
        (!m[2] || c.className.split(/\s+/).includes(m[2])) &&
        (!m[3] || (c.attrs[m[3]] ?? c[m[3]]) === m[4]));
    }
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
    dispatch(ev, extra) {
      const e = Object.assign({ type: ev, preventDefault() {}, stopPropagation() {}, target: this }, extra);
      for (const fn of this.listeners[ev] || []) fn(e);
    }
  }
  class Option extends Element {
    constructor() { super("option"); this._v = null; }
    get value() { return this._v !== null ? this._v : this.textContent; }
    set value(v) { this._v = String(v); }
  }
  // A select as a browser has it: the first option is selected when there is
  // none; setting a value no option has selects nothing, and value is then "".
  class Select extends Element {
    constructor() { super("select"); this._idx = -1; this._cleared = false; }
    get options() { return this.children.filter((c) => c.tagName === "OPTION"); }
    _changed() { if (this._idx < 0 && !this._cleared && this.options.length) this._idx = 0; }
    replaceChildren(...kids) { this.children = []; this._idx = -1; this._cleared = false; this.append(...kids); }
    get value() { const o = this.options[this._idx]; return o ? o.value : ""; }
    set value(v) { this._idx = this.options.findIndex((o) => o.value === v); this._cleared = this._idx < 0; }
    get selectedIndex() { return this._idx; }
  }
  const make = (tag) => (tag === "select" ? new Select() : tag === "option" ? new Option() : new Element(tag));

  const byId = new Map();
  const root = new Element("html");
  const scripts = [];
  {
    const VOID = new Set(["meta", "link", "input", "br", "img", "hr"]);
    const tok = /<!--[\s\S]*?-->|<!doctype[^>]*>|<\/(\w+)\s*>|<(\w+)((?:\s+[^\s=>\/]+(?:=(?:"[^"]*"|'[^']*'|[^\s>]+))?)*)\s*\/?>|([^<]+)/gi;
    const stack = [root];
    let m;
    while ((m = tok.exec(html))) {
      if (m[1]) { const t = m[1].toLowerCase(); while (stack.length > 1 && stack.pop().tagName.toLowerCase() !== t); continue; }
      if (m[4] !== undefined) { if (m[4].trim()) stack[stack.length - 1].append(new Text(m[4].replace(/\s+/g, " "))); continue; }
      if (!m[2]) continue;
      const tag = m[2].toLowerCase(), e = make(tag);
      for (const a of m[3].matchAll(/([^\s=]+)(?:=(?:"([^"]*)"|'([^']*)'|([^\s>]+)))?/g)) {
        const v = a[2] ?? a[3] ?? a[4] ?? "";
        e.attrs[a[1]] = v;
        if (a[1] === "id") { e.id = v; byId.set(v, e); }
        if (a[1] === "class") e.className = v;
        if (a[1] === "checked") e.checked = true;
        if (a[1] === "hidden") e.hidden = true;
        if (a[1] === "type") e.type = v;
      }
      if (tag === "script" && e.attrs.src) scripts.push(e.attrs.src);
      stack[stack.length - 1].append(e);
      if (!VOID.has(tag) && !/\/>$/.test(m[0])) stack.push(e);
    }
  }
  const document = {
    activeElement: null,
    body: root.querySelector("body") || new Element("body"),
    getElementById: (id) => byId.get(id) || null,
    createElement: (t) => make(String(t).toLowerCase()),
    createElementNS: (_, t) => make(t),
    createTextNode: (s) => new Text(s),
    querySelector: (sel) => root.querySelector(sel),
    listeners: {},
    addEventListener: Element.prototype.addEventListener,
    dispatch: Element.prototype.dispatch,
  };
  return { Element, document, root, scripts };
};
