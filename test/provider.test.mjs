import { test } from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import { runMain } from './page.mjs';
import translations from '../src/i18n.js';

// Same harness as dbfield.test.mjs: run the exact shipped page scripts in a
// sandbox with a minimal DOM/fetch/localStorage stub, then check the merged
// view: every provider's sessions in one tree, each root marked with its
// provider's icon, and no provider switcher.

class El {
    constructor(name) {
        this.name = name;
        this._html = '';
        this.writes = 0;
        this.textContent = '';
        this.title = '';
        this.hidden = false;
        this.value = '';
        this.placeholder = '';
        this.style = {setProperty() {}, removeProperty() {}};
        this.dataset = {};
        this.handlers = {};
        this.classList = {add() {}, remove() {}, toggle() {}};
    }
    get innerHTML() { return this._html; }
    set innerHTML(v) { this._html = String(v); this.writes++; }
    addEventListener(ev, fn) { (this.handlers[ev] ||= []).push(fn); }
    setAttribute(k, v) { (this.attrs ||= {})[k] = String(v); }
    dispatch(ev) { for (const fn of this.handlers[ev] || []) fn(); }
    focus() {}
    scrollIntoView() {}
    appendChild(child) { this.child = child; child.parent = this; }
    remove() { if (this.parent) delete this.parent.child; }
    querySelector() { return null; }
    querySelectorAll() { return []; }
    getBoundingClientRect() { return {right: 0, width: 0}; }
}

function makeStorage() {
    const m = new Map();
    return {
        getItem: k => (m.has(k) ? m.get(k) : null),
        setItem: (k, v) => m.set(k, String(v)),
        removeItem: k => m.delete(k),
    };
}

function boot({routes = {}, stored = null, i18n = null, search = ''} = {}) {
    const els = new Map();
    const el = sel => {
        if (!els.has(sel)) els.set(sel, new El(sel));
        return els.get(sel);
    };
    const document = {
        documentElement: new El('html'),
        createElement: name => new El(name),
        title: '',
        body: new El('body'),
        querySelector: sel => sel === '#tree .rninput' ? null : el(sel), // no rename in progress
        querySelectorAll: () => [],
        addEventListener() {},
    };
    const rmap = new Map(Object.entries(routes));
    const fetchLog = [];
    const fetch = async (u, init = {}) => {
        u = u.replace(/\?.*$/, ''); // /api/tree?beats=…
        fetchLog.push({u, init});
        if (u === '/api/db' && (init.method || 'GET') === 'POST') {
            const body = JSON.parse(init.body);
            const res = rmap.get('POST /api/db');
            return {ok: !!res.ok, status: res.ok ? 200 : 400,
                    json: async () => ({ok: !!res.ok, provider: body.provider, path: body.path, error: res.error || ''})};
        }
        const body = rmap.get(u);
        return body ? {ok: true, json: async () => body}
                    : {ok: false, status: 404, json: async () => ({ok: false, error: 'not found'})};
    };
    const storage = makeStorage();
    for (const [k, v] of Object.entries(stored || {})) storage.setItem(k, v);
    const I18N = i18n || {
        tr: k => k,
        LANGS: [],
        curLang: () => 'en',
        setLang() {},
        locale: () => 'en-US',
    };
    const ctx = {
        location: {search, hash: ''}, URLSearchParams,
        document, fetch, I18N, els, routes: rmap, fetchLog, localStorage: storage,
        window: {addEventListener() {}},
        matchMedia: () => ({matches: false, addEventListener() {}}),
        CSS: {escape: s => s},
        setInterval: () => 0,
        AbortController,
        clearInterval() {},
        setTimeout,
        clearTimeout,
        console,
    };
    runMain(ctx);
    return ctx;
}

const settle = async () => {
    await new Promise(r => setTimeout(r, 0));
    await new Promise(r => setTimeout(r, 0));
    await new Promise(r => setTimeout(r, 0));
};

const sess = (prov, raw, o = {}) => ({
    id: prov + ':' + raw, parent: null, title: prov + ' session', agent: 'build', model: null, dir: '/p',
    maxctx: 900, in: 10, out: 20, reason: 5, cr: 7, cw: 8,
    created: Date.now() - 60000, updated: Date.now(), dur: 100000, prov,
    active: false, beats: [], children: [], subtree: {in: 10, out: 20, reason: 5, cr: 7, cw: 8}, ...o,
});

test('roots of every provider share one tree, each with its provider icon', async () => {
    const kid = sess('claude', 'k1', {parent: 'claude:s1', title: 'kid'});
    const ctx = boot({routes: {
        '/api/db': {sources: []},
        '/api/tree': [sess('claude', 's1', {children: [kid]}), sess('codex', 's1'), sess('gemini', 'g1')],
    }});
    await settle();
    const html = ctx.els.get('#treebody').innerHTML;
    assert.ok(html.includes('data-id="claude:s1"') && html.includes('data-id="codex:s1"'), 'both roots listed');
    assert.ok(html.includes("url('/icons/claude.svg')") && html.includes("url('/icons/codex.svg')"), 'roots carry their icon');
    assert.equal(html.split('class="provic').length - 1, 3, 'one icon per root, none on subagents');
    assert.match(html, /provltr" title="gemini">g</, 'a provider without an icon gets a letter badge');
    assert.equal(html.split('class="project"').length - 1, 1, 'same directory groups across providers');
});

test('the page never asks for or switches a provider', async () => {
    const ctx = boot({routes: {'/api/db': {sources: []}, '/api/tree': [sess('claude', 's1')]}});
    await settle();
    assert.ok(!ctx.fetchLog.some(f => f.u.startsWith('/api/provider')), 'no /api/provider calls');
    assert.equal(ctx.els.has('#provsel'), false, 'no provider dropdown is touched');
});

test('favourites and names stored under bare ids move to the qualified ids', async () => {
    const ctx = boot({
        routes: {'/api/db': {sources: []}, '/api/tree': [sess('claude', 's1'), sess('codex', 'x9')]},
        stored: {'ttree-settings': JSON.stringify({v: 2, chk: {only: false, marked: ['s1', 'gone']}, names: {x9: 'mine'}})},
    });
    await settle();
    const saved = JSON.parse(ctx.localStorage.getItem('ttree-settings'));
    assert.deepEqual(saved.chk.marked.sort(), ['claude:s1', 'gone']);
    assert.deepEqual(saved.names, {'codex:x9': 'mine'});
    assert.ok(ctx.els.get('#treebody').innerHTML.includes('mine'), 'the local name shows');
});

// Context composition: the opencode prefix capture states.
const ctxItems = [{kind: 'hidden', tokens: 90, est: 'inferred'}, {kind: 'user', tokens: 10, est: 'text'}];

test('no capture offer when the call is not capturable', async () => {
    const ctx = boot({routes: {'/api/db': {sources: []}, '/api/tree': []}});
    await settle();
    const html = ctx.renderCtx({ctx: 100, items: ctxItems}, 0);
    assert.ok(!html.includes('ctxcapbtn'), 'no capture button');
    assert.ok(!html.includes('ctx.kind.hidden.cap'), 'plain hidden name');
});

test('a capturable call without a capture offers to capture', async () => {
    const ctx = boot({routes: {'/api/db': {sources: []}, '/api/tree': []}});
    await settle();
    const html = ctx.renderCtx({ctx: 100, items: ctxItems, capturable: true}, 0);
    assert.match(html, /id="ctxcapbtn"[^>]* onclick="ctxCapture\(0\)">ctx\.cap\.btn</);
    assert.ok(html.includes('ctx.cap.explain'));
    assert.ok(!html.includes('ctx.cap.again'));
});

test('a stored capture shows its origin, a recapture button and the capture-aware rest', async () => {
    const ctx = boot({routes: {'/api/db': {sources: []}, '/api/tree': []}});
    await settle();
    const html = ctx.renderCtx({ctx: 100, capturable: true,
        capture: {time: Date.UTC(2026, 0, 2), tool: 'opencode', version: '2.5.1', model: 'gis/coding-medium', dir: 'C:\\p'},
        items: [{kind: 'tools', label: 'bash', tokens: 60, est: 'text'}, {kind: 'hidden', tokens: 5, est: 'inferred'}]}, 0);
    assert.ok(html.includes('ctx.cap.again') && html.includes('ctx.cap.hint'));
    assert.match(html, /class="fbtn ctxcapre"[^>]*>↻ ctx\.cap\.again</, 'recapture is a full button with an icon');
    assert.ok(html.includes('opencode 2.5.1') && html.includes('gis/coding-medium'));
    assert.ok(html.includes('ctx.kind.hidden.cap'), 'the small rest is named after the capture');
    assert.ok(html.includes('>bash · '), 'tools open into named rows');
});

test('capturing posts to /api/capture and redraws the box, or shows the error', async () => {
    const ctx = boot({routes: {'/api/db': {sources: []}, '/api/tree': []}});
    await settle();
    vm.runInContext("CALLS = [{mid: 'opencode:m 1', n: 1, ctx: 100}]; curCall = 0;", ctx);
    const posts = [];
    let reply = {status: 500, body: {error: 'opencode not found'}};
    ctx.fetch = async (u, init = {}) => {
        posts.push({u, init});
        return {ok: reply.status < 400, status: reply.status, json: async () => reply.body};
    };
    await ctx.ctxCapture(0);
    assert.equal(posts[0].u, '/api/capture/opencode%3Am%201');
    assert.equal(posts[0].init.method, 'POST');
    assert.equal(posts[0].init.headers['X-Dashboard'], '1');
    assert.equal(ctx.els.get('#ctxcapbtn').disabled, false, 'button re-enabled after a failure');
    assert.ok(ctx.els.get('#ctxcapst').innerHTML.includes('ctx.cap.fail'));

    reply = {status: 200, body: {ctx: 100, capturable: true, capture: {time: 1, tool: 'opencode', version: '2.5.1', model: 'm'}, items: ctxItems}};
    await ctx.ctxCapture(0);
    assert.ok(ctx.els.get('#ccompbox').innerHTML.includes('ctx.cap.again'), 'box redrawn with the capture');
});

test('opening a capturable call without a capture starts one, once', async () => {
    const ctx = boot({routes: {'/api/db': {sources: []}, '/api/tree': []}});
    await settle();
    vm.runInContext("CALLS = [{mid: 'opencode:m1', n: 1, ctx: 100}]; curCall = 0;", ctx);
    const log = [];
    let ctxReply = {ctx: 100, capturable: true, items: ctxItems};
    ctx.fetch = async (u, init = {}) => {
        log.push((init.method || 'GET') + ' ' + u);
        const body = u.startsWith('/api/capture/') ? {error: 'boom'} : ctxReply;
        const status = u.startsWith('/api/capture/') ? 500 : 200;
        return {ok: status < 400, status, json: async () => body};
    };
    await ctx.ctxShow(0);
    await settle();
    assert.deepEqual(log, ['GET /api/context/opencode%3Am1', 'POST /api/capture/opencode%3Am1']);
    // a failed automatic run is not repeated when the call is opened again
    await ctx.ctxShow(0);
    await settle();
    assert.deepEqual(log.slice(2), ['GET /api/context/opencode%3Am1']);
});

test('a call that already has a capture, or is not capturable, does not start one', async () => {
    for (const reply of [
        {ctx: 100, capturable: true, capture: {time: 1, tool: 'opencode'}, items: ctxItems},
        {ctx: 100, items: ctxItems},
    ]) {
        const ctx = boot({routes: {'/api/db': {sources: []}, '/api/tree': []}});
        await settle();
        vm.runInContext("CALLS = [{mid: 'opencode:m1', n: 1, ctx: 100}]; curCall = 0;", ctx);
        const log = [];
        ctx.fetch = async (u, init = {}) => {
            log.push((init.method || 'GET') + ' ' + u);
            return {ok: true, status: 200, json: async () => reply};
        };
        await ctx.ctxShow(0);
        await settle();
        assert.deepEqual(log, ['GET /api/context/opencode%3Am1']);
    }
});

// Start context: the first call's context, its tile next to the timeline and
// the hazard stripe of sessions whose start context is above HOT.start.
const nodeHtml = (html, id) => html.split('<li>').find(x => x.includes(`data-id="${id}"`)) || '';

test('a tree row gets the hazard stripe only when its start context is above HOT.start', async () => {
    const ctx = boot({routes: {'/api/db': {sources: []}, '/api/tree': [
        sess('claude', 'big', {startctx: 62000}), sess('claude', 'small', {startctx: 30000}), sess('claude', 'none'),
    ]}});
    await settle();
    let html = ctx.els.get('#treebody').innerHTML;
    assert.match(nodeHtml(html, 'claude:big'), /<span class="startbar" data-alarm="start\.alarm" data-alarm2="start\.alarm\.sub"><\/span>/);
    assert.ok(!nodeHtml(html, 'claude:small').includes('startbar'), 'below the threshold');
    assert.ok(!nodeHtml(html, 'claude:none').includes('startbar'), 'unknown start context');
    for (const off of ['null', '0']) {
        vm.runInContext(`HOT.start = ${off}; render();`, ctx);
        html = ctx.els.get('#treebody').innerHTML;
        assert.ok(!html.includes('startbar'), `HOT.start = ${off} turns the stripe off`);
    }
    vm.runInContext('HOT.start = 60; render();', ctx);
    assert.ok(nodeHtml(ctx.els.get('#treebody').innerHTML, 'claude:big').includes('startbar'));
});

const startRoutes = (o = {}) => ({
    '/api/db': {sources: []},
    '/api/tree': [sess('opencode', 's1', {startctx: 62000})],
    '/api/calls/opencode%3As1': {calls: [
        {mid: 'opencode:m1', time: 1700000000000, dur: 2000, in: 1, cr: 0, cw: 0, out: 0, reason: 0, ctx: 62000},
        {mid: 'opencode:m2', time: 1700000005000, dur: 3000, in: 1, cr: 0, cw: 0, out: 0, reason: 0, ctx: 64000},
    ]},
    '/api/context/opencode%3Am1': {ctx: 62000, capturable: true, items: ctxItems},
    ...o,
});

test('selecting a session flags call #1, draws the start tile and reads the composition once, never capturing', async () => {
    const ctx = boot({routes: startRoutes()});
    await settle();
    vm.runInContext('CHARTS_ON = true;', ctx);
    await ctx.pick('opencode:s1');
    await settle();
    let html = ctx.els.get('#calls').innerHTML;
    assert.equal(html.split('class="num startcell"').length - 1, 1, 'only row #1 carries the stripe');
    assert.match(html, /<td class="num startcell"><span class="startbar" data-alarm/);
    assert.equal(html.split('class="ctxtile').length - 1, 1, 'one tile, no duplicate entry');
    assert.match(html, /<div class="drow"><button class="ctxtile start" onclick="ctxCall\(0\)" data-alarm="start\.alarm" data-alarm2="start\.tile\.tip">/);
    assert.match(html, /<b class="ctxtot">62\.0k<\/b>/, 'the total is drawn on the pie');
    assert.ok(html.includes('url(#ctxhatchm)'), 'the composition is drawn, inferred slices hatched');
    assert.ok(!html.includes('ctxbtn'), 'the old button is gone');
    assert.ok(html.includes('class="ctxic"'), 'row #1 keeps its pie icon');

    // the refresh tick redraws but does not refetch the composition
    await ctx.load();
    await settle();
    await ctx.load();
    await settle();
    const gets = ctx.fetchLog.filter(f => f.u.startsWith('/api/context/'));
    assert.deepEqual(gets.map(f => f.u), ['/api/context/opencode%3Am1']);
    assert.ok(!ctx.fetchLog.some(f => f.u.startsWith('/api/capture') || (f.init.method || 'GET') !== 'GET' && f.u.startsWith('/api/context')),
        'selection never starts a capture');

    // the tile's click opens the composition of call #1
    const called = [];
    ctx.ctxCall = i => called.push(i);
    const onclick = /class="ctxtile[^"]*" onclick="([^"]+)"/.exec(ctx.els.get('#calls').innerHTML)[1];
    vm.runInContext(onclick, ctx);
    assert.deepEqual(called, [0]);
});

test('without a stored composition the tile is a grey disk with the total of call #1', async () => {
    const ctx = boot({routes: startRoutes({'/api/context/opencode%3Am1': undefined})});
    await settle();
    vm.runInContext('HOT.start = 100; CHARTS_ON = true;', ctx);
    await ctx.pick('opencode:s1');
    await settle();
    const html = ctx.els.get('#calls').innerHTML;
    assert.match(html, /<button class="ctxtile" onclick="ctxCall\(0\)" title="start\.tile\.tip">/, 'not flagged below the threshold');
    assert.ok(html.includes('style="fill: var(--edge)"') && html.includes('<b class="ctxtot">62.0k</b>'));
    assert.ok(!html.includes('startcell'), 'row #1 is not flagged below the threshold');
    await ctx.load();
    await settle();
    assert.equal(ctx.fetchLog.filter(f => f.u.startsWith('/api/context/')).length, 1, 'a 404 is cached too');
});

test('a session without a timeline shows the tile in the segbar', async () => {
    const routes = startRoutes();
    routes['/api/calls/opencode%3As1'] = {calls: routes['/api/calls/opencode%3As1'].calls.map(c => ({...c, dur: 0}))};
    const ctx = boot({routes});
    await settle();
    vm.runInContext('CHARTS_ON = true;', ctx);
    await ctx.pick('opencode:s1');
    await settle();
    const html = ctx.els.get('#calls').innerHTML;
    assert.ok(!html.includes('class="drow"'), 'no timeline');
    assert.match(html, /<div class="segbar"><button class="ctxtile start"/);
    assert.equal(html.split('class="ctxtile').length - 1, 1);
});

// The charts (tile and timeline) are hidden by default; the start context
// still opens from its strip button, which flags an over-threshold start.
test('charts are hidden by default; the start-context button stands in for the tile', async () => {
    const ctx = boot({routes: startRoutes()});
    await settle();
    await ctx.pick('opencode:s1');
    await settle();
    const html = ctx.els.get('#calls').innerHTML;
    assert.ok(!html.includes('ctxtile') && !html.includes('class="drow"') && !html.includes('dstick'), 'no tile, no timeline');
    assert.match(html, /<td class="num startcell"><span class="startbar"/, 'row #1 is still flagged');
    const b = ctx.els.get('#startbtn');
    assert.equal(b.hidden, false, 'the start-context button shows once there is a call');
    vm.runInContext('chartsToggle();', ctx);
    assert.match(ctx.els.get('#calls').innerHTML, /<div class="drow"><button class="ctxtile start"/, 'the toggle brings the charts back');
});

test('saved highlight thresholds without a start threshold get the default 50', async () => {
    const ctx = boot({
        routes: {'/api/db': {sources: []}, '/api/tree': []},
        stored: {'ttree-settings': JSON.stringify({v: 2, hot: {warn: 80, crit: 90, apply: true}})},
    });
    await settle();
    assert.equal(vm.runInContext('JSON.stringify(HOT)', ctx), JSON.stringify({warn: 80, crit: 90, start: 50, apply: true}));
    assert.equal(ctx.els.get('#hlstart').value, 50);

    const off = boot({
        routes: {'/api/db': {sources: []}, '/api/tree': []},
        stored: {'ttree-settings': JSON.stringify({v: 2, hot: {warn: 80, crit: 90, start: null, apply: false}})},
    });
    await settle();
    assert.equal(vm.runInContext('HOT.start', off), null, 'a cleared threshold stays off');
    assert.equal(off.els.get('#hlstart').value, '');
});

test('the start-context window has its own head and text, no call details, and leaves out the prompt', async () => {
    const ctx = boot({routes: {'/api/db': {sources: []}, '/api/tree': []}});
    await settle();
    vm.runInContext("CALLS = [{mid: 'opencode:m1', n: 1, ctx: 100}];", ctx);
    ctx.fetch = async () => ({ok: true, status: 200, json: async () => ({ctx: 100, capture: {time: 1, tool: 'opencode'}, capturable: true,
        items: [{kind: 'user', tokens: 10, est: 'text', text: 'my secret prompt'}, {kind: 'tools', label: 'bash', tokens: 90, est: 'text'}]})});
    await ctx.ctxCall(0);
    await settle();
    assert.ok(ctx.els.get('#modal-body').innerHTML.includes('ctx.modal.what'), 'explains what it is');
    assert.ok(ctx.els.get('#modal-head').innerHTML.includes('ctx.modal.head'));
    const box = ctx.els.get('#ccompbox').innerHTML;
    assert.ok(!box.includes('my secret prompt') && !box.includes('ctx.kind.user'), 'no prompt in the breakdown');
    assert.ok(!box.includes('class="lbl"'), 'no duplicate title');
    assert.ok(box.includes('>bash · '));
    assert.equal(vm.runInContext('CTX_MODAL', ctx), true);
    ctx.modalClose();
    assert.equal(vm.runInContext('CTX_MODAL', ctx), false);
});

test('startOnly subtracts the prompt from the total', async () => {
    const ctx = boot({routes: {'/api/db': {sources: []}, '/api/tree': []}});
    await settle();
    const j = ctx.startOnly({ctx: 100, items: [{kind: 'user', tokens: 10}, {kind: 'system', tokens: 30}, {kind: 'hidden', tokens: 60}]});
    assert.equal(j.ctx, 90);
    assert.deepEqual(j.items.map(i => i.kind), ['system', 'hidden']);
});

test('a linked Claude launch shows its provider under Codex and keeps its own subagents', async () => {
    const native = sess('claude', 'native', {parent: 'claude:worker'});
    const worker = sess('claude', 'worker', {parent: 'codex:owner', dir: '/other', children: [native]});
    const ctx = boot({routes: {
        '/api/db': {sources: []},
        '/api/tree': [sess('codex', 'owner', {children: [worker]})],
    }});
    await settle();
    const html = ctx.els.get('#treebody').innerHTML;
    assert.match(nodeHtml(html, 'codex:owner'), /icons\/codex\.svg/);
    assert.match(nodeHtml(html, 'claude:worker'), /icons\/claude\.svg/);
    assert.ok(nodeHtml(html, 'claude:native'));
    assert.equal(html.split('class="provic').length - 1, 2);
    assert.equal(html.split('class="project"').length - 1, 1);
});

const taskButton = ctx => ctx.els.get('#th-grow')?.child;

test('the grouping button beside Session shows the current grouping and explains the switch on click and refresh', async () => {
    const plain = sess('claude', 'plain');
    const task = sess('codex', 'a', {task: 'acme/71'});
    const ctx = boot({routes: {'/api/db': {sources: []}, '/api/tree': [plain]}});
    await settle();
    assert.equal(taskButton(ctx), undefined);
    for (const next of [[plain], [], {error: 'db_not_found'}]) {
        ctx.routes.set('/api/tree', [task]);
        await ctx.load();
        const button = taskButton(ctx);
        assert.equal(button.id, 'tasksbtn');
        assert.equal(button.type, 'button');
        const check = (label, pressed) => {
            assert.equal(button.textContent, label);
            assert.equal(button.title, pressed ? 'tree.projects.tip' : 'tree.tasks.tip');
            assert.equal(button.attrs['aria-pressed'], String(pressed));
        };
        check('tree.projects', false);
        for (const [label, pressed] of [['tree.tasks', true], ['tree.projects', false]]) {
            button.dispatch('click');
            check(label, pressed);
            await ctx.load();
            assert.equal(taskButton(ctx), button, 'same DOM element after refresh');
            check(label, pressed);
        }
        button.dispatch('click'); // remove the last tag while grouped by task
        assert.equal(vm.runInContext('sortKey', ctx), null);
        ctx.routes.set('/api/tree', next);
        await ctx.load();
        assert.equal(taskButton(ctx), undefined);
        assert.doesNotMatch(ctx.els.get('#treebody').innerHTML, /acme\/71/);
    }
});

test('a task link opens two independent sessions together only when tags exist', async () => {
    const ctx = boot({search: '?group=task', routes: {'/api/db': {sources: []}, '/api/tree': [sess('claude', 'one')]}});
    await settle();
    assert.equal(taskButton(ctx), undefined);
    ctx.routes.set('/api/tree', [
        sess('claude', 'one', {dir: '/a', task: 'demo/42', role: 'Author'}),
        sess('claude', 'two', {dir: '/b', task: 'demo/42', role: 'Reviewer'}),
    ]);
    await ctx.load();
    const html = () => ctx.els.get('#treebody').innerHTML;
    assert.equal(taskButton(ctx).textContent, 'tree.tasks');
    assert.equal(html().match(/class="project"/g).length, 1);
    assert.match(html(), /TASK: .*demo\/42.*claude:one.*Author.*claude:two.*Reviewer/s);
    taskButton(ctx).dispatch('click');
    await ctx.load();
    assert.equal(taskButton(ctx).textContent, 'tree.projects');
    assert.equal(html().match(/class="project"/g).length, 2);
});

test('Tasks groups exact IDs across folders, preserving links, filters, order and selection', async () => {
    const id = '/same';
    const child = sess('claude', 'child', {parent: 'codex:a', task: id, role: '<reviewer>'});
    const roots = [
        sess('codex', 'a', {dir: '/a', task: id, children: [child], maxctx: 1}),
        sess('claude', 'b', {dir: '/b', task: id, taskTitle: '<fix>', maxctx: 2}),
        sess('claude', 'c', {dir: '/b', task: '/Same', taskTitle: '<fix>'}),
        sess('codex', 'd', {dir: id, title: 'unrelated'}),
    ];
    const ctx = boot({routes: {'/api/db': {sources: []}, '/api/tree': roots}});
    await settle();
    const html = () => ctx.els.get('#treebody').innerHTML;
    const button = taskButton(ctx);
    assert.doesNotMatch(html(), /task-label|reviewer/);
    vm.runInContext("sel = 'claude:child'", ctx);
    button.dispatch('click');
    assert.equal(vm.runInContext('sel', ctx), 'claude:child');
    const groups = html().split('<div class="project">').slice(1);
    assert.equal(groups.length, 3);
    assert.match(groups[0], /^<strong class="task-label" title="\/same">TASK: <bdi>&lt;fix&gt;<\/bdi><\/strong> — .*codex:a.*claude:child.*&lt;reviewer&gt;.*claude:b/s);
    assert.match(groups[1], /title="\/Same">TASK: <bdi>&lt;fix&gt;<\/bdi><\/strong> <bdi class="task-dir">\/b<\/bdi> — .*claude:c/s);
    assert.match(groups[2], /^tree\.no_task — .*codex:d/s);
    assert.doesNotMatch(html(), /<fix>|<reviewer>/);
    assert.equal(html().split('data-id="claude:child"').length - 1, 2, 'one row and its rename button');
    assert.equal(vm.runInContext('SHOWN_ROOTS.length', ctx), roots.length);
    ctx.setSort('ctx');
    assert.match(html(), /claude:b.*codex:a/s);
    button.dispatch('click');
    assert.doesNotMatch(html(), /task-label|reviewer/);
    assert.equal(vm.runInContext('sel', ctx), 'claude:child');
    button.dispatch('click');
    vm.runInContext("treeFilter.text = 'unrelated'; render()", ctx);
    const checkFolder = () => {
        assert.equal(taskButton(ctx), undefined);
        assert.match(html(), /<div class="project">\/same — .*codex:d/s);
        assert.doesNotMatch(html(), /tree\.no_task|task-label|codex:a|claude:b|claude:c/);
    };
    checkFolder();
    await ctx.load();
    checkFolder();
    vm.runInContext("treeFilter.text = ''; render()", ctx);
    assert.equal(taskButton(ctx).textContent, 'tree.tasks');
    assert.match(html(), /TASK: .*tree\.no_task — .*codex:d/s);
});

test('a tagged child hidden by favourites leaves its visible untagged parent grouped by folder', async () => {
    const children = ['plain', 'one', 'two'].map(task => sess('claude', task, {
        parent: 'codex:root', task: task === 'plain' ? undefined : task,
    }));
    const root = sess('codex', 'root', {children});
    const ctx = boot({routes: {'/api/db': {sources: []}, '/api/tree': [root]}});
    await settle();
    const html = () => ctx.els.get('#treebody').innerHTML;
    taskButton(ctx).dispatch('click');
    vm.runInContext("CHK.marked.add('claude:plain'); CHK.only = true; render()", ctx);
    assert.equal(taskButton(ctx), undefined);
    assert.match(html(), /<div class="project">\/p — .*codex:root.*claude:plain/s);
    assert.doesNotMatch(html(), /tree\.no_task|claude:one|claude:two/);
    // Marking the parent includes all of its descendants in favourites.
    vm.runInContext("CHK.marked.add('codex:root'); render()", ctx);
    assert.equal(taskButton(ctx).textContent, 'tree.tasks');
    assert.match(html(), /tree\.no_task — .*codex:root.*claude:one.*claude:two/s);
});

test('different task tags on siblings stay with their untagged parent', async () => {
    const children = ['one', 'two'].map(task => sess('claude', task, {task, parent: 'codex:root'}));
    const root = sess('codex', 'root', {children});
    const ctx = boot({routes: {'/api/db': {sources: []}, '/api/tree': [root]}});
    await settle();
    const button = taskButton(ctx);
    assert.equal(button.hidden, false);
    button.dispatch('click');
    const html = ctx.els.get('#treebody').innerHTML;
    assert.equal(html.split('class="project"').length - 1, 1);
    assert.match(html, /tree\.no_task — .*codex:root.*claude:one.*task-label">one<.*claude:two.*task-label">two</s);
});

test('the grouping label matches the rendered headings, with all unassigned roots last across folders', async t => {
    t.after(() => translations.setLang('en'));
    const roots = [
        sess('codex', 'a', {dir: '/first'}),
        sess('codex', 'b', {dir: '/second', task: 'job-1'}),
        sess('claude', 'c', {dir: '/third'}),
        sess('claude', 'd', {dir: '/first', task: 'job-2'}),
    ];
    const ctx = boot({routes: {'/api/db': {sources: []}, '/api/tree': roots}, i18n: translations});
    await settle();
    const button = taskButton(ctx);
    const check = (label, groups) => {
        assert.equal(button.textContent, label);
        const html = ctx.els.get('#treebody').innerHTML;
        const headings = [...html.matchAll(/<div class="project">(.*?) — (.*?) · /g)];
        assert.deepEqual(headings.map(m => m[1].replace(/<[^>]*>/g, '')), groups);
        assert.deepEqual(headings.map(m => parseInt(m[2], 10)), groups === folders ? [2, 1, 1] : [1, 1, 2]);
    };
    const folders = ['/first', '/second', '/third'];
    const tasks = ['TASK: job-1 /second', 'TASK: job-2 /first', 'No task'];
    check('Grouped by folder', folders);
    button.dispatch('click');
    check('Grouped by task', tasks);
    await ctx.load();
    check('Grouped by task', tasks);
    translations.setLang('ru');
    ctx.applyLangStatic();
    ctx.render();
    check('По задачам', [...tasks.slice(0, 2), 'Без задачи']);
    button.dispatch('click');
    check('По проектам', folders);
    await ctx.load();
    check('По проектам', folders);
});

test('task headings show a shared directory only when all roots and descendants agree', async () => {
    const dir = '/<folder>/' + 'x'.repeat(250);
    const task = 'id"<1>';
    const child = sess('claude', 'child', {parent: 'codex:a', dir});
    const roots = [
        sess('codex', 'a', {dir, task, taskTitle: 'Build & test', children: [child]}),
        sess('codex', 'b', {dir, task}),
    ];
    const ctx = boot({routes: {'/api/db': {sources: []}, '/api/tree': roots}});
    await settle();
    taskButton(ctx).dispatch('click');
    const heading = () => ctx.els.get('#treebody').innerHTML.split(' — ')[0];
    const label = '<div class="project"><strong class="task-label" title="id&quot;&lt;1&gt;">TASK: <bdi>Build &amp; test</bdi></strong>';
    assert.equal(heading(), label + ' <bdi class="task-dir">/&lt;folder&gt;/' + 'x'.repeat(250) + '</bdi>');
    child.dir = '/other';
    await ctx.load();
    assert.equal(heading(), label);
});
