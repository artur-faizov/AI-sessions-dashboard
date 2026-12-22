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
    let USAGE_ONLY = false; // show only what the open session itself did, not its subagents
    try {
        USAGE_MODE = localStorage.getItem('usageMode') === 'table' ? 'table' : 'tree';
        USAGE_OPEN = localStorage.getItem('usageOpen') === '1';
        USAGE_ONLY = localStorage.getItem('usageOnly') === '1';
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
    // (pick puts it in #dmain, below #dscroll): the skills, and on its right
    // a strip of small buttons for the rest (agents, hooks, timeline, link)
    function usagePaneHtml() {
        return `<div id="usplit" title="${esc(tr('usage.split.tip'))}"${USAGE_OPEN ? '' : ' hidden'}></div><section id="usagepane" style="height:${USAGE_H}%"${USAGE_OPEN ? '' : ' hidden'}><div id="usgbody"></div></section>`;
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
        if (USAGE_SID !== id) { USAGE = []; USAGE_SKILLS = []; USAGE_SID = null; USAGE_SEEN = 0; }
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

    function usageCopyLink(b) {
        const u = usageLink();
        const done = () => {
            b.classList.add('done');
            setTimeout(() => b.classList.remove('done'), 1200);
        };
        const fallback = () => {
            const t = document.createElement('textarea');
            t.value = u;
            document.body.appendChild(t);
            t.select();
            try { if (document.execCommand('copy')) done(); } catch (e) { /* not copied */ }
            t.remove();
        };
        if (navigator.clipboard && window.isSecureContext) navigator.clipboard.writeText(u).then(done, fallback);
        else fallback();
    }

    function usageMode(mode) {
        USAGE_MODE = mode;
        try { localStorage.setItem('usageMode', mode); } catch (e) { /* storage unavailable */ }
        usageDraw();
    }

    function usageOnlySet(v) {
        USAGE_ONLY = !!v;
        try { localStorage.setItem('usageOnly', USAGE_ONLY ? '1' : '0'); } catch (e) { /* storage unavailable */ }
        usageDraw();
    }

    // usageShown: false for the entries of subagents when the "only this
    // session" checkbox is on
    const usageShown = u => !USAGE_ONLY || u.session === sel;

    // usageTop: the pane's title and the view switch right after it
    function usageTop() {
        const b = (mode, l, tip) => `<button type="button" class="fbtn usgmode${USAGE_MODE === mode ? ' on' : ''}" onclick="usageMode('${mode}')" title="${esc(tr(tip))}">${tr(l)}</button>`;
        return `<div class="usgtop"><span class="usgttl">${tr('usage.title')}</span><span class="usgmodes">${b('tree', 'usage.mode.tree', 'usage.mode.tree.tip')}${b('table', 'usage.mode.table', 'usage.mode.table.tip')}</span><label class="segsw" title="${esc(tr('usage.only.tip'))}"><input type="checkbox"${USAGE_ONLY ? ' checked' : ''} onchange="usageOnlySet(this.checked)">${tr('usage.only')}</label><button type="button" class="fbtn usglinkb" onclick="usageCopyLink(this)" title="${esc(tr('usage.link.tip') + '\n' + usageLink())}">🔗</button></div>`;
    }

    function usageDraw(loading) {
        const body = document.querySelector('#usgbody');
        if (!body) return;
        if (USAGE_SID !== sel) {
            body.innerHTML = usageTop() + (USAGE_ERR ? `<div class="empty">${tr('load.fail', {msg: esc(USAGE_ERR)})}</div>` : `<div class="empty">${tr('loading')}</div>`);
            return;
        }
        body.innerHTML = usageTop() + (USAGE_MODE === 'table' ? usageTable() : usageTree());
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
    // usageViaIc: how, as one icon (the words in its tooltip); hooks keep
    // their event, short already
    const USAGE_VIA_IC = {tool: 'Skill', slash: '/cmd', read: 'read', shell: 'shell', search: 'search'};
    const usageViaIc = u => (u.kind === 'skill' || u.kind === 'skillfile') && USAGE_VIA_IC[u.via]
        ? `<span class="usgvia" title="${esc(usageVia(u))}">${USAGE_VIA_IC[u.via]}</span>` : esc(u.via || '');
    // usageWho: a subagent names its type; the session itself is not named
    const usageWho = u => u.depth > 0 ? `↳ ${esc(u.agent || u.session)}` : '';
    const usageWhoTip = u => esc(`${u.agent || ''}\n${u.session}`);
    const usageTime = t => t ? new Date(t).toLocaleTimeString(I18N.locale(), {hour: '2-digit', minute: '2-digit', second: '2-digit'}) : '—';
    const usageDetail = u => u.kind === 'skillfile' ? `${u.file}${u.lines ? ' · ' + tr('usage.lines', {l: u.lines}) : ''}` : (u.detail || '');

    // usageTree: one tree, all open: a branch per kind (called skills,
    // launched agents, hooks), under it each name (a skill: its loads, how,
    // files read), under that the sessions that did it, nested like the
    // session tree. Agents and hooks can be hidden from the side strip.
    const USAGE_BRANCH = {skill: () => tr('usage.branch.skill'), agent: () => tr('usage.branch.agent'), hook: () => tr('usage.branch.hook')};
    function usageTree() {
        const kinds = USAGE_KINDS;
        return `<div class="usgtree">${kinds.map(k => {
            const byName = new Map();
            const put = nm => byName.has(nm) ? byName.get(nm) : byName.set(nm, []).get(nm);
            USAGE.forEach((u, i) => {
                if (u.kind === k && usageShown(u)) put(u.name || '?').push(i);
            });
            if (k === 'skill') {
                USAGE.forEach(u => { if (u.kind === 'skillfile' && usageShown(u)) put(u.name || '?'); });
                if (!USAGE_ONLY) USAGE_SKILLS.forEach(s => put(s.name || '?'));
            }
            const names = [...byName.entries()].sort((a, b) => b[1].length - a[1].length || a[0].localeCompare(b[0]));
            if (k !== 'skill' && !names.length) return ''; // an empty agents or hooks branch is left out
            const items = names.map(([nm, idx]) => {
                const errs = idx.filter(i => USAGE[i].err).length;
                const files = k === 'skill' ? usageSkillFiles(nm) : null;
                const vias = [...new Set(idx.map(i => USAGE[i].via).filter(Boolean))];
                const how = vias.map(v => usageViaIc({kind: k, via: v})).join(' ');
                return `<details class="usgname usg-${k}" open><summary><span class="usgkic">${USAGE_IC[k]}</span><span class="usgnm">${esc(nm)}</span><span class="usgx">×${idx.length}</span>${errs ? `<span class="segerr" title="${esc(tr('usage.err.tip'))}">✕${errs}</span>` : ''}${how && k !== 'skill' ? `<span class="usghow">${how}</span>` : ''}${files ? files.sum : ''}</summary>
${k === 'skill' ? usageSessTree(nm) : k === 'agent' ? usageAgentTree(idx) : usageSessTree(null, idx)}${files ? files.html : ''}</details>`;
            }).join('');
            return `<div class="usgbranch usgb-${k}"><div class="usgbhead">${USAGE_IC[k]} ${USAGE_BRANCH[k]()} <span class="usgcnt">${names.length}</span></div><div class="usgbkids">${items || `<div class="usgnone">${k === 'skill' && !USAGE_ONLY ? tr('usage.noskills') : '—'}</div>`}</div></div>`;
        }).join('')}</div>`;
    }

    // usageAgentTree: the launches idx, one line each in time order: the
    // launched subagent (a click opens it), when, and the go button to the AI
    // call that launched it. A launch made by a subagent of the same list is
    // nested under it; made by another subagent, it names that one.
    function usageAgentTree(idx) {
        const subs = new Set(idx.map(i => USAGE[i].sub).filter(Boolean));
        const nested = u => u.session !== u.sub && subs.has(u.session);
        const node = i => {
            const u = USAGE[i], n = u.sub && find(TREE, u.sub);
            const title = (n && n.title) || u.detail || u.name || '?';
            const kids = u.sub ? idx.filter(x => nested(USAGE[x]) && USAGE[x].session === u.sub).map(node).join('') : '';
            const by = u.session !== sel && !nested(u) ? `<span class="usgcnt" title="${usageWhoTip(u)}">${usageWho(u)}</span>` : '';
            return `<div class="usgnode"><div class="usgline"><span class="usgsn${u.sub ? ' usggo' : ''}" title="${esc(title + (u.sub ? '\n' + u.sub : ''))}"${u.sub ? ` onclick="usageGo(${i}, event)"` : ''}><span class="usgst">${esc(title)}</span></span>${by}<button type="button" class="fbtn usggocall${u.err ? ' err' : ''}" onclick="usageGoCall(${i}, event)" title="${esc(tr('usage.golaunch.tip') + '\n' + when(u.time))}"><span class="usgcnt">${usageTime(u.time)}</span> ↗</button></div>${kids ? `<div class="usgkids">${kids}</div>` : ''}</div>`;
        };
        return `<div class="usgsess">${idx.filter(i => !nested(USAGE[i])).map(node).join('')}</div>`;
    }

    // usageSessTree: what each session did, nested like the session tree:
    // the open session on top, its subagents under it (and their parents in
    // between, even without entries of their own), siblings in time order;
    // one line per session, its entries as small chips (time, how, file).
    // For a skill (nm): its loads and the reads of its files, the open
    // session's own first, each with its own go button; else idx.
    function usageSessTree(nm, idx) {
        const chips = idx ? usageChips : usageCallBtns;
        if (!idx) {
            idx = [];
            USAGE.forEach((u, i) => { if ((u.kind === 'skill' || u.kind === 'skillfile') && (u.name || '?') === nm && usageShown(u)) idx.push(i); });
        }
        if (!idx.length) return '';
        const by = new Map();
        for (const i of idx) {
            const id = USAGE[i].session;
            if (!by.has(id)) by.set(id, []);
            by.get(id).push(i);
        }
        const memo = new Map();
        const has = n => {
            if (!memo.has(n.id)) memo.set(n.id, by.has(n.id) || (n.children || []).some(has));
            return memo.get(n.id);
        };
        const seen = new Set();
        const node = (n, top) => {
            seen.add(n.id);
            const mine = by.get(n.id) || [];
            const label = top ? `<span class="usgsn top">${tr('usage.this')}</span>`
                : `<span class="usgsn" title="${esc((n.title || '') + '\n' + n.id)}">${USAGE_IC.agent} <b>${esc(n.agent || '')}</b>${n.title ? ` <span class="usgst">${esc(n.title)}</span>` : ''}</span>`;
            const kids = (n.children || []).filter(has).sort((a, b) => (a.created || 0) - (b.created || 0)).map(c => node(c, false)).join('');
            return `<div class="usgnode"><div class="usgline">${label}${chips(mine)}</div>${kids ? `<div class="usgkids">${kids}</div>` : ''}</div>`;
        };
        const root = find(TREE, sel);
        let html = '';
        if (root && has(root)) {
            seen.add(root.id);
            if (nm != null && by.has(root.id)) html = `<div class="usgnode"><div class="usgline"><span class="usgsn top">${tr('usage.this')}</span>${chips(by.get(root.id))}</div></div>`;
            html += (root.children || []).filter(has).sort((a, b) => (a.created || 0) - (b.created || 0)).map(c => node(c, false)).join('');
        }
        // entries of sessions not in the shown tree: flat, after it
        for (const [id, l] of by) if (!seen.has(id)) html += `<div class="usgnode"><div class="usgline"><span class="usgsn">${esc(USAGE[l[0]].agent || id)}</span>${chips(l)}</div></div>`;
        return html ? `<div class="usgsess">${html}</div>` : '';
    }

    // usageCallBtns: a session's skill entries, one button each: how (and the
    // file and lines), the time when the session has several; a click selects
    // the AI call it came from
    function usageCallBtns(l) {
        return l.map(i => {
            const u = USAGE[i];
            const tip = [tr('usage.gocall.tip'), when(u.time), u.kind === 'skillfile' ? usageDetail(u) : '', u.detail || ''].filter(Boolean).join('\n');
            return `<button type="button" class="fbtn usggocall${u.err ? ' err' : ''}" onclick="usageGoCall(${i}, event)" title="${esc(tip)}">${usageViaIc(u)}${u.kind === 'skillfile' ? ` ${esc(u.file)}${u.lines ? `:${esc(u.lines)}` : ''}` : ''}${l.length > 1 ? ` <span class="usgcnt">${usageTime(u.time)}</span>` : ''} ↗</button>`;
        }).join('');
    }

    // usageChips: a session's entries as small chips: how (and the file for
    // a skill file), the same ones counted (×n); the times and commands in
    // the tooltip, a click opens the first one
    function usageChips(l) {
        const groups = new Map();
        for (const i of l) {
            const u = USAGE[i], key = u.kind + '|' + (u.via || '') + '|' + (u.file || '');
            if (!groups.has(key)) groups.set(key, []);
            groups.get(key).push(i);
        }
        return [...groups.values()].map(g => {
            const u = USAGE[g[0]], go = usageTarget(u) || u.mid;
            const tip = g.map(i => [when(USAGE[i].time), USAGE[i].kind === 'skillfile' ? usageDetail(USAGE[i]) : '', USAGE[i].detail || ''].filter(Boolean).join('\n')).join('\n\n');
            const err = g.some(i => USAGE[i].err);
            return `<span class="usgchip${go ? ' usggo' : ''}${err ? ' err' : ''}" title="${esc(tip)}"${go ? ` onclick="usageGo(${g[0]}, event)"` : ''}>${usageViaIc(u)}${u.kind === 'skillfile' ? ` ${esc(u.file)}` : ''}${g.length > 1 ? `<span class="usgcnt">×${g.length}</span>` : ''}</span>`;
        }).join('');
    }

    // usageSkillFiles: the files of skill nm: those read or searched (with
    // how many times, by whom, which lines) and the rest of its directory as
    // it is on disk now, dimmed; null when nothing is known about its files.
    function usageSkillFiles(nm) {
        const sk = USAGE_SKILLS.find(s => s.name === nm);
        const byFile = new Map();
        USAGE.forEach((u, i) => {
            if (u.kind !== 'skillfile' || (u.name || '?') !== nm || !usageShown(u)) return;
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
            const who = [...new Set(idx.filter(i => USAGE[i].depth > 0).map(i => USAGE[i].agent || USAGE[i].session))].join(', ');
            const lines = [...new Set(rd.map(i => USAGE[i].lines).filter(Boolean))].join(', ');
            const gone = sk && sk.files && sk.files.length && !sk.files.includes(f);
            const cls = idx.length ? '' : ' class="usgunread"';
            const go = idx.length ? ` class="usggo" onclick="usageGo(${idx[0]}, event)"` : cls;
            return `<tr${go}><td>${esc(f)}${gone ? ` <span class="usgcnt" title="${esc(tr('usage.file.gone.tip'))}">?</span>` : ''}</td><td class="num">${rd.length ? `📖×${rd.length}` : ''}</td><td class="num">${sr.length ? `<span title="${esc(tr('usage.fvia.search'))}">🔍×${sr.length}</span>` : ''}</td><td>${esc(lines)}</td><td class="usgdet">${esc(who)}</td></tr>`;
        }).join('');
        const tip = sk ? `${tr('usage.files.dir')}: ${sk.dir}` : '';
        return {
            sum: `<span class="usgfchip${nRead ? '' : ' none'}" title="${esc(tr('usage.files.read', {n: nRead, total: all.length}) + (tip ? '\n' + tip : ''))}">📄 ${nRead}/${all.length}</span>`,
            html: `<div class="usgfiles" title="${esc(tip)}">${tr('usage.files.head')}</div><table class="usgtab">${rows}</table>`
        };
    }

    // usageTable: every entry in time order
    function usageTable() {
        const th = l => `<th>${tr(l)}</th>`;
        return `<table class="usgtab full"><thead><tr>${th('usage.th.time')}${th('usage.th.kind')}${th('usage.th.name')}${th('usage.th.via')}${th('usage.th.who')}</tr></thead><tbody>${USAGE.map((u, i) => usageShown(u) ? usageRow(i, true) : '').join('')}</tbody></table>`;
    }

    // usageRow: time, how, and the subagent when it was one; the command
    // (or the file and lines) in the row's tooltip, a click opens it
    function usageRow(i, full) {
        const u = USAGE[i], go = usageTarget(u) || u.mid;
        const tip = [when(u.time), u.kind === 'skillfile' ? usageDetail(u) : '', u.detail || ''].filter(Boolean).join('\n');
        const name = full ? `<td>${USAGE_IC[u.kind] || ''} ${USAGE_KIND1[u.kind] ? USAGE_KIND1[u.kind]() : u.kind}</td><td><b>${esc(u.name || '?')}</b>${u.kind === 'skillfile' ? ` <span class="usgcnt">${esc(u.file)}</span>` : ''}${u.err ? '<span class="segerr">✕</span>' : ''}</td>`
            : u.kind === 'skillfile' ? `<td>${esc(u.file)}</td>` : (u.err ? '<td><span class="segerr">✕</span></td>' : '');
        const who = full ? `<td class="usgwho" title="${usageWhoTip(u)}">${usageWho(u)}</td>` : '';
        return `<tr title="${esc(tip)}"${go ? ` class="usggo" onclick="usageGo(${i}, event)"` : ''}><td class="num usgtm">${usageTime(u.time)}</td>${name}<td>${usageViaIc(u)}</td>${who}</tr>`;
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
            // an entry of a subagent opens its AI call there, once its calls are in
            if (!u.sub && u.mid) PENDING_POP = {sid: t, kind: 'call', val: u.mid};
            modalClose();
            selectSession(t, {reveal: true, scroll: true, push: true});
            return;
        }
        if (u.mid && CALLS.some(c => c.mid === u.mid)) {
            document.querySelector('#modal').classList.remove('ctxmode', 'anchored');
            callPick(u.mid);
        }
    }

    // usageAuto reads the usage again when the selected session or one of
    // its subagents has new activity (its newest "updated" moved), at most
    // every 5 s; refreshDetail calls it on each refresh of the page
    let USAGE_SEEN = 0, USAGE_AT = 0;
    function usageAuto() {
        if (!USAGE_OPEN || !sel || USAGE_SID !== sel) return;
        let up = 0;
        const walk = n => { if (!n) return; up = Math.max(up, n.updated || 0); (n.children || []).forEach(walk); };
        walk(find(TREE, sel));
        if (up === USAGE_SEEN) return;
        if (!USAGE_SEEN) { USAGE_SEEN = up; return; }
        if (Date.now() - USAGE_AT < 5000) return;
        USAGE_SEEN = up;
        USAGE_AT = Date.now();
        usageLoad(true);
    }

    // usageGoCall: the ↗ of one entry (skill or agent launch): its session (the open one or a
    // subagent) and the moment it happened: the tool run that read the skill
    // or the launch, not the AI call that asked for it; a slash command is the
    // human's message, so the first call after it, which carries the message.
    function usageGoCall(i, ev) {
        if (ev) { ev.preventDefault(); ev.stopPropagation(); }
        const u = USAGE[i];
        if (!u) return;
        let mid = u.mid;
        if (!mid && u.session === sel) {
            const c = CALLS.find(c => (c.time || 0) >= u.time);
            mid = c && c.mid;
        }
        if (!mid) return;
        USAGE_MARK = {sid: u.session, mid, u};
        if (u.session === sel) return usageMarkShow();
        PENDING_POP = {sid: u.session, kind: 'mark', val: mid};
        selectSession(u.session, {reveal: true, scroll: true, push: true});
    }

    // USAGE_MARK: what a go button picked: a tool run (seg, known once the
    // session's spans are in) or, without one, an AI call; its row in the
    // calls table stays selected (not opened) until another go
    let USAGE_MARK = null;

    function usageMarked(mid) {
        return !!USAGE_MARK && !USAGE_MARK.seg && USAGE_MARK.sid === sel && USAGE_MARK.mid === mid;
    }

    function usageSegMarked(x) {
        const s = USAGE_MARK && USAGE_MARK.sid === sel && USAGE_MARK.seg;
        return !!s && x.start === s.start && x.mid === s.mid && x.name === s.name && x.sub === s.sub && x.input === s.input;
    }

    // usageSegIdx: the span in SEGS entry u was recorded from, -1 when none;
    // of runs started in the same millisecond, the one naming the file or skill
    function usageSegIdx(u) {
        if (!u.mid) return -1;
        if (u.sub) return SEGS.findIndex(x => x.sub === u.sub && x.mid === u.mid);
        const at = SEGS.map((x, i) => i).filter(i => SEGS[i].kind === 'tool' && SEGS[i].mid === u.mid && SEGS[i].start === u.time);
        const word = (u.file || u.name || '').split('/').pop();
        return at.find(i => (SEGS[i].input || '').includes(word)) ?? at[0] ?? -1;
    }

    function usageMarkShow() {
        if (!USAGE_MARK || USAGE_MARK.sid !== sel) return;
        const i = usageSegIdx(USAGE_MARK.u);
        USAGE_MARK.seg = i >= 0 ? SEGS[i] : null;
        refreshCalls();
        if (i < 0) return chartGo('c:' + USAGE_MARK.mid);
        // no row for it (simple mode, a text filter): its details instead
        if (!chartGo('s:' + i)) segDlgShow(SEGS[i], i);
    }
