import { test } from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import { runMain } from './page.mjs';

// Runs the shipped page scripts (see page.mjs) with a minimal DOM stub and
// drives the attention alerts through successive /api/tree polls.

class El {
    constructor(name) {
        this.name = name;
        this.innerHTML = '';
        this.textContent = '';
        this.title = '';
        this.hidden = false;
        this.value = '';
        this.style = {setProperty() {}, removeProperty() {}};
        this.dataset = {};
        const cls = new Set();
        this.classList = {
            add: c => cls.add(c), remove: c => cls.delete(c),
            toggle: (c, on) => on ? cls.add(c) : cls.delete(c), has: c => cls.has(c),
        };
    }
    addEventListener() {}
    setAttribute(k, v) { (this.attrs ||= {})[k] = String(v); }
    scrollIntoView() {}
    querySelector() { return null; }
    querySelectorAll() { return []; }
    getBoundingClientRect() { return {right: 0, width: 0}; }
}

// extra: globals added to (or replacing) the page context, e.g. navigator
function boot(first, store = {}, extra = {}) {
    const els = new Map();
    const el = sel => {
        if (sel.includes(' ')) return null; // descendant lookups: nothing rendered inside the stubs
        if (!els.has(sel)) els.set(sel, new El(sel));
        return els.get(sel);
    };
    let tree = first; // the page's own first load reads it: the baseline
    const played = [], docOn = {};
    const ctx = {
        document: {
            documentElement: new El('html'), title: '', body: new El('body'),
            querySelector: el, querySelectorAll: () => [],
            addEventListener: (ev, fn) => (docOn[ev] = docOn[ev] || []).push(fn),
        },
        fetch: async u => u.replace(/\?.*$/, '') === '/api/tree' ? {ok: true, json: async () => tree} : {ok: false, status: 404},
        I18N: {tr: k => k, LANGS: [], curLang: () => 'en', setLang() {}, locale: () => 'en-US'},
        localStorage: {
            getItem: k => k in store ? store[k] : null,
            setItem: (k, v) => { store[k] = String(v); },
            removeItem: k => { delete store[k]; },
        },
        Audio: class {
            constructor(src) { this.src = src; }
            play() { played.push(this.src); return Promise.resolve(); }
        },
        CSS: {escape: s => s},
        window: {addEventListener() {}},
        matchMedia: () => ({matches: false, addEventListener() {}}),
        setInterval: () => 0,
        AbortController,
        setTimeout: () => 0,
        clearTimeout() {},
        console,
        ...extra,
    };
    runMain(ctx);
    return {
        ctx, els, played, store,
        fire: ev => (docOn[ev] || []).forEach(fn => fn({type: ev})),
        async poll(t) {
            tree = t;
            await ctx.load();
        },
        row: () => els.get('#treebody').innerHTML,
        run: code => vm.runInContext(code, ctx),
    };
}

const sess = (o = {}) => ({
    id: 's1', parent: null, title: 'fix session', agent: 'build', model: null, dir: '/p',
    maxctx: 900, in: 10, out: 20, reason: 5, cr: 7, cw: 8,
    created: Date.now() - 100000, updated: Date.now(), dur: 100000,
    active: true, beats: [], children: [], subtree: {in: 10, out: 20, reason: 5, cr: 7, cw: 8}, ...o,
});

const settle = () => new Promise(r => setTimeout(r, 0));

test('first poll records the baseline only: no sound, no blinking', async () => {
    const b = boot([sess({state: 'ask'})]);
    await settle();
    assert.deepEqual(b.played, []);
    assert.ok(!b.row().includes('attn'));
});

test('question, permission and done each play their own sound and blink until clicked', async () => {
    const b = boot([sess({state: 'busy'})]);
    await settle();
    await b.poll([sess({state: 'ask'})]);
    assert.deepEqual(b.played, ['/sounds/ask.oga']);
    assert.ok(b.row().includes('attn attn-ask'));

    await b.poll([sess({state: 'ask'})]);
    assert.equal(b.played.length, 1, 'an unchanged state rings once');

    await b.poll([sess({state: 'perm'})]);
    assert.equal(b.played.at(-1), '/sounds/perm.oga');
    assert.ok(b.row().includes('attn attn-perm'));

    await b.poll([sess({state: 'idle'})]);
    assert.equal(b.played.at(-1), '/sounds/done.oga');
    assert.ok(b.row().includes('attn attn-done'));

    b.ctx.dismissAttn('s1');
    assert.ok(!b.row().includes('attn'));
});

test('done waits for the whole subtree; a subagent question blinks on its collapsed parent', async () => {
    const tree = (root, kid) => [sess({state: root, children: [sess({id: 'k1', parent: 's1', state: kid})]})];
    const b = boot(tree('busy', 'busy'));
    await settle();
    await b.poll(tree('idle', 'busy'));
    assert.deepEqual(b.played, [], 'a subagent still works: not done');
    await b.poll(tree('idle', 'idle'));
    assert.deepEqual(b.played, ['/sounds/done.oga']);
    assert.ok(!b.row().includes('data-id="k1" title='), 'subagents never get a done mark');

    await b.poll(tree('busy', 'busy'));
    assert.ok(!b.row().includes('attn'), 'a new turn clears done');
    b.run("COLLAPSED.add('s1')");
    await b.poll(tree('busy', 'perm'));
    assert.match(b.row(), /class="node root[^"]* attn attn-perm" data-id="s1" title="node.attn.inside"/);
});

test('a mark goes away when the human already reacted in the terminal', async () => {
    const b = boot([sess({state: 'busy'})]);
    await settle();
    await b.poll([sess({state: 'ask'})]);
    await b.poll([sess({state: 'busy'})]);
    assert.ok(!b.row().includes('attn'));
});

test('toggles: off by choice silences sound and hides blinking; marks survive a reload', async () => {
    const b = boot([sess({state: 'busy'})], {alerts: JSON.stringify({sound: false, blink: false})});
    await settle();
    await b.poll([sess({state: 'ask'})]);
    assert.deepEqual(b.played, []);
    assert.ok(!b.row().includes('attn'));
    assert.ok(!b.els.get('#sndbtn').checked, 'the sound checkbox in settings is off');

    const r = boot([sess({state: 'ask'})], {...b.store, alerts: JSON.stringify({sound: true, blink: true})});
    await settle();
    assert.ok(r.row().includes('attn attn-ask'), 'an unanswered question still blinks after reload');
    assert.deepEqual(r.played, []);
});

const fakeAudioContext = notes => class {
    constructor() { this.state = 'running'; this.currentTime = 0; this.destination = {}; this.sampleRate = 8000; }
    createOscillator() {
        const p = () => {};
        const o = {frequency: {setValueAtTime: f => notes.push({wave: o.type, f}), exponentialRampToValueAtTime: p}, connect: g => g, start: p, stop: p};
        return o;
    }
    createGain() {
        const g = {gain: {setValueAtTime() {}, linearRampToValueAtTime() {}, exponentialRampToValueAtTime() {}}, connect: d => d};
        return g;
    }
};

test('a synthesized sound plays its pattern at the chosen volume instead of the chime file', async () => {
    const notes = [];
    const b = boot([sess({state: 'busy'})], {alerts: JSON.stringify({tone: 'alarm', vol: 30})});
    let master = null;
    const AC = fakeAudioContext(notes);
    b.ctx.AudioContext = class extends AC {
        createGain() { const g = super.createGain(); master = master || g; return g; }
    };
    await settle();
    await b.poll([sess({state: 'perm'})]);
    assert.deepEqual(b.played, [], 'no chime file played');
    assert.equal(notes.length, 3, 'perm rings three notes');
    assert.ok(notes.every(x => x.wave === 'square'));
    assert.equal(master.gain.value, .3);
});

test('chimes play the file at the chosen volume; unknown and old settings map onto the list', async () => {
    const b = boot([sess({state: 'busy'})], {alerts: JSON.stringify({tone: 'chimes', vol: 40})});
    await settle();
    await b.poll([sess({state: 'ask'})]);
    assert.deepEqual(b.played, ['/sounds/ask.oga']);
    assert.equal(b.run("SOUNDS.ask.volume"), .4);

    for (const [old, now] of [['sharp', 'alarm'], ['soft', 'chimes'], [1, 'chimes'], [3, 'beep'], ['bogus', 'chimes']]) {
        const r = boot([sess({state: 'busy'})], {alerts: JSON.stringify({tone: old})});
        assert.equal(r.run('ALERT.tone'), now, `tone ${old}`);
        assert.equal(r.run('ALERT.vol'), 60, 'default volume');
    }
});

test('every sound in the list has a label and the picker shows them all', () => {
    const b = boot([sess()]);
    b.run('buildSoundPicker()');
    const ids = b.run('SND.map(x => x.id)');
    const html = b.els.get('#sndsel').innerHTML;
    for (const id of ids) assert.ok(html.includes(`value="${id}"`), id);
    assert.deepEqual(Object.keys(b.run('SND_LABEL')).sort(), [...ids].sort());
});

test('a browser-blocked sound shows on the gear button too, until the first interaction', async () => {
    const nav = {userActivation: {hasBeenActive: false}};
    const b = boot([sess()], {}, {navigator: nav});
    const gear = b.els.get('#gearbtn'), chk = b.els.get('#sndchk');
    assert.ok(chk.classList.has('blocked'), 'the sound checkbox in the closed menu is amber');
    assert.ok(gear.classList.has('blocked'), 'the gear in the header is amber');
    assert.equal(gear.title, 'alert.sound.blocked');

    b.fire('pointerdown'); // any click unlocks audio
    assert.ok(!chk.classList.has('blocked'));
    assert.ok(!gear.classList.has('blocked'), 'the gear turns back to normal');
    assert.equal(gear.title, 'gear.title');

    // the autoplay policy rejects a later play: amber again until a key or click
    const r = boot([sess({state: 'busy'})], {}, {
        Audio: class { play() { return Promise.reject(new Error('NotAllowedError')); } },
    });
    await settle();
    assert.ok(!r.els.get('#gearbtn').classList.has('blocked'), 'no navigator.userActivation: not blocked up front');
    await r.poll([sess({state: 'ask'})]);
    await settle();
    assert.ok(r.els.get('#gearbtn').classList.has('blocked'), 'a rejected play marks the gear');
    r.fire('keydown');
    assert.ok(!r.els.get('#gearbtn').classList.has('blocked'));

    // sound switched off: nothing to warn about
    const off = boot([sess()], {alerts: JSON.stringify({sound: false})}, {navigator: nav});
    assert.ok(!off.els.get('#gearbtn').classList.has('blocked'));
    assert.equal(off.els.get('#gearbtn').title, 'gear.title');
});
