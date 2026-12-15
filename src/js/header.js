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

    // SPLIT: the calls pane width in % (null = default), set by dragging the
    // splitter. One value for both modes, so switching full / simple does not
    // move the border; an old stored per-mode value {full, simple} keeps its full-mode width.
    let SPLIT = null;
    try {
        const v = JSON.parse(localStorage.getItem('split') || 'null');
        SPLIT = typeof v === 'number' ? v : v && typeof v.full === 'number' ? v.full : null;
    } catch (e) { /* bad or no value */ }

    function applySplit() {
        const main = document.querySelector('main'), w = SPLIT;
        if (w == null) {
            main.style.removeProperty('--detailw');
            main.style.removeProperty('--detailmin');
        } else {
            main.style.setProperty('--detailw', w + '%');
            main.style.setProperty('--detailmin', '0');
        }
    }

    function saveSplit(pct) {
        SPLIT = pct;
        try { localStorage.setItem('split', JSON.stringify(SPLIT)); } catch (e) { /* storage unavailable */ }
        applySplit();
    }

    // DFOLD: the calls pane folded to a strip on the right. One value for both
    // modes, so switching full / simple does not open or fold the pane. An old
    // stored per-mode value {full, simple} keeps its full-mode state.
    let DFOLD = false;
    try {
        const v = JSON.parse(localStorage.getItem('collapsed') || 'false');
        DFOLD = typeof v === 'boolean' ? v : !!(v && v.full);
    } catch (e) { /* bad or no value */ }

    function applyCollapsed() {
        document.body.classList.toggle('dcollapsed', DFOLD);
        document.querySelector('#railtxt').textContent = tr('detail.calls');
        document.querySelector('#detailrail').title = tr('detail.expand');
        document.querySelectorAll('.dcollapse').forEach(b => b.title = tr('detail.collapse'));
    }

    // anchorTo opens a dialog next to the side-strip button that opened it, like
    // the strip menus, instead of in the middle of the screen: to the right of
    // a button in the left strip, to the left of one in the right strip, top
    // aligned with the button and kept inside the window.
    function anchorTo(ovl, box, btn) {
        ovl.classList.add('anchored');
        box.style.left = box.style.right = '';
        if (!btn) return;
        const r = btn.getBoundingClientRect();
        if (r.left < innerWidth / 2) box.style.left = (r.right + 6) + 'px';
        else box.style.right = (innerWidth - r.left + 6) + 'px';
        box.style.top = Math.max(8, Math.min(r.top, innerHeight - box.offsetHeight - 8)) + 'px';
    }

    function setDetailCollapsed(v) {
        DFOLD = !!v;
        try { localStorage.setItem('collapsed', JSON.stringify(DFOLD)); } catch (e) { /* storage unavailable */ }
        applyCollapsed();
    }

    function applySimple() {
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
        updateFilterBtns();
        document.querySelector('#fddbtn').title = tr('filter.menu.title');
        document.querySelector('#treetitle').textContent = tr('tree.title');
        syncTaskView();
        document.querySelector('#treetitle').title = tr('tree.th.session.tip');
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
        document.querySelector('#hddbtn').title = tr('hl.menu');
        document.querySelector('#hlhead').textContent = tr('hl.menu.head');
        document.querySelector('#fddhead').textContent = tr('filter.menu.head');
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
        if (!document.querySelector('#grp-filter').hidden) fillTreeExtra();
        if (fmodalKind === 'call') openCallFilter();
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
