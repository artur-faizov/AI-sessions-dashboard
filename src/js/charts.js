    // contents: session timeline charts (calls, tools, waits), time split, chart pinning, duration chart, hover tooltips, calls legend
    // Timeline of what a session did, as rectangles: x = the time a span took,
    // height = its duration. Every moment gets one category, the first that
    // applies: AI call, tool, waiting for the human, waiting for a subagent;
    // whatever nothing explains is "unknown". Each category is toggled from the
    // legend (a hidden category stays hidden, it does not turn into unknown).
    const CHART_KINDS = ['ai', 'tool', 'human', 'sub', 'unk'];
    const chartLabel = k => ({
        ai: tr('calls.chart.ai'), tool: tr('calls.chart.tool'), human: tr('calls.chart.human'),
        sub: tr('calls.chart.sub'), unk: tr('calls.chart.unk')
    }[k]);
    const CHART_ON = {ai: true, tool: true, human: true, sub: true, unk: true};
    let CHART_FULL = false, SEGS = [];

    function chartToggle(k, ev) {
        ev.stopPropagation();
        CHART_ON[k] = !CHART_ON[k];
        refreshCalls();
    }

    function chartFull(on, ev) {
        if (ev) ev.stopPropagation();
        CHART_FULL = on;
        refreshCalls();
    }

    // chartGo scrolls the calls table to the row behind a chart rectangle and
    // flashes it: "c:<mid>" an AI call, "w:<mid>" the wait before it, "s:<i>"
    // the sub-row of SEGS[i] (its call is expanded first).
    function chartGo(go) {
        const seg = go.startsWith('s:') ? SEGS[+go.slice(2)] : null;
        // the call whose sub-rows hold the row; '' the spans after the last
        // call (segsByCall), null none
        let host = seg ? (CALLS.some(c => c.mid === seg.mid) ? seg.mid : '') : null;
        if (go.startsWith('w:')) {
            const i = CALLS.findIndex(c => c.mid === go.slice(2));
            host = i > 0 ? CALLS[i - 1].mid : null;
        }
        if (CHART_FULL || (host !== null && !segIsOpen(host))) {
            CHART_FULL = false;
            if (host !== null) segSetOpen(host, true);
            refreshCalls();
        }
        const row = [...document.querySelectorAll('table.calls tbody tr[data-go]')].find(r => r.dataset.go === go);
        if (!row) return false;
        row.scrollIntoView({block: 'center', behavior: 'smooth'});
        row.classList.remove('flash');
        void row.offsetWidth;
        row.classList.add('flash');
        return true;
    }

    const chevIc = up => `<svg width="14" height="10" viewBox="0 0 14 10" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="${up ? 'M3 5l4-3 4 3M3 9l4-3 4 3' : 'M3 1l4 3 4-3M3 5l4 3 4-3'}"/></svg>`;
    const zoomIc = plus => `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true"><circle cx="10" cy="10" r="6.5"/><path d="M15 15l6 6M7 10h6${plus ? 'M10 7v6' : ''}"/></svg>`;

    document.addEventListener('keydown', e => {
        if (e.key !== 'Escape') return;
        if (!document.querySelector('#segdlg').hidden) segDlgClose();
        else if (CHART_FULL) chartFull(false);
    });

    // chartSegments splits [t0, t1] into non-overlapping spans, each moment
    // taken by the highest-ranked span covering it; spans are {kind, start,
    // end, n?, go?, name?} where go is the table row a rectangle points to.
    function chartSegments(spans, t0, t1) {
        const cuts = [...new Set([t0, t1, ...spans.flatMap(x => [x.start, x.end])])].filter(t => t >= t0 && t <= t1).sort((a, b) => a - b);
        const rank = {ai: 0, tool: 1, human: 2, sub: 3};
        const out = [];
        // sweep the cut points keeping only the covering spans active (in their
        // original order, so rank ties resolve exactly as a full scan would);
        // scanning every span per interval is quadratic on long sessions
        const ev = spans.map((x, i) => ({x, i})).filter(o => o.x.start < o.x.end).sort((a, b) => a.x.start - b.x.start);
        let j = 0;
        const active = [];
        for (let i = 0; i + 1 < cuts.length; i++) {
            const a = cuts[i], b = cuts[i + 1];
            while (j < ev.length && ev[j].x.start <= a) {
                const o = ev[j++];
                let k = active.length;
                while (k > 0 && active[k - 1].i > o.i) k--;
                active.splice(k, 0, o);
            }
            for (let k = active.length - 1; k >= 0; k--) if (active[k].x.end < b) active.splice(k, 1);
            let best = null;
            for (const o of active) { const x = o.x; if (x.start <= a && (!best || rank[x.kind] < rank[best.kind])) best = x; }
            const kind = best ? best.kind : 'unk', n = best && best.n || 0, go = best && best.go || '', name = best && best.name || '';
            const last = out[out.length - 1];
            if (last && last.kind === kind && last.n === n && last.go === go && last.name === name && last.end === a) last.end = b;
            else out.push({kind, start: a, end: b, n, go, name});
        }
        return out;
    }

    // chartSpans collects what the chart and the time split draw from: the
    // calls' AI and human-wait spans, then the spans of segs (those the table
    // lists, segListed, point to their sub-row).
    function chartSpans(calls, segs) {
        const endOf = c => c.end || c.time;
        const spans = [];
        calls.forEach((c, i) => {
            const e = endOf(c), d = c.dur || 0;
            if (e <= 0) return;
            const st = d > 0 ? e - d : e;
            if (d > 0) spans.push({kind: 'ai', start: st, end: e, n: i + 1, go: 'c:' + c.mid});
            const w = waitSpan(calls, i);
            if (w) spans.push(Object.assign({go: 'w:' + c.mid}, w));
        });
        if (!spans.length) return spans;
        segs.forEach((x, i) => {
            if (x.end > x.start) spans.push({kind: x.kind, start: x.start, end: x.end, name: x.name, go: segListed(x) && segShown(x) ? 's:' + i : ''});
        });
        return spans;
    }

    // timeSplit is the strip above the chart: the session's whole time split
    // into the chart's categories, one coloured part per category, with each
    // category's total and share below. Legend toggles do not apply here.
    // The tool part's tooltip also lists the 5 tools that took the most time.
    // title, when given, names the bar at the start of its legend.
    function timeSplit(spans, title) {
        if (!spans.length) return '';
        let t0 = Infinity, t1 = -Infinity;
        for (const x of spans) {
            if (x.start < t0) t0 = x.start;
            if (x.end > t1) t1 = x.end;
        }
        const all = Math.max(1, t1 - t0);
        const tot = {}, tools = {};
        chartSegments(spans, t0, t1).forEach(x => {
            tot[x.kind] = (tot[x.kind] || 0) + x.end - x.start;
            if (x.kind === 'tool') tools[x.name || '?'] = (tools[x.name || '?'] || 0) + x.end - x.start;
        });
        const ks = CHART_KINDS.filter(k => tot[k] > 0);
        const pct = k => (tot[k] / all * 100).toFixed(1) + '%';
        const top = Object.entries(tools).sort((a, b) => b[1] - a[1]).slice(0, 5).map(([n, d]) => `${n} · ${dur(d)}`);
        const tip = k => [`${chartLabel(k)} · ${dur(tot[k])} · ${pct(k)}`, ...(k === 'tool' ? ['', tr('calls.split.top'), ...top] : [])].join('\n');
        const parts = ks.map(k => `<span class="${k}" style="width:${(tot[k] / all * 100).toFixed(3)}%" title="${esc(tip(k))}"></span>`).join('');
        const legs = ks.map(k => `<span title="${esc(tip(k))}"><i class="dsq ${k}"></i>${chartLabel(k)} <b>${dur(tot[k])}</b> ${pct(k)}</span>`).join('');
        return `<div class="tsplit"><div class="tsbar">${parts}</div><div class="tslegs">${title ? `<span class="tstitle">${title}</span>` : ''}<span>${tr('calls.split.total')} <b>${dur(t1 - t0)}</b></span>${legs}</div></div>`;
    }

    // callsCharts is the time split and the chart above the calls table; both
    // stick to the top (see pinChart). A session
    // with subagents gets two splits: the whole subtree first, then its own.
    // The splits are folded by default under a thin grey tab on top of the
    // chart; clicking the tab unfolds them above it or folds them back.
    let SPLIT_OPEN = false;

    function splitOpen(on) {
        SPLIT_OPEN = on;
        refreshCalls();
    }

    function callsCharts(calls) {
        if (!CHARTS_ON) {
            TILE_IN_CHART = false;
            return '';
        }
        const spans = chartSpans(calls, SEGS);
        const kids = TREE_SPANS && TREE_SPANS.id === sel ? TREE_SPANS.spans : null;
        const chart = durChart(spans);
        const split = !SPLIT_OPEN ? '' : kids ? timeSplit([...spans, ...kids], tr('calls.split.all')) + timeSplit(spans, tr('calls.split.own')) : timeSplit(spans);
        const tab = spans.length ? `<div class="tstab" onclick="splitOpen(!SPLIT_OPEN)" title="${tr(SPLIT_OPEN ? 'calls.split.close' : 'calls.split.open')}">${chevIc(SPLIT_OPEN)}</div>` : '';
        TILE_IN_CHART = !!chart && calls.length > 0;
        return `<div class="dstick">${split}${tab}${chart ? `<div class="drow">${startTile()}${chart}</div>` : ''}</div>`;
    }

    // pinChart puts the calls table's sticky header right under the stuck chart.
    // Reading offsetHeight right after an innerHTML write forces a synchronous
    // style+layout pass; a ResizeObserver reports the height after the regular
    // layout instead, and also tracks later changes (fonts, zoom, legend folds).
    let stickRO = null;
    function pinChart() {
        const st = document.querySelector('#calls .dstick'), sc = document.querySelector('#dscroll');
        if (!sc || !sc.style || typeof sc.style.setProperty !== 'function') return;
        if (typeof ResizeObserver === 'function') {
            if (stickRO) stickRO.disconnect();
            if (!st) return void sc.style.setProperty('--dstick', '0px');
            stickRO = new ResizeObserver(() => sc.style.setProperty('--dstick', st.offsetHeight + 'px'));
            stickRO.observe(st);
        } else {
            sc.style.setProperty('--dstick', (st ? st.offsetHeight : 0) + 'px');
        }
    }

    window.addEventListener('resize', pinChart);

    // KID_SPANS caches each subagent's chart spans by id, refetched only when
    // the tree shows it updated since. TREE_SPANS holds the spans of all the
    // subagents under the selected session, for its "with subagents" split.
    const KID_SPANS = {};
    let TREE_SPANS = null;

    async function loadTreeSpans(id) {
        const s = find(TREE, id), kids = [];
        const walk = n => n.children.forEach(k => {
            kids.push(k);
            walk(k);
        });
        if (s) walk(s);
        if (!kids.length) {
            TREE_SPANS = null;
            return;
        }
        let changed = false;
        await Promise.all(kids.map(async k => {
            const c = KID_SPANS[k.id];
            if (c && c.updated === k.updated) return;
            const j = await getJson('/api/calls/' + encodeURIComponent(k.id));
            if (j) {
                KID_SPANS[k.id] = {updated: k.updated, spans: chartSpans(j.calls || [], j.segs || [])};
                changed = true;
            }
        }));
        if (sel !== id) return;
        // skip the table rebuild when neither the subtree nor its spans changed
        const key = kids.map(k => k.id + ':' + k.updated).join(',');
        if (!changed && TREE_SPANS && TREE_SPANS.id === id && TREE_SPANS.key === key) return;
        TREE_SPANS = {id, key, spans: kids.flatMap(k => KID_SPANS[k.id] ? KID_SPANS[k.id].spans : [])};
        refreshCalls();
    }

    // A span of CHART_LONG or more (a night away, a hung tool) is drawn
    // collapsed: a dark full-height bar of a fixed CHART_LONG_W% of the width
    // (shared down to CHART_LONG_MAX% in total) with its rounded duration
    // inside, so it does not squeeze the rest of the session into a sliver.
    const CHART_LONG = 36e5, CHART_LONG_W = 10, CHART_LONG_MAX = 50;
    const durRound = ms => ms < 864e5 ? Math.round(ms / 36e5) + 'h' : Math.round(ms / 864e5) + 'd';

    function durChart(spans) {
        if (!spans.length) return '';
        let t0 = Infinity, t1 = -Infinity;
        for (const x of spans) {
            if (x.start < t0) t0 = x.start;
            if (x.end > t1) t1 = x.end;
        }
        const all = chartSegments(spans, t0, t1);
        const long = all.filter(x => x.end - x.start >= CHART_LONG);
        const lw = long.length ? Math.min(CHART_LONG_W, CHART_LONG_MAX / long.length) : 0;
        const rest = Math.max(1, t1 - t0 - long.reduce((a, x) => a + x.end - x.start, 0));
        const kw = (100 - lw * long.length) / rest;
        let at = 0;
        all.forEach(x => {
            x.long = x.end - x.start >= CHART_LONG;
            x.left = at;
            x.w = x.long ? lw : (x.end - x.start) * kw;
            at += x.w;
        });
        const segs = all.filter(x => CHART_ON[x.kind]);
        let mD = 1;
        for (const x of segs) if (!x.long && x.end - x.start > mD) mD = x.end - x.start;
        const bars = segs.map(x => {
            const d = x.end - x.start;
            const sg = x.go.startsWith('s:') ? SEGS[+x.go.slice(2)] : null;
            const tip = x.n ? tr('calls.chart.tip', {n: x.n, t: when(x.end), d: dur(d)}) : segTip({kind: x.kind, start: x.start, end: x.end, name: sg && sg.name, input: sg && sg.input, output: sg && sg.output});
            return `<span class="dbar ${x.kind}${x.long ? ' long' : ''}"${x.go ? ` data-go="1" onclick="chartGo('${esc(x.go)}')"` : ''} style="left:${x.left.toFixed(3)}%;width:${x.w.toFixed(3)}%;height:${x.long ? 100 : Math.max(2, d / mD * 100).toFixed(1)}%" data-tip="${esc(tip)}">${x.long ? durRound(d) : ''}</span>`;
        }).join('');
        const leg = k => `<span class="dleg${CHART_ON[k] ? '' : ' off'}" onclick="chartToggle('${k}', event)"><i class="dsq ${k}"></i>${chartLabel(k)}</span>`;
        return `<div class="dchart${CHART_FULL ? ' full' : ''}"><div class="dax"><span class="dlegs"><span class="dtitle" title="${esc(tr('calls.chart.title.tip'))}">${tr('calls.chart.title')}</span>${CHART_KINDS.map(leg).join('')}</span><span class="dtools">max ${dur(mD)}<button class="dzoom" ${CHART_FULL ? '' : 'disabled'} onclick="chartFull(false, event)" title="${tr('calls.chart.zoomout')}">${zoomIc(false)}</button><button class="dzoom" ${CHART_FULL ? 'disabled' : ''} onclick="chartFull(true, event)" title="${tr('calls.chart.zoomin')}">${zoomIc(true)}</button></span></div>
  <div class="dplot">${bars}</div>
  <div class="dax"><span>${when(t0)}</span><span>${when(t1)}</span></div></div>`;
    }

    // dtipMove shows the data-tip of the bar under the mouse in #dtip,
    // kept inside the window. Positioned by transform (compositor-only, no
    // per-mousemove invalidation); size is measured only when the text changes,
    // not on every mousemove.
    let dtipW = 0, dtipH = 0;
    function dtipMove(e) {
        const t = document.querySelector('#dtip');
        const b = e.target.closest && e.target.closest('[data-tip]');
        if (!b) return void (t.hidden = true);
        if (t.textContent !== b.dataset.tip) {
            t.textContent = b.dataset.tip;
            t.hidden = false;
            dtipW = t.offsetWidth;
            dtipH = t.offsetHeight;
        }
        t.hidden = false;
        const x = Math.max(4, Math.min(e.clientX + 12, innerWidth - dtipW - 4));
        const y = e.clientY + 16 + dtipH > innerHeight ? e.clientY - 8 - dtipH : e.clientY + 16;
        t.style.transform = `translate(${x}px, ${y}px)`;
    }

    if (typeof document.addEventListener === 'function') document.addEventListener('mousemove', dtipMove);

    // #atip is the styled tooltip of [data-alarm] elements (a title cannot be
    // styled): a big uppercase alarm line and data-alarm2 under it, by the
    // cursor. The title of an enclosing element is lifted while it shows, so
    // the browser's own tooltip does not cover it.
    let atipEl = null, atipTitle = null, atipW = 0, atipH = 0;

    function atipHide() {
        const t = document.querySelector('#atip');
        if (t) t.hidden = true;
        if (atipTitle) atipTitle.el.setAttribute('title', atipTitle.t);
        atipEl = atipTitle = null;
    }

    function atipMove(e) {
        const b = e.target && e.target.closest ? e.target.closest('[data-alarm]') : null;
        if (!b) return void (atipEl && atipHide());
        const t = document.querySelector('#atip');
        if (atipEl !== b) {
            atipHide();
            atipEl = b;
            const tl = b.closest('[title]');
            if (tl) {
                atipTitle = {el: tl, t: tl.getAttribute('title')};
                tl.removeAttribute('title');
            }
            t.innerHTML = `<b>${esc(b.dataset.alarm)}</b>${b.dataset.alarm2 ? `<span>${esc(b.dataset.alarm2)}</span>` : ''}`;
            t.hidden = false;
            atipW = t.offsetWidth;
            atipH = t.offsetHeight;
        }
        const x = Math.max(4, Math.min(e.clientX + 14, innerWidth - atipW - 4));
        const y = e.clientY + 18 + atipH > innerHeight ? e.clientY - 10 - atipH : e.clientY + 18;
        t.style.transform = `translate(${x}px, ${y}px)`;
    }

    if (typeof document.addEventListener === 'function') {
        document.addEventListener('mousemove', atipMove);
        document.addEventListener('click', atipHide, true);
    }
    if (document.documentElement && document.documentElement.addEventListener) document.documentElement.addEventListener('mouseleave', atipHide);
    window.addEventListener('scroll', atipHide, true);

    // callsLegend explains the row highlights; only lists the given ones
    // (all by default: the exchanges table has no hum/ask/start rows)
    function callsLegend(only) {
        const item = (sq, ic, txt) => !only || only.includes(sq) ? `<span><i class="hlsq ${sq}"></i>${ic}${txt}</span>` : '';
        return `<div class="calls-legend">
  ${item('hum', humIcon('text'), tr('calls.legend.hum'))}
  ${item('ask', askIcon(), tr('calls.legend.ask'))}
  ${item('warn', '', tr('calls.legend.warn', {k: HOT.warn}))}
  ${item('crit', '', tr('calls.legend.crit', {k: HOT.crit}))}
  ${HOT.start > 0 ? item('start', '', tr('calls.legend.start', {k: HOT.start})) : ''}
</div>`;
    }
