    // contents: call modal: navigation, trigger and reply views, context window (pie, groups), context capture
    let curCall = -1;

    // CTX_MODAL: the modal shows the start-context window, not a call.
    let CTX_MODAL = false;

    function modalClose() {
        curCall = -1;
        curTurn = -1;
        CTX_MODAL = false;
        const m = document.querySelector('#modal');
        m.hidden = true;
        m.classList.remove('ctxmode', 'anchored');
    }

    function callPick(mid) {
        const i = CALLS.findIndex(x => x.mid === mid);
        if (i >= 0) return showCall(i);
    }

    function callNav(d) {
        if (CTX_MODAL || !VISIBLE.length) return;
        let p = VISIBLE.indexOf(curCall);
        if (p < 0) return showCall(d > 0 ? VISIBLE[0] : VISIBLE[VISIBLE.length - 1]);
        const np = p + d;
        if (np < 0 || np >= VISIBLE.length) return;
        return showCall(VISIBLE[np]);
    }

    function updateNav() {
        const p = VISIBLE.indexOf(curCall);
        document.querySelector('#cnav-prev').classList.toggle('disabled', p === 0 || !VISIBLE.length);
        document.querySelector('#cnav-next').classList.toggle('disabled', p === VISIBLE.length - 1 || !VISIBLE.length);
    }

    async function showCall(idx) {
        const c = CALLS[idx];
        if (!c) return;
        curCall = idx;
        CTX_MODAL = false;
        document.querySelector('#modal').classList.remove('ctxmode');
        const now = CALLS[CALLS.length - 1];
        const prev = CALLS[idx - 1];
        const d = prev ? c.ctx - prev.ctx : c.ctx;
        document.querySelector('#modal').hidden = false;
        setPopLink('#modal-link', 'call', c.mid);
        document.querySelector('#modal-head').innerHTML = `<span>${tr('call.head', {n: c.n, total: CALLS.length, now: fmt(now.ctx), req: fmt(c.ctx), delta: fmt(d), fresh: fmt(c.in), out: fmt(c.out)})}</span><button id="modal-close" onclick="modalClose()">✕</button>`;
        updateNav();
        const body = document.querySelector('#modal-body');
        body.innerHTML = tr('loading');
        try {
            const r = await fetch('/api/trigger/' + encodeURIComponent(c.mid));
            if (!r.ok) throw new Error('HTTP ' + r.status);
            const j = await r.json();
            if (curCall !== idx) return;
            renderTrigger(j, c);
        } catch (e) {
            if (curCall === idx) body.innerHTML = `<div class="empty">${tr('load.fail', {msg: esc(e.message)})}</div>`;
        }
    }

    function trigPartHtml(p, cls) {
        const c = cls ? ` ${cls}` : '';
        if (p.kind === 'text') {
            return `<div class="tblock${c}"><div class="lbl">${tr('trig.text')}</div><pre class="prompt">${esc(p.text)}${p.cut ? '\n\n' + tr('trig.trunc') : ''}</pre></div>`;
        }
        if (p.kind === 'tool') {
            return `<div class="tblock${c}"><div class="lbl">${tr('trig.tool', {tool: esc(p.tool), status: esc(p.status || '—')})}</div><pre class="prompt">${tr('trig.input')}
${cmdHtml(p.input || '')}${p.cut_i ? '\n' + tr('trig.trunc_in') : ''}${p.output ? `

${tr('trig.output')}
${esc(p.output)}${p.cut_o ? '\n' + tr('trig.trunc_out') : ''}` : ''}</pre></div>`;
        }
        return '';
    }

    // For a call that asked the human, the AI's reply comes first; the input
    // that triggered the call follows.
    function renderTrigger(j, c) {
        let h = '';
        if (c && c.ask && (j.reply || []).length) {
            h += `<div class="tblock reply"><div class="lbl">${askIcon()}${tr('trig.reply')}</div></div>`;
            for (const p of j.reply) h += trigPartHtml(p, 'reply');
        }
        const lbl = j.case === 'user' ? tr('trig.user')
            : j.case === 'assistant' ? tr('trig.assistant')
            : tr('trig.start');
        h += `<div class="tblock"><div class="lbl">${c && c.hu ? humIcon(c.hu) : ''}${lbl}</div></div>`;
        if (c && c.n === 1) h += `<div class="tblock"><button class="fbtn" id="ccompbtn" title="${esc(tr('ctx.btn.tip'))}" onclick="ctxShow(${CALLS.indexOf(c)})">🥧 ${tr('ctx.btn')}</button><div id="ccompbox"></div></div>`;
        for (const p of (j.parts || [])) h += trigPartHtml(p);
        if (!(j.parts || []).length && j.case !== 'start') h += `<div class="empty">${tr('trig.empty')}</div>`;
        document.querySelector('#modal-body').innerHTML = h;
    }

    // Context composition of a call (/api/context): items of free-form kinds,
    // grouped by kind into a pie; each kind opens into its items and texts.
    const CTX_COLORS = {
        system: '#7aa2f7', hidden: '#565f89', user: '#9ece6a', instructions: '#e0af68',
        skills: '#bb9af7', agents: '#f7768e', hooks: '#ff9e64', files: '#2ac3de',
        tools: '#4fb3a3', mcp: '#73daca', reminders: '#a9b1d6'
    };
    const CTX_SPARE = ['#73daca', '#c0caf5', '#db4b4b', '#b4f9f8', '#cfc9c2'];

    function ctxColor(kind) {
        if (CTX_COLORS[kind]) return CTX_COLORS[kind];
        let h = 0;
        for (const ch of kind) h = (h * 31 + ch.charCodeAt(0)) >>> 0;
        return CTX_SPARE[h % CTX_SPARE.length];
    }

    function ctxKindName(kind) {
        const k = 'ctx.kind.' + kind, v = tr(k);
        return v === k ? kind : v;
    }

    // ctxPie draws the groups as SVG slices; inferred groups are hatched.
    // mini: the inert small copy of the start-context tile (own pattern id,
    // no slice tips or clicks).
    function ctxPie(groups, total, name = ctxKindName, mini = false) {
        const hid = mini ? 'ctxhatchm' : 'ctxhatch';
        const R = 90, C = 100;
        let a = -Math.PI / 2, h = '';
        groups.forEach((g, i) => {
            const frac = g.tokens / total;
            if (frac <= 0) return;
            const fill = g.inferred ? `url(#${hid})` : g.color;
            const tip = mini ? '' : `<title>${esc(name(g.kind))} · ${fmt(g.tokens)} · ${(frac * 100).toFixed(1)}%</title>`;
            const click = mini ? '' : `onclick="ctxOpen(${i})"`;
            if (frac >= 0.9999) {
                h += `<circle cx="${C}" cy="${C}" r="${R}" fill="${fill}" ${click}>${tip}</circle>`;
                return;
            }
            const b = a + frac * 2 * Math.PI;
            const p = t => `${(C + R * Math.cos(t)).toFixed(2)},${(C + R * Math.sin(t)).toFixed(2)}`;
            h += `<path d="M${C},${C} L${p(a)} A${R},${R} 0 ${frac > 0.5 ? 1 : 0} 1 ${p(b)} Z" fill="${fill}" ${click}>${tip}</path>`;
            a = b;
        });
        return `<svg class="ctxpie${mini ? ' mini' : ''}" viewBox="0 0 200 200"><defs><pattern id="${hid}" width="8" height="8" patternUnits="userSpaceOnUse" patternTransform="rotate(45)"><rect width="8" height="8" fill="${CTX_COLORS.hidden}"/><line x1="0" y1="0" x2="0" y2="8" stroke="#9aa5ce" stroke-width="3"/></pattern></defs>${h}</svg>`;
    }

    function ctxOpen(i) {
        const d = document.querySelector('#ctxgrp' + i);
        if (!d) return;
        d.open = true;
        d.scrollIntoView({block: 'nearest'});
    }

    // ctxCapBlock offers to capture the exact prefix (opencode records neither
    // its system prompt nor its tools), or tells where the shown capture is from.
    function ctxCapBlock(j, idx) {
        if (!j.capturable) return '';
        const cap = j.capture;
        const btn = (cls, key, ic) => `<button class="fbtn ${cls}" id="ctxcapbtn" title="${esc(tr('ctx.cap.explain'))}" onclick="ctxCapture(${idx})">${ic}${tr(key)}</button>`;
        if (!cap) return `<div class="ctxcap">${btn('ctxcapgo', 'ctx.cap.btn', '')}<div class="ctxnote">${tr('ctx.cap.explain')}</div><div id="ctxcapst"></div></div>`;
        const what = [tr('ctx.cap.when', {t: esc(when(cap.time))})];
        if (cap.tool) what.push(esc(cap.tool + (cap.version ? ' ' + cap.version : '')));
        if (cap.model) what.push(esc(cap.model));
        return `<div class="ctxcap"><div class="ctxcapline"><span>${what.join(' · ')}</span>${btn('ctxcapre', 'ctx.cap.again', '↻ ')}</div><div class="ctxnote">${tr('ctx.cap.hint')}</div><div id="ctxcapst"></div></div>`;
    }

    // startOnly drops the user's own prompt from a composition: the start
    // context is what the model got besides it. The total shrinks by the
    // prompt's tokens.
    function startOnly(j) {
        const user = (j.items || []).filter(it => it.kind === 'user').reduce((a, it) => a + it.tokens, 0);
        return {...j, ctx: Math.max(0, (j.ctx || 0) - user), items: (j.items || []).filter(it => it.kind !== 'user')};
    }

    // ctxGroups sums the items of a composition by kind, largest first; a
    // group is inferred when none of its items was estimated from text.
    function ctxGroups(j) {
        const by = {};
        for (const it of j.items || []) {
            const g = by[it.kind] || (by[it.kind] = {kind: it.kind, tokens: 0, items: [], inferred: true, color: ctxColor(it.kind)});
            g.tokens += it.tokens;
            g.items.push(it);
            if (it.est !== 'inferred') g.inferred = false;
        }
        return Object.values(by).sort((a, b) => b.tokens - a.tokens);
    }

    function renderCtx(j, idx) {
        j = startOnly(j);
        const head = CTX_MODAL && document.querySelector('#ctxhead');
        if (head) head.innerHTML = tr('ctx.modal.head', {ctx: fmt(j.ctx)});
        const name = k => k === 'hidden' && j.capture ? tr('ctx.kind.hidden.cap') : ctxKindName(k);
        const groups = ctxGroups(j);
        const total = Math.max(1, j.ctx);
        const pct = n => (n / total * 100).toFixed(1) + '%';
        const rows = groups.map((g, i) => {
            const sq = `<i class="dsq${g.inferred ? ' hatch' : ''}" style="background:${g.color}"></i>`;
            const items = g.items.slice().sort((a, b) => b.tokens - a.tokens).map(it => {
                const head = `${esc(it.label || name(it.kind))} · <b>${fmt(it.tokens)}</b>${it.est === 'inferred' ? ' · ' + tr('ctx.est.inferred') : ''}`;
                return it.text
                    ? `<details class="ctxitem"><summary>${head}</summary><pre class="prompt">${esc(it.text)}${it.cut ? '\n\n' + tr('trig.trunc') : ''}</pre></details>`
                    : `<div class="ctxitem">${head}</div>`;
            }).join('');
            return `<details class="ctxgrp" id="ctxgrp${i}"><summary>${sq}${esc(name(g.kind))} <b>${fmt(g.tokens)}</b> ${pct(g.tokens)}</summary>${items}</details>`;
        }).join('');
        return `${CTX_MODAL ? '' : `<div class="lbl">${tr('ctx.title', {ctx: fmt(j.ctx)})}</div>`}${ctxCapBlock(j, idx)}<div class="ctxwrap">${ctxPie(groups, total, name)}<div class="ctxlegs">${rows}</div></div><div class="ctxnote">${tr('ctx.note')}</div>`;
    }

    // ctxCall opens the start-context window: what it is, the pie and its
    // parts, without the call's request and reply (no call arrows either).
    async function ctxCall(idx) {
        const c = CALLS[idx];
        if (!c) return;
        curCall = idx;
        CTX_MODAL = true;
        const m = document.querySelector('#modal');
        m.hidden = false;
        m.classList.add('ctxmode');
        const known = START_CTX.get(c.mid);
        setPopLink('#modal-link', 'context', c.mid);
        document.querySelector('#modal-head').innerHTML = `<span id="ctxhead">${tr('ctx.modal.head', {ctx: fmt(known ? startOnly(known).ctx : c.ctx)})}</span><button id="modal-close" onclick="modalClose()">✕</button>`;
        document.querySelector('#modal-body').innerHTML = `<div class="ctxwhat">${tr('ctx.modal.what')}</div><div id="ccompbox"></div>`;
        await ctxShow(idx);
    }

    async function ctxShow(idx) {
        const c = CALLS[idx], box = document.querySelector('#ccompbox');
        if (!c || !box) return;
        document.querySelector('#ccompbtn')?.remove();
        box.innerHTML = tr('loading');
        try {
            const r = await fetch('/api/context/' + encodeURIComponent(c.mid));
            if (r.status === 404) {
                const e = await r.json().catch(() => ({}));
                box.innerHTML = `<div class="empty">${tr(e.error === 'not_supported' ? 'ctx.unsupported' : 'ctx.na')}</div>`;
                return;
            }
            if (!r.ok) throw new Error('HTTP ' + r.status);
            const j = await r.json();
            if (idx === 0) START_CTX.set(c.mid, j);
            if (curCall !== idx) return;
            box.innerHTML = renderCtx(j, idx);
            // no capture yet: take one at once, but only once per call and page
            // load, so a failing run is not repeated on every open
            if (j.capturable && !j.capture && !CAP_AUTO.has(c.mid)) {
                CAP_AUTO.add(c.mid);
                ctxCapture(idx);
            }
        } catch (e) {
            if (curCall === idx) box.innerHTML = `<div class="empty">${tr('load.fail', {msg: esc(e.message)})}</div>`;
        }
    }

    // CAP_AUTO holds the calls whose capture was started on open.
    const CAP_AUTO = new Set();
    // CAP_TYPICAL_MS is a typical run; the server reports no progress, so the
    // bar fills by time, approaching (never reaching) the end until it answers.
    const CAP_TYPICAL_MS = 5000;

    function ctxCapProgress(st) {
        const t0 = Date.now();
        st.innerHTML = `<div class="ctxbar"><i></i></div><span class="ctxcapsec"></span>`;
        const bar = st.querySelector('.ctxbar > i'), sec = st.querySelector('.ctxcapsec');
        const tick = () => {
            const ms = Date.now() - t0;
            if (bar) bar.style.width = (95 * (1 - Math.exp(-2 * ms / CAP_TYPICAL_MS))).toFixed(1) + '%';
            if (sec) sec.textContent = tr('ctx.cap.running', {s: Math.floor(ms / 1000)});
        };
        tick();
        const id = setInterval(tick, 250);
        return () => {
            clearInterval(id);
            if (bar) bar.style.width = '100%';
        };
    }

    // ctxCapture runs opencode once against the server's fake API (a few
    // seconds, up to a minute) and redraws the box with the captured prefix.
    async function ctxCapture(idx) {
        const c = CALLS[idx], box = document.querySelector('#ccompbox');
        if (!c || !box) return;
        const btn = document.querySelector('#ctxcapbtn'), st = document.querySelector('#ctxcapst');
        if (btn) btn.disabled = true;
        const stop = st ? ctxCapProgress(st) : () => {};
        try {
            const r = await fetch('/api/capture/' + encodeURIComponent(c.mid),
                {method: 'POST', headers: {'Content-Type': 'application/json', 'X-Dashboard': '1'}});
            const j = await r.json().catch(() => ({}));
            stop();
            if (!r.ok || j.error) throw new Error(j.error || 'HTTP ' + r.status);
            if (idx === 0) {
                START_CTX.set(c.mid, j);
                refreshCalls();
            }
            if (curCall === idx) box.innerHTML = renderCtx(j, idx);
        } catch (e) {
            stop();
            if (curCall !== idx) return;
            const b = document.querySelector('#ctxcapbtn'), s = document.querySelector('#ctxcapst');
            if (b) b.disabled = false;
            if (s) s.innerHTML = `<span class="ctxcaperr">${tr('ctx.cap.fail', {msg: esc(e.message)})}</span>`;
        }
    }

    window.addEventListener('keydown', e => {
        if (!document.querySelector('#fmodal').hidden) {
            if (e.key === 'Escape') fmodalClose();
            return;
        }
        if (e.key === 'Escape' && !document.querySelector('#gearmenu').hidden) {
            document.querySelector('#gearmenu').hidden = true;
            return;
        }
        if (document.querySelector('#modal').hidden) return treeKey(e);
        if (e.key === 'Escape') modalClose();
        else if (e.key === 'ArrowLeft') callNav(-1);
        else if (e.key === 'ArrowRight') callNav(1);
    });
