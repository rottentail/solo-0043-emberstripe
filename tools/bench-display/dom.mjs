// Minimal DOM/browser shim used to drive the workbench modules headlessly.
// It models just enough of the browser contract for the panels: elements,
// attributes, events, forms, canvas contexts, observers, media elements and
// callbacks. It is test scaffolding only; production code never imports it.

export class ClassList {
  constructor() { this.set = new Set(); }
  add(...names) { for (const name of names) this.set.add(name); }
  remove(...names) { for (const name of names) this.set.delete(name); }
  contains(name) { return this.set.has(name); }
  toggle(name, force) {
    const on = force === undefined ? !this.set.has(name) : Boolean(force);
    if (on) this.set.add(name); else this.set.delete(name);
    return on;
  }
}

export class Element {
  constructor(tag, doc) {
    this.tagName = tag.toUpperCase();
    this.ownerDocument = doc;
    this.attributes = new Map();
    this.dataset = {};
    this.children = [];
    this.parent = null;
    this.listeners = new Map();
    this.hidden = false;
    this.disabled = false;
    this.value = '';
    this.textContent = '';
    this.className = '';
    this.classList = new ClassList();
    this.options = [];
    this.selectedIndex = -1;
    this.clientWidth = 100;
    this.clientHeight = 100;
    this.width = 0;
    this.height = 0;
    this.currentTime = 0;
    this.readyState = 0;
    this.download = '';
    this.href = '';
    this.named = {};
    this._query = new Map();
  }
  setAttribute(name, value) { this.attributes.set(name, String(value)); }
  getAttribute(name) { return this.attributes.has(name) ? this.attributes.get(name) : null; }
  removeAttribute(name) { this.attributes.delete(name); }
  hasAttribute(name) { return this.attributes.has(name); }
  toggleAttribute(name, force) {
    const on = force === undefined ? !this.hasAttribute(name) : Boolean(force);
    if (on) this.setAttribute(name, ''); else this.removeAttribute(name);
    return on;
  }
  get src() { return this.getAttribute('src') || ''; }
  set src(value) { this.setAttribute('src', value); }
  get valueAsNumber() { return Number(this.value); }
  get elements() { return this.named; }
  append(...nodes) {
    for (const node of nodes) {
      if (node.parent) node.parent.children = node.parent.children.filter((child) => child !== node);
      node.parent = this;
      this.children.push(node);
    }
  }
  appendChild(node) { this.append(node); return node; }
  replaceChildren(...nodes) { this.children = []; this.append(...nodes); }
  remove() {
    if (!this.parent) return;
    this.parent.children = this.parent.children.filter((child) => child !== this);
    this.parent = null;
  }
  addEventListener(type, fn) {
    if (!this.listeners.has(type)) this.listeners.set(type, []);
    this.listeners.get(type).push(fn);
  }
  removeEventListener(type, fn) {
    this.listeners.set(type, (this.listeners.get(type) || []).filter((item) => item !== fn));
  }
  dispatch(type, init = {}) {
    const event = {
      type,
      target: this,
      currentTarget: this,
      defaultPrevented: false,
      preventDefault() { this.defaultPrevented = true; },
      ...init,
    };
    for (const fn of [...(this.listeners.get(type) || [])]) {
      try {
        fn(event);
      } catch (error) {
        this.ownerDocument.recordError(this, type, error);
      }
    }
    return event;
  }
  getBoundingClientRect() { return { left: 0, top: 0, width: this.clientWidth, height: this.clientHeight }; }
  getContext() {
    if (!this._context) this._context = new Context();
    return this._context;
  }
  querySelector(selector) {
    if (this._query.has(selector)) return this._query.get(selector);
    if (selector.startsWith('#')) return this.ownerDocument.getElementById(selector.slice(1));
    return null;
  }
  querySelectorAll(selector) { const found = this.querySelector(selector); return found ? [found] : []; }
  load() { this.readyState = 0; this.dispatch('loadstart'); }
}

export class Select extends Element {
  constructor(doc, choices, value) {
    super('select', doc);
    for (const choice of choices) {
      const option = doc.createElement('option');
      option.value = choice.value;
      option.textContent = choice.label ?? choice.value;
      option.disabled = Boolean(choice.disabled);
      this.options.push(option);
    }
    this.value = value;
  }
  get value() { return this.options[this.selectedIndex]?.value ?? ''; }
  set value(value) {
    if (!this.options) return;
    this.selectedIndex = this.options.findIndex((option) => option.value === value);
  }
}

class Context {
  constructor() { this.ops = []; }
  setTransform(...args) { this.ops.push(['setTransform', args]); }
  setLineDash(args) { this.ops.push(['setLineDash', args]); }
  beginPath() { this.ops.push(['beginPath']); }
  moveTo(...args) { this.ops.push(['moveTo', args]); }
  lineTo(...args) { this.ops.push(['lineTo', args]); }
  stroke() { this.ops.push(['stroke', this.strokeStyle]); }
  fillRect(...args) { this.ops.push(['fillRect', this.fillStyle, args]); }
  rect(...args) { this.ops.push(['rect', args]); }
  clip() { this.ops.push(['clip']); }
  save() { this.ops.push(['save']); }
  restore() { this.ops.push(['restore']); }
}

export class Document {
  constructor() {
    this.byId = new Map();
    this.errors = [];
    this.main = null;
  }
  createElement(tag) { return new Element(tag, this); }
  getElementById(id) { return this.byId.get(id) || null; }
  querySelector(selector) {
    if (selector === 'main[data-reel]') return this.main;
    if (selector.startsWith('#')) return this.getElementById(selector.slice(1));
    return null;
  }
  querySelectorAll(selector) { const found = this.querySelector(selector); return found ? [found] : []; }
  add(element) { if (element.id) this.byId.set(element.id, element); return element; }
  recordError(element, type, error) {
    this.errors.push({
      id: element.id || null,
      type,
      message: String(error && error.message ? error.message : error),
    });
  }
}

export function element(doc, tag, id, extras = {}) {  const node = doc.createElement(tag);
  node.id = id;
  doc.add(node);
  Object.assign(node, extras);
  return node;
}

export function form(doc, id, fields, buttonLabel) {
  const node = element(doc, 'form', id);
  for (const [name, node2] of Object.entries(fields)) {
    node.named[name] = node2;
    node2.setAttribute('name', name);
    node._query.set(`[name="${name}"]`, node2);
    node.append(node2);
  }
  if (buttonLabel !== undefined) {
    const button = element(doc, 'button', '', { textContent: buttonLabel, type: 'submit' });
    node.named.button = button;
    node._query.set('button', button);
    node._query.set('button[type="submit"]', button);
    node.append(button);
  }
  return node;
}

export function readings(doc, id, keys) {
  const node = element(doc, 'dl', id);
  for (const key of keys) {
    const row = doc.createElement('div');
    const term = doc.createElement('dt');
    const value = doc.createElement('dd');
    value.setAttribute('data-value', key);
    value.textContent = '—';
    row.append(term, value);
    node.append(row);
    node._query.set(`[data-value="${key}"]`, value);
  }
  return node;
}

export function installGlobals(doc, fetchImpl) {
  globalThis.document = doc;
  globalThis.FormData = class FormData {
    constructor(target) {
      // Only successful controls carry a name; buttons stay out of the body.
      this.data = new Map(Object.entries(target.named)
        .filter(([, node]) => node.hasAttribute('name'))
        .map(([key, node]) => [key, node.value]));
    }
    entries() { return this.data.entries(); }
    get(key) { return this.data.get(key); }
    [Symbol.iterator]() { return this.data.entries(); }
  };
  globalThis.ResizeObserver = class ResizeObserver {
    constructor(fn) { this.fn = fn; }
    observe() { setTimeout(() => this.fn(), 0); }
  };
  globalThis.fetch = fetchImpl;
  globalThis.devicePixelRatio = 1;
  globalThis.window = globalThis;
}
