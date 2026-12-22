import { test } from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import { boot, settle, sess, storage } from './page.mjs';

const load = (session, mid, time) => ({kind: 'skill', name: 'sk', via: 'tool', time, mid, session, agent: session, depth: session === 's1' ? 0 : 1});

async function page() {
    const ctx = boot({
        '/api/tree': [sess({id: 's1', children: [sess({id: 'c1', parent: 's1', title: 'sub'})]})],
    }, {localStorage: storage({})});
    await settle();
    await ctx.load();
    await settle();
    ctx.items = [load('s1', 'm0', 1000), load('c1', 'm1', 2000), load('c1', 'm2', 3000)];
    vm.runInContext(`sel = 's1'; USAGE = items; USAGE_SID = 's1'; USAGE_SKILLS = []`, ctx);
    return ctx;
}
const gos = h => [...h.matchAll(/usageGoCall\((\d+), event\)/g)].map(m => +m[1]);

test('every load of a skill has its own go button, the open session included', async () => {
    const ctx = await page();
    const h = vm.runInContext('usageTree()', ctx);
    assert.deepEqual(gos(h), [0, 1, 2]);
    assert.match(h, /×3/);
});

test('"only this session" shows only the own loads, in both views', async () => {
    const ctx = await page();
    vm.runInContext('usageOnlySet(true)', ctx);
    const h = vm.runInContext('usageTree()', ctx);
    assert.deepEqual(gos(h), [0]);
    assert.match(h, /×1/);
    assert.equal(vm.runInContext('usageTable()', ctx).match(/usageGo\(/g).length, 1);
});

test('a go button picks the call of its own entry', async () => {
    const ctx = await page();
    vm.runInContext('usageGoCall(2)', ctx);
    assert.equal(vm.runInContext('USAGE_MARK.sid + USAGE_MARK.mid', ctx), 'c1m2');
});

test('every agent launch has its own line and go button, nested by launcher', async () => {
    const ctx = await page();
    const launch = (session, mid, sub, time) => ({kind: 'agent', name: 'gp', time, mid, sub, session, agent: 'gp', depth: session === 's1' ? 0 : 1});
    ctx.items = [launch('s1', 'm0', 'c1', 1000), launch('c1', 'm1', 'c2', 2000), launch('s1', 'm2', 'c3', 3000)];
    vm.runInContext('USAGE = items', ctx);
    const h = vm.runInContext('usageTree()', ctx);
    assert.deepEqual(gos(h), [0, 1, 2]);
    assert.equal(h.match(/usgkids/g).length, 1);
    assert.match(h, />sub</); // the launched subagent's title
    vm.runInContext('usageGoCall(2)', ctx);
    assert.equal(vm.runInContext('USAGE_MARK.sid + USAGE_MARK.mid', ctx), 's1m2');
    vm.runInContext('usageOnlySet(true)', ctx);
    assert.deepEqual(gos(vm.runInContext('usageTree()', ctx)), [0, 2]);
});

test('a go button selects the tool run that read the skill, however short', async () => {
    const ctx = await page();
    const run = (name, input, start = 1000) => ({kind: 'tool', name, input, start, end: start + 5, mid: 'm0'});
    ctx.calls = [{mid: 'm0', n: 1, time: 900, ctx: 1, dur: 10}, {mid: 'm3', n: 2, time: 5000, ctx: 1, dur: 10, hu: 'text'}];
    ctx.segs = [run('Read', 'other.md'), run('Skill', '{"skill":"sk"}'), run('Bash', 'ls', 1100)];
    vm.runInContext('CALLS = calls; SEGS = segs; SIMPLE = false; usageGoCall(0)', ctx);
    const rows = h => [...h.matchAll(/<tr class="segrow([^"]*)" data-go="s:(\d+)"/g)].map(m => m[2] + m[1]);
    const h = vm.runInContext('callsTable(CALLS)', ctx);
    assert.deepEqual(rows(h), ['1 gosel']);
    assert.equal(h.match(/gosel/g).length, 1); // not the call that asked for it

    // a slash command has no tool run: the call carrying the message
    ctx.items[0] = {...ctx.items[0], via: 'slash', mid: '', time: 4000};
    vm.runInContext('usageGoCall(0)', ctx);
    const s = vm.runInContext('callsTable(CALLS)', ctx);
    assert.deepEqual(rows(s), []);
    assert.match(s, /data-mid="m3"[^>]*gosel/);
});
