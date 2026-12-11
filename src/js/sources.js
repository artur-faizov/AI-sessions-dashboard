    // contents: data sources panel: per-provider on/off, data path edit/browse, row counts and status
    // ---- data sources (settings panel, bottom) ----
    // Every provider serves the tree at once. Each gets a row in the settings
    // panel: on/off, its data path (the autodetected default dimmed), edit /
    // Browse… / reset, and whether its data was found. Picked paths and
    // switched-off providers live on the server; the browser remembers them
    // and re-applies them on the next launch.
    const DB_STORE_KEY = 'db.path', DB_OFF_KEY = 'db.off';
    let DBINFO = {}; // provider -> its last /api/db source
    let dbProvs = null; // providers the rendered rows belong to

    // opencode keeps the historic key; other providers get their own
    const dbKey = prov => prov && prov !== 'opencode' ? DB_STORE_KEY + '.' + prov : DB_STORE_KEY;

    function lsGet(k) {
        if (typeof localStorage === 'undefined') return null;
        try { return localStorage.getItem(k); } catch (e) { return null; }
    }

    function lsSet(k, v) {
        if (typeof localStorage === 'undefined') return;
        try {
            if (v === null) localStorage.removeItem(k);
            else localStorage.setItem(k, v);
        } catch (e) { }
    }

    const lsGetDb = prov => lsGet(dbKey(prov));
    const lsSetDb = (prov, v) => lsSet(dbKey(prov), v);

    function lsGetOff() {
        try { const v = JSON.parse(lsGet(DB_OFF_KEY) || '[]'); return Array.isArray(v) ? v : []; } catch (e) { return []; }
    }

    function lsSetOff(prov, off) {
        const s = new Set(lsGetOff());
        if (off) s.add(prov); else s.delete(prov);
        lsSet(DB_OFF_KEY, s.size ? JSON.stringify([...s]) : null);
    }

    async function fetchDbInfo() {
        try {
            const r = await fetch('/api/db');
            const j = r.ok ? await r.json() : null;
            return j && Array.isArray(j.sources) ? j.sources : null;
        } catch (e) { return null; }
    }

    const PROV_ICONS = new Set(['claude', 'codex', 'copilot', 'opencode', 'folder']);
    const provLabel = n => ({claude: tr('prov.claude'), codex: tr('prov.codex'), copilot: tr('prov.copilot'),
        opencode: tr('prov.opencode'), folder: tr('prov.folder')})[n] || n;

    // provIcon is the small mark of the provider serving a session (empty when unknown).
    // A CSS background shares one cached decoded image across tree rebuilds;
    // fresh <img> elements each trigger an async decode and a full re-render.
    function provIcon(p) {
        if (!p) return '';
        const tip = esc(provLabel(p));
        return PROV_ICONS.has(p)
            ? `<span class="provic" role="img" aria-label="${tip}" title="${tip}" style="background-image:url('/icons/${esc(p)}.svg')"></span>`
            : `<span class="provic provltr" title="${tip}">${esc(p.slice(0, 1))}</span>`;
    }

    async function postDb(body) {
        try {
            const r = await fetch('/api/db', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify(body)
            });
            return await r.json();
        } catch (e) { return { ok: false, error: String(e) }; }
    }
    const postDbPath = (prov, path) => postDb({provider: prov, path});

    const dbEl = (part, prov) => document.querySelector(`#${part}-${prov}`);

    function dbWrapHtml(prov) {
        const p = esc(prov);
        return `<div id="dbwrap-${p}" class="dbwrap"><input type="checkbox" id="dbon-${p}" class="dbon">${provIcon(prov)}<span class="dbprov">${esc(provLabel(prov))}</span><span id="dbpath-${p}" class="dbpath"></span><span id="dbstat-${p}" class="dbstat"></span><input type="text" id="dbcustom-${p}" class="dbcustom" list="dbcands-${p}" hidden><datalist id="dbcands-${p}"></datalist><button class="fbtn" id="dbapply-${p}" hidden></button><button class="fbtn" id="dbedit-${p}"></button><button class="fbtn" id="dbbrowse-${p}"></button><button class="fbtn" id="dbreset-${p}"></button></div>`;
    }

    // a file path (the opencode DB) browses from its directory
    const browseStart = p => /\.[a-z0-9]+$/i.test(p || '') ? p.replace(/[\\/][^\\/]*$/, '') : (p || '');

    function bindDbField(prov) {
        const on = dbEl('dbon', prov);
        if (on) on.addEventListener('change', () => setDbEnabled(prov, !!on.checked));
        const ed = dbEl('dbedit', prov);
        if (ed) ed.addEventListener('click', () => {
            const inp = dbEl('dbcustom', prov);
            if (inp) inp.value = (DBINFO[prov] && DBINFO[prov].path) || '';
            showDbCustom(prov, !!(inp && inp.hidden));
        });
        const btn = dbEl('dbapply', prov);
        if (btn) btn.addEventListener('click', async () => {
            const inp = dbEl('dbcustom', prov);
            const p = ((inp && inp.value) || '').trim();
            if (p) await applyDbPath(prov, p);
        });
        const br = dbEl('dbbrowse', prov);
        if (br) br.addEventListener('click', () => {
            const i = DBINFO[prov] || {};
            browseOpen(browseStart(i.path || i.default), p => applyDbPath(prov, p));
        });
        const rs = dbEl('dbreset', prov);
        if (rs) rs.addEventListener('click', () => resetDbPath(prov));
    }

    const dbCount = prov => TREE.filter ? TREE.filter(n => n.prov === prov).length : 0;

    function dbStatus(info) {
        if (info.enabled === false) return {text: tr('src.off'), cls: 'off', tip: ''};
        if (!info.path) return {text: '', cls: '', tip: ''}; // nothing picked (no default), nothing missing
        if (!info.found) return {text: tr('src.missing'), cls: 'bad', tip: info.error || ''};
        return {text: tr('src.found', {n: dbCount(info.provider)}), cls: 'ok', tip: ''};
    }

    function renderDbField(info) {
        const prov = info.provider;
        DBINFO[prov] = info;
        const isDefault = !!info.path && info.path === info.default;
        const path = dbEl('dbpath', prov);
        if (path) {
            path.textContent = (info.path || tr('src.none')) + (isDefault ? ' · ' + tr('src.default') : '');
            path.title = info.path || '';
            path.className = 'dbpath' + (isDefault || !info.path ? ' dflt' : '');
        }
        const st = dbEl('dbstat', prov), stat = dbStatus(info);
        if (st) {
            st.textContent = stat.text;
            st.title = stat.tip;
            st.className = 'dbstat ' + stat.cls;
        }
        const on = dbEl('dbon', prov);
        if (on) {
            on.checked = info.enabled !== false;
            on.title = tr('src.on.tip');
        }
        const dl = dbEl('dbcands', prov);
        if (dl) dl.innerHTML = (info.candidates || []).map(c => `<option value="${esc(c)}">`).join('');
        const dbi = dbEl('dbcustom', prov), dba = dbEl('dbapply', prov), dbe = dbEl('dbedit', prov),
            dbb = dbEl('dbbrowse', prov), dbr = dbEl('dbreset', prov);
        if (dbi) dbi.placeholder = tr(prov === 'folder' ? 'exp.folder.ph' : 'src.path.ph');
        if (dba) dba.textContent = tr('db.apply');
        if (dbe) { dbe.textContent = tr('src.edit'); dbe.hidden = !info.switchable; }
        if (dbb) { dbb.textContent = tr('exp.browse'); dbb.hidden = !info.switchable; }
        if (dbr) {
            dbr.textContent = tr('src.reset');
            dbr.title = tr('src.reset.tip');
            dbr.hidden = !info.switchable || info.path === (info.default || '');
        }
        const wrap = dbEl('dbwrap', prov);
        if (wrap) {
            if (info.found && info.enabled !== false) wrap.classList.remove('absent', 'missing');
            else wrap.classList.add('absent');
        }
    }

    // renderDbFields (re)builds one row per provider.
    function renderDbFields(sources) {
        const box = document.querySelector('#dbsrcs');
        const names = sources.map(x => x.provider).join(',');
        if (box && dbProvs !== names) {
            dbProvs = names;
            DBINFO = {};
            box.innerHTML = sources.map(x => dbWrapHtml(x.provider)).join('');
            for (const x of sources) bindDbField(x.provider);
        }
        for (const x of sources) renderDbField(x);
    }

    // session counts follow each tree refresh
    function syncDbCounts() {
        for (const info of Object.values(DBINFO)) renderDbField(info);
    }

    async function refreshDbState() {
        const sources = await fetchDbInfo();
        if (sources) renderDbFields(sources);
        return sources;
    }

    function showDbCustom(prov, show) {
        const inp = dbEl('dbcustom', prov), btn = dbEl('dbapply', prov);
        if (inp) inp.hidden = !show;
        if (btn) btn.hidden = !show;
    }

    function dbFailed(prov, res) {
        const wrap = dbEl('dbwrap', prov), st = dbEl('dbstat', prov);
        if (wrap) wrap.classList.add('missing');
        if (st) { st.textContent = res.error || tr('src.missing'); st.title = res.error || ''; st.className = 'dbstat bad'; }
    }

    async function applyDbPath(prov, path) {
        const res = await postDbPath(prov, path);
        if (res.ok) {
            lsSetDb(prov, path);
            showDbCustom(prov, false);
            await refreshDbState();
            load();
        } else dbFailed(prov, res);
    }

    async function resetDbPath(prov) {
        const res = await postDb({provider: prov, reset: true});
        if (res.ok) {
            lsSetDb(prov, null);
            showDbCustom(prov, false);
            await refreshDbState();
            load();
        } else dbFailed(prov, res);
    }

    async function setDbEnabled(prov, on) {
        const res = await postDb({provider: prov, enabled: on});
        if (res.ok) {
            lsSetOff(prov, !on);
            await refreshDbState();
            load();
        } else dbFailed(prov, res);
    }

    async function initDbField() {
        const sources = await refreshDbState();
        // stored choices from a previous run: re-apply them; a path that no
        // longer validates leaves the server's autodetected one and is dropped
        let applied = false;
        const off = new Set(lsGetOff());
        for (const info of sources || []) {
            const prov = info.provider;
            if (off.has(prov) && info.enabled !== false) {
                if ((await postDb({provider: prov, enabled: false})).ok) applied = true;
            }
            const stored = lsGetDb(prov);
            if (!stored || stored === info.path) continue;
            const res = await postDbPath(prov, stored);
            if (res.ok) applied = true;
            else lsSetDb(prov, null);
        }
        if (applied) { await refreshDbState(); load(); }
    }
