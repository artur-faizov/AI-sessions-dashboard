    // contents: the period math of the FILTER-LOGIC block (calendar days and weeks, presets, ◀ ▶ steps, range text) and the timeline's zoom, axis ticks and histogram buckets
    // FILTER-LOGIC-START
    // Pure period / timeline math — no DOM access. The tests run every
    // FILTER-LOGIC block of the page together in node (test/page.mjs logic());
    // dfmt (the Intl cache) is in base.js's block.
    const MIN_MS = 60000, HOUR_MS = 3600000, DAY_MS = 86400000;

    // The calendar day or week ('day' | 'week', weeks start on Monday) holding t,
    // moved by step whole periods: [start, end) in ms.
    function periodRange(kind, t, step) {
        const d = new Date(t);
        d.setHours(0, 0, 0, 0);
        if (kind === 'week') d.setDate(d.getDate() - (d.getDay() + 6) % 7);
        const len = kind === 'week' ? 7 : 1;
        d.setDate(d.getDate() + step * len);
        const from = d.getTime();
        d.setDate(d.getDate() + len);
        return [from, d.getTime()];
    }

    // [from, to) moved by its own length in direction dir (-1 / +1). Periods made
    // of whole days move by calendar days, so DST changes keep them on midnight.
    function shiftSpan(from, to, dir) {
        const a = new Date(from), b = new Date(to);
        const midnight = d => d.getHours() === 0 && d.getMinutes() === 0 && d.getSeconds() === 0 && d.getMilliseconds() === 0;
        if (midnight(a) && midnight(b)) {
            const days = Math.round((to - from) / DAY_MS) * dir;
            a.setDate(a.getDate() + days);
            b.setDate(b.getDate() + days);
            return [a.getTime(), b.getTime()];
        }
        const len = (to - from) * dir;
        return [from + len, to + len];
    }

    // Sessions (subagents included) active in each bucketMs slot of [start, end):
    // a session counts in every slot its [created, updated] interval touches.
    function spanActivity(tree, start, end, bucketMs) {
        const n = Math.max(0, Math.ceil((end - start) / bucketMs)), out = new Array(n).fill(0);
        (function walk(ns) {
            for (const x of ns) {
                const c = x.created || 0, u = Math.max(c, x.updated || 0);
                if (c && u >= start && c < end) {
                    const i1 = Math.min(n - 1, Math.floor((u - start) / bucketMs));
                    for (let i = Math.max(0, Math.floor((c - start) / bucketMs)); i <= i1; i++) out[i]++;
                }
                walk(x.children);
            }
        })(tree);
        return out;
    }

    // The timeline's window [vs, ve) for the period [from, to) at now on a strip
    // widthPx wide. It zooms with the period: ~6× its shown part (up to now),
    // 2 hours to 28 days (fewer on a narrow strip: ≥ 36 px a day), and never
    // shorter than the period plus a quarter of context. A period reaching now
    // sits at the right end (the window ends at now); a past one is centred,
    // the window never passing now.
    function spanViewRange(from, to, now, widthPx) {
        const len = Math.max(MIN_MS, Math.min(to, now) - from);
        const maxLen = Math.max(2 * HOUR_MS, Math.min(28, widthPx > 0 ? Math.floor(widthPx / 36) : 28) * DAY_MS);
        const vlen = Math.max(Math.min(Math.max(6 * len, 2 * HOUR_MS), maxLen), len * 1.25);
        if (to >= now) return [now - vlen, now];
        const end = Math.min(now, to + (vlen - len) / 2);
        return [end - vlen, end];
    }

    // The histogram's buckets over [vs, ve): ~100 across, the size snapped to
    // 1/5/10/15/30 min, 1/2/3/6 h or a day, the first one starting on a local
    // clock multiple of it (a midnight for days) at or before vs.
    const SPAN_BUCKETS = [1, 5, 10, 15, 30, 60, 120, 180, 360, 1440].map(m => m * MIN_MS);
    function spanBuckets(vs, ve) {
        const want = Math.max(MIN_MS, (ve - vs) / 100), off = b => Math.abs(Math.log(b / want));
        const size = SPAN_BUCKETS.reduce((b, c) => off(c) < off(b) ? c : b);
        const d = new Date(vs), m = size / MIN_MS;
        d.setHours(0, size >= DAY_MS ? 0 : Math.floor((d.getHours() * 60 + d.getMinutes()) / m) * m, 0, 0);
        return {start: Math.min(vs, d.getTime()), size};
    }

    // The axis of [vs, ve) on a strip widthPx wide: ticks a step apart, the step
    // (15, 30 min, 1, 2, 3, 6, 12 h or a day) the first that leaves ≥ 56 px per
    // label. Each local midnight is a tick labelled with its day ("Thu 11",
    // "Dec 1" on the 1st; with a day step a narrow strip shortens these to the
    // number, "Dec" on the 1st); hour ticks fall on local clock multiples of the
    // step (DST-safe) and read "14:00" / "2 PM" as loc writes hours.
    // Returns [{t, end, kind: 'hour'|'day'|'mon'|'month', major, we, label}]:
    // major — a longer tick (midnights between hour ticks; Mondays and the 1st
    // with a day step), we — a weekend day. Below 18 px a day only the 1st
    // keeps a label (its month).
    const SPAN_STEPS = [15, 30, 60, 120, 180, 360, 720].map(m => m * MIN_MS);
    function spanAxisTicks(vs, ve, widthPx, loc) {
        const pxMs = (widthPx > 0 ? widthPx : 1000) / Math.max(1, ve - vs), dayPx = DAY_MS * pxMs;
        const step = SPAN_STEPS.find(s => s * pxMs >= 56) || DAY_MS;
        const wd = dfmt(loc, 'wd', {weekday: 'short'}), md = dfmt(loc, 'md', {month: 'short', day: 'numeric'});
        const mo = dfmt(loc, 'mo', {month: 'short'});
        const hc = dfmt(loc, 'hc', {hour: 'numeric'}).resolvedOptions().hourCycle, h24 = hc === 'h23' || hc === 'h24';
        const hh = h24 ? dfmt(loc, 'hm24', {hour: '2-digit', minute: '2-digit', hourCycle: 'h23'}) : dfmt(loc, 'h12', {hour: 'numeric'});
        const hm = h24 ? hh : dfmt(loc, 'hm12', {hour: 'numeric', minute: '2-digit'});
        const out = [], d = new Date(periodRange('day', vs, 0)[0]);
        const push = k => {
            const last = out[out.length - 1];
            if (k.t >= vs && k.t < ve && (!last || k.t > last.t)) out.push(k);
        };
        while (d.getTime() < ve) {
            const t = d.getTime(), y = d.getFullYear(), m = d.getMonth(), date = d.getDate(), dow = d.getDay();
            const kind = date === 1 ? 'month' : dow === 1 ? 'mon' : 'day', full = () => date === 1 ? md.format(t) : wd.format(t) + ' ' + date;
            // the 1st always keeps its month; other days lose their label below 18 px
            const label = step < DAY_MS || dayPx >= 48 ? full() : kind === 'month' ? mo.format(t)
                : dayPx < 18 ? '' : kind === 'mon' && dayPx >= 40 ? full() : String(date);
            push({t, kind, major: step < DAY_MS || kind !== 'day', we: dow === 0 || dow === 6, label});
            d.setDate(date + 1);
            for (let min = step / MIN_MS; step < DAY_MS; min += step / MIN_MS) {
                const h = new Date(y, m, date, 0, min).getTime();
                if (h >= d.getTime()) break;
                const hd = new Date(h);
                push({t: h, kind: 'hour', major: false, we: false, label: (hd.getMinutes() ? hm : hh).format(h)});
            }
        }
        out.forEach((k, i) => k.end = i + 1 < out.length ? out[i + 1].t : Math.min(ve, k.t + step));
        return out;
    }

    // Period presets. Live ones end at now and move with it (ms back from now;
    // d7 goes back 7 calendar days, so a DST change keeps the clock time).
    // Calendar ones are the day or Monday-based week holding now, or the one before.
    const SPAN_LIVE = {m15: 15 * MIN_MS, h1: HOUR_MS, h4: 4 * HOUR_MS, h24: 24 * HOUR_MS, d7: 7 * DAY_MS};
    const SPAN_CAL = {today: ['day', 0], yesterday: ['day', -1], week: ['week', 0], lastweek: ['week', -1]};
    const ownKey = (o, k) => typeof k === 'string' && Object.prototype.hasOwnProperty.call(o, k);
    const spanPresetKnown = k => ownKey(SPAN_LIVE, k) || ownKey(SPAN_CAL, k);
    const spanPresetLive = k => ownKey(SPAN_LIVE, k);
    // presets holding now follow it (live ones, today, this week) and are kept
    // as presets; yesterday / last week are stored as fixed ranges, so a past
    // day never moves after midnight — they only lend their name to the label
    const spanPresetFollows = k => spanPresetLive(k) || (ownKey(SPAN_CAL, k) && SPAN_CAL[k][1] === 0);

    // A preset's [from, to) at now.
    function presetRange(key, now) {
        if (ownKey(SPAN_CAL, key)) return periodRange(SPAN_CAL[key][0], now, SPAN_CAL[key][1]);
        if (key !== 'd7') return [now - SPAN_LIVE[key], now];
        const d = new Date(now);
        d.setDate(d.getDate() - 7);
        return [d.getTime(), now];
    }

    // The preset that is exactly [from, to) at now, or null: calendar ones, and
    // live ones when the range ends at now.
    function presetOf(from, to, now) {
        for (const k of [...Object.keys(SPAN_CAL), ...(to === now ? Object.keys(SPAN_LIVE) : [])]) {
            const [a, b] = presetRange(k, now);
            if (a === from && b === to) return k;
        }
        return null;
    }

    // The longest period: a stored or dragged range keeps at most its last
    // SPAN_MAX, so the timeline (spanViewRange, up to 1.25× it) stays ≤ 35 days.
    const SPAN_MAX = 28 * DAY_MS;
    const clampSpanRange = (from, to) => [Math.max(from, to - SPAN_MAX), to];

    // The range a drag on the timeline makes from d = {mode, from, to, anchor,
    // g}: 'l' / 'r' move an edge of [from, to) to t, 'move' shifts it by dt,
    // 'new' spans anchor..t; g (the snap grid) is the least length. The end
    // never passes now (unless the range already did: then it only moves back)
    // and the range never gets longer than SPAN_MAX. Returns [from, to], or
    // null while a new range is shorter than g.
    function spanDragRange(d, t, dt, now) {
        const g = d.g;
        if (d.mode === 'l') return [Math.max(Math.min(t, d.to - g), d.to - SPAN_MAX), d.to];
        if (d.mode === 'r') return [d.from, Math.min(Math.max(Math.min(t, now), d.from + g), d.from + SPAN_MAX)];
        if (d.mode === 'move') {
            dt = Math.min(dt, Math.max(0, now - d.to));
            return [d.from + dt, d.to + dt];
        }
        let from = Math.min(t, d.anchor), to = Math.min(Math.max(t, d.anchor), now);
        if (to - from < g) return null;
        if (t < d.anchor) from = Math.max(from, to - SPAN_MAX);
        else to = Math.min(to, from + SPAN_MAX);
        return [from, to];
    }

    // The span to store for [from, to) at now: {preset, from, to}, the preset
    // set only for one that follows now (spanPresetFollows); from clamped to
    // SPAN_MAX before to.
    function spanOf(from, to, now) {
        [from, to] = clampSpanRange(from, to);
        const p = presetOf(from, to, now);
        return {preset: spanPresetFollows(p) ? p : null, from, to};
    }

    // ◀ ▶: span {preset, from, to} moved by its own length (shiftSpan: whole
    // days by calendar days). A step forward that lands less than a length
    // before now (or past it) ends at now instead: a live range again when one
    // has that length. Whole-day ranges keep their days (today is today).
    // Returns {preset, from, to} (spanOf).
    function stepSpanRange(span, dir, now) {
        let [from, to] = shiftSpan(span.from, span.to, dir);
        const len = span.to - span.from, mid = t => new Date(t).setHours(0, 0, 0, 0) === t;
        if (dir > 0 && now - to < len && !(mid(from) && mid(to))) [from, to] = [now - len, now];
        return spanOf(from, to, now);
    }

    // ▶ is allowed while the range ends before now.
    const spanCanNext = (span, now) => span.to < now;

    // [from, to) as text for loc: whole days by date ("Dec 1 – 7", one day with
    // its weekday), other ranges with times; the year only when not now's year.
    function rangeText(from, to, loc, now) {
        const a = new Date(from), b = new Date(to), mid = d => d.getTime() === new Date(d).setHours(0, 0, 0, 0);
        const yr = new Date(now).getFullYear(), days = mid(a) && mid(b);
        if (days) b.setDate(b.getDate() - 1);
        const o = {day: 'numeric', month: 'short'};
        if (a.getFullYear() !== yr || b.getFullYear() !== yr) o.year = 'numeric';
        const f = extra => {
            const opts = Object.assign({}, o, extra);
            return dfmt(loc, JSON.stringify(opts), opts);
        };
        if (!days) return f({hour: '2-digit', minute: '2-digit'}).formatRange(a, b);
        if (a.getTime() === b.getTime()) return f({weekday: 'short'}).format(a);
        return f({}).formatRange(a, b);
    }

    if (typeof module !== 'undefined' && module.exports) Object.assign(module.exports, {
        periodRange, shiftSpan, spanActivity, spanViewRange, spanBuckets, spanAxisTicks,
        SPAN_MAX, clampSpanRange, spanDragRange, SPAN_LIVE, SPAN_CAL, spanPresetKnown, spanPresetLive, spanPresetFollows, presetRange, presetOf, spanOf,
        stepSpanRange, spanCanNext, rangeText
    });
    // FILTER-LOGIC-END
