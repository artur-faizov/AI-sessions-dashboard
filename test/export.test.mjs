import { test } from 'node:test';
import assert from 'node:assert/strict';
import { boot, settle, sess, storage } from './page.mjs';

// The export dialog (src/js/export.js) runs on the shipped page scripts: the
// side-strip button calls expOpen() inline, so a missing helper there leaves the
// button silently dead. These tests open the dialog and run a real export flow.

// bootExport boots the page with two top-level sessions and records every
// POST /api/export body; reply(body) answers it.
async function bootExport(reply) {
    const posts = [];
    const ctx = boot({
        '/api/tree': [sess({id: 's1', title: 'first'}), sess({id: 's2', title: 'second'})],
    }, {localStorage: storage({}), innerWidth: 1000, innerHeight: 800});
    const pageFetch = ctx.fetch;
    ctx.fetch = async (u, opts) => {
        if (u === '/api/export') {
            const body = JSON.parse(opts.body);
            posts.push(body);
            return {ok: true, json: async () => reply(body)};
        }
        return pageFetch(u, opts);
    };
    // the stub DOM returns null from querySelector; the dialog needs its box
    const box = ctx.document.querySelector('#expdlg .ovl-box');
    ctx.document.querySelector('#expdlg').querySelector = () => box;
    await settle();
    await ctx.load();
    await settle();
    return {ctx, posts};
}

const sizes = body => ({sizes: Object.fromEntries(body.ids.map(id => [id, 2048])), errors: []});

test('export button opens the dialog listing the shown sessions', async () => {
    const {ctx} = await bootExport(sizes);
    const dlg = ctx.document.querySelector('#expdlg');
    dlg.hidden = true;
    assert.doesNotThrow(() => ctx.expOpen(), 'expOpen (the export button) must not throw');
    assert.equal(dlg.hidden, false, 'the export dialog must open');
    const list = ctx.document.querySelector('#explist').innerHTML;
    assert.ok(list.includes('data-id="s1"') && list.includes('data-id="s2"'), 'both shown sessions are listed');
    assert.ok(list.includes(' checked'), 'shown sessions start selected');
});

test('opening the dialog measures the export size with a dry run', async () => {
    const {ctx, posts} = await bootExport(sizes);
    ctx.expOpen();
    await settle();
    assert.equal(posts.length, 1);
    assert.equal(posts[0].dryRun, true, 'the size request is a dry run');
    assert.deepEqual([...posts[0].ids].sort(), ['s1', 's2']);
    assert.equal(posts[0].dir, undefined, 'a dry run sends no folder');
    assert.equal(ctx.document.querySelector('#expsize').textContent, 'exp.size', 'the total size is shown');
});

test('export posts the selected sessions and the folder, and reports the result', async () => {
    const {ctx, posts} = await bootExport(body => body.dryRun ? sizes(body)
        : {ok: true, written: body.ids, skipped: [], errors: []});
    ctx.expOpen();
    await settle();
    ctx.document.querySelector('#expdir').value = '/tmp/out';
    await ctx.expGo();
    const run = posts.find(p => !p.dryRun);
    assert.ok(run, 'expGo must POST a real export');
    assert.equal(run.dir, '/tmp/out');
    assert.deepEqual([...run.ids].sort(), ['s1', 's2']);
    assert.equal(ctx.localStorage.getItem('export.dir'), '/tmp/out', 'the folder is remembered');
    assert.equal(ctx.document.querySelector('#expmsg').textContent, 'exp.done');
});

test('export without a folder asks for one and posts nothing', async () => {
    const {ctx, posts} = await bootExport(sizes);
    ctx.expOpen();
    await settle();
    ctx.document.querySelector('#expdir').value = '';
    await ctx.expGo();
    assert.equal(posts.filter(p => !p.dryRun).length, 0);
    assert.equal(ctx.document.querySelector('#expmsg').textContent, 'exp.err.dir');
});
