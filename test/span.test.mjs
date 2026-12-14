import { test } from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import { logic, boot, settle, sess, storage } from './page.mjs';

// The period picker: the pure preset / step / label helpers of the
// FILTER-LOGIC block in src/js/period.js, then the range button on the booted page.
const L = logic();

const step = (...a) => ({...L.stepSpanRange(...a)});

function inTz(tz, fn) {
    const old = process.env.TZ;
    process.env.TZ = tz;
    try { fn(); } finally {
        if (old === undefined) delete process.env.TZ; else process.env.TZ = old;
    }
}

test('spanPresetKnown / spanPresetLive: only own preset keys', () => {
    for (const k of ['m15', 'h1', 'h4', 'h24', 'd7']) assert.ok(L.spanPresetKnown(k) && L.spanPresetLive(k), k);
    for (const k of ['today', 'yesterday', 'week', 'lastweek']) assert.ok(L.spanPresetKnown(k) && !L.spanPresetLive(k), k);
    for (const k of ['day', 'toString', '', null, undefined]) assert.equal(L.spanPresetKnown(k), false, String(k));
});

test('presetRange: live windows end at now; calendar ones are local days and Monday weeks', () => {
    const now = new Date(2026, 9, 21, 15, 30).getTime(), m = 60000; // Wed 21 Oct 2026
    assert.deepEqual([...L.presetRange('m15', now)], [now - 15 * m, now]);
    assert.deepEqual([...L.presetRange('h1', now)], [now - 60 * m, now]);
    assert.deepEqual([...L.presetRange('h4', now)], [now - 240 * m, now]);
    assert.deepEqual([...L.presetRange('h24', now)], [now - 1440 * m, now]);
    assert.deepEqual([...L.presetRange('d7', now)], [new Date(2026, 9, 14, 15, 30).getTime(), now]);
    assert.deepEqual([...L.presetRange('today', now)], [new Date(2026, 9, 21).getTime(), new Date(2026, 9, 22).getTime()]);
    assert.deepEqual([...L.presetRange('yesterday', now)], [new Date(2026, 9, 20).getTime(), new Date(2026, 9, 21).getTime()]);
    assert.deepEqual([...L.presetRange('week', now)], [new Date(2026, 9, 19).getTime(), new Date(2026, 9, 26).getTime()]);
    assert.deepEqual([...L.presetRange('lastweek', now)], [new Date(2026, 9, 12).getTime(), new Date(2026, 9, 19).getTime()]);
});

test('presetRange: DST-safe — calendar presets stay on midnight, last 7 days keeps the clock time', () => {
    inTz('Europe/Berlin', () => {
        // clocks went forward on Sun 29 Mar 2026: that day is 23 h long
        const sun = new Date(2026, 2, 29, 12).getTime();
        const [a, b] = L.presetRange('today', sun);
        assert.equal(b - a, 23 * 3600000);
        assert.equal(new Date(b).getHours(), 0);
        const [w0, w1] = L.presetRange('week', sun);
        assert.equal(new Date(w0).getDay(), 1);
        assert.equal(new Date(w1).getHours(), 0);
        const thu = new Date(2026, 3, 2, 12).getTime();
        const [d0] = L.presetRange('d7', thu);
        assert.equal(new Date(d0).getHours(), 12, 'same clock time a week ago');
        assert.equal(thu - d0, 7 * 86400000 - 3600000);
        // ◀ from today lands on the whole previous day, not 24 h back (a fixed range)
        const y = step({preset: 'today', from: a, to: b}, -1, sun);
        assert.deepEqual([y.preset, y.from, y.to], [null, new Date(2026, 2, 28).getTime(), a]);
    });
});

test('presetOf: calendar ranges by their exact days; live ones only when the range ends at now', () => {
    const now = new Date(2026, 9, 21, 15, 30).getTime();
    assert.equal(L.presetOf(...L.presetRange('today', now), now), 'today');
    assert.equal(L.presetOf(...L.presetRange('lastweek', now), now), 'lastweek');
    assert.equal(L.presetOf(now - 3600000, now, now), 'h1');
    assert.equal(L.presetOf(now - 3600000 - 1, now - 1, now), null);
    assert.equal(L.presetOf(new Date(2026, 9, 1).getTime(), new Date(2026, 9, 2).getTime(), now), null);
});

test('stepSpanRange: by its own length; live turns fixed; forward never passes now', () => {
    const now = new Date(2026, 9, 21, 15, 30).getTime(), h = 3600000;
    const back = step({preset: 'h1', from: now - h, to: now}, -1, now);
    assert.deepEqual(back, {preset: null, from: now - 2 * h, to: now - h});
    assert.deepEqual(step(back, 1, now), {preset: 'h1', from: now - h, to: now}, 'back to the live hour');
    // a step forward never passes now and snaps to it when less than a length is left
    assert.deepEqual(step({preset: null, from: now - 3 * h, to: now - h / 2}, 1, now),
        {preset: null, from: now - 2.5 * h, to: now});
    assert.deepEqual(step({preset: null, from: now - 2 * h - 60000, to: now - h - 60000}, 1, now),
        {preset: 'h1', from: now - h, to: now}, 'a minute short of now: the live hour');
    assert.deepEqual(step({preset: null, from: now - 5 * h, to: now - 4 * h}, 1, now),
        {preset: null, from: now - 4 * h, to: now - 3 * h});
    const [t0, t1] = L.presetRange('today', now);
    const y = step({preset: 'today', from: t0, to: t1}, -1, now);
    assert.equal(y.preset, null, 'a past day is a fixed range: it does not move after midnight');
    assert.equal(L.presetOf(y.from, y.to, now), 'yesterday', 'it is labelled yesterday while it is');
    assert.deepEqual(step(y, 1, now), {preset: 'today', from: t0, to: t1}, 'whole days keep their days');
    const [w0, w1] = L.presetRange('week', now);
    const lw = step({preset: 'week', from: w0, to: w1}, -1, now);
    assert.equal(lw.preset, null);
    assert.equal(L.presetOf(lw.from, lw.to, now), 'lastweek');
    const lw2 = step(lw, -1, now);
    assert.deepEqual(lw2, {preset: null, from: new Date(2026, 9, 5).getTime(), to: new Date(2026, 9, 12).getTime()});
});

test('spanCanNext: only while the range ends before now', () => {
    const now = 1e12;
    assert.equal(L.spanCanNext({from: now - 10, to: now}, now), false);
    assert.equal(L.spanCanNext({from: now - 10, to: now + 5}, now), false);
    assert.equal(L.spanCanNext({from: now - 10, to: now - 1}, now), true);
});

test('rangeText: whole days by date, other ranges with times, the year only when not this one', () => {
    const n = s => s.replace(/[\u2009\u202f\u00a0]/g, ' ');
    const now = new Date(2026, 9, 21, 15, 30).getTime();
    const d = (...a) => new Date(...a).getTime();
    assert.equal(n(L.rangeText(d(2026, 9, 21), d(2026, 9, 22), 'en-US', now)), 'Wed, Oct 21');
    assert.equal(n(L.rangeText(d(2026, 9, 19), d(2026, 9, 26), 'en-US', now)), 'Oct 19 – 25');
    assert.match(n(L.rangeText(d(2026, 9, 19), d(2026, 9, 26), 'ru-RU', now)), /^19\s?–\s?25 окт/);
    const t = n(L.rangeText(d(2026, 9, 21, 10), d(2026, 9, 21, 14), 'en-US', now));
    assert.match(t, /Oct 21/);
    assert.match(t, /10:00/);
    assert.match(t, /02:00|2:00/);
    assert.match(n(L.rangeText(d(2025, 11, 30), d(2026, 0, 2), 'en-US', now)), /2025/);
    assert.doesNotMatch(n(L.rangeText(d(2026, 9, 19), d(2026, 9, 26), 'en-US', now)), /2026/);
});

const H = 3600000;
const span = ctx => JSON.parse(vm.runInNewContext('JSON.stringify(SPAN)', ctx));
const run = (ctx, code) => vm.runInNewContext(code, ctx);

test('with nothing stored the period is the live last 24 hours', async () => {
    const t0 = Date.now();
    const ctx = boot({'/api/tree': [sess()]});
    await settle();
    const s = span(ctx);
    assert.equal(s.preset, 'h24');
    assert.ok(s.to >= t0 && s.to <= Date.now(), 'ends at now');
    assert.equal(s.to - s.from, 24 * H);
    assert.equal(ctx.els.get('#spantxt').textContent, 'span.p.h24');
    assert.equal(ctx.els.get('#spannext').disabled, true, 'a live range cannot step forward');
    assert.match(ctx.els.get('#spanmenu').innerHTML, /data-preset="h24" aria-checked="true" class="on"/);
    assert.equal((ctx.els.get('#spanmenu').innerHTML.match(/aria-checked="true"/g) || []).length, 1);
    assert.match(ctx.els.get('#spanbtn').title, /span\.title/, 'the tooltip says it filters the tree only');
});

test('a live range follows now on every refresh', async () => {
    const ctx = boot({'/api/tree': [sess()]});
    await settle();
    const before = span(ctx).to;
    await new Promise(r => setTimeout(r, 5));
    await ctx.load();
    assert.ok(span(ctx).to > before);
});

test('choosing a preset filters the tree, highlights it and is saved', async () => {
    const ls = storage({});
    const ctx = boot({'/api/tree': [
        sess({id: 'p', created: Date.now() - 30 * H, updated: Date.now() - 24 * H,
            children: [sess({id: 'k', created: Date.now() - 5 * 60000, updated: Date.now()})]}),
        sess({id: 'old', created: Date.now() - 30 * H, updated: Date.now() - 2 * H}),
    ]}, {localStorage: ls});
    await settle();
    run(ctx, "pickPreset('m15')");
    const tree = ctx.els.get('#treebody').innerHTML;
    assert.ok(tree.includes('data-id="p"') && tree.includes('data-id="k"'), 'a root shown for a recent subagent, with it');
    assert.ok(!tree.includes('data-id="old"'), 'a session idle for 2 h is left out');
    assert.equal(ctx.els.get('#spantxt').textContent, 'span.p.m15');
    assert.match(ctx.els.get('#spanmenu').innerHTML, /data-preset="m15" aria-checked="true"/);
    assert.equal(JSON.parse(ls.getItem('ttree-settings')).span.preset, 'm15');
    assert.equal(JSON.parse(ls.getItem('ttree-settings')).rec, undefined, 'no "recent" settings any more');
    run(ctx, "pickPreset('today')");
    assert.equal(span(ctx).preset, 'today');
    assert.equal(new Date(span(ctx).from).getHours(), 0);
});

test('◀ makes a live range a fixed one of the same length, ▶ brings it back', async () => {
    const ctx = boot({'/api/tree': [sess()]});
    await settle();
    run(ctx, "pickPreset('h4')");
    run(ctx, 'stepSpan(-1)');
    let s = span(ctx);
    assert.equal(s.preset, null);
    assert.equal(s.to - s.from, 4 * H);
    assert.ok(Math.abs(Date.now() - 4 * H - s.to) < 1000, 'the 4 h before the live window');
    assert.equal(ctx.els.get('#spannext').disabled, false);
    assert.match(ctx.els.get('#spantxt').textContent, /\d/, 'a fixed range is labelled by its dates');
    assert.doesNotMatch(ctx.els.get('#spanmenu').innerHTML, /aria-checked="true"/, 'no preset highlighted');
    run(ctx, 'stepSpan(1)');
    s = span(ctx);
    assert.equal(s.preset, 'h4', 'back to the live window');
    assert.equal(ctx.els.get('#spannext').disabled, true);
    run(ctx, 'stepSpan(1)');
    assert.equal(span(ctx).preset, 'h4', '▶ never passes now');
});

test('calendar presets step by whole days', async () => {
    const ctx = boot({'/api/tree': [sess()]});
    await settle();
    run(ctx, "pickPreset('today')");
    run(ctx, 'stepSpan(-1)');
    const y = span(ctx);
    assert.equal(y.preset, null, 'yesterday is stored as a fixed range');
    assert.equal(y.to, new Date().setHours(0, 0, 0, 0));
    assert.equal(ctx.els.get('#spantxt').textContent, 'span.p.yesterday', 'but labelled yesterday');
    assert.match(ctx.els.get('#spanmenu').innerHTML, /data-preset="yesterday" aria-checked="true"/);
    run(ctx, 'stepSpan(-1)');
    const s = span(ctx);
    assert.equal(s.preset, null);
    assert.equal(new Date(s.from).getHours(), 0);
    assert.equal(new Date(s.to).getHours(), 0);
    run(ctx, 'stepSpan(1); stepSpan(1)');
    assert.equal(span(ctx).preset, 'today');
});

test('old stored "recent" and day/week period settings are ignored', async () => {
    const old = {v: 2, rec: {only: true, win: 30}, span: {scale: 'week', live: false, from: 1, to: 2},
        hot: {warn: 90, crit: 120, start: 50, apply: false}};
    const ls = storage({'ttree-settings': JSON.stringify(old)});
    const ctx = boot({'/api/tree': [sess()]}, {localStorage: ls});
    await settle();
    assert.equal(span(ctx).preset, 'h24');
    assert.equal(run(ctx, 'HOT.warn'), 90, 'the rest of the settings still load');
    run(ctx, 'saveSettings()');
    const saved = JSON.parse(ls.getItem('ttree-settings'));
    assert.equal(saved.rec, undefined);
    assert.equal(saved.span.preset, 'h24');
});

test('a stored custom range and a stored preset are restored', async () => {
    const from = new Date(2026, 0, 5, 10).getTime(), to = from + 3 * H;
    let ls = storage({'ttree-settings': JSON.stringify({v: 2, span: {preset: null, from, to}})});
    let ctx = boot({'/api/tree': [sess()]}, {localStorage: ls});
    await settle();
    assert.deepEqual(span(ctx), {preset: null, from, to});
    ls = storage({'ttree-settings': JSON.stringify({v: 2, span: {preset: 'week', from: 1, to: 2}})});
    ctx = boot({'/api/tree': [sess()]}, {localStorage: ls});
    await settle();
    assert.equal(span(ctx).preset, 'week');
    // an old stored "yesterday" becomes the fixed day it is now
    ls = storage({'ttree-settings': JSON.stringify({v: 2, span: {preset: 'yesterday', from: 1, to: 2}})});
    ctx = boot({'/api/tree': [sess()]}, {localStorage: ls});
    await settle();
    assert.equal(span(ctx).preset, null);
    assert.equal(span(ctx).to, new Date().setHours(0, 0, 0, 0));
});

test('spanViewRange: the window zooms with the period, 2 h to 28 days, never past now', () => {
    const now = new Date(2026, 9, 21, 15, 30).getTime(), M = 60000, D = 24 * H;
    // live ranges end at now: the window ends there too, ~6× the range
    assert.deepEqual([...L.spanViewRange(now - 15 * M, now, now, 1200)], [now - 2 * H, now], '15 min: at least 2 h');
    assert.deepEqual([...L.spanViewRange(now - H, now, now, 1200)], [now - 6 * H, now]);
    assert.deepEqual([...L.spanViewRange(now - 4 * H, now, now, 1200)], [now - 24 * H, now]);
    assert.deepEqual([...L.spanViewRange(now - D, now, now, 1200)], [now - 6 * D, now]);
    assert.deepEqual([...L.spanViewRange(now - 7 * D, now, now, 1200)], [now - 28 * D, now], 'at most 28 days');
    // today / this week zoom on their part up to now, the window still ends at now
    const [t0, t1] = L.presetRange('today', now);
    assert.deepEqual([...L.spanViewRange(t0, t1, now, 1200)], [now - 6 * (now - t0), now]);
    // a narrow strip keeps ≥ 36 px a day; a long range is never cut
    assert.equal(L.spanViewRange(now - 7 * D, now, now, 360).reduce((a, b) => b - a), 10 * D);
    assert.equal(L.spanViewRange(now - 45 * D, now, now, 1200).reduce((a, b) => b - a), 45 * D * 1.25);
    // a past range is centred with context, the window never passing now
    const [y0, y1] = L.presetRange('yesterday', now);
    const [v0, v1] = L.spanViewRange(y0, y1, now, 1200);
    assert.equal(v1, now, 'the right context is cut at now');
    assert.equal(v1 - v0, 6 * D);
    const old = [now - 10 * D, now - 10 * D + 2 * H];
    assert.deepEqual([...L.spanViewRange(...old, now, 1200)], [old[0] - 5 * H, old[1] + 5 * H], 'centred');
});

test('spanBuckets: ~100 buckets of a round size, starting on the local clock', () => {
    const d = (...a) => new Date(...a).getTime(), M = 60000;
    const at = (vs, ve) => L.spanBuckets(vs, ve);
    assert.equal(at(d(2026, 9, 21, 9, 30), d(2026, 9, 21, 15, 30)).size, 5 * M, '6 h: 5 min');
    assert.equal(at(d(2026, 9, 20, 15, 30), d(2026, 9, 21, 15, 30)).size, 15 * M, '24 h: 15 min');
    assert.equal(at(d(2026, 9, 15, 15, 30), d(2026, 9, 21, 15, 30)).size, 2 * H, '6 d: 2 h');
    assert.equal(at(d(2026, 8, 23, 15, 30), d(2026, 9, 21, 15, 30)).size, 6 * H, '28 d: 6 h');
    const b = at(d(2026, 9, 20, 15, 37), d(2026, 9, 21, 15, 37));
    assert.equal(b.start, d(2026, 9, 20, 15, 30), 'on a quarter of an hour at or before vs');
    assert.equal(at(d(2026, 8, 23, 15, 30), d(2026, 9, 21, 15, 30)).start, d(2026, 8, 23, 12));
    assert.equal(at(d(2026, 0, 1), d(2026, 3, 1)).start, d(2026, 0, 1), 'day buckets start at midnight');
    // the histogram counts over them like before
    const tree = [{created: d(2026, 9, 21, 10, 2), updated: d(2026, 9, 21, 10, 20), children: []}];
    const v = L.spanActivity(tree, b.start, d(2026, 9, 21, 15, 37), b.size);
    assert.equal(v.reduce((a, c) => a + c), 2, 'touches the 10:00 and 10:15 buckets');
});

test('spanAxisTicks: the step leaves room for labels; hours as the locale writes them; midnights dated', () => {
    const n = s => s.replace(/[\u2009\u202f\u00a0]/g, ' ');
    const d = (...a) => new Date(...a).getTime();
    // 6 h on 1200 px: 30 min ticks (100 px), 15 min would be 50 px
    let ks = L.spanAxisTicks(d(2026, 9, 21, 9, 30), d(2026, 9, 21, 15, 30), 1200, 'en-US');
    assert.equal(ks[1].t - ks[0].t, 30 * 60000);
    assert.deepEqual([...ks.slice(0, 3).map(k => n(k.label))], ['9:30 AM', '10 AM', '10:30 AM']);
    assert.ok(ks.every(k => k.kind === 'hour' && !k.major));
    ks = L.spanAxisTicks(d(2026, 9, 21, 9, 30), d(2026, 9, 21, 15, 30), 1200, 'ru-RU');
    assert.deepEqual([...ks.slice(0, 2).map(k => k.label)], ['09:30', '10:00']);
    // 24 h on 1200 px: 2 h ticks, the midnight between them dated and major
    ks = L.spanAxisTicks(d(2026, 9, 20, 15, 30), d(2026, 9, 21, 15, 30), 1200, 'en-US');
    assert.equal(ks[1].t - ks[0].t, 2 * H);
    const mid = ks.find(k => k.t === d(2026, 9, 21));
    assert.deepEqual([mid.kind, mid.major, n(mid.label)], ['day', true, 'Wed 21']);
    assert.ok(ks.every((k, i) => !i || (k.t - ks[i - 1].t) / (24 * H) * 1200 >= 56), 'labels ≥ 56 px apart');
    assert.ok(ks.every(k => k.end > k.t));
    // the 1st carries the month; 28 days: a day step, Mondays and the 1st major, weekends marked
    ks = L.spanAxisTicks(d(2026, 10, 20), d(2026, 11, 18), 1200, 'en-US');
    assert.ok(ks.every(k => k.kind !== 'hour'));
    const first = ks.find(k => k.t === d(2026, 11, 1));
    assert.deepEqual([first.kind, first.major, first.label], ['month', true, 'Dec']);
    const mon = ks.find(k => k.t === d(2026, 10, 23));
    assert.deepEqual([mon.kind, mon.major, mon.label], ['mon', true, 'Mon 23']);
    const sat = ks.find(k => k.t === d(2026, 10, 21));
    assert.deepEqual([sat.kind, sat.major, sat.we, sat.label], ['day', false, true, '21']);
    // a wide strip over 7 days: every day gets its weekday
    ks = L.spanAxisTicks(d(2026, 10, 20), d(2026, 10, 27), 3000, 'en-US');
    assert.equal(ks.find(k => k.t === d(2026, 10, 25)).label, 'Wed 25');
    inTz('Europe/Berlin', () => {
        // DST: clocks go forward on Sun 29 Mar 2026 at 02:00, back on 25 Oct at 03:00
        for (const [a, b] of [[d(2026, 2, 28, 18), d(2026, 2, 29, 18)], [d(2026, 9, 24, 18), d(2026, 9, 25, 18)]]) {
            const ts = L.spanAxisTicks(a, b, 2400, 'de-DE');
            assert.equal(ts[1].t - ts[0].t, H, '1 h ticks');
            assert.ok(ts.every((k, i) => !i || k.t > ts[i - 1].t), 'strictly increasing');
            assert.ok(ts.every(k => new Date(k.t).getMinutes() === 0), 'on whole local hours');
            assert.equal(ts.filter(k => k.kind !== 'hour').length, 1, 'one midnight');
            assert.equal(new Date(ts.find(k => k.kind !== 'hour').t).getHours(), 0);
        }
    });
});

test('picking yesterday stores a fixed range named yesterday; ◀ ▶ close the menu and are labelled', async () => {
    const ls = storage({});
    const ctx = boot({'/api/tree': [sess()]}, {localStorage: ls});
    await settle();
    assert.equal(ctx.els.get('#spanprev').attrs['aria-label'], 'span.prev');
    assert.equal(ctx.els.get('#spannext').attrs['aria-label'], 'span.next');
    assert.equal(ctx.els.get('#spanmenu').attrs['aria-label'], 'span.menu');
    run(ctx, "pickPreset('yesterday')");
    const s = span(ctx), midnight = new Date().setHours(0, 0, 0, 0);
    assert.deepEqual([s.preset, s.to], [null, midnight]);
    assert.equal(JSON.parse(ls.getItem('ttree-settings')).span.preset, null);
    assert.equal(ctx.els.get('#spantxt').textContent, 'span.p.yesterday');
    run(ctx, "pickPreset('lastweek')");
    assert.equal(span(ctx).preset, null);
    assert.equal(ctx.els.get('#spantxt').textContent, 'span.p.lastweek');
    run(ctx, "pickPreset('week')");
    assert.equal(span(ctx).preset, 'week', 'this week follows now');
    ctx.els.get('#spanmenu').hidden = false;
    run(ctx, 'stepSpan(-1)');
    assert.equal(ctx.els.get('#spanmenu').hidden, true, '◀ closes the open menu');
});

test('a short live window keeps an active session waiting on the user', async () => {
    const ctx = boot({'/api/tree': [
        sess({id: 'p', created: Date.now() - 5 * H, updated: Date.now() - 3 * H,
            children: [sess({id: 'k', created: Date.now() - 4 * H, updated: Date.now() - 2 * H, active: true})]}),
        sess({id: 'idle', created: Date.now() - 5 * H, updated: Date.now() - 2 * H}),
    ]});
    await settle();
    run(ctx, "pickPreset('m15')");
    const tree = ctx.els.get('#treebody').innerHTML;
    assert.ok(tree.includes('data-id="p"') && tree.includes('data-id="k"'), 'the active child and its parent');
    assert.ok(!tree.includes('data-id="idle"'));
});

test('the strip draws a time axis and the range on the selection', async () => {
    const ctx = boot({'/api/tree': [sess()]});
    await settle();
    const axis = ctx.els.get('#spandays').innerHTML;
    assert.ok((axis.match(/<div class="/g) || []).length >= 7, 'ticks across the 6 days the last 24 hours zoom to');
    assert.match(axis, /class="(day|mon|month) major/, 'midnights are major ticks');
    assert.equal(ctx.els.get('#spansellbl').textContent.length > 0, true);
});

test('long ranges: stored, set and loaded ranges keep at most their last 28 days', async () => {
    const D = 24 * H, now = new Date(2026, 9, 21, 15, 30).getTime();
    assert.equal(L.SPAN_MAX, 28 * D);
    assert.deepEqual([...L.clampSpanRange(now - 400 * D, now)], [now - 28 * D, now]);
    assert.deepEqual([...L.clampSpanRange(now - 3 * D, now)], [now - 3 * D, now], 'a short range is kept');
    assert.deepEqual({...L.spanOf(0, now - D, now)}, {preset: null, from: now - 29 * D, to: now - D});
    // the window stays ≤ 35 days and holds the range: ≤ ~140 buckets
    const v = L.spanViewRange(now - 28 * D, now, now, 1200);
    assert.ok(v[1] - v[0] <= 35 * D && v[0] <= now - 28 * D);
    assert.ok((v[1] - v[0]) / L.spanBuckets(...v).size <= 150);
    // an old stored year-long range is cut on load
    const to = new Date(2026, 0, 5, 10).getTime();
    const ls = storage({'ttree-settings': JSON.stringify({v: 2, span: {preset: null, from: 0, to}})});
    const ctx = boot({'/api/tree': [sess()]}, {localStorage: ls});
    await settle();
    assert.deepEqual(span(ctx), {preset: null, from: to - 28 * D, to});
});

test('spanAxisTicks: on a long narrow view the 1st keeps its month label, other days none', () => {
    const d = (...a) => new Date(...a).getTime();
    // 35 days on 360 px: ~10 px a day
    const ks = L.spanAxisTicks(d(2026, 10, 10), d(2026, 11, 15), 360, 'en-US');
    const first = ks.find(k => k.t === d(2026, 11, 1));
    assert.deepEqual([first.kind, first.label], ['month', 'Dec']);
    assert.ok(ks.filter(k => k.kind !== 'month').every(k => k.label === ''), 'other days unlabelled');
});

test('spanDragRange: the end never passes now, the range never passes 28 days', () => {
    const D = 24 * H, M = 60000, now = new Date(2026, 9, 21, 15, 30).getTime(), g = 5 * M;
    const d = (mode, from, to, anchor = 0) => ({mode, from, to, anchor, g});
    // the right edge: up to now, at least g long, at most 28 days
    assert.deepEqual([...L.spanDragRange(d('r', now - 2 * H, now - H), now + 3 * M, 0, now)], [now - 2 * H, now]);
    assert.deepEqual([...L.spanDragRange(d('r', now - 2 * H, now - H), now - 3 * H, 0, now)], [now - 2 * H, now - 2 * H + g]);
    assert.deepEqual([...L.spanDragRange(d('r', now - 30 * D, now - 29 * D), now, 0, now)], [now - 30 * D, now - 2 * D]);
    // the left edge: at most 28 days before the end
    assert.deepEqual([...L.spanDragRange(d('l', now - 2 * H, now), now - 40 * D, 0, now)], [now - 28 * D, now]);
    // a move stops at now, keeping the length; moving back is free
    assert.deepEqual([...L.spanDragRange(d('move', now - 3 * H, now - H), 0, 2 * H, now)], [now - 2 * H, now]);
    assert.deepEqual([...L.spanDragRange(d('move', now - 3 * H, now - H), 0, -H, now)], [now - 4 * H, now - 2 * H]);
    // a range already past now (today) only moves back
    assert.deepEqual([...L.spanDragRange(d('move', now - H, now + H), 0, H, now)], [now - H, now + H]);
    // a new range: anchor..t, cut at now and to 28 days, null while shorter than g
    assert.equal(L.spanDragRange(d('new', 0, 0, now - H), now - H + M, 0, now), null);
    assert.deepEqual([...L.spanDragRange(d('new', 0, 0, now - H), now + M, 0, now)], [now - H, now]);
    assert.deepEqual([...L.spanDragRange(d('new', 0, 0, now - 40 * D), now - D, 0, now)], [now - 40 * D, now - 12 * D]);
    assert.deepEqual([...L.spanDragRange(d('new', 0, 0, now - D), now - 40 * D, 0, now)], [now - 29 * D, now - D]);
});
