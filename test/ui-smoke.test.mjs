import { test } from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import { readFileSync } from 'node:fs';
import { html, scripts, boot, settle, sess, storage } from './page.mjs';

// Smoke tests for the whole UI, not one feature: a function deleted or renamed
// in one script while another script or an onclick="…" in index.html still
// calls it leaves a button silently dead (a ReferenceError only in the browser
// console). Both tests below catch that for every control, in well under a second.

const i18nSrc = readFileSync(new URL('../src/i18n.js', import.meta.url), 'utf8');
const inlineScripts = [...html.matchAll(/<script>([\s\S]*?)<\/script>/g)].map(m => m[1]);
const handlers = [...html.matchAll(/\son([a-z]+)="([^"]*)"/g)].map(m => ({type: m[1], code: m[2]}));

// Browser globals the stubbed tests cannot see in node's globalThis.
const BROWSER = new Set(['alert', 'confirm', 'prompt', 'requestAnimationFrame', 'cancelAnimationFrame',
    'getSelection', 'getComputedStyle', 'Audio', 'Notification', 'open', 'close', 'print', 'scrollTo']);
const KEYWORDS = new Set(('if for while switch catch function return typeof new await async super import yield '
    + 'delete void in of do else case throw instanceof').split(' '));

// strip drops comments, strings, template literals and regex literals, so
// only code is left to scan for calls.
function strip(s) {
    return s
        .replace(/\/\*[\s\S]*?\*\//g, ' ')
        .replace(/`(?:\\.|[^`\\])*`/g, '``')
        .replace(/'(?:\\.|[^'\\\n])*'/g, "''")
        .replace(/"(?:\\.|[^"\\\n])*"/g, '""')
        .replace(/([(,=:[!&|?{};]|\breturn)\s*\/(?![/*])(?:\\.|\[(?:\\.|[^\]\\\n])*\]|[^/\\\n[])+\/[a-z]*/g, '$1 /re/')
        .replace(/(^|[^:\\])\/\/.*$/gm, '$1');
}

// declared collects every name the code declares: functions, classes,
// variables (also destructured and comma-listed), parameters.
function declared(code) {
    const d = new Set();
    const add = list => list.split(/[,\s=.{}[\]:]+/).forEach(x => x && d.add(x.replace(/^\.\.\./, '')));
    for (const m of code.matchAll(/\b(?:function\s*\*?|const|let|var|class)\s+([A-Za-z_$][\w$]*)/g)) d.add(m[1]);
    for (const m of code.matchAll(/\b(?:const|let|var)\s*[{[]([^}\]]*)[}\]]/g)) add(m[1]);
    for (const m of code.matchAll(/\b(?:const|let|var)\s+[^;]*?,\s*([A-Za-z_$][\w$]*)\s*=/g)) d.add(m[1]);
    for (const m of code.matchAll(/\(([^()]*)\)\s*(?:=>|\{)/g)) add(m[1]);
    for (const m of code.matchAll(/([A-Za-z_$][\w$]*)\s*=>/g)) d.add(m[1]);
    return d;
}

test('every function the page calls is defined somewhere', () => {
    const code = strip([...scripts.map(s => s.code), ...inlineScripts, i18nSrc].join('\n'));
    const calls = strip(scripts.map(s => s.code).join('\n') + '\n' + handlers.map(h => h.code).join(';\n'));
    const decl = declared(code);
    const missing = new Set();
    for (const m of calls.matchAll(/(?<![.\w$])([A-Za-z_$][\w$]*)\s*\(/g)) {
        const n = m[1];
        if (!KEYWORDS.has(n) && !decl.has(n) && !BROWSER.has(n) && !(n in globalThis)) missing.add(n);
    }
    assert.deepEqual([...missing], [], 'called but never defined (deleted or renamed?)');
});

// fakeEvent is enough of an event for any handler to get past its first lines.
const fakeEvent = (type, target) => ({
    type, target, currentTarget: target, key: 'Escape', code: 'Escape', button: 0, buttons: 0,
    clientX: 0, clientY: 0, deltaY: 0, detail: 0, isComposing: false, altKey: false, ctrlKey: false,
    metaKey: false, shiftKey: false, dataTransfer: {setData() {}, getData: () => ''},
    preventDefault() {}, stopPropagation() {}, stopImmediatePropagation() {},
});

// keep records a ReferenceError; other errors are the stub DOM or the fake
// events falling short, not a missing name, so they are ignored.
const keep = (broken, label) => e => {
    if (e instanceof ReferenceError || e?.name === 'ReferenceError') broken.push(`${label}: ${e.message}`);
};

// run calls fn and keeps a ReferenceError it throws, sync or async.
async function run(label, fn, broken) {
    try { await fn(); } catch (e) { keep(broken, label)(e); }
}

test('every button, menu and inline handler runs without a ReferenceError', async (t) => {
    const broken = [];
    // timers and promises the handlers leave behind are checked the same way
    const later = keep(broken, 'deferred work');
    const timer = (f, ms, ...a) => setTimeout(() => {
        try { Promise.resolve(f(...a)).catch(later); } catch (e) { later(e); }
    }, Math.min(ms || 0, 5));
    process.on('unhandledRejection', later);
    t.after(() => process.off('unhandledRejection', later));
    const ctx = boot({
        '/api/tree': [sess({id: 's1', children: [sess({id: 'c1', parent: 's1', title: 'sub'})]}), sess({id: 's2', title: 'other'})],
        '/api/prompt/s1': {texts: ['hi']},
        '/api/calls/s1': {calls: []},
    }, {localStorage: storage({}), innerWidth: 1200, innerHeight: 800, alert() {}, confirm: () => false,
        setTimeout: timer, requestAnimationFrame: f => timer(f, 0),
        Audio: class { play() { return Promise.resolve(); } pause() {} }, getSelection: () => ({toString: () => ''}),
        getComputedStyle: () => ({getPropertyValue: () => ''})});
    await settle();
    await ctx.load();
    await settle();

    // drag handlers divide by the element's width: give the stub one
    const rect = {left: 0, top: 0, right: 600, bottom: 20, width: 600, height: 20, x: 0, y: 0};
    for (const sel of ['#spanbar', '#main', '#splitter']) ctx.document.querySelector(sel).getBoundingClientRect = () => rect;
    const listeners = ctx.listeners.slice();
    assert.ok(listeners.length >= 30, `only ${listeners.length} listeners recorded: the harness lost them`);
    for (const l of listeners) {
        await run(`${l.on} ${l.type} listener`, () => l.fn(fakeEvent(l.type, ctx.document.querySelector(l.on))), broken);
    }
    assert.ok(handlers.length >= 5, `only ${handlers.length} inline on…= handlers found in index.html`);
    for (const h of handlers) {
        ctx.event = fakeEvent(h.type, ctx.document.body);
        await run(`index.html on${h.type}="${h.code}"`, () => vm.runInContext(`(async function(event){${h.code}}).call(document.body, event)`, ctx), broken);
    }
    await settle();
    assert.deepEqual(broken, [], 'handlers calling something that does not exist');
});
