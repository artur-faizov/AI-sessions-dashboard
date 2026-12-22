    // contents: skills (and the files read inside them), subagents and hooks of the selected session and its subagents (/api/usage), in a pane docked at the bottom of the AI calls side, tree and table views
    // Only what the records say: a skill tool call, a slash command that
    // expanded a skill, a read of a SKILL.md; a file read or searched by its
    // absolute path inside the directory of a skill loaded in the tree; a
    // subagent launch; a hook the tool recorded. USAGE is the list shown,
    // USAGE_SKILLS the loaded skills with the files in their directories,
    // USAGE_SID their session. The pane follows the selected session while
    // open (USAGE_OPEN); USAGE_H is its height in % of the side, set by
    // dragging its top border.
    let USAGE = [], USAGE_SKILLS = [], USAGE_SID = null, USAGE_ERR = '', USAGE_MODE = 'tree', USAGE_OPEN = false, USAGE_H = 50;
    try {
        USAGE_MODE = localStorage.getItem('usageMode') === 'table' ? 'table' : 'tree';
        USAGE_OPEN = localStorage.getItem('usageOpen') === '1';
        const h = parseFloat(localStorage.getItem('usageH'));
        if (h >= 10 && h <= 90) USAGE_H = h;
    } catch (e) { /* storage unavailable */ }

    const USAGE_KINDS = ['skill', 'agent', 'hook'];
    const USAGE_IC = {skill: '📘', agent: '🤖', hook: '🪝', skillfile: '📄'};
    const USAGE_KIND = {skill: () => tr('usage.kind.skill'), agent: () => tr('usage.kind.agent'), hook: () => tr('usage.kind.hook')};
    const USAGE_KIND1 = {skill: () => tr('usage.kind1.skill'), agent: () => tr('usage.kind1.agent'), hook: () => tr('usage.kind1.hook'), skillfile: () => tr('usage.kind1.skillfile')};
    const USAGE_VIA = {tool: () => tr('usage.via.tool'), slash: () => tr('usage.via.slash'), read: () => tr('usage.via.read'), shell: () => tr('usage.via.shell')};
    const USAGE_FVIA = {read: () => tr('usage.fvia.read'), search: () => tr('usage.fvia.search'), shell: () => tr('usage.fvia.shell')};

    function usageBtnHtml() {
        return `<button type="button" class="fbtn sidebtn${USAGE_OPEN ? ' on' : ''}" id="usagebtn" onclick="usageToggle()" title="${esc(tr('usage.btn.tip'))}"><svg class="ficon" viewBox="0 0 16 16" aria-hidden="true"><path d="M6 1.5h4v2.2a1.4 1.4 0 1 0 2.3 0V3.5H14.5v4h-2.2a1.4 1.4 0 1 0 0 2.3h2.2v4.7h-4v-2.2a1.4 1.4 0 1 0-2.3 0v2.2H1.5v-4.7h2.2a1.4 1.4 0 1 0 0-2.3H1.5v-4H6z" fill="#9b7fd9"/></svg></button>`;
    }

    // usagePaneHtml: the border to drag and the pane under the calls list
    // (pick puts it in #dmain, below #dscroll)
    function usagePaneHtml() {
        return `<div id="usplit" title="${esc(tr('usage.split.tip'))}"${USAGE_OPEN ? '' : ' hidden'}></div><section id="usagepane" style="height:${USAGE_H}%"${USAGE_OPEN ? '' : ' hidden'}><div id="usghead"></div><div class="poplink" id="usglink" hidden></div><div id="usgbody"></div></section>`;
    }

    function usageSetOpen(v) {
        USAGE_OPEN = !!v;
        try { localStorage.setItem('usageOpen', USAGE_OPEN ? '1' : '0'); } catch (e) { /* storage unavailable */ }
        document.querySelector('#usagebtn')?.classList.toggle('on', USAGE_OPEN);
        const p = document.querySelector('#usagepane'), s = document.querySelector('#usplit');
        if (p) p.hidden = !USAGE_OPEN;
        if (s) s.hidden = !USAGE_OPEN;
        if (USAGE_OPEN) usageLoad(true);
    }

    function usageToggle() {
        usageSetOpen(!USAGE_OPEN);
    }

    // usageLoad fetches the usage of the selected session into the pane; the
    // pane is drawn again for each session it is open on (pick calls it).
    // force: fetch again even when that session is the one shown.
    async function usageLoad(force) {
        const id = sel;
        if (!id || !USAGE_OPEN || !document.querySelector('#usagepane')) return;
        if (!force && USAGE_SID === id) return usageDraw();
        USAGE_ERR = '';
        if (USAGE_SID !== id) { USAGE = []; USAGE_SKILLS = []; USAGE_SID = null; }
        usageDraw(true);
        const seq = usageLoad.seq = (usageLoad.seq || 0) + 1;
        try {
            const r = await fetch('/api/usage/' + encodeURIComponent(id));
            if (!r.ok) throw new Error('HTTP ' + r.status);
            const j = await r.json();
            if (sel !== id || seq !== usageLoad.seq) return;
            USAGE = j.items || [];
            USAGE_SKILLS = j.skills || [];
            USAGE_SID = id;
        } catch (e) {
            if (sel !== id || seq !== usageLoad.seq) return;
            USAGE_ERR = e.message;
        }
        usageDraw();
    }

    // usageLink: the link to this pane for the selected session, to share
    function usageLink() {
        if (!sel || typeof location === 'undefined') return '';
        return location.origin + location.pathname + '#session=' + encodeURIComponent(sel) + '&usage=' + USAGE_MODE;
    }

    function usageHead(loading) {
        const h = document.querySelector('#usghead');
        if (!h) return;
        const n = USAGE_SID === sel ? USAGE.filter(u => u.kind !== 'skillfile').length : 0;
        const b = (mode, l) => `<button type="button" class="fbtn usgmode${USAGE_MODE === mode ? ' on' : ''}" onclick="usageMode('${mode}')">${tr(l)}</button>`;
        h.innerHTML = `<span class="usgtitle">${tr('usage.head', {n})}</span><span class="usgmodes">${b('tree', 'usage.mode.tree')}${b('table', 'usage.mode.table')}</span><button type="button" class="fbtn" onclick="usageLoad(true)" title="${esc(tr('usage.reload'))}"${loading ? ' disabled' : ''}>↻</button><button type="button" class="fbtn" onclick="usageSetOpen(false)" title="${esc(tr('usage.close'))}">✕</button>`;
        const l = document.querySelector('#usglink'), u = usageLink();
        if (l) {
            l.hidden = !u;
            l.innerHTML = u ? `<span class="plurl" title="${esc(tr('poplink.tip'))}">${esc(u)}</span><button type="button" class="fbtn plcopy" onclick="copyPopLink(this)">${tr('poplink.copy')}</button>` : '';
        }
    }

    function usageMode(mode) {
        USAGE_MODE = mode;
        try { localStorage.setItem('usageMode', mode); } catch (e) { /* storage unavailable */ }
        usageDraw();
    }

    function usageDraw(loading) {
        usageHead(loading);
        const body = document.querySelector('#usgbody');
        if (!body) return;
        if (USAGE_SID !== sel) {
            body.innerHTML = USAGE_ERR ? `<div class="empty">${tr('load.fail', {msg: esc(USAGE_ERR)})}</div>` : `<div class="empty">${tr('loading')}</div>`;
            return;
        }
        const what = `<details class="ctxwhat"><summary>${tr('usage.what.sum')}</summary>${tr('usage.what')}</details>`;
        body.innerHTML = what + (!USAGE.length ? `<div class="empty">${tr('usage.empty')}</div>` : USAGE_MODE === 'table' ? usageTable() : usageTree());
    }

    // usageSplitDown: drag the pane's top border; double-click resets it
    function usageSplitDown(ev) {
        const s = ev.target.closest && ev.target.closest('#usplit');
        if (!s) return;
        ev.preventDefault();
        const box = document.querySelector('#dmain'), p = document.querySelector('#usagepane');
        if (!box || !p) return;
        s.classList.add('active');
        const move = e => {
            const r = box.getBoundingClientRect();
            USAGE_H = Math.min(90, Math.max(10, (r.bottom - e.clientY) / r.height * 100));
            p.style.height = USAGE_H + '%';
        };
        const up = () => {
            s.classList.remove('active');
            document.removeEventListener('mousemove', move);
            document.removeEventListener('mouseup', up);
            try { localStorage.setItem('usageH', String(Math.round(USAGE_H))); } catch (e) { /* storage unavailable */ }
        };
        document.addEventListener('mousemove', move);
        document.addEventListener('mouseup', up);
    }
    document.addEventListener('mousedown', usageSplitDown);
    document.addEventListener('dblclick', ev => {
        if (!(ev.target.closest && ev.target.closest('#usplit'))) return;
        USAGE_H = 50;
        const p = document.querySelector('#usagepane');
        if (p) p.style.height = '50%';
        try { localStorage.removeItem('usageH'); } catch (e) { /* storage unavailable */ }
    });

    // a link #session=<id>&usage=tree|table opens the pane in that view
    function applyHashUsage(hash) {
        const m = /(?:^#|&)usage=(tree|table)\b/.exec(hash || '');
        if (!m) return;
        USAGE_MODE = m[1];
        if (!USAGE_OPEN) usageSetOpen(true);
        else usageDraw();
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
            return `<div class="usggrp"><div class="usgghead">${USAGE_IC[k]} ${USAGE_KIND[k]()} <span class="usgcnt">${total}</span></div>${items || `<div class="usgnone">—</div>`}</div>`;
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
        const isRead = f => (byFile.get(f) || []).some(i => USAGE[i].via === 'read' || USAGE[i].via === 'shell');
        const nRead = all.filter(isRead).length;
        const rows = all.map(f => {
            const idx = byFile.get(f) || [];
            const rd = idx.filter(i => USAGE[i].via === 'read' || USAGE[i].via === 'shell'), sr = idx.filter(i => USAGE[i].via === 'search');
            const who = [...new Set(idx.map(i => USAGE[i].agent || USAGE[i].session))].join(', ');
            const lines = [...new Set(rd.map(i => USAGE[i].lines).filter(Boolean))].join(', ');
            const gone = sk && sk.files && sk.files.length && !sk.files.includes(f);
            const cls = idx.length ? '' : ' class="usgunread"';
            const go = idx.length ? ` class="usggo" onclick="usageGo(${idx[0]}, event)"` : cls;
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
        return `<tr${go ? ` class="usggo" onclick="usageGo(${i}, event)"` : ''}><td class="num">${when(u.time)}</td>${full ? `<td>${USAGE_IC[u.kind] || ''} ${(USAGE_KIND1[u.kind] ? USAGE_KIND1[u.kind]() : u.kind)}</td><td><b>${esc(u.name || '?')}</b>${u.err ? '<span class="segerr">✕</span>' : ''}</td>` : ''}<td>${esc(usageVia(u))}</td><td class="usgwho" title="${usageWhoTip(u)}">${usageWho(u)}</td><td class="usgdet" title="${esc(tip)}">${esc(line.length > 120 ? line.slice(0, 120) + '…' : line)}</td></tr>`;
    }

    // usageTarget: the session a click opens: the launched subagent, or the
    // subagent the entry was recorded in; null for the open session's own
    // entries (a click shows their AI call)
    const usageTarget = u => u.sub || (u.session && u.session !== sel ? u.session : null);

    // usageGo: a launched subagent or another session of the tree opens in
    // the tree; an entry of the open session shows the tool run it came
    // from (the command itself), else its AI call.
    function usageGo(i, ev) {
        const u = USAGE[i];
        if (!u) return;
        if (u.kind !== "agent" && u.session === sel) {
            const si = SEGS.findIndex(x => x.start === u.time && x.mid === u.mid && x.kind === "tool");
            if (si >= 0) return segDlgShow(SEGS[si], si, ev);
        }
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
