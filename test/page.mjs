// The page's scripts as the browser loads them: index.html is a shell whose
// <script src="/js/…"> tags list the UI's classic scripts in load order. The
// tests read that order from index.html, so they always run the shipped code.
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const src = p => new URL('../src/' + p, import.meta.url);
export const html = readFileSync(src('index.html'), 'utf8');

const tags = [...html.matchAll(/<script src="\/(js\/[\w-]+\.js)(?:\?[^"]*)?"><\/script>/g)].map(m => m[1]);
if (!tags.length) throw new Error('no <script src="/js/…"> tags in index.html');
// every /js/ reference must be a tag parsed above: a tag with extra attributes
// (defer, type…) would otherwise drop out of the tests unnoticed
const refs = (html.match(/\/js\//g) || []).length;
if (refs !== tags.length) throw new Error(`index.html references /js/ ${refs} times but ${tags.length} <script src="/js/…"> tags parsed`);
// settings-sync.js runs before i18n.js; the main scripts follow i18n.js
const i18n = html.indexOf('<script src="/i18n.js"></script>');
if (i18n < 0) throw new Error('i18n.js tag not found in index.html');

/** All page scripts in load order: [{file, code}]. */
export const scripts = tags.map(file => ({ file, code: readFileSync(src(file), 'utf8') }));

/** The main scripts (those after i18n.js) in load order: [{file, code}]. */
export const mainScripts = scripts.filter(s => html.indexOf(`/${s.file}`) > i18n);

/** The main scripts' sources concatenated in load order. */
export const mainSource = mainScripts.map(s => s.code).join('\n');

/**
 * The pure FILTER-LOGIC blocks (base.js, period.js), run together in a
 * sandbox in load order: their module.exports merged.
 */
export function logic() {
    const blocks = [...mainSource.matchAll(/\/\/\s*FILTER-LOGIC-START([\s\S]*?)\/\/\s*FILTER-LOGIC-END/g)].map(m => m[1]);
    if (!blocks.length) throw new Error('no FILTER-LOGIC block in the page scripts');
    const mod = { exports: {} };
    vm.runInNewContext(blocks.join('\n'), { module: mod, console, SNAME: {} });
    return mod.exports;
}

/** index.html plus every page script: the text the whole UI is made of. */
export const pageText = [html, ...scripts.map(s => s.code)].join('\n');

/**
 * Runs the main scripts in ctx (contextified here) one by one, like the
 * browser runs consecutive classic scripts: one global scope, top-level
 * declarations shared, but a script only sees functions of earlier ones.
 */
export function runMain(ctx) {
    vm.createContext(ctx);
    for (const s of mainScripts) vm.runInContext(s.code, ctx, { filename: 'src/' + s.file });
    return ctx;
}

// --- a minimal DOM / fetch stub to boot the page in tests ---
// boot(routes, extra) runs the main scripts with fetch answering routes
// ({url: body | async () => body}); extra adds globals (localStorage…).
// ctx.listeners holds every listener the scripts added, for smoke tests.

// listeners every addEventListener of the current boot recorded: [{on, type, fn}]
let LISTENERS = [];

class El {
    constructor(name) {
        this.name = name;
        this._html = '';
        this.writes = 0;
        this.textContent = '';
        this.title = '';
        this.hidden = false;
        this.value = '';
        this.lang = '';
        this.style = {setProperty() {}, removeProperty() {}};
        this.dataset = {};
        this.classList = {add() {}, remove() {}, toggle() {}};
    }
    get innerHTML() { return this._html; }
    set innerHTML(v) { this._html = String(v); this.writes++; }
    addEventListener(type, fn) { LISTENERS.push({on: this.name, type, fn}); }
    setAttribute(k, v) { (this.attrs ||= {})[k] = String(v); }
    getAttribute(k) { return this.attrs?.[k] ?? null; }
    closest() { return null; }
    matches() { return false; }
    contains() { return false; }
    scrollIntoView() {}
    querySelector() { return null; }
    querySelectorAll() { return []; }
    getBoundingClientRect() { return {right: 0, width: 0}; }
}

export function boot(routes = {}, extra = {}) {
    const listeners = LISTENERS = [];
    const els = new Map();
    const el = sel => {
        if (!els.has(sel)) els.set(sel, new El(sel));
        return els.get(sel);
    };
    const document = {
        documentElement: new El('html'),
        title: '',
        body: new El('body'),
        querySelector: sel => sel === '#tree .rninput' ? null : el(sel),
        querySelectorAll: () => [],
        addEventListener: (type, fn) => listeners.push({on: 'document', type, fn}),
        createElement: name => {
            const e = new El(name);
            e.on = {};
            e.addEventListener = (t, fn) => { e.on[t] = fn; listeners.push({on: name, type: t, fn}); };
            e.focus = () => {};
            e.remove = () => {};
            return e;
        },
    };
    const rmap = new Map(Object.entries(routes));
    const fetchLog = [];
    const fetch = async u => {
        u = u.replace(/\?.*$/, ''); // /api/tree?beats=…
        fetchLog.push(u);
        let body = rmap.get(u);
        if (typeof body === 'function') body = await body(); // a slow route
        return body ? {ok: true, json: async () => body} : {ok: false, status: 404};
    };
    const I18N = {
        tr: k => k,
        LANGS: [],
        curLang: () => 'en',
        setLang() {},
        locale: () => 'en-US',
    };
    const ctx = {
        document, fetch, I18N, fetchLog, els, listeners,
        routes: rmap,
        window: {addEventListener: (type, fn) => listeners.push({on: 'window', type, fn})},
        matchMedia: () => ({matches: false, addEventListener() {}}),
        CSS: {escape: s => s},
        setInterval: () => 0,
        AbortController,
        setTimeout,
        clearTimeout,
        console,
        ...extra,
    };
    runMain(ctx);
    return ctx;
}

export const settle = async () => {
    await new Promise(r => setTimeout(r, 0));
    await new Promise(r => setTimeout(r, 0));
};

export const sess = (o = {}) => ({
    id: 's1', parent: null, title: 'fix session', agent: 'build', model: null, dir: '/p',
    maxctx: 900, in: 10, out: 20, reason: 5, cr: 7, cw: 8,
    created: Date.now() - 60000, updated: Date.now(), dur: 100000,
    active: false, beats: [], children: [], subtree: {in: 10, out: 20, reason: 5, cr: 7, cw: 8}, ...o,
});

// storage is a localStorage stub holding the given items.
export const storage = items => {
    const m = new Map(Object.entries(items));
    return {
        get length() { return m.size; },
        key: i => [...m.keys()][i] ?? null,
        getItem: k => m.has(k) ? m.get(k) : null,
        setItem: (k, v) => m.set(k, String(v)),
        removeItem: k => m.delete(k),
    };
};
