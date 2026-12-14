import { test } from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import { boot, settle, sess, storage } from './page.mjs';

// The UI is a set of classic scripts listed in index.html; page.mjs boots the
// exact shipped scripts in a sandbox with a minimal DOM/fetch stub, so these
// tests exercise the real refresh flow (load/pick) end to end.

const call = (o = {}) => ({mid: 'm', time: 1700000000000, in: 1, cr: 0, cw: 0, out: 0, reason: 0, ctx: 111, ...o});

test('refresh re-fetches AI calls of the selected session', async () => {
    const ctx = boot({
        '/api/tree': [sess()],
        '/api/prompt/s1': {texts: []},
        '/api/calls/s1': {calls: [call({mid: 'm1', ctx: 111})]},
    });
    await settle();
    await ctx.pick('s1');
    await settle();
    assert.ok(ctx.els.get('#calls').innerHTML.includes('111'), 'picked session renders its calls');

    // new data arrives on the server; refresh must pick it up
    ctx.routes.set('/api/calls/s1', {calls: [call({mid: 'm1', ctx: 111}), call({mid: 'm2', ctx: 777})]});
    ctx.fetchLog.length = 0;
    await ctx.load();
    await settle();

    assert.ok(ctx.fetchLog.includes('/api/calls/s1'),
        'refresh must re-fetch the AI calls of the selected session');
    assert.ok(ctx.els.get('#calls').innerHTML.includes('777'),
        'refreshed calls table must show the new call');
});

test('refresh updates the detail panel in place, not rebuilding it', async () => {
    const ctx = boot({
        '/api/tree': [sess()],
        '/api/prompt/s1': {texts: []},
        '/api/calls/s1': {calls: [call({mid: 'm1', ctx: 111})]},
    });
    await settle();
    await ctx.pick('s1');
    await settle();
    const detailWrites = ctx.els.get('#detail').writes;

    await ctx.load();
    await settle();

    assert.equal(ctx.els.get('#detail').writes, detailWrites,
        '#detail must not be rewritten on refresh: it is the scroll container, a rewrite resets scroll and flashes loading');
});

test('tree row shows total(own) for nodes with subagents, and refresh re-renders it', async () => {
    const child = sess({id: 'c1', parent: 's1', title: 'sub', in: 500, out: 0, reason: 0, cr: 0, cw: 0,
        subtree: {in: 500, out: 0, reason: 0, cr: 0, cw: 0}});
    const parent = (own) => sess({in: own, out: 0, reason: 0, cr: 0, cw: 0, children: [child],
        subtree: {in: own + 500, out: 0, reason: 0, cr: 0, cw: 0}});
    const ctx = boot({'/api/tree': [parent(1000)]});
    await settle();
    await ctx.load();
    await settle();
    const totalOwn = html => html.match(/<b>([^<]+)<\/b><span class="own-part">\(([^<]+)\)<\/span>/);
    const before = totalOwn(ctx.document.querySelector('#treebody').innerHTML);
    assert.ok(before, 'spent cell must show both subtree total and own tokens');
    assert.deepEqual([before[1], before[2]], ['1.5k', '1.0k'], 'parent shows exact subtree total and own tokens');

    ctx.routes.set('/api/tree', [parent(4200)]);
    await ctx.load();
    await settle();

    const after = totalOwn(ctx.document.querySelector('#treebody').innerHTML);
    assert.ok(after, 'refreshed spent cell must retain total(own) format');
    assert.deepEqual([after[1], after[2]], ['4.7k', '4.2k'], 'refresh updates exact subtree total and own tokens');
});

test('per-model totals count nested subagents once', async () => {
    // a node's bymodel sums its whole subtree, as every provider serves it
    const bm = n => ({m1: {in: n, out: 0, reason: 0, cr: 0, cw: 0}});
    const grand = sess({id: 'g1', parent: 'c1', in: 5, bymodel: bm(5)});
    const child = sess({id: 'c1', parent: 's1', in: 50, children: [grand], bymodel: bm(55)});
    const ctx = boot({'/api/tree': [sess({in: 500, children: [child], bymodel: bm(555)})]});
    await settle();
    await ctx.load();
    await settle();
    assert.equal(ctx.modelTotals().get('m1').in, 555);
});

test('refresh does not fetch detail calls when no session is selected', async () => {
    const ctx = boot({
        '/api/tree': [],
        '/api/calls/s1': {calls: [call({mid: 'm1', ctx: 111})]},
    });
    await settle();
    ctx.fetchLog.length = 0;
    await ctx.load();
    await settle();
    assert.ok(!ctx.fetchLog.some(u => u.startsWith('/api/calls')));
});

test('tree hearts: active sessions get an ECG even when old; stale inactive sessions do not', async () => {
    const ctx = boot({
        '/api/tree': [
            sess({id: 'top', active: true, updated: Date.now() - 24 * 60 * 60 * 1000}),
            sess({id: 'second', active: true, updated: Date.now() - 48 * 60 * 60 * 1000}),
            sess({id: 'idle', updated: Date.now() - 48 * 60 * 60 * 1000}),
        ],
    });
    await settle();
    const tree = ctx.els.get('#treebody').innerHTML;
    assert.equal((tree.match(/<svg class="ttlbg"/g) || []).length, 2, 'one background ecg per active session');
    assert.ok(!/class="ecg (xl|lg)"/.test(tree), 'no size variants');
});

test('agent badge column is gone for every agent', async () => {
    const ctx = boot({
        '/api/tree': [
            sess({id: 'r1', agent: 'build'}),
            sess({id: 'r2', agent: 'plan', children: [sess({id: 'ke', agent: 'explore'})]}),
        ],
    });
    await settle();
    const tree = ctx.els.get('#treebody').innerHTML;
    assert.ok(!tree.includes('badge agent'), 'no agent badge rendered');
});

test('favourite star only on roots, filled when marked', async () => {
    const ctx = boot({
        '/api/tree': [sess({id: 'r1', children: [sess({id: 'k1'})]})],
    });
    await settle();
    vm.runInNewContext("CHK.marked.add('r1'); render();", ctx);
    const tree = ctx.els.get('#treebody').innerHTML;
    assert.equal((tree.match(/class="star/g) || []).length, 1, 'subagent has no star');
    assert.ok(/class="star on"[^>]*>★</.test(tree), 'marked root shows filled star');
});

test('favourites filter shows subagents spawned after the root was starred', async () => {
    const ctx = boot({
        '/api/tree': [sess({id: 'r1', children: [sess({id: 'k1', children: [sess({id: 'g1'})]})]}), sess({id: 'r2'})],
    });
    await settle();
    vm.runInNewContext("CHK.marked.add('r1'); CHK.only = true; render();", ctx);
    const tree = ctx.els.get('#treebody').innerHTML;
    assert.ok(tree.includes('data-id="k1"'), 'new subagent of a favourite is visible');
    assert.ok(tree.includes('data-id="g1"'), 'nested new subagent is visible');
    assert.ok(!tree.includes('data-id="r2"'), 'non-favourite root is dropped');
});

test('active sessions render an ECG sparkline across the heart', async () => {
    const now = Date.now();
    const ctx = boot({
        '/api/tree': [sess({id: 'beat', active: true, updated: now, beats: [[now - 600000, now - 590000], [now - 120000, 0]]})],
    });
    await settle();
    const tree = ctx.els.get('#treebody').innerHTML;
    assert.ok(/<svg class="ttlbg"/.test(tree), 'active session renders a background ECG svg');
    assert.ok(/<path class="trace" d="M[^"]+"/.test(tree), 'sparkline trace path rendered');
});

test('refresh tolerates the selected session vanishing from the tree', async () => {
    const ctx = boot({
        '/api/tree': [sess()],
        '/api/prompt/s1': {texts: []},
        '/api/calls/s1': {calls: [call({mid: 'm1', ctx: 111})]},
    });
    await settle();
    await ctx.pick('s1');
    await settle();
    assert.ok(ctx.els.get('#calls').innerHTML.includes('111'));

    ctx.routes.set('/api/tree', []);
    ctx.fetchLog.length = 0;
    await ctx.load();
    await settle();

    assert.ok(!ctx.fetchLog.some(u => u.startsWith('/api/calls')),
        'no calls fetch for a session that no longer exists');
    assert.equal(vm.runInNewContext('sel', ctx), null, 'the vanished session is deselected');
    assert.ok(ctx.els.get('#detail').innerHTML.includes('detail.select'),
        'detail panel drops the stale calls and asks to select a session');
});

test('a tree filter that hides the selected session clears the detail panel', async () => {
    const ctx = boot({
        '/api/tree': [sess(), sess({id: 's2', title: 'other'})],
        '/api/calls/s1': {calls: [call({mid: 'm1', ctx: 111})]},
    });
    await settle();
    await ctx.pick('s1');
    await settle();

    vm.runInNewContext('treeFilter.text = "other"; applyTreeFilter();', ctx);
    assert.equal(vm.runInNewContext('sel', ctx), null, 'the hidden session is deselected');
    assert.ok(ctx.els.get('#detail').innerHTML.includes('detail.select'));

    ctx.fetchLog.length = 0;
    await ctx.load();
    await settle();
    assert.ok(!ctx.fetchLog.some(u => u.startsWith('/api/calls')),
        'the hidden session is no longer polled');
});

test('a filter that keeps the selected session keeps the selection', async () => {
    const ctx = boot({
        '/api/tree': [sess(), sess({id: 's2', title: 'other'})],
        '/api/calls/s1': {calls: [call({mid: 'm1', ctx: 111})]},
    });
    await settle();
    await ctx.pick('s1');
    await settle();
    vm.runInNewContext('treeFilter.text = "fix"; applyTreeFilter();', ctx);
    assert.equal(vm.runInNewContext('sel', ctx), 's1');
});

test('selecting a session hidden by a filter is refused', async () => {
    const ctx = boot({'/api/tree': [sess(), sess({id: 's2', title: 'other'})]});
    await settle();
    vm.runInNewContext('treeFilter.text = "other"; applyTreeFilter();', ctx);
    assert.equal(vm.runInNewContext('selectSession("s1")', ctx), false);
});

test('a stopped server is reported, and the report clears when it answers again', async () => {
    const ctx = boot({'/api/tree': [sess()]});
    await settle();
    const badge = ctx.els.get('#offline');
    assert.equal(badge.hidden, true, 'no badge while the server answers');

    const okFetch = ctx.fetch;
    vm.runInNewContext('fetch = async () => { throw new TypeError("Failed to fetch"); }', ctx);
    await ctx.load(); // must not throw: the timer calls it
    assert.equal(badge.hidden, false, 'unreachable server shows the badge');
    assert.ok(badge.textContent.includes('offline'));
    assert.ok(ctx.els.get('#treebody').innerHTML.includes('data-id="s1"'), 'last known tree stays');

    vm.runInNewContext('fetch = async () => ({ok: false, status: 502, json: async () => { throw new SyntaxError("x"); }})', ctx);
    await ctx.load();
    assert.equal(badge.hidden, false, 'a proxy error page counts as down too');

    ctx.fetch = okFetch;
    await ctx.load();
    assert.equal(badge.hidden, true, 'badge goes away once the server answers');
});

test('a slow poll is not stacked by the refresh timer', async () => {
    let release;
    const ctx = boot({'/api/tree': [sess()]});
    await settle();
    ctx.routes.set('/api/tree', () => new Promise(r => { release = () => r([sess()]); }));
    const polls = () => ctx.fetchLog.filter(u => u === '/api/tree').length;
    const before = polls();
    const p = ctx.load();
    for (let i = 0; i < 5; i++) ctx.refreshTick();
    assert.equal(polls(), before + 1, 'ticks wait for the poll in flight');
    release();
    await p;
});

test('the theme button switches light and dark, the OS theme until then', () => {
    const store = {};
    const ctx = boot({}, {
        localStorage: {getItem: k => store[k] ?? null, setItem: (k, v) => { store[k] = v; }},
    });
    const b = ctx.els.get('#themebtn'), html = ctx.document.documentElement;
    html.dataset.theme = 'dark'; // the OS theme, applied by <head>
    ctx.themeBtnSync();
    assert.equal(b.dataset.theme, 'dark');
    assert.equal(b.title, 'theme.to.light');
    ctx.themeToggle();
    assert.equal(store.theme, 'light');
    assert.equal(html.dataset.theme, 'light');
    assert.equal(b.title, 'theme.to.dark');
    ctx.themeToggle();
    assert.equal(store.theme, 'dark', 'no third (auto) state');
});

test('a late calls response for an older request does not overwrite a newer one', async () => {
    let release;
    const ctx = boot({'/api/tree': [sess()]});
    await settle();
    const base = ctx.fetch;
    let n = 0;
    ctx.fetch = async u => {
        if (!u.startsWith('/api/calls')) return base(u);
        const mine = ++n;
        if (mine === 1) await new Promise(r => { release = r; });
        return {ok: true, json: async () => ({calls: [call({ctx: mine === 1 ? 111 : 777})]})};
    };
    const first = ctx.pick('s1');
    await settle();
    await ctx.refreshDetail();
    release();
    await first;
    assert.ok(ctx.els.get('#calls').innerHTML.includes('777'), 'newer response wins');
    assert.ok(!ctx.els.get('#calls').innerHTML.includes('111'), 'older response is dropped');
});

test('cancelling a rename re-renders the tree it emptied', async () => {
    const ctx = boot({'/api/tree': [sess()], '/api/prompt/s1': {texts: []}, '/api/calls/s1': {calls: []}});
    await settle();
    await ctx.pick('s1');
    await settle();
    ctx.render();
    const tree = ctx.els.get('#treebody');
    const writes = tree.writes;
    let inp = null;
    const ttl = {querySelector: () => null, textContent: 'fix session', appendChild: e => { inp = e; }};
    ctx.renameSession({stopPropagation() {}, target: {dataset: {id: 's1'}, closest: () => ttl}});
    assert.equal(ttl.textContent, '', 'the title is swapped for the input');
    inp.on.keydown({key: 'Escape', stopPropagation() {}});
    assert.ok(tree.writes > writes, 'Escape must rewrite the tree, or the row stays without its title');
});

const turn = (o = {}) => ({k: 1, first: 0, last: 0, first_mid: 'm1', last_mid: 'm1', n: 1, hu: 'text',
    start: 1700000000000, dur: 1000, ctx_in: 50, ctx: 111, you: 'fix it', ai: 'fixed', ...o});

test('simple mode renders exchanges from /api/turns, without per-exchange trigger fetches', async () => {
    const ctx = boot({
        '/api/tree': [sess()],
        '/api/prompt/s1': {texts: []},
        '/api/calls/s1': {calls: [call({mid: 'm1', hu: 'text'}), call({mid: 'm2'}), call({mid: 'm3', hu: 'text'})]},
        '/api/turns/s1': {turns: [
            turn({first: 0, last: 1, last_mid: 'm2', n: 2, ctx_in: 1200, ctx: 105000, you: 'first ask', ai: 'first reply'}),
            turn({k: 2, first: 2, last: 2, first_mid: 'm3', last_mid: 'm3', ctx: 150000, you: 'second ask', ai: ''}),
        ]},
    }, {localStorage: storage({simple: '1'})});
    await settle();
    ctx.fetchLog.length = 0;
    await ctx.pick('s1');
    await settle();
    const h = ctx.els.get('#calls').innerHTML;
    assert.ok(h.includes('first ask') && h.includes('first reply') && h.includes('second ask'), 'texts come from /api/turns');
    assert.ok(h.includes('class="warn"') && h.includes('class="crit"'), 'exchange rows get the context highlight');
    // № | you | context in | duration | AI | context out
    const heads = [...h.matchAll(/<th[^>]*>([^<]*)<\/th>/g)].map(m => m[1]);
    assert.deepEqual(heads, ['calls.th.num', 'turn.th.you', 'turn.th.ctxin', 'calls.th.dur', 'turn.th.ai', 'turn.th.ctxout']);
    assert.ok(h.includes('colspan="6"'), 'the gap row spans every column');
    const row = h.slice(h.indexOf('first ask'), h.indexOf('second ask'));
    const at = s => row.indexOf(s);
    assert.ok(at('first ask') < at('1.2k') && at('1.2k') < at('first reply') && at('first reply') < at('105.0k'),
        'start context after your text, end context after the AI text');
    assert.ok(!h.includes('hlsq hum') && !h.includes('hlsq start'), 'the legend lists only highlights the table has');
    assert.deepEqual(ctx.fetchLog.filter(u => u.startsWith('/api/turns')), ['/api/turns/s1'], 'turns fetched once per load');
    assert.ok(!ctx.fetchLog.some(u => u.startsWith('/api/trigger')), 'no trigger fetch while rendering');

    // a refresh re-renders from the cached turns, it never fetches from the render
    ctx.fetchLog.length = 0;
    ctx.refreshCalls();
    await settle();
    assert.equal(ctx.fetchLog.length, 0);
});

test("simple mode never shows another session's exchanges", async () => {
    const ctx = boot({
        '/api/tree': [sess(), sess({id: 's2', title: 'other'})],
        '/api/prompt/s1': {texts: []},
        '/api/prompt/s2': {texts: []},
        '/api/calls/s1': {calls: [call({mid: 'm1', hu: 'text'})]},
        '/api/calls/s2': {calls: [call({mid: 'x1', hu: 'text'})]},
        '/api/turns/s1': {turns: [turn({you: 'session one text'})]},
    }, {localStorage: storage({simple: '1'})});
    await settle();
    await ctx.pick('s1');
    await settle();
    assert.ok(ctx.els.get('#calls').innerHTML.includes('session one text'));

    // s2's turns fail to load: its calls arrive, s1's exchanges must not be drawn
    await ctx.pick('s2');
    await settle();
    const h = ctx.els.get('#calls').innerHTML;
    assert.ok(!h.includes('session one text'), 'stale exchanges of the previous session');
    assert.ok(h.includes('load.fail'), 'the failure is shown');
});

test('a slow /api/turns is not requested again while it is in flight', async () => {
    let release;
    const gate = new Promise(r => { release = r; });
    const ctx = boot({
        '/api/tree': [sess()],
        '/api/prompt/s1': {texts: []},
        '/api/calls/s1': {calls: [call({mid: 'm1', hu: 'text'})]},
        '/api/turns/s1': () => gate.then(() => ({turns: [turn({you: 'slow text'})]})),
    }, {localStorage: storage({simple: '1'})});
    await settle();
    const picked = ctx.pick('s1');
    await settle();
    // two refresh ticks while the first request is still running
    const r1 = ctx.refreshDetail();
    const r2 = ctx.refreshDetail();
    await settle();
    assert.deepEqual(ctx.fetchLog.filter(u => u.startsWith('/api/turns')), ['/api/turns/s1'], 'one request in flight per session');
    assert.equal(ctx.fetchLog.filter(u => u === '/api/calls/s1').length >= 3, true, 'the calls are still refreshed');
    assert.ok(!ctx.els.get('#calls').innerHTML.includes('slow text'));
    release();
    await Promise.all([picked, r1, r2]);
    await settle();
    assert.ok(ctx.els.get('#calls').innerHTML.includes('slow text'), 'the shared response is drawn');

    // once it is done, the next tick asks again
    await ctx.refreshDetail();
    assert.equal(ctx.fetchLog.filter(u => u.startsWith('/api/turns')).length, 2);
});

// Live work: the server ends a running span (run) at "now" on every poll and
// the chart grows it; the calls table must show it too, growing, however
// short it still is (SEG_MIN hides only finished spans).
test('live spans get table rows that grow on refresh, despite SEG_MIN', async () => {
    const t0 = 1700000000000;
    const calls = [call({mid: 'm1', hu: 'text', time: t0 + 9000, end: t0 + 9000, dur: 9000}),
        call({mid: 'm2', time: t0 + 13000, end: t0 + 13000, dur: 2000})];
    const segs = runEnd => [
        {kind: 'tool', name: 'Read', start: t0 + 9000, end: t0 + 10000, mid: 'm1'},
        {kind: 'tool', name: 'Bash', start: t0 + 13500, end: runEnd, mid: 'm2', run: true},
        {kind: 'ai', name: 'API request', start: t0 + 13200, end: runEnd, run: true},
        {kind: 'sub', name: 'helper', start: t0 + 13300, end: t0 + 14000, mid: 'm2', sub: 'c1', run: true},
        {kind: 'sub', name: 'done', start: t0 + 13300, end: t0 + 14000, mid: 'm2', sub: 'c2'},
        {kind: 'sub', name: 'codex', start: t0 + 100, end: t0 + 200},
    ];
    const tree = [sess({active: true, children: [sess({id: 'c1', parent: 's1', active: true}), sess({id: 'c2', parent: 's1', active: true})]})];
    const ctx = boot({'/api/tree': tree, '/api/prompt/s1': {texts: []}, '/api/calls/s1': {calls, segs: segs(t0 + 15500)}});
    await settle();
    vm.runInContext('CHARTS_ON = true;', ctx); // the chart boxes point to their rows
    await ctx.pick('s1');
    await settle();
    const d = ms => vm.runInContext(`dur(${ms})`, ctx);
    const rowOf = (h, go) => (h.match(new RegExp(`<tr[^>]*data-go="${go}"[\\s\\S]*?</tr>`)) || [''])[0];
    let h = ctx.els.get('#calls').innerHTML;
    assert.ok(!rowOf(h, 's:0'), 'a finished 1 s tool stays hidden by SEG_MIN');
    assert.ok(rowOf(h, 'c:m2'), 'the 2 s call stays: it carries a live sub-row');
    let run = rowOf(h, 's:1');
    assert.ok(run.includes('calls.seg.run') && run.includes('dvbar run') && run.includes(d(2000)), 'the running 2 s tool shows, marked running');
    const ai = rowOf(h, 's:2');
    assert.ok(ai.includes('calls.seg.run') && ai.includes('#ai-bot') && ai.includes(d(2300)), 'the request not written yet shows');
    assert.ok(h.indexOf('data-go="s:2"') > h.indexOf('data-go="s:1"'), 'the unlisted request comes after the last call');
    assert.ok(rowOf(h, 's:3').includes('calls.seg.run'), 'the wait for a subagent the server marks running is live');
    assert.ok(!rowOf(h, 's:4'), 'a finished subagent follows SEG_MIN, even while its session is still active');
    assert.ok(!rowOf(h, 's:5'), 'a span of no call that is not live stays on the chart only');
    assert.ok(h.includes(`data-go="1" onclick="chartGo('s:2')"`), 'the chart box of the request points to its row');
    const w = r => +r.match(/dvbar run[^>]*><span class="\w+" style="width:([\d.]+)%/)[1];
    const w1 = w(run);

    ctx.routes.set('/api/calls/s1', {calls, segs: segs(t0 + 30000)});
    await ctx.refreshDetail();
    h = ctx.els.get('#calls').innerHTML;
    run = rowOf(h, 's:1');
    assert.ok(run.includes(d(16500)), 'the running tool grows with the server\'s now');
    assert.ok(rowOf(h, 's:2').includes(d(16800)), 'so does the request');
    assert.ok(w(run) > w1, 'its bar grows too');
});

test('simple mode: the last exchange grows while its work still runs', async () => {
    const t0 = 1700000000000;
    const ctx = boot({
        '/api/tree': [sess({active: true})],
        '/api/prompt/s1': {texts: []},
        '/api/calls/s1': {calls: [call({mid: 'm1', hu: 'text', time: t0 + 4000, end: t0 + 4000, dur: 4000})],
            segs: [{kind: 'tool', name: 'Bash', start: t0 + 4100, end: t0 + 20000, mid: 'm1', run: true}]},
        '/api/turns/s1': {turns: [turn({start: t0, dur: 4000, you: 'go'})]},
    }, {localStorage: storage({simple: '1'})});
    await settle();
    await ctx.pick('s1');
    await settle();
    const h = ctx.els.get('#calls').innerHTML;
    assert.ok(h.includes('dvbar run') && h.includes(vm.runInContext('dur(20000)', ctx)), 'the exchange runs from its start to now');
    assert.ok(!h.includes(vm.runInContext('dur(4000)', ctx) + '</td>'), 'not only to its last call');
});

// Simple mode: a wait on the human (AskUserQuestion, kind human) is not the
// AI's work, and once a newer human-triggered call is listed a new exchange
// began, so neither stretches the last exchange.
test('simple mode: the last exchange does not grow on a human wait or past a new prompt', async () => {
    const t0 = 1700000000000;
    const c1 = call({mid: 'm1', hu: 'text', time: t0 + 4000, end: t0 + 4000, dur: 4000});
    const ask = {kind: 'human', name: 'AskUserQuestion', start: t0 + 4100, end: t0 + 20000, mid: 'm1', run: true};
    const ctx = boot({
        '/api/tree': [sess({active: true})],
        '/api/prompt/s1': {texts: []},
        '/api/calls/s1': {calls: [c1], segs: [ask]},
        '/api/turns/s1': {turns: [turn({start: t0, dur: 4000, you: 'go'})]},
    }, {localStorage: storage({simple: '1'})});
    await settle();
    await ctx.pick('s1');
    await settle();
    const d = ms => vm.runInContext(`dur(${ms})`, ctx);
    let h = ctx.els.get('#calls').innerHTML;
    assert.ok(!h.includes('dvbar run') && h.includes(d(4000)), 'a question to the human does not stretch it');

    // the next prompt's call is listed, its turn not fetched yet
    const c2 = call({mid: 'm2', hu: 'text', time: t0 + 30000, end: t0 + 30000, dur: 2000});
    ctx.routes.set('/api/calls/s1', {calls: [c1, c2], segs: [{kind: 'tool', name: 'Bash', start: t0 + 30100, end: t0 + 40000, mid: 'm2', run: true}]});
    await ctx.refreshDetail();
    h = ctx.els.get('#calls').innerHTML;
    assert.ok(!h.includes('dvbar run') && h.includes(d(4000)), 'the work of a newer exchange does not stretch the previous one');
});

// A popup link (#session=<id>&call=<mid>, &context=, &turn=, &span=) opens its
// popup once the session's calls are in.
test('a popup link names one item and opens its popup when the session loads', async () => {
    const ctx = boot({
        '/api/tree': [sess()],
        '/api/calls/s1': {calls: [call({mid: 'm1', ctx: 111}), call({mid: 'm2', ctx: 222})]},
        '/api/trigger/m2': {case: 'user', parts: [], reply: ''},
    });
    await settle();
    assert.equal(vm.runInContext("JSON.stringify(parseHashPop('#session=a&context=claude%3Ax'))", ctx), '{"kind":"context","val":"claude:x"}');
    assert.equal(vm.runInContext("parseHashPop('#session=a')", ctx), null);
    vm.runInContext("PENDING_POP = {sid: 's1', kind: 'call', val: 'm2'};", ctx);
    await ctx.pick('s1');
    await settle();
    assert.ok(ctx.fetchLog.includes('/api/trigger/m2'), 'the named call is opened');
    assert.equal(ctx.els.get('#modal').hidden, false);
    assert.equal(vm.runInContext('PENDING_POP', ctx), null, 'opened once');
    assert.equal(vm.runInContext('curCall', ctx), 1);
});
