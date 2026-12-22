    // contents: skills (and the files read inside them), subagents and hooks of the selected session and its subagents (/api/usage), tree and table views
    // Only what the records say: a skill tool call, a slash command that
    // expanded a skill, a read of a SKILL.md; a file read or searched by its
    // absolute path inside the directory of a skill loaded in the tree; a
    // subagent launch; a hook the tool recorded. USAGE is the open list,
    // USAGE_SKILLS the loaded skills with the files in their directories,
    // USAGE_SID their session.
    let USAGE = [], USAGE_SKILLS = [], USAGE_SID = null, USAGE_MODE = 'tree';
    try { USAGE_MODE = localStorage.getItem('usageMode') === 'table' ? 'table' : 'tree'; } catch (e) { /* storage unavailable */ }

    const USAGE_KINDS = ['skill', 'agent', 'hook'];
    const USAGE_IC = {skill: '📘', agent: '🤖', hook: '🪝', skillfile: '📄'};
    const USAGE_KIND = {skill: () => tr('usage.kind.skill'), agent: () => tr('usage.kind.agent'), hook: () => tr('usage.kind.hook')};
    const USAGE_KIND1 = {skill: () => tr('usage.kind1.skill'), agent: () => tr('usage.kind1.agent'), hook: () => tr('usage.kind1.hook'), skillfile: () => tr('usage.kind1.skillfile')};
    const USAGE_VIA = {tool: () => tr('usage.via.tool'), slash: () => tr('usage.via.slash'), read: () => tr('usage.via.read')};
    const USAGE_FVIA = {read: () => tr('usage.fvia.read'), search: () => tr('usage.fvia.search')};

    function usageBtnHtml() {
        return `<button type="button" class="fbtn sidebtn" id="usagebtn" onclick="usageOpen()" title="${esc(tr('usage.btn.tip'))}"><svg class="ficon" viewBox="0 0 16 16" aria-hidden="true"><path d="M6 1.5h4v2.2a1.4 1.4 0 1 0 2.3 0V3.5H14.5v4h-2.2a1.4 1.4 0 1 0 0 2.3h2.2v4.7h-4v-2.2a1.4 1.4 0 1 0-2.3 0v2.2H1.5v-4.7h2.2a1.4 1.4 0 1 0 0-2.3H1.5v-4H6z" fill="#9b7fd9"/></svg></button>`;
    }

    async function usageOpen() {
        const id = sel;
        if (!id) return;
        curCall = -1;
        curTurn = -1;
        CTX_MODAL = true; // no call navigation
        const m = document.querySelector('#modal');
        m.hidden = false;
        m.classList.add('ctxmode');
        setPopLink('#modal-link', null, null);
        usageHead();
        anchorTo(m, document.querySelector('#modal-box'), document.querySelector('#usagebtn'));
        const body = document.querySelector('#modal-body');
        body.innerHTML = tr('loading');
        try {
            const r = await fetch('/api/usage/' + encodeURIComponent(id));
            if (!r.ok) throw new Error('HTTP ' + r.status);
            const j = await r.json();
            if (sel !== id || m.hidden) return;
            USAGE = j.items || [];
            USAGE_SKILLS = j.skills || [];
            USAGE_SID = id;
            usageHead();
            usageDraw();
        } catch (e) {
            if (sel === id) body.innerHTML = `<div class="empty">${tr('load.fail', {msg: esc(e.message)})}</div>`;
        }
    }

    function usageHead() {
        const n = USAGE_SID === sel ? USAGE.filter(u => u.kind !== 'skillfile').length : 0;
        const b = (mode, l) => `<button type="button" class="fbtn usgmode${USAGE_MODE === mode ? ' on' : ''}" onclick="usageMode('${mode}')">${tr(l)}</button>`;
        document.querySelector('#modal-head').innerHTML = `<span>${tr('usage.head', {n})}</span><span class="usgmodes">${b('tree', 'usage.mode.tree')}${b('table', 'usage.mode.table')}</span><button id="modal-close" onclick="modalClose()">✕</button>`;
    }

    function usageMode(mode) {
        USAGE_MODE = mode;
        try { localStorage.setItem('usageMode', mode); } catch (e) { /* storage unavailable */ }
        usageHead();
        usageDraw();
    }

    function usageDraw() {
        const body = document.querySelector('#modal-body');
        if (!body || USAGE_SID !== sel) return;
        if (!USAGE.length) {
            body.innerHTML = `<div class="ctxwhat">${tr('usage.what')}</div><div class="empty">${tr('usage.empty')}</div>`;
            return;
        }
        body.innerHTML = `<div class="ctxwhat">${tr('usage.what')}</div>` + (USAGE_MODE === 'table' ? usageTable() : usageTree());
    }

    const usageVia = u => u.kind === 'skill' && USAGE_VIA[u.via] ? USAGE_VIA[u.via]()
        : u.kind === 'skillfile' && USAGE_FVIA[u.via] ? USAGE_FVIA[u.via]() : (u.via || '');
    const usageWho = u => `${u.depth > 0 ? '↳ ' : ''}${esc(u.agent || u.session)}`;
    const usageWhoTip = u => esc(`${u.agent || ''}\n${u.session}`);
    const usageDetail = u => u.kind === 'skillfile' ? `${u.file}${u.lines ? ' · ' + tr('usage.lines', {l: u.lines}) : ''}` : (u.detail || '');

    // usageTree: by kind, then by name with how many times, each name opens
    // to its calls in time order; a skill also lists the files of its
    // directory: read, searched, not touched
    function usageTree() {
        return USAGE_KINDS.map(k => {
            const byName = new Map();
            const put = nm => byName.has(nm) ? byName.get(nm) : byName.set(nm, []).get(nm);
            USAGE.forEach((u, i) => {
                if (u.kind === k) put(u.name || '?').push(i);
            });
            if (k === 'skill') {
                USAGE.forEach(u => { if (u.kind === 'skillfile') put(u.name || '?'); });
                USAGE_SKILLS.forEach(s => put(s.name || '?'));
            }
            const names = [...byName.entries()].sort((a, b) => b[1].length - a[1].length || a[0].localeCompare(b[0]));
            const total = names.reduce((s, e) => s + e[1].length, 0);
            const items = names.map(([nm, idx]) => {
                const errs = idx.filter(i => USAGE[i].err).length;
                const files = k === 'skill' ? usageSkillFiles(nm) : '';
                return `<details class="usgname"><summary><b>${esc(nm)}</b> <span class="usgcnt">×${idx.length}</span>${errs ? `<span class="segerr" title="${esc(tr('usage.err.tip'))}">✕${errs}</span>` : ''}${files ? files.sum : ''}</summary>
${idx.length ? `<table class="usgtab">${idx.map(i => usageRow(i, false)).join('')}</table>` : ''}${files ? files.html : ''}</details>`;
            }).join('');
            return `<div class="usggrp"><div class="usgghead">${USAGE_IC[k]} ${USAGE_KIND[k]()} <span class="usgcnt">${total}</span></div>${items || `<div class="empty">—</div>`}</div>`;
        }).join('');
    }

    // usageSkillFiles: the files of skill nm: those read or searched (with
    // how many times, by whom, which lines) and the rest of its directory as
    // it is on disk now, dimmed; null when nothing is known about its files.
    function usageSkillFiles(nm) {
        const sk = USAGE_SKILLS.find(s => s.name === nm);
        const byFile = new Map();
        USAGE.forEach((u, i) => {
            if (u.kind !== 'skillfile' || u.name !== nm) return;
            if (!byFile.has(u.file)) byFile.set(u.file, []);
            byFile.get(u.file).push(i);
        });
        const all = [...new Set([...(sk ? sk.files || [] : []), ...byFile.keys()])].sort();
        if (!all.length) return null;
        const isRead = f => (byFile.get(f) || []).some(i => USAGE[i].via === 'read');
        const nRead = all.filter(isRead).length;
        const rows = all.map(f => {
            const idx = byFile.get(f) || [];
            const rd = idx.filter(i => USAGE[i].via === 'read'), sr = idx.filter(i => USAGE[i].via === 'search');
            const who = [...new Set(idx.map(i => USAGE[i].agent || USAGE[i].session))].join(', ');
            const lines = [...new Set(rd.map(i => USAGE[i].lines).filter(Boolean))].join(', ');
            const gone = sk && sk.files && sk.files.length && !sk.files.includes(f);
            const cls = idx.length ? '' : ' class="usgunread"';
            const go = idx.length ? ` class="usggo" onclick="usageGo(${idx[0]})"` : cls;
            return `<tr${go}><td>${esc(f)}${gone ? ` <span class="usgcnt" title="${esc(tr('usage.file.gone.tip'))}">?</span>` : ''}</td><td class="num">${rd.length ? `📖×${rd.length}` : ''}</td><td class="num">${sr.length ? `<span title="${esc(tr('usage.fvia.search'))}">🔍×${sr.length}</span>` : ''}</td><td>${esc(lines)}</td><td class="usgdet">${esc(who)}</td></tr>`;
        }).join('');
        const tip = sk ? `${tr('usage.files.dir')}: ${sk.dir}` : '';
        return {
            sum: ` <span class="usgcnt" title="${esc(tip)}">· ${tr('usage.files.read', {n: nRead, total: all.length})}</span>`,
            html: `<div class="usgfiles" title="${esc(tip)}">${tr('usage.files.head')}</div><table class="usgtab">${rows}</table>`
        };
    }

    // usageTable: every entry in time order
    function usageTable() {
        const th = l => `<th>${tr(l)}</th>`;
        return `<table class="usgtab full"><thead><tr>${th('usage.th.time')}${th('usage.th.kind')}${th('usage.th.name')}${th('usage.th.via')}${th('usage.th.who')}${th('usage.th.detail')}</tr></thead><tbody>${USAGE.map((u, i) => usageRow(i, true)).join('')}</tbody></table>`;
    }

    function usageRow(i, full) {
        const u = USAGE[i], go = usageTarget(u) || u.mid, det = usageDetail(u), tip = u.kind === 'skillfile' ? u.detail || '' : det;
        const line = det.split('\n')[0];
        return `<tr${go ? ` class="usggo" onclick="usageGo(${i})"` : ''}><td class="num">${when(u.time)}</td>${full ? `<td>${USAGE_IC[u.kind] || ''} ${(USAGE_KIND1[u.kind] ? USAGE_KIND1[u.kind]() : u.kind)}</td><td><b>${esc(u.name || '?')}</b>${u.err ? '<span class="segerr">✕</span>' : ''}</td>` : ''}<td>${esc(usageVia(u))}</td><td title="${usageWhoTip(u)}">${usageWho(u)}</td><td class="usgdet" title="${esc(tip)}">${esc(line.length > 120 ? line.slice(0, 120) + '…' : line)}</td></tr>`;
    }

    // usageTarget: the session a click opens: the launched subagent, or the
    // subagent the entry was recorded in; null for the open session's own
    // entries (a click shows their AI call)
    const usageTarget = u => u.sub || (u.session && u.session !== sel ? u.session : null);

    function usageGo(i) {
        const u = USAGE[i];
        if (!u) return;
        const t = usageTarget(u);
        if (t) {
            modalClose();
            selectSession(t, {reveal: true, scroll: true, push: true});
            return;
        }
        if (u.mid && CALLS.some(c => c.mid === u.mid)) {
            document.querySelector('#modal').classList.remove('ctxmode', 'anchored');
            callPick(u.mid);
        }
    }
