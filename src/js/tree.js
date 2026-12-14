    // contents: session tree: sorting, render, node rows, expand/collapse, human/bot icons
    function maxDepth(ns) {
        let d = 0;
        for (const x of ns) d = Math.max(d, 1 + maxDepth(x.children));
        return d
    }

    function setSort(k) {
        if (sortKey !== k) {
            sortKey = k;
            sortAsc = false;
        } else if (!sortAsc) {
            sortAsc = true;
        } else {
            sortKey = null;
            sortAsc = false;
        }
        render();
    }

    function sortVal(s) {
        return sortKey === 'dur' ? s.dur : sortKey === 'ctx' ? (s.maxctx || 0)
            : sortKey === 'time' ? (s.created || 0)
            : sortKey === 'money' ? costNode(s)
            : tokEqOf(s.subtree);
    }

    function sorted(ns) {
        return sortKey ? [...ns].sort((a, b) => sortAsc ? sortVal(a) - sortVal(b) : sortVal(b) - sortVal(a)) : ns;
    }

    // Shared timeline anchor: one Date.now() per render pass so every EKG row
    // maps beat timestamps onto the identical time axis — spikes line up
    // vertically across sessions, making start order obvious.
    let NOW = 0, SPAN_TREE = [];
    let SHOWN_IDS = new Set(); // ids of the sessions the last render put in the tree
    let SHOWN_ROOTS = []; // top-level sessions the last render showed, in display order (the export list)

    function render() {
        if (document.querySelector('#tree .rninput')) return; // keep an in-progress rename alive across auto-refresh
        NOW = Date.now();
        PTIP = pricesTip();
        ACT_TIPS = [];
        resolveSpan(NOW);
        let h = '';
        // the timeline histogram shows what the non-time filters leave
        const filtered = TREE.filter(s => matches(s)
            && (!hotFilterActive() || treeHotVisible(s, HOT.warn, HOT.crit))
            && (!CHK.only || treeCheckedVisible(s, CHK.marked)));
        const roots = sorted(filtered.filter(s => treeSpanVisible(s, SPAN.from, SPAN.to, NOW)));
        const HEARTS = heartSizes(roots);
        let mc = 0, mt = 0, mm = 0, md = 0;
        (function scan(ns) {
            for (const x of ns) {
                if (x.maxctx > mc) mc = x.maxctx;
                if (x.dur > md) md = x.dur;
                const te = tokEqOf(x.subtree), mo = costNode(x);
                if (te > mt) mt = te;
                if (mo > mm) mm = mo;
                scan(x.children);
            }
        })(roots);
        VMAX = {ctx: mc, tok: mt, money: mm, dur: md};
        const th = (k, lbl, tip) => `<span class="val${k === 'time' ? ' v-idx' : k === 'dur' ? ' v-dur' : k === 'ctx' ? ' v-ctx' : k === 'tok' ? ' v-tok' : k === 'money' ? ' v-money' : ''} th${sortKey === k ? ' active' + (sortAsc ? ' asc' : '') : ''}" title="${tip}" onclick="setSort('${k}')"><span class="thl">${lbl}</span></span>`;
        const thc = (cls, lbl, tip) => `<span class="thc ${cls}" title="${esc(tip)}">${lbl}</span>`;
        h += `<div class="thead"><span class="chkcol"></span><span class="hlead"></span>${th('time', tr('tree.th.time'), tr('tree.th.time.tip'))}${thc('grow', tr('tree.th.session'), tr('tree.th.session.tip'))}${thc('thmodel', tr('tree.th.model'), tr('tree.th.model.tip'))}<span class="vals">${th('dur', tr('tree.th.dur'), tr('tree.th.dur.tip'))}${th('ctx', tr('tree.th.ctx'), tr('tree.th.ctx.tip'))}${th('tok', tr('tree.th.spent'), tr('tree.th.spent.tip'))}${th('money', tr('tree.th.money'), tr('tree.th.money.tip'))}</span></div>`;
        let groups = 0;
        SHOWN = {roots: 0, total: TREE.length};
        SHOWN_IDS = new Set();
        SHOWN_ROOTS = [];
        const groupLine = (cls, label, vis) => {
            const tot = vis.reduce((a, s) => ({tok: a.tok + tokEqOf(s.subtree), money: a.money + costNode(s)}), {tok: 0, money: 0});
            return `<div class="${cls}">${label} — ${tr('tree.sessions', {n: vis.length})} · ${tr('tree.project.spent', {spent: fmt(tot.tok), money: fmtMoney(tot.money)})}</div>`;
        };
        const list = vis => {
            let u = '<ul>';
            for (const s of vis) {
                SHOWN_ROOTS.push(s);
                u += node(s, 1, HEARTS);
            }
            return u + '</ul>';
        };
        const byWt = TREE_GROUP === 'worktree';
        for (const [dirName, sessions] of docmap(roots, byWt)) {
            const vis = sessions.filter(matches);
            if (!vis.length) continue;
            groups++;
            SHOWN.roots += vis.length;
            h += groupLine('project', esc(dirName), vis);
            if (!byWt || !vis[0].repo) {
                h += list(vis);
                continue;
            }
            // one sub-group per worktree of the repo: the main one first
            const wts = new Map();
            for (const s of vis) {
                const k = s.wt || s.dir;
                if (!wts.has(k)) wts.set(k, []);
                wts.get(k).push(s);
            }
            const keys = [...wts.keys()].sort((a, b) => (a === dirName ? -1 : b === dirName ? 1 : 0));
            for (const k of keys) {
                const ss = wts.get(k), br = ss[0].branch || '?';
                const where = k === dirName ? tr('tree.wt.main') : k.startsWith(dirName + '/') ? k.slice(dirName.length + 1) : k;
                h += groupLine('project wtgroup', `<span class="wtbr">⎇ ${esc(br)}</span> <span class="wtpath">${esc(where)}</span>`, ss);
                h += list(ss);
            }
        }
        if (!groups) h += `<div class="empty">${tr('tree.empty')}</div>`;
        setHtml(document.querySelector('#tree'), h);
        for (const [id, tip] of ACT_TIPS) {
            const el = document.querySelector(`#tree .node[data-id="${CSS.escape(id)}"] > .ttl`);
            if (el && el.title !== tip) el.title = tip;
        }
        updateFilterCount();
        syncGearStats();
        SPAN_TREE = filtered;
        renderSpan(filtered);
        // the selected session is gone or hidden by a filter: its calls would show stale, unrelated data
        if (sel && load.done && !SHOWN_IDS.has(sel)) clearSel();
    }

    function syncGearStats() {
        const el = document.querySelector('#statrows');
        if (!el) return;
        const allTok = TREE.reduce((a, s) => a + tokEqOf(s.subtree), 0);
        const allMoney = TREE.reduce((a, s) => a + costNode(s), 0);
        el.textContent = tr('stats.rows', {n: TREE.length, spent: fmt(allTok), money: fmtMoney(allMoney)});
    }

    const DEFAULT_AGENT = 'build';

    // The period filters roots only: once a session is shown, its whole
    // subagent tree stays visible, including subagents outside the period.
    // favIn: an ancestor is a favourite, so the whole subtree stays visible —
    // including subagents spawned after the star was set (not in CHK.marked).
    function node(s, depth, HEARTS, favIn) {
        SHOWN_IDS.add(s.id);
        const t = s.subtree;
        const fav = favIn || CHK.marked.has(s.id);
        const kids = sorted(s.children).filter(k =>
            (!hotFilterActive() || treeHotVisible(k, HOT.warn, HOT.crit))
            && (!CHK.only || fav || treeCheckedVisible(k, CHK.marked)));
        const hasSub = kids.length > 0;
        const spent = tokEqOf(t);
        const hasKids = s.children.length > 0;
        const own = tokEqOf(s);
        const money = costNode(s);
        const ownMoney = costOf(s);
        const durPct = VMAX.dur && s.dur > 0 ? Math.max(2, s.dur / VMAX.dur * 100) : 0;
        const ctxPct = VMAX.ctx && s.maxctx ? Math.max(2, s.maxctx / VMAX.ctx * 100) : 0;
        const tokPct = VMAX.tok && spent ? Math.max(2, spent / VMAX.tok * 100) : 0;
        const monPct = VMAX.money && money ? Math.max(2, money / VMAX.money * 100) : 0;
        const totalOwnTip = tr('node.totalown.tip') + ' · ';
        const spentTip = totalOwnTip + tr('node.spent.tip') + ' · ' + PTIP;
        const moneyTip = totalOwnTip + tr('node.money.tip') + ' · ' + PTIP;
        const open = COLLAPSED.has(s.id) ? false : EXPANDED.has(s.id) ? true : (depth < 2 || hasSub && kids.length <= 6);
        const heartNow = NOW || Date.now();
        const [ew0, ew1] = ecgWindow(heartNow), ecgO = {win: Math.max(1, ew1 - ew0)};
        let heart = '';
        if ((s.active && ew1 === heartNow) || (s.updated >= ew0 && (s.created || 0) <= ew1)) {
            const ec = ecgSpans(s.beats, ew1, ecgO);
            heart = `<svg class="ttlbg" viewBox="0 0 34 20" preserveAspectRatio="none" aria-hidden="true"><path class="trace" d="${ecgPointsOf(ec)}"/><path class="rise" d="${ecgRisesOf(ec)}"/></svg>`;
        }
        if (s.active) ACT_TIPS.push([s.id, `${s.title} · ${tr('node.active.tip')} · ${tr('node.active.updated', {ago: dur(heartNow - s.updated)})}`]);
        const hl = hotLevel(s.maxctx, HOT.warn, HOT.crit);
        const at = nodeAttn(s, open);
        const atCls = at && at.kind ? ` attn attn-${at.kind}` : '';
        const atTip = at && at.kind ? tr(at.own ? ATTN_TIP[at.own] : 'node.attn.inside') : '';
            const hasAgent = s.agent && s.agent !== DEFAULT_AGENT;
        let h = `<li><div class="node${depth === 1 ? ' root' : ''}${hl ? ' ' + hl : ''}${sel === s.id ? ' sel' : ''}${atCls}" data-id="${s.id}"${atTip ? ` title="${esc(atTip)}"` : ''}>${startOver(s.startctx) ? startBar(s.startctx) : ''}
    ${depth === 1 ? `<span class="star${CHK.marked.has(s.id) ? ' on' : ''}" data-id="${esc(s.id)}" onclick="chkToggle(event)" title="${esc(tr('favourites.title'))}">${CHK.marked.has(s.id) ? '★' : '☆'}</span>` : '<span class="chkcol"></span>'}
    <span class="val v-idx" title="${when(s.created)}">${ORDER.get(s.id) || '·'}</span>
    <span class="tgl${hasSub ? ' on' : ''}"${hasSub ? ` title="${esc(tr('node.toggle.tip'))}"` : ''}>${hasSub ? (open ? '−' : '+') : ''}</span>
    <span class="ttl" title="${esc(s.title)}">${heart}${SNAME[s.id] ? `<span class="rnmark" title="${esc(tr('rename.mark'))}">📝</span>` : ''}${depth === 1 ? provIcon(s.prov) : ''}<span class="tname">${esc(SNAME[s.id] || (hasAgent ? displayTitle(s.title, s.agent) : s.title))}</span><span class="rnbtn" data-id="${esc(s.id)}" onclick="renameSession(event)" title="${esc(tr('rename.title'))}">✎</span></span>
    ${s.model ? `<span class="badge">${esc(modelName(s.model))}</span>` : ''}
    <span class="vals"><span class="val v-dur" title="${tr('node.dur.tip', { active: dur(s.dur), total: dur(s.dur + (s.wait || 0)), wait: dur(s.wait || 0) })}">${s.dur < 0 ? '' : `<span class="vbar dur"><span style="width:${durPct}%"></span></span>${dur(s.dur)}`}</span><span class="val v-ctx" title="${tr('node.ctx.tip')}">${s.maxctx ? `<span class="vbar"><span style="width:${ctxPct}%"></span></span><span class="ctxsize">${fmt(s.maxctx)}</span>` : ''}</span></span><span class="val v-tok" title="${spentTip}"><span class="vbar amber"><span style="width:${spent ? tokPct : 0}%"></span></span><b>${fmt(spent)}</b>${hasKids ? `<span class="own-part">(${fmt(own)})</span>` : ''}</span><span class="val v-money" title="${moneyTip}"><span class="vbar green"><span style="width:${money ? monPct : 0}%"></span></span><b>${fmtMoney(money)}</b>${hasKids ? `<span class="own-part">(${fmtMoney(ownMoney)})</span>` : ''}</span></span></div>`;
        if (hasSub) h += `<ul style="display:${open ? '' : 'none'}">${kids.map(k => node(k, depth + 1, HEARTS, fav)).join('')}</ul>`;
        return h + '</li>';
    }

    // docmap groups the roots by folder, or by git repo (the main worktree's
    // folder; sessions outside git keep their folder) when byRepo
    function docmap(list, byRepo) {
        const g = new Map();
        for (const s of list) {
            const k = (byRepo && s.repo) || s.dir || tr('tree.unknown_dir');
            if (!g.has(k)) g.set(k, []);
            g.get(k).push(s);
        }
        return [...g.entries()];
    }

    function toggleNode(nd) {
        const li = nd.closest('li');
        const ul = li.querySelector(':scope > ul');
        if (!ul) return;
        const id = nd.dataset.id;
        const tgl = nd.querySelector(':scope > .tgl');
        if (tgl) tgl.textContent = ul.style.display === 'none' ? '−' : '+';
        if (ul.style.display === 'none') {
            ul.style.display = '';
            EXPANDED.add(id);
            COLLAPSED.delete(id);
        } else {
            ul.style.display = 'none';
            COLLAPSED.add(id);
            EXPANDED.delete(id);
        }
    }

    const HUM_IC = {text: 'hum-text', question: 'hum-question', approval: 'hum-approval', image: 'hum-image', agent: 'hum-agent'};
    // isHuman: hu set by the human (not a message from another agent)
    const isHuman = hu => !!hu && hu !== 'agent';

    function humIcon(kind) {
        return `<svg class="human-ic" width="16" height="16" viewBox="0 0 24 24" aria-hidden="true"><use href="#${HUM_IC[kind] || 'hum-text'}"/></svg>`;
    }

    function botIcon() {
        return `<svg class="human-ic" width="16" height="16" viewBox="0 0 24 24" aria-hidden="true"><use href="#ai-bot"/></svg>`;
    }

    function askIcon() {
        return `<svg class="human-ic" width="16" height="16" viewBox="0 0 24 24" aria-hidden="true"><use href="#ai-ask"/></svg>`;
    }

    function humTip(kind) {
        switch (kind) {
            case 'question': return tr('calls.hum.question.tip');
            case 'approval': return tr('calls.hum.approval.tip');
            case 'image': return tr('calls.hum.image.tip');
            case 'agent': return tr('calls.hum.agent.tip');
            default: return tr('calls.hum.text.tip');
        }
    }
