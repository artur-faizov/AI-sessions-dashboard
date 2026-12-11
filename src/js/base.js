    // contents: shared globals, formatters, setHtml, getJson, esc, and the pure FILTER-LOGIC block (Intl cache, costs, predicates; the period math is in period.js)
    let TREE = [], CALLS = [], VISIBLE = [], sel = null, VMAX = {ctx: 0, tok: 0, money: 0, dur: 0},
        sortKey = null, sortAsc = false, ORDER = new Map(), COLLAPSED = new Set(), EXPANDED = new Set();
    const tr = I18N.tr;

    function computeOrder() {
        ORDER = new Map();
        [...TREE].sort((a, b) => (a.created || 0) - (b.created || 0)).forEach((r, i) => {
            ORDER.set(r.id, i + 1);
            r.order = i + 1;
        });
        (function walk(ns) {
            for (const x of ns) {
                [...x.children].sort((a, b) => (a.created || 0) - (b.created || 0))
                    .forEach((c, i) => {
                        ORDER.set(c.id, i + 1);
                        c.order = i + 1;
                    });
                walk(x.children);
            }
        })(TREE);
    }
    const fmt = n => {
        const a = Math.abs(n || 0), s = n < 0 ? '-' : '';
        return a >= 1e6 ? s + (a / 1e6).toFixed(1) + 'M' : a >= 1e3 ? s + (a / 1e3).toFixed(1) + 'k' : s + a;
    };
    const fmtMoney = n => {
        const a = Math.abs(n || 0), s = n < 0 ? '-' : '';
        if (!a) return '$0';
        if (a < 0.01) return '$' + s + a.toFixed(4);
        if (a < 1e4) return '$' + s + a.toFixed(2);
        return a >= 1e6 ? '$' + s + (a / 1e6).toFixed(1) + 'M' : '$' + s + (a / 1e3).toFixed(1) + 'k';
    };
    const dur = ms => ms < 0 ? '—' : ms < 6e4 ? (ms / 1e3).toFixed(0) + 's' : ms < 36e5 ? (ms / 6e4).toFixed(1) + 'm' : (ms / 36e5).toFixed(1) + 'h';
    const when = t => t ? dfmt(I18N.locale(), 'w', {year: 'numeric', month: 'numeric', day: 'numeric', hour: 'numeric', minute: 'numeric', second: 'numeric'}).format(t) : '—';
    // writing identical HTML still tears the whole subtree down and rebuilds it
    // (style, layout, paint, extension mutation observers): skip no-op writes
    const LAST_HTML = new WeakMap();
    function setHtml(el, h) {
        if (!el || LAST_HTML.get(el) === h) return false;
        LAST_HTML.set(el, h);
        el.innerHTML = h;
        return true;
    }
    // call before editing el's DOM by hand, so the next setHtml rewrites it
    const forgetHtml = el => { if (el) LAST_HTML.delete(el); };

    async function getJson(u, errEl) {
        try {
            const r = await fetch(u);
            if (!r.ok) throw new Error('HTTP ' + r.status);
            return await r.json();
        } catch (e) {
            if (errEl) setHtml(errEl, tr('load.fail', {msg: esc(e.message)}));
            return null;
        }
    }

    function esc(s) {
        return String(s ?? '').replace(/[&<>"]/g, c => ({'&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;'}[c]))
    }
    // FILTER-LOGIC-START
    // Pure filter predicates — no DOM access. The tests run every FILTER-LOGIC
    // block of the page (this one, then period.js) together in node (test/page.mjs
    // logic()), so keep them self-contained between the markers.

    // Intl formatters are expensive to construct: one per locale and option set
    const FMTS = new Map();
    const dfmt = (loc, id, opts) => {
        const k = loc + '|' + id;
        let f = FMTS.get(k);
        if (!f) FMTS.set(k, f = new Intl.DateTimeFormat(loc, opts));
        return f;
    };

    const COST_DEF = {in: {on: true, price: 4}, out: {on: true, price: 20}, reason: {on: true, price: 20}, cw: {on: true, price: 5}, cr: {on: true, price: 0.2}};
    let COST = JSON.parse(JSON.stringify(COST_DEF));

    // t = {in, out, reason, cr, cw} token counts; returns dollars
    function costOf(t) {
        return (COST.in.on ? t.in / 1e6 * COST.in.price : 0) + (COST.out.on ? t.out / 1e6 * COST.out.price : 0)
            + (COST.reason.on ? t.reason / 1e6 * COST.reason.price : 0) + (COST.cw.on ? t.cw / 1e6 * COST.cw.price : 0)
            + (COST.cr.on ? t.cr / 1e6 * COST.cr.price : 0);
    }

    // money-weighted token count, normalized to fresh-input equivalents
    function tokEqOf(t) {
        const p = COST.in.price || 1;
        return (COST.in.on ? t.in : 0) + (COST.out.on ? t.out * COST.out.price / p : 0)
            + (COST.reason.on ? t.reason * COST.reason.price / p : 0) + (COST.cw.on ? t.cw * COST.cw.price / p : 0)
            + (COST.cr.on ? t.cr * COST.cr.price / p : 0);
    }

    function resetCost() {
        Object.keys(COST).forEach(k => delete COST[k]);
        Object.assign(COST, JSON.parse(JSON.stringify(COST_DEF)));
        MCOST = {};
    }

    // Per-model price overrides: model -> {in: price, ...}; a missing field
    // falls back to the global COST price.
    let MCOST = {};

    // t = {in, out, reason, cr, cw} token counts, model = string or undefined;
    // returns dollars using per-model overrides where set.
    function costT(t, model) {
        const o = model ? MCOST[model] : null;
        const p = k => (o && o[k] != null) ? +o[k] : COST[k].price;
        return (COST.in.on ? (t.in || 0) / 1e6 * p('in') : 0) + (COST.out.on ? (t.out || 0) / 1e6 * p('out') : 0)
            + (COST.reason.on ? (t.reason || 0) / 1e6 * p('reason') : 0) + (COST.cw.on ? (t.cw || 0) / 1e6 * p('cw') : 0)
            + (COST.cr.on ? (t.cr || 0) / 1e6 * p('cr') : 0);
    }

    // Node cost: per-model subtree sums when present, else global subtree cost.
    function costNode(n) {
        if (n && n.bymodel) {
            let s = 0, any = false;
            for (const m of Object.keys(n.bymodel)) { s += costT(n.bymodel[m], m); any = true; }
            if (any) return s;
        }
        return costT((n && n.subtree) || {});
    }

    function modelName(m) {
        return !m ? '—' : typeof m === 'object' ? (m.modelID || m.id || '—') : m;
    }

    function nodeProvider(n) {
        return n.model && typeof n.model === 'object' ? (n.model.providerID || '(none)') : '(none)';
    }

    function inRange(v, min, max) {
        return (min == null || v >= min) && (max == null || v <= max);
    }

    function hmsToMs(h, m, s) {
        if ([h, m, s].every(x => x === '' || x == null)) return null;
        const num = x => (x === '' || x == null || isNaN(Number(x))) ? 0 : Number(x);
        return (num(h) * 3600 + num(m) * 60 + num(s)) * 1000;
    }

    function kilo(k) {
        return k == null ? null : k * 1000;
    }

    function nodeDir(n) {
        return n.dir || '(unknown)';
    }

    function treeMatchesNode(n, f) {
        if (f.text) {
            const hay = ((SNAME[n.id] || '') + ' ' + n.title + ' ' + n.agent + ' ' + modelName(n.model)).toLowerCase();
            if (!hay.includes(f.text.toLowerCase())) return false;
        }
        if (f.models.size && !f.models.has(modelName(n.model))) return false;
        if (f.providers.size && !f.providers.has(nodeProvider(n))) return false;
        if (f.dirs.size && !f.dirsOff && !f.dirs.has(nodeDir(n))) return false;
        if (!inRange(n.order || 0, f.numMin, f.numMax)) return false;
        if (!inRange(n.maxctx || 0, kilo(f.ctxMin), kilo(f.ctxMax))) return false;
        if (!inRange(costNode(n), f.spentMin, f.spentMax)) return false;
        if (!inRange(n.dur, f.durMin, f.durMax)) return false;
        return true;
    }

    function treeVisible(n, f) {
        return treeMatchesNode(n, f) || n.children.some(c => treeVisible(c, f));
    }

    function hotLevel(v, warn, crit) {
        if (crit != null && v > crit * 1000) return 'crit';
        if (warn != null && v > warn * 1000) return 'warn';
        return '';
    }

    function treeHotVisible(n, warn, crit) {
        return !!hotLevel(n.maxctx, warn, crit) || n.children.some(c => treeHotVisible(c, warn, crit));
    }

    function treeActiveVisible(n) {
        return !!n.active || n.children.some(c => treeActiveVisible(c));
    }

    // Active at any moment of the period [from, to): created before its end and
    // updated at/after its start — the session itself or any subagent.
    // An active session (one that may be waiting on the user, so not updated
    // lately) counts in any period reaching now (to >= now).
    function treeSpanVisible(n, from, to, now) {
        const c = n.created || 0;
        return (c < to && Math.max(c, n.updated || 0) >= from) || (!!n.active && now != null && to >= now)
            || n.children.some(x => treeSpanVisible(x, from, to, now));
    }

    function treeCheckedVisible(n, marked) {
        return marked.has(n.id) || n.children.some(c => treeCheckedVisible(c, marked));
    }

    function treeFilterCount(f) {
        const set = (a, b) => a != null || b != null;
        return [
            !!f.text, f.models.size > 0, f.providers.size > 0, f.dirs.size > 0 && !f.dirsOff, set(f.numMin, f.numMax),
            set(f.ctxMin, f.ctxMax), set(f.spentMin, f.spentMax), set(f.durMin, f.durMax)
        ].filter(Boolean).length;
    }

    function heartSizes(roots) {
        const actives = [];
        (function walk(ns) {
            for (const n of ns) {
                if (n.active) actives.push(n);
                walk(n.children);
            }
        })(roots);
        actives.sort((a, b) => b.updated - a.updated);
        const m = new Map();
        actives.forEach((n, i) => m.set(n.id, i === 0 ? 'xl' : i === 1 ? 'lg' : ''));
        return m;
    }

    // Each beat is [sent, finished]: a triangle from sent to finished with its
    // peak halfway between (an in-flight call, finished = 0, keeps climbing to
    // a peak at now). Nothing is drawn between calls or after the last one, so
    // a session that ended long ago leaves no flat line across the row.
    // Overlapping pulses merge so x keeps increasing.
    function ecgSpans(beats, now, o) {
        o = o || {};
        const w = o.w || 34, h = o.h || 20, win = o.win || 15 * 60 * 1000;
        const lo = now - win, minW = 0.25;
        const x = t => Math.max(0, Math.min(w, (t - lo) / win * w));
        const spans = [];
        for (const [s, e] of (beats || []).map(b => [b[0], b[1]]).sort((a, b) => a[0] - b[0])) {
            if ((e || now) < lo || s > now) continue;
            const xs = Math.min(x(s), w - minW), xe = Math.max(x(e || now), xs + minW);
            const last = spans[spans.length - 1];
            if (last && xs <= last[1]) {
                last[1] = Math.max(last[1], xe);
                last[2] = last[2] || !e;
            } else spans.push([xs, xe, !e]);
        }
        return {spans, w, base: h * 0.85, top: h * 0.15};
    }

    function ecgPoints(beats, now, o) {
        return ecgPointsOf(ecgSpans(beats, now, o));
    }

    // ecgPointsOf: an SVG path, one subpath per pulse (no baseline between).
    function ecgPointsOf({spans, base, top}) {
        const f = (x, y) => x.toFixed(1) + ',' + y.toFixed(1);
        return spans.map(([xs, xe, open]) => open
            ? `M${f(xs, base)}L${f(xe, top)}`
            : `M${f(xs, base)}L${f((xs + xe) / 2, top)}L${f(xe, base)}`).join('');
    }

    // The rising (request) edges alone, drawn bolder on top of the trace.
    function ecgRises(beats, now, o) {
        return ecgRisesOf(ecgSpans(beats, now, o));
    }

    function ecgRisesOf({spans, base, top}) {
        return spans.map(([xs, xe, open]) =>
            `M${xs.toFixed(1)},${base.toFixed(1)}L${(open ? xe : (xs + xe) / 2).toFixed(1)},${top.toFixed(1)}`).join('');
    }

    function callDeltaAt(calls, i) {
        return i ? calls[i].ctx - calls[i - 1].ctx : calls[i].ctx;
    }

    function callRowMatches(r, f) {
        if (f.text && !(r.text || '').toLowerCase().includes(f.text.toLowerCase())) return false;
        return inRange(r.n, f.numMin, f.numMax)
            && inRange(r.ctx, kilo(f.ctxMin), kilo(f.ctxMax))
            && inRange(r.delta, kilo(f.deltaMin), kilo(f.deltaMax))
            && inRange(r.out, kilo(f.outMin), kilo(f.outMax))
            && inRange(r.reason, kilo(f.reasonMin), kilo(f.reasonMax))
            && inRange(r.in, kilo(f.inMin), kilo(f.inMax))
            && inRange(r.cr, kilo(f.crMin), kilo(f.crMax));
    }

    function visibleCallRows(calls, f, textOf) {
        textOf = textOf || (c => c.time ? String(c.time) : '');
        return calls.map((c, i) => ({
            n: i + 1, mid: c.mid, time: c.time, ctx: c.ctx, delta: callDeltaAt(calls, i),
            out: c.out, reason: c.reason, in: c.in, cr: c.cr, cw: c.cw || 0, text: textOf(c), hu: c.hu || '', ask: !!c.ask,
        })).filter(r => callRowMatches(r, f));
    }

    // opencode titles subagent sessions "Task (@general subagent)"; the agent
    // badge already says that, so the suffix is dropped when it names the same agent.
    function displayTitle(title, agent) {
        const t = String(title ?? '');
        if (!agent) return t;
        const m = /\s*\(@([\w.-]+) subagent\)\s*$/.exec(t);
        return m && m[1] === agent && m.index > 0 ? t.slice(0, m.index) : t;
    }

    function callFilterCount(f) {
        const set = (a, b) => a != null || b != null;
        return [
            !!f.text, set(f.numMin, f.numMax), set(f.ctxMin, f.ctxMax), set(f.deltaMin, f.deltaMax),
            set(f.outMin, f.outMax), set(f.reasonMin, f.reasonMax), set(f.inMin, f.inMax), set(f.crMin, f.crMax)
        ].filter(Boolean).length;
    }

    function parseHashSel(hash) {
        const m = /(?:^#|&)session=([^&]*)/.exec(hash || '');
        if (!m || !m[1]) return null;
        try { return decodeURIComponent(m[1]); } catch (e) { return null; }
    }

    // Session ids are qualified by the provider that serves them ("claude:abc").
    // legacyIds maps each bare id from before the merged view to its qualified
    // id; a bare id two providers share is left out (ambiguous).
    function legacyIds(tree) {
        const m = new Map(), dup = new Set();
        (function walk(ns) {
            for (const n of ns || []) {
                const i = n.id.indexOf(':');
                if (i > 0) {
                    const raw = n.id.slice(i + 1);
                    if (m.has(raw)) dup.add(raw); else m.set(raw, n.id);
                }
                walk(n.children);
            }
        })(tree);
        for (const raw of dup) m.delete(raw);
        return m;
    }

    // requalify re-keys stored favourites and local names saved under bare ids;
    // it reports whether anything changed.
    function requalify(tree, marked, names) {
        const m = legacyIds(tree);
        let changed = false;
        for (const id of [...marked]) {
            const q = !id.includes(':') && m.get(id);
            if (q) { marked.delete(id); marked.add(q); changed = true; }
        }
        for (const id of Object.keys(names)) {
            const q = !id.includes(':') && m.get(id);
            if (q) { if (!names[q]) names[q] = names[id]; delete names[id]; changed = true; }
        }
        return changed;
    }

    // turnLiveEnd is how far the last exchange lt (simple mode) has got: the
    // latest end of the live spans (run) that started within it, 0 when none.
    // Waits on the human (kind human) are not the AI's work; and once calls
    // hold a human-triggered call after lt's last one, a new exchange began
    // (its turn not fetched yet), so lt is not stretched.
    function turnLiveEnd(segs, calls, lt) {
        if (!lt || !(lt.start > 0)) return 0;
        const i = calls.findIndex(c => c.mid === lt.last_mid);
        if (i >= 0 && calls.slice(i + 1).some(c => c.hu)) return 0;
        let e = 0;
        for (const x of segs) if (x.run && x.kind !== 'human' && x.start >= lt.start && x.end > e) e = x.end;
        return e;
    }

    if (typeof module !== 'undefined' && module.exports) Object.assign(module.exports, {
        modelName, turnLiveEnd, nodeProvider, inRange, hmsToMs, dfmt,
        treeMatchesNode, treeVisible, hotLevel, treeHotVisible, treeActiveVisible, treeSpanVisible, treeCheckedVisible, nodeDir, heartSizes, ecgPoints, ecgRises,
        callDeltaAt, callRowMatches, visibleCallRows, displayTitle, treeFilterCount, callFilterCount, parseHashSel, legacyIds, requalify,
        COST_DEF, COST, MCOST, costOf, costT, costNode, tokEqOf, resetCost
    });
    // FILTER-LOGIC-END
