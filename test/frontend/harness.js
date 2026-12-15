// Loads the UI scripts of frontend/ without a browser: the scripts run in a
// vm context with a fake page, a fake backend and a fake clock. State is made
// reactive by the app's own copy of Alpine.js, so objects behave as in the app.
// No npm packages are needed; run with: node --test 'test/frontend/*.test.js'
'use strict';
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { pathToFileURL } = require('node:url');

const ROOT = path.resolve(__dirname, '../../frontend');
const html = fs.readFileSync(path.join(ROOT, 'index.html'), 'utf8');
// The scripts in the order index.html loads them.
const scripts = [...html.matchAll(/<script(?: defer)? src="([^"]+)"/g)].map((m) => m[1]);

// plain copies a value out of the vm context, for assert.deepEqual.
const plain = (v) => (v === undefined ? undefined : JSON.parse(JSON.stringify(v)));

// settle lets every promise that can go on do so.
async function settle() { for (let i = 0; i < 5; i++) await new Promise((r) => setImmediate(r)); }

// deferred is a promise ended from outside, for answers that come late.
function deferred() {
  const d = {};
  d.promise = new Promise((resolve, reject) => Object.assign(d, { resolve, reject }));
  return d;
}

function element(props = {}) {
  return {
    tagName: 'DIV', type: '', disabled: false, tabIndex: 0, offsetParent: {}, focused: 0, width: 200, css: {},
    style: {}, dataset: {}, scrollHeight: 500, scrollTop: 0,
    focus() { this.focused++; }, blur() {}, scrollTo() {}, querySelectorAll() { return []; },
    getBoundingClientRect() { return { width: this.width }; },
    ...props,
  };
}

// load runs the scripts and returns the page:
//   ui        the component named in index.html (x-data)
//   backend   the fake Go methods: set backend.List = (...args) => answer;
//             a method that is called without being set rejects
//   calls     every call as [method, ...args]
//   emit      sends a backend event
//   fire      sends a window event to the listeners of the UI
//   advance   moves the clock on and runs the timers that are due
//   run       evaluates an expression in the context of the scripts
function load({ storage = {}, languages = ['en-US'], backend = {}, runtime = true } = {}) {
  const calls = [];
  const events = {}; // backend events
  const listeners = {}; // window events
  const documentListeners = {};
  let now = Date.UTC(2026, 0, 2, 3, 4, 5);
  let timerSeq = 0;
  const timers = new Map();
  const addTimer = (fn, ms, every) => { timers.set(++timerSeq, { fn, at: now + (ms || 0), every }); return timerSeq; };

  const refs = {};
  const watchers = {};
  const components = {};
  const root = element();
  const document = {
    documentElement: root, body: element(), title: '', hidden: false, activeElement: element(), modal: null, invalid: null,
    addEventListener(name, fn) { (documentListeners[name] ||= []).push(fn); },
    removeEventListener() {}, dispatchEvent() {}, querySelectorAll() { return []; }, createElement: () => element(),
    querySelector(sel) { return sel === '.modal' ? this.modal : sel === '.modal .invalid' ? this.invalid : null; },
  };
  class FakeDate extends Date {
    constructor(...a) { if (a.length) super(...a); else super(now); }
    static now() { return now; }
  }
  const context = {
    console, document, URLSearchParams, TextEncoder, TextDecoder, atob, btoa,
    navigator: { languages, language: languages[0] },
    Date: FakeDate,
    localStorage: {
      getItem: (k) => (k in storage ? storage[k] : null),
      setItem: (k, v) => { storage[k] = String(v); },
    },
    setTimeout: (fn, ms) => addTimer(fn, ms), clearTimeout: (id) => timers.delete(id),
    setInterval: (fn, ms) => addTimer(fn, ms, ms), clearInterval: (id) => timers.delete(id),
    requestAnimationFrame: (fn) => addTimer(fn, 16),
    queueMicrotask() {}, // Alpine starts itself with this; there is no page to start on
    MutationObserver: class { observe() {} disconnect() {} takeRecords() { return []; } },
    getComputedStyle: (el) => el.css,
    CustomEvent: class {}, Element: class {}, ShadowRoot: class {}, HTMLElement: class {},
    innerHeight: 800,
    addEventListener(name, fn) { (listeners[name] ||= new Set()).add(fn); },
    removeEventListener(name, fn) { listeners[name]?.delete(fn); },
  };
  context.window = context;
  context.globalThis = context;
  const app = new Proxy(backend, {
    get: (t, name) => (...args) => {
      calls.push([name, ...args.map(plain)]);
      if (!(name in t)) return Promise.reject(`unexpected call of ${name}`);
      // Wails hands over copies and reports errors as strings.
      try { return Promise.resolve(t[name](...args)).then(plain); } catch (e) { return Promise.reject(String(e)); }
    },
  });
  const connectRuntime = () => {
    context.go = { main: { App: app } };
    context.runtime = {
      EventsOn: (name, fn) => { events[name] = fn; },
      OnFileDrop: (fn) => { events['file-drop'] = fn; },
    };
  };
  if (runtime) connectRuntime();

  vm.createContext(context);
  const run = (code) => vm.runInContext(code, context);
  for (const s of scripts) {
    const file = path.join(ROOT, s);
    vm.runInContext(fs.readFileSync(file, 'utf8'), context, { filename: pathToFileURL(file).href });
  }
  const { Alpine } = context;
  Alpine.data = (name, make) => { components[name] = make; };
  for (const fn of documentListeners['alpine:init'] || []) fn();
  const name = /x-data="(\w+)"/.exec(html)[1];
  const raw = components[name]();
  const ui = Alpine.reactive(raw);
  raw.$refs = refs;
  raw.$nextTick = (fn) => { Promise.resolve().then(fn); };
  raw.$watch = (key, fn) => { watchers[key] = fn; };

  return {
    ui, backend, calls, storage, refs, watchers, document, root, context, run, timers, connectRuntime,
    called: (method) => calls.filter((c) => c[0] === method).map((c) => c.slice(1)),
    emit: (event, data) => events[event](data),
    drop: (paths) => events['file-drop'](0, 0, paths),
    fire: (event, data = {}) => { for (const fn of [...(listeners[event] || [])]) fn(data); },
    listening: (event) => (listeners[event] || new Set()).size,
    skip: (ms) => { now += ms; }, // time passes while something runs
    async advance(ms) {
      const end = now + ms;
      await settle();
      for (;;) {
        const due = [...timers].filter(([, t]) => t.at <= end).sort((a, b) => a[1].at - b[1].at)[0];
        if (!due) break;
        const [id, t] = due;
        now = Math.max(now, t.at);
        if (t.every) t.at += t.every; else timers.delete(id);
        t.fn();
        await settle();
      }
      now = end;
    },
    toasts: () => plain(ui.toasts.map((t) => t.kind + ': ' + t.text)),
  };
}

// key makes a keydown event; calls of preventDefault are counted.
function key(k, props = {}) {
  const ev = { key: k, target: element(props.target), prevented: 0, preventDefault() { this.prevented++; }, ...props };
  ev.target = element(props.target);
  return ev;
}

module.exports = { load, plain, settle, deferred, element, key, html, scripts, ROOT };
