    // contents: refresh countdown state, language switcher, simple/split mode, theme button, static texts, update check, applyLang, autoSelect
    // a poll costs ~5 ms on the server (transcripts are tailed, not re-read) and ~10 ms here
    const REFRESH_SEC = 2;
    let refreshLeft = REFRESH_SEC;
    let treeLoading = false; // a /api/tree poll is in flight

    function buildLangSwitcher() {
        const el = document.querySelector('#langsw');
        el.title = tr('lang.title');
        el.innerHTML = I18N.LANGS.map(l =>
            `<span data-lang="${l.code}"${I18N.curLang() === l.code ? ' class="on"' : ''}>${l.label}</span>`).join('');
        el.querySelectorAll('span').forEach(b => b.addEventListener('click', () => {
            if (I18N.curLang() !== b.dataset.lang) {
                I18N.setLang(b.dataset.lang);
                applyLang();
            }
        }));
    }

    // SIMPLE: the session tree keeps only duration, context and price ($ as a
    // number, no bar), and the AI calls pane shows one row per exchange
    // (turnsTable) instead of the calls table
    let SIMPLE = false;
    try { SIMPLE = localStorage.getItem('simple') === '1'; } catch (e) { /* storage unavailable */ }

    // SPLIT: the calls pane width in % per mode (null = default), set by
    // dragging the splitter; simple mode shows the narrower exchanges table, so it starts narrower
    const SPLIT_DEF = {full: null, simple: 45};
    let SPLIT = {full: null, simple: null};
    try { Object.assign(SPLIT, JSON.parse(localStorage.getItem('split') || '{}')); } catch (e) { /* bad or no value */ }
    const splitMode = () => SIMPLE ? 'simple' : 'full';

    function applySplit() {
        const main = document.querySelector('main'), w = SPLIT[splitMode()] ?? SPLIT_DEF[splitMode()];
        if (w == null) {
            main.style.removeProperty('--detailw');
            main.style.removeProperty('--detailmin');
        } else {
            main.style.setProperty('--detailw', w + '%');
            main.style.setProperty('--detailmin', '0');
        }
    }

    function saveSplit(pct) {
        SPLIT[splitMode()] = pct;
        try { localStorage.setItem('split', JSON.stringify(SPLIT)); } catch (e) { /* storage unavailable */ }
        applySplit();
    }

    // DFOLD: the calls pane folded to a strip on the right, per mode;
    // simple mode starts folded (the tree is the main view there)
    const DFOLD = {full: false, simple: true};
    try { Object.assign(DFOLD, JSON.parse(localStorage.getItem('collapsed') || '{}')); } catch (e) { /* bad or no value */ }

    function applyCollapsed() {
        document.body.classList.toggle('dcollapsed', !!DFOLD[splitMode()]);
        document.querySelector('#railtxt').textContent = tr('detail.calls');
        document.querySelector('#detailrail').title = tr('detail.expand');
        document.querySelectorAll('.dcollapse').forEach(b => b.title = tr('detail.collapse'));
    }

    function setDetailCollapsed(v) {
        DFOLD[splitMode()] = v;
        try { localStorage.setItem('collapsed', JSON.stringify(DFOLD)); } catch (e) { /* storage unavailable */ }
        applyCollapsed();
    }

    // TREE_GROUP: the sessions tree grouped by folder, or by git repo then
    // worktree (several agents working in worktrees of one repo)
    let TREE_GROUP = 'folder';
    try { if (localStorage.getItem('treegroup') === 'worktree') TREE_GROUP = 'worktree'; } catch (e) { /* storage unavailable */ }

    function applyGroup() {
        const b = document.querySelector('#groupbtn');
        b.textContent = tr(TREE_GROUP === 'worktree' ? 'group.wt' : 'group.folder'); // the current grouping
        b.title = tr(TREE_GROUP === 'worktree' ? 'group.to.folder' : 'group.to.wt');
    }

    function toggleGroup() {
        TREE_GROUP = TREE_GROUP === 'worktree' ? 'folder' : 'worktree';
        try { localStorage.setItem('treegroup', TREE_GROUP); } catch (e) { /* storage unavailable */ }
        applyGroup();
        render();
    }

    function applySimple() {
        applyGroup();
        applySplit();
        applyCollapsed();
        document.body.classList.toggle('simple', SIMPLE);
        const b = document.querySelector('#simplebtn');
        b.textContent = tr(SIMPLE ? 'simple.simple' : 'simple.full'); // the current mode
        b.title = tr(SIMPLE ? 'simple.to.full' : 'simple.to.simple');
    }

    document.querySelector('#simplebtn').addEventListener('click', () => {
        SIMPLE = !SIMPLE;
        try { localStorage.setItem('simple', SIMPLE ? '1' : '0'); } catch (e) { /* storage unavailable */ }
        applySimple();
        refreshCalls();
        if (SIMPLE && sel) loadTurns(sel).then(ok => ok && SIMPLE && refreshCalls());
    });

    // aisdTheme lives in <head> (applied before the first paint); the page
    // script must also run without it
    // themeShown: the theme on screen (the OS one until a click picks one)
    const themeShown = () => document.documentElement.dataset.theme === 'light' ? 'light' : 'dark';

    // themeBtnSync: the button shows the theme a click switches to (sun on
    // dark, moon on light); also called by the OS theme listener in <head>
    function themeBtnSync() {
        const t = themeShown(), b = document.querySelector('#themebtn');
        b.dataset.theme = t;
        b.title = tr(t === 'light' ? 'theme.to.dark' : 'theme.to.light');
    }

    function themeToggle() {
        const next = themeShown() === 'light' ? 'dark' : 'light';
        try { localStorage.setItem('theme', next); } catch (e) { /* storage unavailable */ }
        if (typeof aisdTheme === 'function') aisdTheme(); // lives in <head>
        else document.documentElement.dataset.theme = next;
        themeBtnSync();
    }

    document.querySelector('#themebtn').addEventListener('click', themeToggle);

    function applyLangStatic() {
        document.documentElement.lang = I18N.curLang();
        document.title = tr('doc.title');
        const fb = document.querySelector('#tree-fbtn');
        fb.title = tr('filter.btn.title');
        updateFilterBtns();
        document.querySelector('#fbymark').textContent = tr('filter.by');
        document.querySelector('#treetitle').textContent = tr('tree.title');
        document.querySelector('#hlbox').title = tr('hl.title');
        document.querySelector('#hllabel').textContent = tr('filter.threshold');
        document.querySelector('#hlwarn').title = tr('hl.warn.title');
        document.querySelector('#hlcrit').title = tr('hl.crit.title');
        document.querySelector('#hlstart').title = tr('hl.start.title');
        document.querySelector('#hlstartbox').title = tr('hl.start.title');
        document.querySelector('#hlstartlabel').textContent = tr('hl.start.label');
        document.querySelector('#hlapply').title = tr('hl.apply.title');
        document.querySelector('#ctxbox').title = tr('hl.apply.title');
        document.querySelector('#ctxlabel').textContent = tr('filter.ctxsize');
        syncSpanLang();
        document.querySelector('#chkbox').title = tr('favourites.only.title');
        document.querySelector('#chklabel').title = tr('favourites.only.title');
        document.querySelector('#chklabel').textContent = tr('filter.favourites');
        document.querySelector('#version').title = tr('version.title');
        document.querySelector('#gearbtn').title = tr('gear.title');
        document.querySelector('#gearstats').textContent = tr('gear.stats');
        syncGearStats();
        document.querySelector('#gearcost').textContent = tr('gear.cost');
        document.querySelector('#gearmodels-sect').textContent = tr('gear.models');
        document.querySelector('#gearmodels').title = tr('gear.models.tip');
        document.querySelector('#gearsrc').textContent = tr('gear.sources');
        COST_FIELDS.forEach(k => document.querySelector('#lbl-' + k).textContent = tr(costKey(k)));
        COST_FIELDS.forEach(k => document.querySelector('#pr-' + k).title = tr('gear.price.ph'));
        document.querySelector('#gearreset').textContent = tr('gear.reset');
        document.querySelector('#gearformula').title = tr('gear.formula.tip');
        document.querySelector('#splitter').title = tr('splitter.title');
        document.querySelector('#expbtn').textContent = tr('exp.btn');
        document.querySelector('#expbtn').title = tr('exp.btn.title');
        document.querySelector('#exphead').textContent = tr('exp.head');
        document.querySelector('#expall').textContent = tr('exp.all');
        document.querySelector('#expnone').textContent = tr('exp.none');
        document.querySelector('#expdir').placeholder = tr('exp.dir.ph');
        document.querySelector('#expbrowse').textContent = tr('exp.browse');
        document.querySelector('#expgo').textContent = tr('exp.go');
        document.querySelector('#brhead').textContent = tr('exp.browse.head');
        document.querySelector('#brpick').textContent = tr('exp.browse.pick');
        for (const src of Object.values(DBINFO)) renderDbField(src);
        if (document.querySelector('#detailempty')) document.querySelector('#detail').innerHTML = emptyDetailHtml();
        syncAlertBtns();
        buildSoundPicker();
        buildLangSwitcher();
        themeBtnSync();
        applySimple();
        syncUpd();
    }

    // Updates: the server checks GitHub's latest release (only when asked, so
    // turning the check off sends nothing) and can install it and restart.
    const UPD_KEY = 'aisd.updcheck';
    const UPD = {on: (() => { try { return localStorage.getItem(UPD_KEY) !== '0'; } catch (e) { return true; } })(), info: null, busy: false};

    async function checkUpdate() {
        if (UPD.on) try {
            UPD.info = await (await fetch('/api/update')).json();
        } catch (e) { /* offline — try again later */ }
        syncUpd();
    }

    function syncUpd() {
        const b = document.querySelector('#updbtn'), i = UPD.info;
        document.querySelector('#updon').checked = UPD.on;
        document.querySelector('#updonlbl').textContent = tr('upd.check');
        document.querySelector('#updchk').title = tr('upd.check.title');
        b.hidden = !UPD.on || !i || !i.newer;
        if (b.hidden) return;
        b.disabled = UPD.busy;
        b.textContent = UPD.busy ? tr('upd.busy') : tr('upd.btn', {v: i.latest});
        b.title = i.canAuto ? tr('upd.title', {v: i.latest}) : i.hint === 'plugin' ? tr('upd.plugin')
            : i.hint ? tr('upd.cmd', {cmd: i.hint}) : tr('upd.page');
    }

    document.querySelector('#updon').addEventListener('change', e => {
        UPD.on = e.target.checked;
        try { localStorage.setItem(UPD_KEY, UPD.on ? '1' : '0'); } catch (err) { /* ignore */ }
        checkUpdate();
    });

    document.querySelector('#updbtn').addEventListener('click', async () => {
        const i = UPD.info;
        if (!i) return;
        if (!i.canAuto) {
            if (i.hint === 'plugin') return alert(tr('upd.plugin'));
            if (i.hint) {
                try { await navigator.clipboard.writeText(i.hint); } catch (e) { /* ignore */ }
                return alert(tr('upd.cmd', {cmd: i.hint}));
            }
            return void window.open(i.page, '_blank');
        }
        if (!confirm(tr('upd.confirm', {v: i.latest}))) return;
        UPD.busy = true;
        syncUpd();
        try {
            const r = await fetch('/api/update/install', {method: 'POST', headers: {'X-Dashboard': '1'}});
            const j = await r.json().catch(() => ({}));
            if (!r.ok) throw new Error(j.error || r.statusText);
        } catch (e) {
            UPD.busy = false;
            syncUpd();
            return alert(tr('upd.failed', {err: e.message}));
        }
        // the server restarts on the same port: reload once the new version answers
        const t0 = Date.now();
        (async function wait() {
            try {
                const j = await (await fetch('/api/update?' + Date.now())).json();
                if (j.current === i.latest) return location.reload();
            } catch (e) { /* restarting */ }
            if (Date.now() - t0 < 120000) setTimeout(wait, 1000);
            else location.reload();
        })();
    });

    checkUpdate();
    setInterval(checkUpdate, 6 * 3600 * 1000);

    function applyLang() {
        applyLangStatic();
        render();
        if (sel) pick(sel);
        if (curCall >= 0) showCall(curCall);
        if (fmodalKind === 'tree') openTreeFilter();
        else if (fmodalKind === 'call') openCallFilter();
    }

    // nothing in the URL: open the most recently updated active session, else the most recent one
    function autoSelect() {
        const all = [];
        (function walk(ns) {
            for (const n of ns) {
                if (SHOWN_IDS.has(n.id)) all.push(n);
                walk(n.children);
            }
        })(TREE);
        const best = (list) => list.reduce((a, b) => (!a || (b.updated || 0) > (a.updated || 0) ? b : a), null);
        const n = best(all.filter(x => x.active)) || best(all);
        if (n) selectSession(n.id, {reveal: true, scroll: true});
    }
