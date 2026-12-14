    // contents: prices tooltip, filter/highlight/span/favourite state, settings load/save, filter matching, filter buttons and counts, project picker
    const COST_FIELDS = ['in', 'out', 'reason', 'cw', 'cr'];
    const costKey = k => 'cost.' + k;
    const pricesTip = () => COST_FIELDS.map(k => `${tr(costKey(k))}: $${COST[k].price}/1M${COST[k].on ? '' : ' ✕'}`).join(' · ');
    // per-render caches: the prices tip is identical for every node, and the
    // "updated X ago" titles are applied after the HTML write so a ticking ago
    // alone never forces a tree rebuild
    let PTIP = '', ACT_TIPS = [];

    const newTreeFilter = () => ({
        text: '', models: new Set(), providers: new Set(), dirs: new Set(), dirsOff: false,
        numMin: null, numMax: null,
        ctxMin: null, ctxMax: null, spentMin: null, spentMax: null, durMin: null, durMax: null
    });
    const newCallFilter = () => ({
        text: '', numMin: null, numMax: null, ctxMin: null, ctxMax: null, deltaMin: null, deltaMax: null,
        outMin: null, outMax: null, reasonMin: null, reasonMax: null, inMin: null, inMax: null, crMin: null, crMax: null
    });
    let treeFilter = newTreeFilter(), callFilter = newCallFilter();
    // start: k tokens of the first call's context above which a session gets
    // the hazard stripe (null/0 = off); apply filters by warn/crit only
    const HOT_DEF = {warn: 100, crit: 120, start: 50, apply: false};
    let HOT = Object.assign({}, HOT_DEF);
    // Timeline period [from, to) in ms: a preset (period.js SPAN_LIVE / SPAN_CAL),
    // re-resolved on every render so a live range follows now and "today"
    // stays today after midnight, or a fixed custom range (preset null).
    let SPAN = { preset: 'h24', from: 0, to: 0 };
    let CHK = { only: false, marked: new Set() };
    let SNAME = {}; // local session names: id -> text (replaces the title in the UI)
    let CSORT = {key: null, asc: false}; // AI calls table sort; key null = chronological

    const SET_KEY = 'ttree-settings';

    function saveSettings() {
        if (typeof localStorage === 'undefined') return;
        try {
            const tree = Object.assign({}, treeFilter, {
                models: [...treeFilter.models], providers: [...treeFilter.providers], dirs: [...treeFilter.dirs]
            });
            localStorage.setItem(SET_KEY, JSON.stringify({v: 2, tree, call: callFilter, hot: HOT, span: SPAN,
                chk: {only: CHK.only, marked: [...CHK.marked]}, names: SNAME, cost: COST, mcost: MCOST, segc: SEG_COLLAPSED, segmin: SEG_MIN, charts: CHARTS_ON, csort: CSORT}));
        } catch (e) { /* storage unavailable — ignore */ }
    }

    function mergeCost(saved) {
        const c = JSON.parse(JSON.stringify(COST_DEF));
        for (const k of COST_FIELDS) {
            const f = saved && saved[k];
            if (f && typeof f.on === 'boolean' && typeof f.price === 'number' && Number.isFinite(f.price)) {
                c[k] = {on: f.on, price: f.price};
            }
        }
        return c;
    }

    function mergeMCost(saved) {
        const out = {};
        if (!saved || typeof saved !== 'object') return out;
        for (const m of Object.keys(saved)) {
            const f = saved[m];
            if (!f || typeof f !== 'object') continue;
            const clean = {};
            for (const k of COST_FIELDS) {
                if (typeof f[k] === 'number' && Number.isFinite(f[k])) clean[k] = f[k];
            }
            if (Object.keys(clean).length) out[m] = clean;
        }
        return out;
    }

    function loadSettings() {
        if (typeof localStorage === 'undefined') return;
        let s;
        try { s = JSON.parse(localStorage.getItem(SET_KEY)); } catch (e) { return; }
        if (!s || (s.v !== 1 && s.v !== 2)) return;
        try {
            if (s.tree) treeFilter = Object.assign(newTreeFilter(), s.tree,
                {models: new Set(s.tree.models || []), providers: new Set(s.tree.providers || []), dirs: new Set(s.tree.dirs || [])});
            if (s.call) callFilter = Object.assign(newCallFilter(), s.call);
            if (s.hot) HOT = Object.assign({}, HOT_DEF, s.hot);
            // the old day/week scale and "recent" (rec) settings are not read
            const sp = s.span;
            if (sp && spanPresetFollows(sp.preset)) SPAN = {preset: sp.preset, from: 0, to: 0};
            // an old stored yesterday / last week: fixed at the day / week it is now
            else if (sp && spanPresetKnown(sp.preset)) SPAN = spanOf(...presetRange(sp.preset, Date.now()), Date.now());
            else if (sp && sp.preset === null && Number.isFinite(sp.from) && Number.isFinite(sp.to) && sp.from < sp.to)
                SPAN = {preset: null, from: Math.max(sp.from, sp.to - SPAN_MAX), to: sp.to};
            SEG_COLLAPSED = s.segc === true;
            CHARTS_ON = s.charts === true;
            if (s.segmin && typeof s.segmin.sec === 'number') SEG_MIN = {on: s.segmin.on !== false, sec: s.segmin.sec};
            if (s.csort && typeof s.csort.key === 'string') CSORT = {key: s.csort.key, asc: !!s.csort.asc};
            if (s.chk) CHK = Object.assign({only: false, marked: new Set(s.chk.marked || [])}, {only: !!s.chk.only});
            if (s.names && typeof s.names === 'object') {
                SNAME = {};
                for (const k of Object.keys(s.names)) if (typeof s.names[k] === 'string' && s.names[k]) SNAME[k] = s.names[k];
            }
            if (s.cost) Object.assign(COST, mergeCost(s.cost));
            MCOST = mergeMCost(s.mcost);
            document.querySelector('#hlwarn').value = HOT.warn ?? '';
            document.querySelector('#hlcrit').value = HOT.crit ?? '';
            document.querySelector('#hlstart').value = HOT.start ?? '';
            document.querySelector('#hlapply').checked = !!HOT.apply;
            syncFav();
        } catch (e) { /* corrupt — keep defaults */ }
    }

    function hotFilterActive() {
        return HOT.apply && (HOT.warn != null || HOT.crit != null);
    }

    function matches(s) {
        return treeVisible(s, treeFilter);
    }

    function treeFilterActive() {
        const f = treeFilter;
        return !!(f.text || f.models.size || f.providers.size || f.numMin != null || f.numMax != null
            || f.ctxMin != null || f.ctxMax != null || f.spentMin != null || f.spentMax != null || f.durMin != null || f.durMax != null);
    }

    function callFilterActive() {
        return Object.entries(callFilter).some(([k, v]) => k === 'text' ? !!v : v != null);
    }

    function updateFilterBtns() {
        const mb = document.querySelector('#fddbtn');
        const mn = treeFilterCount(treeFilter) + (hotFilterActive() ? 1 : 0) + (CHK.only ? 1 : 0);
        mb.classList.toggle('on', mn > 0);
        mb.innerHTML = '<svg class="ficon" viewBox="0 0 16 16" aria-hidden="true"><path d="M2 3h12l-4.6 5.4V13l-2.8-1.4V8.4z" fill="currentColor"/></svg>' + (mn ? '<b>' + mn + '</b>' : '');
        const cb = document.querySelector('#call-fbtn');
        if (cb) {
            const cn = callFilterCount(callFilter);
            cb.classList.toggle('on', cn > 0);
            cb.innerHTML = '<svg class="ficon" viewBox="0 0 16 16" aria-hidden="true"><path d="M2 3h12l-4.6 5.4V13l-2.8-1.4V8.4z" fill="currentColor"/></svg>' + (cn ? '<b>' + cn + '</b>' : '');
        }
        updateFilterCount();
    }

    let SHOWN = {roots: 0, total: 0};

    const shortDir = d => d.split('/').filter(Boolean).slice(-2).join('/') || d;

    function refreshProjSel() {
        syncNameSel();
        const menu = document.querySelector('#projmenu');
        if (!menu) return;
        const sel = treeFilter.dirs;
        const last = new Map();
        (function walk(ns) {
            for (const n of ns) {
                const d = nodeDir(n);
                last.set(d, Math.max(last.get(d) || 0, n.updated || 0));
                walk(n.children);
            }
        })(TREE);
        const vals = [...last.keys()].sort((a, b) => last.get(b) - last.get(a) || a.localeCompare(b));
        sel.forEach(v => vals.includes(v) || vals.push(v));
        const q = document.querySelector('#projsearch').value.trim().toLowerCase();
        const shown = q ? vals.filter(v => v.toLowerCase().includes(q)) : vals;
        document.querySelector('#projsearch').placeholder = tr('filter.project.search');
        document.querySelector('#projlist').innerHTML = !shown.length ? `<div class="projnone">${esc(tr('filter.project.none'))}</div>` : shown.map(v => `<label title="${esc(v)}"><input type="checkbox" value="${esc(v)}"${sel.has(v) ? ' checked' : ''}>${esc(q && !shortDir(v).toLowerCase().includes(q) ? v : shortDir(v))}</label>`).join('');
        const btn = document.querySelector('#projbtn');
        btn.textContent = tr('filter.project.n', {n: sel.size});
        btn.title = tr('fmod.folder');
        btn.classList.toggle('on', sel.size > 0 && !treeFilter.dirsOff);
        const on = document.querySelector('#projon');
        on.checked = !treeFilter.dirsOff;
        on.title = tr('filter.project.on');
        document.querySelector('#ctxbox').classList.toggle('on', !!HOT.apply);
    }

    function syncNameSel() {
        const el = document.querySelector('#namesel');
        if (document.activeElement !== el) el.value = treeFilter.text;
        el.classList.toggle('on', !!treeFilter.text);
        el.placeholder = tr('filter.name.ph');
        el.title = tr('ftree.text.ph');
    }

    document.querySelector('#namesel').addEventListener('input', e => {
        treeFilter.text = e.target.value;
        applyTreeFilter();
    });

    document.querySelector('#projon').addEventListener('change', e => {
        treeFilter.dirsOff = !e.target.checked;
        applyTreeFilter();
    });

    document.querySelector('#projbtn').addEventListener('click', () => {
        const open = document.querySelector('#projdd').classList.toggle('open');
        if (open) document.querySelector('#projsearch').focus();
    });
    document.querySelector('#projsearch').addEventListener('input', refreshProjSel);
    document.querySelector('#projmenu').addEventListener('change', e => {
        if (e.target.type !== 'checkbox') return;
        const v = e.target.value;
        e.target.checked ? treeFilter.dirs.add(v) : treeFilter.dirs.delete(v);
        applyTreeFilter();
    });
    document.addEventListener('click', e => {
        if (e.target.closest('#projdd')) return;
        document.querySelector('#projdd').classList.remove('open');
        const q = document.querySelector('#projsearch');
        if (q.value) {
            q.value = '';
            refreshProjSel();
        }
    });

    function updateFilterCount() {
        refreshProjSel();
        const el = document.querySelector('#fcount');
        const tc = document.querySelector('#ftcount');
        if (tc) tc.textContent = tr('ftree.count', {n: SHOWN.roots, total: SHOWN.total});
        if (!el) return;
        el.textContent = fmodalKind === 'tree'
            ? tr('ftree.count', {n: SHOWN.roots, total: SHOWN.total})
            : tr('fcall.count', {n: VISIBLE.length, total: CALLS.length});
    }

    // Two menus in the tree's column-header row: the session filters and the
    // highlight thresholds. A button opens its menu (and closes the other); a
    // click outside or Escape closes it.
    const DDS = {fdd: ['#fddbtn', '#grp-filter', '#namesel'], hdd: ['#hddbtn', '#hlmenu', '#hlwarn']};

    function ddOpen(key, on) {
        const [btn, menu, focus] = DDS[key], m = document.querySelector(menu);
        if (m.hidden === !on) return;
        m.hidden = !on;
        document.querySelector(btn).setAttribute('aria-expanded', on ? 'true' : 'false');
        if (on && key === 'fdd') fillTreeExtra();
        if (on) document.querySelector(focus).focus();
    }

    for (const key of Object.keys(DDS)) document.querySelector(DDS[key][0]).addEventListener('click', () => {
        const open = document.querySelector(DDS[key][1]).hidden;
        for (const k of Object.keys(DDS)) ddOpen(k, open && k === key);
    });
    document.addEventListener('click', e => {
        if (!e.target.isConnected) return;
        for (const k of Object.keys(DDS)) if (!e.target.closest('#' + k)) ddOpen(k, false);
    });
    document.addEventListener('keydown', e => {
        if (e.key === 'Escape') for (const k of Object.keys(DDS)) ddOpen(k, false);
    });
