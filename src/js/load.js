    // contents: offline banner, the /api/tree poll (load) and the 1 s refreshTick driver
    // setOffline: the server stopped answering (err) or answers again (null). The tree and
    // details stay as they were, dimmed, with the time of the last good refresh.
    let lastOk = 0;

    function setOffline(err) {
        const b = document.querySelector('#offline');
        if (!err) lastOk = Date.now();
        b.hidden = !err;
        if (err) {
            b.textContent = tr('offline', {t: lastOk ? new Date(lastOk).toLocaleTimeString(I18N.locale()) : '—'});
            b.title = tr('offline.tip', {msg: err.message || String(err)});
        }
        document.body.classList.toggle('offline', !!err);
    }

    const TREE_TIMEOUT_MS = 15000;

    async function load() {
        treeLoading = true;
        refreshLeft = REFRESH_SEC;
        try {
            const need = beatsNeed();
            let r, j;
            try {
                // a server that accepts but never answers must not stop polling for good
                const ac = new AbortController(), to = setTimeout(() => ac.abort(), TREE_TIMEOUT_MS);
                try {
                    r = await fetch('/api/tree?beats=' + need, {signal: ac.signal});
                    j = await r.json().catch(() => null);
                } finally {
                    clearTimeout(to);
                }
                if (!r.ok && !(j && j.error === 'db_not_found')) throw new Error('HTTP ' + r.status);
                if (!j) throw new Error('bad response');
            } catch (e) {
                setOffline(e);
                return;
            }
            setOffline(null);
            const pv = r.headers && r.headers.get('X-Prices-Ver');
            if (pv && pv !== PRICES.ver && !PRICES.pending) await pullPrices();
            const missing = j && j.error === 'db_not_found';
            TREE = missing ? [] : j;
            computeOrder();
            if (missing) {
                syncTaskView([]);
                setHtml(document.querySelector('#treebody'), `<div class="empty">${esc(tr('db.notfound'))}</div>`);
                syncGearStats();
                await refreshDbState();
                return;
            }
            beatsFrom = need;
            if (requalify(TREE, CHK.marked, SNAME)) saveSettings();
            syncDbCounts();
            scanAlerts(TREE);
            render();
            refreshDetail();
            updateFilterBtns();
            if (!load.done) {
                load.done = true;
                applyHashSel();
                if (!sel) autoSelect();
            }
        } finally {
            treeLoading = false;
        }
    }

    function refreshTick() {
        // a slow server must not stack polls: wait for the one in flight
        if (treeLoading) return;
        if (--refreshLeft <= 0) return load();
    }
