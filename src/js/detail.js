    // contents: detail pane: pick a session, load its calls/turns, selection, URL hash, reveal in tree
    function collapseBtnHtml() {
        return `<button type="button" class="fbtn dcollapse" onclick="setDetailCollapsed(true)" title="${tr('detail.collapse')}">›</button>`;
    }

    function emptyDetailHtml() {
        return `<div class="empty" id="detailempty">${tr('detail.select')}</div><div class="dside">${collapseBtnHtml()}</div>`;
    }

    async function pick(id) {
        sel = id;
        TURNS_ERR = '';
        const s = find(TREE, id);
        if (!s) return;
        document.querySelector('#detail').innerHTML = `<div id="dmain"><div id="dscroll"><div id="calls">${tr('loading')}</div></div>${usagePaneHtml()}</div><div class="dside">${collapseBtnHtml()}<button type="button" class="fbtn sidebtn${CHARTS_ON ? ' on' : ''}" id="chartbtn" onclick="chartsToggle()" title="${tr('calls.charts.tip')}"><svg class="ficon" viewBox="0 0 16 16" aria-hidden="true"><path d="M1.5 14.5h13" stroke="currentColor" stroke-width="1.4" stroke-linecap="round"/><rect x="2" y="8" width="2.6" height="5.5" rx=".5" fill="#5aa9ff"/><rect x="5.2" y="4" width="2.6" height="9.5" rx=".5" fill="#4fb3a3"/><rect x="8.4" y="1.5" width="2.6" height="12" rx=".5" fill="#f08a24"/><rect x="11.6" y="6" width="2.6" height="7.5" rx=".5" fill="#9b7fd9"/></svg></button><button type="button" class="fbtn sidebtn" id="startbtn" onclick="startOpen()" title="${esc(tr('start.tile.tip'))}" hidden><svg class="ficon" viewBox="0 0 16 16" aria-hidden="true"><path d="M8 8V1.5A6.5 6.5 0 0 1 14.5 8z" fill="#4fb3a3"/><path d="M8 8h6.5A6.5 6.5 0 0 1 4 13.1z" fill="#9b7fd9"/><path d="M8 8 4 13.1A6.5 6.5 0 0 1 3.4 3.4z" fill="#5aa9ff"/><path d="M8 8 3.4 3.4A6.5 6.5 0 0 1 8 1.5z" fill="#f7768e"/></svg></button>${usageBtnHtml()}<button class="fbtn sidebtn" id="call-fbtn" onclick="openCallFilter()" title="${tr('filter.calls.btn.title')}"></button></div>`;
        usageLoad();
        await fillDetail(id);
    }

    async function refreshDetail() {
        const id = sel;
        if (!id) return;
        const s = find(TREE, id);
        if (!s) return;
        await fillDetail(id);
        usageAuto();
    }

    // loadTurns fetches the exchanges of session id into TURNS and resolves
    // to true when they (or the error) are taken; the caller redraws. While a
    // request for that session is in flight it is reused, not repeated: on a
    // slow provider the 2 s refresh must not pile up requests.
    function loadTurns(id) {
        const f = loadTurns.flight;
        if (f && f.id === id) return f.p;
        const seq = loadTurns.seq = (loadTurns.seq || 0) + 1;
        const fl = {id};
        fl.p = fetch('/api/turns/' + encodeURIComponent(id))
            .then(r => r.ok ? r.json() : Promise.reject(new Error('HTTP ' + r.status)))
            .catch(e => ({error: e.message}))
            .then(tj => {
                if (loadTurns.flight === fl) loadTurns.flight = null;
                if (sel !== id || seq !== loadTurns.seq) return false;
                if (!tj.error) {
                    TURNS = tj.turns || [];
                    TURNS_SID = id;
                    TURNS_ERR = '';
                } else if (TURNS_SID !== id) TURNS_ERR = tj.error; // a failed refresh keeps the turns shown
                return true;
            });
        loadTurns.flight = fl;
        return fl.p;
    }

    async function fillDetail(id) {
        const seq = fillDetail.seq = (fillDetail.seq || 0) + 1;
        const [cj] = await Promise.all([getJson('/api/calls/' + encodeURIComponent(id), document.querySelector('#calls')), SIMPLE && loadTurns(id)]);
        if (sel !== id || seq !== fillDetail.seq) return;
        if (!SIMPLE) TURNS_SID = null; // not kept fresh in full mode
        if (cj) {
            CALLS = (cj.calls || []).map((c, i) => Object.assign({}, c, {n: i + 1}));
            SEGS = cj.segs || [];
            SEG_FLIP = new Set();
            refreshCalls();
            loadStartCtx();
            loadTreeSpans(id);
            renderSpan(SPAN_TREE);
            openPendingPop();
        }
        updateFilterBtns();
    }

    function find(ns, id) {
        for (const x of ns) {
            if (x.id === id) return x;
            const r = find(x.children, id);
            if (r) return r
        }
        return null
    }

    function markSel(id) {
        document.querySelectorAll('#tree .node.sel').forEach(x => x.classList.remove('sel'));
        const nd = document.querySelector(`#tree .node[data-id="${CSS.escape(id)}"]`);
        if (nd) nd.classList.add('sel');
        return nd;
    }

    function syncUrl(id, push) {
        if (typeof location === 'undefined' || typeof history === 'undefined') return;
        const h = id ? '#session=' + encodeURIComponent(id) : '';
        if (location.hash === h || (!h && !location.hash)) return;
        const url = location.pathname + location.search + h;
        if (push) history.pushState(null, '', url); else history.replaceState(null, '', url);
    }

    // appUrlSync: the Windows app window has no address bar, so the page shows
    // its address on top, to copy (the app's init script sets __AISD_APP)
    function appUrlSync() {
        const e = typeof document !== 'undefined' && document.querySelector('#appurl');
        if (!e || !globalThis.__AISD_APP || typeof location === 'undefined') return;
        const u = location.href;
        if (e.dataset.u === u) return;
        e.dataset.u = u;
        e.hidden = false;
        e.innerHTML = `<span class="plurl" title="${esc(tr('appurl.tip'))}">${esc(u)}</span><button type="button" class="fbtn plcopy" onclick="copyPopLink(this)">${tr('poplink.copy')}</button>`;
    }
    if (globalThis.__AISD_APP) setInterval(appUrlSync, 500);

    // expand every collapsed ancestor so the selected row is reachable in the tree
    function revealPath(id) {
        const path = [];
        (function walk(ns) {
            for (const x of ns) {
                if (x.id === id) return true;
                path.push(x.id);
                if (walk(x.children)) return true;
                path.pop();
            }
            return false;
        })(TREE);
        let changed = false;
        for (const a of path) {
            if (!EXPANDED.has(a)) changed = true;
            COLLAPSED.delete(a);
            EXPANDED.add(a);
        }
        if (changed) render();
    }

    function selectSession(id, o) {
        o = o || {};
        if (!find(TREE, id) || (load.done && !SHOWN_IDS.has(id))) return false;
        if (o.reveal) revealPath(id);
        const nd = markSel(id);
        if (nd && o.scroll) nd.scrollIntoView({block: 'nearest'});
        syncUrl(id, !!o.push);
        if (sel !== id) {
            clearTimeout(selectSession.t);
            if (o.delay) {
                sel = id;
                selectSession.t = setTimeout(() => sel === id && pick(id), o.delay);
            } else pick(id);
        }
        return true;
    }

    // clearSel: nothing selected — the detail panel shows the "select a session" hint
    function clearSel() {
        clearTimeout(selectSession.t);
        sel = null;
        CALLS = [];
        TURNS = [];
        TURNS_SID = null;
        renderSpan(SPAN_TREE);
        markSel('');
        syncUrl(null);
        document.querySelector('#detail').innerHTML = emptyDetailHtml();
    }

    function applyHashSel() {
        if (typeof location === 'undefined') return;
        let id = parseHashSel(location.hash);
        if (id && !find(TREE, id)) id = legacyIds(TREE).get(id) || id; // a link from before the merged view
        if (!id && sel) return clearSel();
        applyHashUsage(location.hash);
        const pop = parseHashPop(location.hash);
        PENDING_POP = id && pop ? Object.assign({sid: id}, pop) : null;
        if (id && id !== sel) selectSession(id, {reveal: true, scroll: true});
        else openPendingPop();
    }

    // Popup links: a dashboard link may name one item of its session, opened in
    // a popup — #session=<id>&call=<mid> (an AI call), &context=<mid> (a call's
    // input context), &turn=<k> (an exchange), &span=<start ms> (a tool run or a
    // wait). Each such popup shows its link on top, to copy and hand to an AI
    // (/api/help tells it which endpoints serve each one).
    const POP_KINDS = ['call', 'context', 'turn', 'span'];
    let PENDING_POP = null;

    function parseHashPop(hash) {
        for (const k of POP_KINDS) {
            const m = new RegExp('(?:^#|&)' + k + '=([^&]*)').exec(hash || '');
            if (m && m[1]) try { return {kind: k, val: decodeURIComponent(m[1])}; } catch (e) { return null; }
        }
        return null;
    }

    // openPendingPop opens the popup a link named, once its session's data is in
    function openPendingPop() {
        const p = PENDING_POP;
        if (!p || p.sid !== sel) return;
        let i = -1;
        if (p.kind === 'call' || p.kind === 'context' || p.kind === 'mark') i = CALLS.findIndex(c => c.mid === p.val);
        else if (p.kind === 'turn') i = TURNS_SID === sel ? TURNS.findIndex(t => String(t.k) === p.val) : -1;
        else if (p.kind === 'span') i = SEGS.findIndex(x => String(x.start) === p.val);
        if (i < 0) return; // not loaded yet: the next fill tries again
        PENDING_POP = null;
        if (p.kind === 'mark') usageMarkShow();
        else if (p.kind === 'call') showCall(i);
        else if (p.kind === 'context') ctxCall(i);
        else if (p.kind === 'turn') showTurn(i);
        else segDlgShow(SEGS[i], i);
    }

    function popLink(kind, val) {
        if (!sel || typeof location === 'undefined') return '';
        return location.origin + location.pathname + '#session=' + encodeURIComponent(sel) + '&' + kind + '=' + encodeURIComponent(val);
    }

    // setPopLink fills a popup's link line (el: its selector)
    function setPopLink(el, kind, val) {
        const e = document.querySelector(el);
        if (!e) return;
        const u = val == null ? '' : popLink(kind, val);
        e.hidden = !u;
        e.innerHTML = u ? `<span class="plurl" title="${esc(tr('poplink.tip'))}">${esc(u)}</span><button type="button" class="fbtn plcopy" onclick="copyPopLink(this)">${tr('poplink.copy')}</button>` : '';
    }

    function copyPopLink(b) {
        const span = b.parentNode.querySelector('.plurl'), u = span.textContent;
        const done = () => {
            b.textContent = tr('poplink.copied');
            setTimeout(() => { b.textContent = tr('poplink.copy'); }, 1500);
        };
        const fallback = () => { // no clipboard API: copy the selected text
            const r = document.createRange();
            r.selectNodeContents(span);
            const s = getSelection();
            s.removeAllRanges();
            s.addRange(r);
            try { if (document.execCommand('copy')) done(); } catch (e) { /* the text stays selected */ }
        };
        if (navigator.clipboard && window.isSecureContext) navigator.clipboard.writeText(u).then(done, fallback);
        else fallback();
    }

    window.addEventListener('popstate', applyHashSel);

    function visibleNodes() {
        return [...document.querySelectorAll('#tree .node')].filter(n => n.offsetParent !== null);
    }

    function treeKey(e) {
        if (e.ctrlKey || e.metaKey || e.altKey) return;
        const tag = (e.target && e.target.tagName) || '';
        if (/^(INPUT|SELECT|TEXTAREA)$/.test(tag) || (e.target && e.target.isContentEditable)) return;
        if (tag === 'BUTTON' && e.key === 'Enter') return;
        if (!['ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight', 'Enter', 'Home', 'End'].includes(e.key)) return;
        const nodes = visibleNodes();
        if (!nodes.length) return;
        e.preventDefault();
        const cur = nodes.findIndex(n => n.dataset.id === sel);
        const go = i => selectSession(nodes[Math.max(0, Math.min(nodes.length - 1, i))].dataset.id, {scroll: true, delay: 150});
        if (e.key === 'ArrowDown') return go(cur < 0 ? 0 : cur + 1);
        if (e.key === 'ArrowUp') return go(cur < 0 ? 0 : cur - 1);
        if (e.key === 'Home') return go(0);
        if (e.key === 'End') return go(nodes.length - 1);
        if (cur < 0) return;
        const nd = nodes[cur];
        const ul = nd.parentElement.querySelector(':scope > ul');
        const open = ul && ul.style.display !== 'none';
        if (e.key === 'Enter') {
            if (ul) toggleNode(nd);
        } else if (e.key === 'ArrowRight') {
            if (ul && !open) toggleNode(nd);
            else if (open) go(cur + 1);
        } else if (e.key === 'ArrowLeft') {
            if (open) toggleNode(nd);
            else {
                const up = nd.parentElement.parentElement.closest('li');
                if (up) selectSession(up.querySelector(':scope > .node').dataset.id, {scroll: true, delay: 150});
            }
        }
    }

    document.querySelector('#tree').addEventListener('click', e => {
        const nd = e.target.closest('.node');
        if (nd && e.target.closest('.tgl.on')) return toggleNode(nd);
        if (nd) {
            dismissAttn(nd.dataset.id);
            if (nd.dataset.id === sel) return;
            selectSession(nd.dataset.id, {push: true});
        }
    });
    document.querySelector('#tree').addEventListener('dblclick', e => {
        const nd = e.target.closest('.node');
        if (!nd || e.target.closest('.star, .rnbtn, .tgl')) return;
        const sel = window.getSelection();
        if (sel) sel.removeAllRanges();
        toggleNode(nd);
    });
