    // contents: calls table and simple-mode turns table, refreshCalls, call sorting, segment rows and dialogs
    // ---- simple mode: one row per exchange (a "turn") ----
    // A turn starts at a call you triggered and runs until the next one: your
    // message, the AI's work in between (calls, tools, subagents) and what it
    // came back with. The server splits the calls and cuts both texts to one
    // line (/api/turns); loadTurns fetches them (fillDetail with the calls),
    // only in simple mode. TURNS_SID is the session TURNS belong to: another
    // session's turns are never drawn.
    let TURNS = [], TURNS_SID = null, TURNS_ERR = '', curTurn = -1;

    function turnsTable() {
        VISIBLE = [];
        if (TURNS_SID !== sel) return TURNS_ERR ? `<div class="empty">${tr('load.fail', {msg: esc(TURNS_ERR)})}</div>` : `<div class="empty">${tr('loading')}</div>`;
        if (!TURNS.length) return `<div class="empty">${tr('calls.empty')}</div>`;
        // the last exchange runs until now while one of its spans is live:
        // /api/turns stops at its last call's end, the chart grows past it
        const lt = TURNS[TURNS.length - 1], le = turnLiveEnd(SEGS, CALLS, lt), live = lt.start > 0 && le > lt.start + lt.dur ? le - lt.start : 0;
        const tdur = t => t === lt && live ? live : t.dur;
        let mD = 1, mC = 1;
        for (const t of TURNS) { if (tdur(t) > mD) mD = tdur(t); mC = Math.max(mC, t.ctx || 0, t.ctx_in || 0); }
        const bar = (v, m) => `<span class="vbar"><span style="width:${v > 0 ? Math.max(2, v / m * 100) : 0}%"></span></span>`;
        const rows = TURNS.map((t, i) => {
            const you = t.you || '—', ai = t.ai || '—', cls = hotLevel(t.ctx, HOT.warn, HOT.crit);
            return `<tr${cls ? ` class="${cls}"` : ''} onclick="showTurn(${i})">
  <td class="num">${t.k}</td>
  <td class="ttext tyou" title="${esc(you)}">${humIcon(t.hu || 'text')}${esc(you)}</td>
  <td class="num sep" title="${esc(tr('turn.ctxin.tip'))}">${bar(t.ctx_in || 0, mC)}<b class="ctxsize">${fmt(t.ctx_in || 0)}</b></td>
  <td class="num sep" title="${esc(tr('turn.dur.tip'))}">${durCell(tdur(t), mD, 'ai', '', t === lt && live > 0)}</td>
  <td class="ttext tai sep" title="${esc(ai)}">${t.ask ? askIcon() : botIcon()}${esc(ai)}</td>
  <td class="num sep" title="${esc(tr('turn.ctx.tip'))}">${bar(t.ctx, mC)}<b class="ctxsize">${fmt(t.ctx)}</b></td></tr>`;
        }).join('');
        const th = (l, tip, cls) => `<th${cls ? ` class="${cls}"` : ''} title="${esc(tip)}">${l}</th>`;
        return `<table class="calls turns"><thead><tr>${th(tr('calls.th.num'), tr('turn.num.tip'))}${th(tr('turn.th.you'), tr('turn.th.you.tip'))}${th(tr('turn.th.ctxin'), tr('turn.ctxin.tip'), 'sep')}${th(tr('calls.th.dur'), tr('turn.dur.tip'), 'sep')}${th(tr('turn.th.ai'), tr('turn.th.ai.tip'), 'sep')}${th(tr('turn.th.ctxout'), tr('turn.ctx.tip'), 'sep')}</tr></thead>
  <tbody><tr class="gap"><td colspan="6"></td></tr>${rows}</tbody>
</table>${callsLegend(['warn', 'crit'])}`;
    }

    // showTurn: your message, the time the AI took as a separator, its reply
    async function showTurn(i) {
        const t = TURNS[i];
        if (!t) return;
        curCall = -1;
        curTurn = i;
        CTX_MODAL = false;
        const m = document.querySelector('#modal');
        m.classList.remove('ctxmode');
        m.hidden = false;
        document.querySelector('#cnav-prev').classList.add('disabled');
        document.querySelector('#cnav-next').classList.add('disabled');
        setPopLink('#modal-link', 'turn', t.k);
        document.querySelector('#modal-head').innerHTML = `<span>${tr('turn.head', {k: t.k, total: TURNS.length, dur: dur(t.dur), n: t.n, ctxin: fmt(t.ctx_in || 0), ctx: fmt(t.ctx)})}</span><button id="modal-close" onclick="modalClose()">✕</button>`;
        const body = document.querySelector('#modal-body');
        body.innerHTML = tr('loading');
        const get = async mid => {
            const r = await fetch('/api/trigger/' + encodeURIComponent(mid));
            if (!r.ok) throw new Error('HTTP ' + r.status);
            return r.json();
        };
        try {
            const [pj, rjOwn] = await Promise.all([get(t.first_mid), t.last_mid === t.first_mid ? null : get(t.last_mid)]);
            if (curTurn !== i) return;
            const rj = rjOwn || pj;
            let h = `<div class="tblock"><div class="lbl">${t.hu ? humIcon(t.hu) : ''}${tr(t.hu === 'agent' ? 'turn.agent' : 'turn.you')}</div></div>`;
            h += ((pj && pj.parts) || []).map(p => trigPartHtml(p)).join('') || `<div class="empty">${tr('trig.empty')}</div>`;
            h += `<div class="turnsep"><span class="dvbar"><span class="ai" style="width:100%"></span></span><b>${dur(t.dur)}</b><span>${tr('turn.work', {n: t.n})}</span></div>`;
            h += `<div class="tblock reply"><div class="lbl">${t.ask ? askIcon() : ''}${tr('turn.ai')}</div></div>`;
            h += ((rj && rj.reply) || []).map(p => trigPartHtml(p, 'reply')).join('') || `<div class="empty">${tr('turn.noreply')}</div>`;
            body.innerHTML = h;
        } catch (e) {
            if (curTurn === i) body.innerHTML = `<div class="empty">${tr('load.fail', {msg: esc(e.message)})}</div>`;
        }
    }

    function callsTable(calls) {
        if (!calls.length) {
            VISIBLE = [];
            return `<div class="empty">${tr('calls.empty')}</div>`;
        }
        if (SIMPLE) return turnsTable();
        const byMid = new Map();
        SEGS.forEach((x, i) => {
            if (!x.mid) return;
            let l = byMid.get(x.mid);
            if (!l) byMid.set(x.mid, l = []);
            l.push(i);
        });
        const kids = segsByCall(), found = visibleCallRows(calls, callFilter, c => when(c.time));
        // the first call always stays: it carries the context pie, and a
        // subagent's first call is short and not human-triggered, so SEG_MIN
        // would hide it
        const vis = found.filter(r => r.n === 1 || callShown(calls[r.n - 1], kids));
        vis.forEach(r => {
            r.dur = stepDur(calls[r.n - 1], byMid.get(r.mid));
            r.tokeq = tokEqOf(r);
            r.money = costT(r, r.model);
        });
        const k = CSORT.key, f = k === 'num' ? 'n' : k;
        if (k) vis.sort((a, b) => (CSORT.asc ? a[f] - b[f] : b[f] - a[f]) || a.n - b.n);
        VISIBLE = vis.map(r => r.n - 1);
        if (!found.length) return `<div class="empty">${tr('calls.empty_filtered')}</div>`;
        if (!vis.length) return `${callsCharts(calls)}${segSwitch()}<div class="empty">${tr('calls.empty_filtered')}</div>`;
        const all = calls.map((c, i) => ({
            n: i + 1, ctx: c.ctx, delta: callDeltaAt(calls, i),
            out: c.out, reason: c.reason, in: c.in, cr: c.cr, cw: c.cw || 0
        }));
        const mx = k => vis.reduce((m, r) => Math.max(m, r[k]), 1);
        const mCtx = mx('ctx'), mD = mx('delta'),
            mOut = mx('out'), mRn = mx('reason'), mIn = mx('in'), mCr = mx('cr'), mTq = mx('tokeq'), mMon = mx('money');
        const bar = (v, m, cls) => `<span class="vbar${cls ? ' ' + cls : ''}"><span style="width:${v > 0 ? Math.max(2, v / m * 100) : 0}%"></span></span>`;
        // a spread of a long array into Math.max can overflow the argument stack
        let segMax = 1;
        for (const x of SEGS) if (x.end - x.start > segMax) segMax = x.end - x.start;
        calls.forEach((c, i) => {
            if ((c.dur || 0) > segMax) segMax = c.dur;
            const w = waitSpan(calls, i);
            if (w && w.end - w.start > segMax) segMax = w.end - w.start;
        });
        if (k === 'dur') for (const r of vis) if (r.dur > segMax) segMax = r.dur;
        // newest first: the wait before a call goes under it, unlisted spans on top;
        // waits sit between calls, so a sort by value drops them
        const rev = k === 'num' && !CSORT.asc, chrono = !k || k === 'num';
        const tl = segIsOpen('') ? kids[''] || [] : [], tail = (rev ? [...tl].reverse() : tl).map(i => segRow(i, segMax)).join('');
        let rows = rev ? tail : '';
        vis.forEach(r => {
            const w = waitSpan(calls, r.n - 1);
            const wr = w && chrono && segIsOpen(calls[r.n - 2].mid) && segShown(w) ? waitRow(r.n - 1, w, segMax) : '';
            if (!rev) rows += wr;
            const cls = [r.ask ? 'ask' : isHuman(r.hu) ? 'hum' : hotLevel(r.ctx, HOT.warn, HOT.crit), usageMarked(r.mid) ? 'gosel' : ''].filter(Boolean).join(' ');
            const tip = [r.hu ? humTip(r.hu) : '', r.ask ? tr('calls.ask.tip') : ''].filter(Boolean).join('\n');
            const ks = kids[r.mid] || [], open = segIsOpen(r.mid);
            rows += `<tr data-mid="${esc(r.mid)}" data-go="c:${esc(r.mid)}"${cls ? ` class="${cls}"` : ''}${tip ? ` title="${tip}"` : ''} onclick="callPick('${esc(r.mid)}')">
  <td class="num${r.n === 1 && startOver(r.ctx) ? ' startcell' : ''}">${r.n === 1 && startOver(r.ctx) ? startBar(r.ctx) : ''}${r.n === 1 ? `<span class="ctxic" title="${esc(tr('ctx.btn.tip'))}" onclick="event.stopPropagation(); ctxCall(0)">🥧</span>` : ''}${r.n}${r.hu ? humIcon(r.hu) : ''}${r.ask ? askIcon() : ''}</td>
  <td class="num sep">${callSearch(calls, r.n - 1, byMid) ? searchIcon('calls.search.tip') : ''}${k === 'dur' && r.dur !== (calls[r.n - 1].dur || 0)
        ? durCell(r.dur, segMax, 'ai', tr('calls.dur.step.tip', {t: dur(r.dur), c: dur(calls[r.n - 1].dur || 0)}))
        : durCell(calls[r.n - 1].dur || 0, segMax, 'ai')}</td>
  <td class="num sep">${bar(r.ctx, mCtx)}<b class="ctxsize">${fmt(r.ctx)}</b></td>
  <td class="num">${bar(r.delta, mD)}${fmt(r.delta)}</td>
  <td class="num">${bar(r.out, mOut)}${fmt(r.out)}</td>
  <td class="num">${bar(r.reason, mRn)}${fmt(r.reason)}</td>
  <td class="num sep">${bar(r.in, mIn)}${fmt(r.in)}</td>
  <td class="num">${bar(r.cr, mCr)}${fmt(r.cr)}</td>
  <td class="num sep">${bar(r.tokeq, mTq, 'amber')}${fmt(r.tokeq)}</td>
  <td class="num">${bar(r.money, mMon, 'green')}${fmtMoney(r.money)}</td></tr>`;
            if (open) rows += ks.map(i => segRow(i, segMax)).join('');
            if (rev) rows += wr;
        });
        if (!rev) rows += tail;
        const heads = [
            ['num', tr('calls.th.num'), tr('calls.th.num.tip'), ''],
            ['dur', tr('calls.th.dur'), tr('calls.th.dur.tip'), 'sep'],
            ['ctx', tr('calls.th.ctx'), tr('calls.th.ctx.tip'), 'sep'],
            ['delta', tr('calls.th.delta'), tr('calls.th.delta.tip'), ''],
            ['out', tr('calls.th.out'), tr('calls.th.out.tip'), ''],
            ['reason', tr('calls.th.reason'), tr('calls.th.reason.tip'), ''],
            ['in', tr('calls.th.in'), tr('calls.th.in.tip'), 'sep'],
            ['cr', tr('calls.th.cr'), tr('calls.th.cr.tip'), ''],
            ['tokeq', tr('calls.th.tokeq'), tr('calls.th.tokeq.tip'), 'sep'],
            ['money', tr('calls.th.money'), tr('calls.th.money.tip'), '']
        ];
        const thCls = h => ['srt', h[3], k === h[0] ? 'active' + (CSORT.asc ? ' asc' : '') : ''].filter(Boolean).join(' ');
        return `${callsCharts(calls)}${segSwitch()}<table class="calls"><thead><tr>${heads.map(h => `<th class="${thCls(h)}" title="${h[2]}\n${tr('calls.th.sort.tip')}" onclick="setCallSort('${h[0]}')">${h[1]}</th>`).join('')}</tr></thead>
  <tbody><tr class="gap"><td colspan="10"></td></tr>${rows}</tbody>
</table>${callsLegend()}`;
    }

    function refreshCalls() {
        const el = document.querySelector('#calls');
        if (setHtml(el, callsTable(CALLS))) pinChart();
        syncStartBtn();
    }

    // setCallSort cycles a calls column: descending, ascending, chronological.
    function setCallSort(k) {
        CSORT = CSORT.key !== k ? {key: k, asc: false} : !CSORT.asc ? {key: k, asc: true} : {key: null, asc: false};
        saveSettings();
        refreshCalls();
    }

    // segsByCall groups the indexes into SEGS by the AI call that issued them,
    // in time order. Spans of a call not listed yet (opencode records a call
    // once its step ends, after its tools ran) go under '', drawn after the
    // last call, and so do the AI requests not written yet (Claude: kind ai,
    // no mid) and anything else still running: the chart draws them all.
    function segsByCall() {
        const out = {}, known = new Set(CALLS.map(c => c.mid));
        SEGS.forEach((x, i) => {
            const k = known.has(x.mid) ? x.mid : '';
            if (segListed(x) && segShown(x)) (out[k] = out[k] || []).push(i);
        });
        Object.values(out).forEach(l => l.sort((a, b) => SEGS[a].start - SEGS[b].start));
        return out;
    }

    const callEnd = c => c.end || c.time;

    // stepDur is the wall-clock time of an AI call together with the tools,
    // subagents and waits it issued (its sub-rows); overlaps count once.
    function stepDur(c, idx) {
        const segs = idx ? idx.map(i => SEGS[i]) : SEGS.filter(x => x.mid === c.mid);
        const iv = segs.filter(x => x.end > x.start).map(x => [x.start, x.end]);
        if (c.dur > 0) iv.push([callEnd(c) - c.dur, callEnd(c)]);
        iv.sort((a, b) => a[0] - b[0]);
        let t = 0, e = -Infinity;
        for (const [a, b] of iv) {
            if (b <= e) continue;
            t += b - Math.max(a, e);
            e = b;
        }
        return t;
    }

    // segIcon marks a sub-row in the # column: an hourglass with a person for
    // waiting on the human, a robot for a subagent, a wrench for a tool.
    const SEG_IC = {human: 'seg-wait', sub: 'seg-sub', ai: 'ai-bot'};
    const searchIcon = (tip = 'calls.seg.search.tip') => `<svg class="srch-ic" width="11" height="11" viewBox="0 0 24 24"><title>${tr(tip)}</title><use href="#seg-search"/></svg>`;

    // callSearch reports whether calls[i] was fed only searches: the tool runs
    // issued by the call before it (its input in the call popup) all searchOnly.
    function callSearch(calls, i, byMid) {
        if (i < 1 || calls[i].hu) return false;
        const idx = byMid && byMid.get(calls[i - 1].mid);
        const ts = idx ? idx.map(j => SEGS[j]) : SEGS.filter(x => x.mid === calls[i - 1].mid);
        return ts.length > 0 && ts.every(x => x.kind === 'tool' && segSearchOnly(x));
    }

    // searchOnly parses the command with regexes; a span's verdict never
    // changes, so cache it on the span object (callSearch and segRow both ask)
    const SEG_SEARCH = new WeakMap();
    function segSearchOnly(x) {
        let v = SEG_SEARCH.get(x);
        if (v === undefined) SEG_SEARCH.set(x, v = searchOnly(x.name, x.input));
        return v;
    }
    const segIcon = kind => `<svg class="seg-ic" width="15" height="15" viewBox="0 0 24 24" aria-hidden="true"><use href="#${SEG_IC[kind] || 'seg-tool'}"/></svg>`;

    // durCell is the duration column: a bar on the scale shared by the calls,
    // their sub-rows and the waits, then the duration; run marks a span still
    // running (its bar is striped and moves).
    const durCell = (d, mx, kind, tip, run) => d > 0
        ? `<span class="dvbar${run ? ' run' : ''}"${tip ? ` data-tip="${esc(tip)}"` : ''}><span class="${kind}" style="width:${Math.max(2, d / mx * 100).toFixed(1)}%"></span></span>${dur(d)}` : '';

    // waitSpan is the time calls[i] waited for the human: from the previous
    // call's end to its own start, when the human triggered it; else null.
    function waitSpan(calls, i) {
        const c = calls[i];
        if (!c || !isHuman(c.hu) || i < 1 || callEnd(c) <= 0) return null;
        const start = callEnd(calls[i - 1]), end = callEnd(c) - (c.dur || 0);
        return end > start ? {kind: 'human', start, end} : null;
    }

    // segListed: the span gets a row in the calls table. Spans without a
    // call (Codex subagents) are left to the chart, except AI requests whose
    // call is not written yet and live spans, which sit at the end.
    const segListed = x => !!x.mid || x.kind === 'ai' || segLive(x);

    // segLive: the span is still going on, its end is "now" and moves on
    // every refresh: a running tool, request or subagent wait (run; the
    // server sets it on a subagent only while its launch has no result yet).
    const segLive = x => !!x.run;

    // a live span always shows, however short: the chart already draws it; so
    // does the one a go button of the skills pane picked (a read takes no time)
    const segShown = x => !SEG_MIN.on || x.end - x.start >= SEG_MIN.sec * 1000 || segLive(x) || usageSegMarked(x);

    // callShown hides an AI call shorter than SEG_MIN too, unless its duration
    // is unknown, it was triggered by the human or asks them a question, or it
    // carries a sub-row long enough to show (kids from segsByCall).
    const callShown = (c, kids) => !SEG_MIN.on || !(c.dur > 0) || c.dur >= SEG_MIN.sec * 1000 || !!c.hu || !!c.ask || !!(kids[c.mid] || []).length;

    // waitRow is the wait before calls[i] drawn like a tool sub-row, at the
    // end of the previous call's sub-rows.
    function waitRow(i, w, mx) {
        const d = w.end - w.start;
        return `<tr class="segrow" data-go="w:${esc(CALLS[i].mid)}" onclick="waitDlg(${i}, event)" title="${tr('calls.wait.tip')}"><td class="num">${segIcon('human')}</td><td class="num sep">${durCell(d, mx, 'human')}</td><td colspan="8" class="sep">${tr('calls.chart.human')}</td></tr>`;
    }

    function waitDlg(i, ev) {
        const w = waitSpan(CALLS, i);
        if (w) segDlgShow(Object.assign({mid: CALLS[i].mid, name: tr('calls.chart.human')}, w), -1, ev);
    }

    const SEG_TIP_LINES = 15;

    // segTip is the hover text of a span's bar: name, end, duration, the
    // command one per line and the head of the reply.
    function segTip(x) {
        let t = tr('calls.chart.tip2', {k: x.name || chartLabel(x.kind), t: when(x.end), d: dur(x.end - x.start)});
        if (x.input) t += `\n\n${tr('calls.seg.cmd')}:\n${cmdLines(x.input)}`;
        if (x.output) {
            const ls = x.output.split('\n');
            t += `\n\n${tr('calls.seg.reply')}:\n${ls.slice(0, SEG_TIP_LINES).join('\n')}${ls.length > SEG_TIP_LINES ? '\n…' : ''}`;
        }
        return t;
    }

    // segRow is the sub-row under an AI call for one tool, wait or subagent it
    // issued: its name and a bar as long as its duration. Clicking it opens
    // segDlg with the details.
    function segRow(i, mx) {
        const x = SEGS[i], d = x.end - x.start, rt = ` title="${tr('calls.seg.details')}"`, live = segLive(x);
        return `<tr class="segrow${usageSegMarked(x) ? ' gosel' : ''}" data-go="s:${i}" onclick="segDlg(${i}, event)"><td class="num"${rt}>${segIcon(x.kind)}</td><td class="num sep">${x.kind === 'tool' && segSearchOnly(x) ? searchIcon() : ''}${durCell(d, mx, x.kind, segTip(x), live)}</td><td colspan="8" class="sep"${rt}>${esc(x.name || chartLabel(x.kind))}${x.err ? '<span class="segerr">✕</span>' : ''}${live ? `<span class="segrun">${tr('calls.seg.run')}</span>` : ''}</td></tr>`;
    }

    function segDlg(i, ev) {
        if (SEGS[i]) segDlgShow(SEGS[i], i, ev);
    }
