    // contents: time span bar (the period row under the header): range button with its preset menu, ◀ ▶, zooming timeline strip, activity histogram, dragging, resize
    // Timeline period: one range button (presets: live "last N" windows and
    // calendar days / weeks), ◀ ▶ stepping the range by its own length, and a
    // timeline that zooms with the period (spanViewRange: ~6× it, 2 h to 28 d)
    // with an activity histogram (spanBuckets) over a time axis (spanAxisTicks)
    // and a draggable [from, to); outside the period the strip is dimmed.
    // the range menu: [group title key, [[preset, label key], …]]
    const SPAN_MENU = [
        ['span.live', [['m15', 'span.p.m15'], ['h1', 'span.p.h1'], ['h4', 'span.p.h4'], ['h24', 'span.p.h24'], ['d7', 'span.p.d7']]],
        ['span.cal', [['today', 'span.p.today'], ['yesterday', 'span.p.yesterday'], ['week', 'span.p.week'], ['lastweek', 'span.p.lastweek']]],
    ];
    const SPAN_LABEL = Object.fromEntries(SPAN_MENU.flatMap(([, ps]) => ps));
    let spanDrag = null, spanRaf = 0;

    // The strip's window: it zooms with the period and never passes now.
    const spanView = now => spanViewRange(SPAN.from, SPAN.to, now, document.querySelector('#spanbar').clientWidth);

    // Dragging snaps to the histogram's bucket, 5 min to 1 h, on the local clock.
    const spanGrid = view => Math.min(HOUR_MS, Math.max(5 * MIN_MS, spanBuckets(...view).size));
    function spanSnap(t, g) {
        const d = new Date(t + g / 2), m = g / MIN_MS;
        d.setMinutes(Math.floor(d.getMinutes() / m) * m, 0, 0);
        return d.getTime();
    }

    const spanText = (from, to) => rangeText(from, to, I18N.locale(), NOW || Date.now());

    // The preset the period shows as: its own, or the one a fixed range is
    // exactly at the moment (yesterday, last week…), null for a custom range.
    const spanShown = () => SPAN.preset || presetOf(SPAN.from, SPAN.to, NOW || Date.now());

    // the range button's text: the preset's name, or the custom range's dates
    const spanLabel = () => spanShown() ? tr(SPAN_LABEL[spanShown()]) : spanText(SPAN.from, SPAN.to);

    function placeSpanSel(view) {
        const [vs, ve] = view, pct = t => (Math.min(ve, Math.max(vs, t)) - vs) / (ve - vs) * 100;
        const el = document.querySelector('#spansel'), w = pct(SPAN.to) - pct(SPAN.from);
        // at least as wide as its borders, grown leftwards so it always ends at SPAN.to
        // (a 15 min window is under a pixel on the strip)
        const left = `calc(${pct(SPAN.to)}% - max(${w}%, 8px))`;
        el.style.width = `max(${w}%, 8px)`;
        el.style.left = left;
        // the veil dims the strip on both sides of the period
        const [vl, vr] = document.querySelectorAll('#spanveil > i');
        if (vl) vl.style.width = `max(0px, ${left})`;
        if (vr) vr.style.left = pct(SPAN.to) + '%';
        // the range on the selection itself, when it fits (~6 px a character)
        const lbl = document.querySelector('#spansellbl'), txt = spanText(SPAN.from, SPAN.to);
        lbl.textContent = txt;
        lbl.hidden = document.querySelector('#spanbar').clientWidth * w / 100 < txt.length * 6 + 16;
    }

    function spanMenuHtml() {
        const on = spanShown();
        return SPAN_MENU.map(([head, ps]) => `<div class="spangrp" role="group" aria-label="${esc(tr(head))}"><div class="spanhd">${esc(tr(head))}</div>`
            + ps.map(([k, key]) => `<button type="button" role="menuitemradio" tabindex="-1" data-preset="${k}" aria-checked="${on === k}"${on === k ? ' class="on"' : ''}>${esc(tr(key))}</button>`).join('')
            + '</div>').join('');
    }

    function renderSpan(tree) {
        const now = NOW || Date.now();
        const view = spanDrag ? spanDrag.view : spanView(now);
        const [vs, ve] = view, len = ve - vs, pct = t => (t - vs) / len * 100;
        setHtml(document.querySelector('#spandays'), spanAxisHtml(vs, ve));
        // buckets of the zoom's size (~100 across) on the local clock
        const bk = spanBuckets(vs, ve), bx = i => pct(Math.min(ve, Math.max(vs, bk.start + i * bk.size)));
        const act = spanActivity(tree, bk.start, ve, bk.size), mx = Math.sqrt(Math.max(1, ...act));
        let p = 'M0 100';
        act.forEach((v, i) => {
            const x0 = bx(i), x1 = bx(i + 1), y = 100 - Math.sqrt(v) / mx * 100;
            p += `L${x0.toFixed(3)} ${y.toFixed(2)}L${x1.toFixed(3)} ${y.toFixed(2)}`;
        });
        // the session's line goes in its own layer above the veil (#spanline)
        const sp = spanSessPath(vs, ve, bk), hist = document.querySelector('#spanhist');
        setHtml(hist, `<path d="${p}L100 100Z"/>`);
        setHtml(document.querySelector('#spanline'), sp);
        hist.classList.toggle('hassess', !!sp);
        // the selected session's whole run, first to last activity, in the session colour (--sess-line)
        const ss = sel && find(TREE, sel), sb = document.querySelector('#spansess');
        sb.hidden = !ss || !ss.created || ss.created >= ve || (ss.updated || ss.created) < vs;
        if (!sb.hidden) {
            const a = pct(Math.max(vs, ss.created)), b = pct(Math.min(ve, ss.updated || ss.created));
            sb.style.width = `max(${b - a}%, 4px)`;
            sb.style.left = `calc(${b}% - max(${b - a}%, 4px))`;
            sb.title = spanText(ss.created, ss.updated || ss.created);
        }
        // "now" off the shown range (an earlier period) would stretch the page sideways
        const nowEl = document.querySelector('#spannow'), nowPct = pct(now);
        nowEl.hidden = !(nowPct >= 0 && nowPct <= 100);
        nowEl.style.left = nowPct + '%';
        placeSpanSel(view);
        const range = spanText(SPAN.from, SPAN.to);
        document.querySelector('#spansel').title = range;
        document.querySelector('#spantxt').textContent = spanLabel();
        const btn = document.querySelector('#spanbtn');
        btn.title = range + ' · ' + tr('span.title');
        btn.classList.toggle('live', spanPresetLive(SPAN.preset));
        setHtml(document.querySelector('#spanmenu'), spanMenuHtml());
        document.querySelector('#spannext').disabled = !spanCanNext(SPAN, now);
    }

    // The time axis (spanAxisTicks): a tick per step with its label right of
    // it, each in a box as wide as the step so labels never overlap; midnights
    // and (with a day step) Mondays and the 1st are major: longer, bold.
    function spanAxisHtml(vs, ve) {
        const loc = I18N.locale(), pct = t => (t - vs) / (ve - vs) * 100;
        const full = dfmt(loc, 'dl', {weekday: 'long', day: 'numeric', month: 'long'});
        const fullT = dfmt(loc, 'dlt', {weekday: 'long', day: 'numeric', month: 'long', hour: 'numeric', minute: '2-digit'});
        return spanAxisTicks(vs, ve, document.querySelector('#spanbar').clientWidth, loc).map(k => {
            const x0 = pct(k.t), x1 = pct(Math.min(k.end, ve));
            const cls = k.kind + (k.major ? ' major' : '') + (k.we ? ' we' : '');
            const tip = (k.kind === 'hour' ? fullT : full).format(k.t);
            return `<div class="${cls}" style="left:${x0}%;width:${x1 - x0}%" title="${esc(tip)}">${esc(k.label)}</div>`;
        }).join('');
    }

    // The time window the session EKGs draw: the selected period up to now.
    function ecgWindow(now) {
        return [SPAN.from, Math.min(SPAN.to, now)];
    }

    // The selected session's calls per histogram bucket bk ({start, size}) as
    // a step line in the session colour (--sess-line) over the histogram (own scale), so its share of
    // the common timeline stands out.
    function spanSessPath(vs, ve, bk) {
        if (!sel || !CALLS.length) return '';
        const n = Math.ceil((ve - bk.start) / bk.size), cnt = new Array(n).fill(0);
        for (const c of CALLS) {
            const t = c.time;
            if (t >= vs && t < ve) cnt[Math.floor((t - bk.start) / bk.size)]++;
        }
        const mx = Math.sqrt(Math.max(0, ...cnt));
        if (!mx) return '';
        const pct = t => ((t - vs) / (ve - vs) * 100).toFixed(3);
        let d = '', up = false;
        cnt.forEach((v, i) => {
            const x0 = pct(Math.max(vs, bk.start + i * bk.size)), x1 = pct(Math.min(ve, bk.start + (i + 1) * bk.size));
            if (!v) return void (up = false);
            const y = (100 - Math.max(12, Math.sqrt(v) / mx * 100)).toFixed(2);
            d += (up ? 'L' : `M${x0} 100L`) + `${x0} ${y}L${x1} ${y}`;
            if (!cnt[i + 1]) d += `L${x1} 100`;
            up = true;
        });
        return `<path class="sess" d="${d}"/>`;
    }

    // Ask the server for beats back to the EKG window start when it moved
    // before what the last poll covered (a past period was picked).
    let beatsFrom = 0;
    function beatsNeed() {
        const now = Date.now();
        resolveSpan(now);
        return Math.floor(ecgWindow(now)[0] / 60000) * 60000;
    }
    function beatsCheck() {
        if (beatsFrom && beatsNeed() < beatsFrom) load();
    }

    // a preset follows now: live ones end at it, calendar ones hold it
    function resolveSpan(now) {
        if (SPAN.preset) [SPAN.from, SPAN.to] = presetRange(SPAN.preset, now);
    }

    function applySpan(span) {
        SPAN = span;
        render();
        saveSettings();
        beatsCheck();
    }

    // a fixed range; it becomes a preset when it is exactly one that follows
    // now (today, this week), so a past day never moves after midnight
    const setSpan = (from, to) => applySpan(spanOf(from, to, Date.now()));

    // yesterday / last week are picked as fixed ranges (spanPresetFollows)
    function pickPreset(k) {
        if (!spanPresetKnown(k)) return;
        const [from, to] = presetRange(k, Date.now());
        applySpan({preset: spanPresetFollows(k) ? k : null, from, to});
    }

    // ◀ ▶ move the range by its own length (calendar ranges by days); a live
    // range becomes a fixed one, and stepping forward never passes now.
    function stepSpan(dir) {
        spanMenuClose(false);
        const now = Date.now();
        resolveSpan(now);
        if (dir > 0 && !spanCanNext(SPAN, now)) return;
        applySpan(stepSpanRange(SPAN, dir, now));
    }

    function syncSpanLang() {
        for (const [id, key] of [['#spanprev', 'span.prev'], ['#spannext', 'span.next']]) {
            const b = document.querySelector(id);
            b.title = tr(key);
            b.setAttribute('aria-label', tr(key));
        }
        document.querySelector('#spanbar').title = tr('span.bar.title');
        document.querySelector('#spanmenu').setAttribute('aria-label', tr('span.menu'));
    }

    // the range menu: opens below the button; arrows move, Enter/Space picks,
    // Esc / Tab / a click outside closes it
    const spanBtn = document.querySelector('#spanbtn'), spanMenu = document.querySelector('#spanmenu');
    const spanItems = () => [...spanMenu.querySelectorAll('[role=menuitemradio]')];

    function spanMenuOpen(focus) {
        spanMenu.hidden = false;
        spanBtn.setAttribute('aria-expanded', 'true');
        if (focus) (spanMenu.querySelector('.on') || spanItems()[0]).focus();
    }

    function spanMenuClose(refocus) {
        if (spanMenu.hidden) return;
        spanMenu.hidden = true;
        spanBtn.setAttribute('aria-expanded', 'false');
        if (refocus) spanBtn.focus();
    }

    spanBtn.addEventListener('click', e => spanMenu.hidden ? spanMenuOpen(e.detail === 0) : spanMenuClose(false));
    spanBtn.addEventListener('keydown', e => {
        if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
        e.preventDefault();
        spanMenuOpen(true);
    });
    spanMenu.addEventListener('click', e => {
        const b = e.target.closest('[data-preset]');
        if (!b) return;
        spanMenuClose(true);
        pickPreset(b.dataset.preset);
    });
    spanMenu.addEventListener('keydown', e => {
        const items = spanItems(), i = items.indexOf(document.activeElement);
        const go = j => {
            e.preventDefault();
            items[(j + items.length) % items.length].focus();
        };
        if (e.key === 'ArrowDown') go(i + 1);
        else if (e.key === 'ArrowUp') go(i - 1);
        else if (e.key === 'Home') go(0);
        else if (e.key === 'End') go(items.length - 1);
        else if (e.key === 'Tab') spanMenuClose(false);
    });
    document.addEventListener('keydown', e => {
        if (e.key === 'Escape' && !spanMenu.hidden) spanMenuClose(true);
    });
    document.addEventListener('click', e => {
        if (!e.target.closest('#spanpick')) spanMenuClose(false);
    });

    document.querySelector('#spanprev').addEventListener('click', () => stepSpan(-1));
    document.querySelector('#spannext').addEventListener('click', () => stepSpan(1));

    // Drag on the strip: on an edge resizes, inside the period moves it,
    // elsewhere draws a new period; all snapped (spanGrid) to the zoom.
    const spanBar = document.querySelector('#spanbar');
    const spanTimeAt = (e, view) => {
        const r = spanBar.getBoundingClientRect();
        return view[0] + Math.min(1, Math.max(0, (e.clientX - r.left) / r.width)) * (view[1] - view[0]);
    };
    spanBar.addEventListener('pointerdown', e => {
        if (e.button !== 0) return;
        const view = spanView(Date.now()), t = spanTimeAt(e, view);
        const mode = e.target.matches('#spansel > .l') ? 'l' : e.target.matches('#spansel > .r') ? 'r'
            : e.target.id === 'spansel' ? 'move' : 'new';
        const g = spanGrid(view);
        spanDrag = {view, g, mode, t0: t, from: SPAN.from, to: SPAN.to, anchor: spanSnap(t, g)};
        spanBar.setPointerCapture(e.pointerId);
        e.preventDefault();
    });
    spanBar.addEventListener('pointermove', e => {
        const d = spanDrag;
        if (!d) return;
        const g = d.g, t = spanSnap(spanTimeAt(e, d.view), g);
        const dt = d.mode === 'move' ? spanSnap(d.from + spanTimeAt(e, d.view) - d.t0, g) - d.from : 0;
        // the end stays at or before now, the range ≤ SPAN_MAX (spanDragRange)
        const r = spanDragRange(d, t, dt, Date.now());
        if (!r) return;
        const [from, to] = r;
        if (from === d.from && to === d.to) return;
        d.moved = true;
        // a dragged range is fixed: it no longer follows now
        SPAN = {preset: null, from, to};
        placeSpanSel(d.view);
        if (!spanRaf) spanRaf = requestAnimationFrame(() => {
            spanRaf = 0;
            render();
        });
    });
    // a click without dragging picks the whole day under it
    const spanDragEnd = e => {
        const d = spanDrag;
        if (!d) return;
        spanDrag = null;
        if (d.moved) setSpan(SPAN.from, SPAN.to);
        else if (e.type === 'pointerup') setSpan(...periodRange('day', spanTimeAt(e, d.view), 0));
    };
    spanBar.addEventListener('pointerup', spanDragEnd);
    spanBar.addEventListener('pointercancel', spanDragEnd);
    // the bar spans the window: on resize re-decide the zoom and labels
    window.addEventListener('resize', () => {
        if (!spanRaf) spanRaf = requestAnimationFrame(() => {
            spanRaf = 0;
            renderSpan(SPAN_TREE);
        });
    });
