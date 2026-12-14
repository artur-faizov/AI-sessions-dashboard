    // contents: favourites, session rename, settings (gear) menu, cost settings and price sync
    function syncFav() {
        const b = document.querySelector('#chkbox');
        b.classList.toggle('on', !!CHK.only);
        b.setAttribute('aria-checked', CHK.only ? 'true' : 'false');
        document.querySelector('#chkonly').textContent = CHK.only ? '★' : '☆';
    }

    function favFilterToggle() {
        CHK.only = !CHK.only;
        syncFav();
        render();
        saveSettings();
    }

    document.querySelector('#chkbox').addEventListener('click', favFilterToggle);
    document.querySelector('#chkbox').addEventListener('keydown', e => {
        if (e.key === ' ' || e.key === 'Enter') {
            e.preventDefault();
            favFilterToggle();
        }
    });

    function renameSession(e) {
        e.stopPropagation();
        const id = e.target.dataset.id;
        const s = find(TREE, id);
        const ttl = e.target.closest('.ttl');
        if (!s || !ttl || ttl.querySelector('.rninput')) return;
        forgetHtml(document.querySelector('#treebody'));
        const inp = document.createElement('input');
        inp.type = 'text';
        inp.className = 'rninput';
        inp.value = SNAME[id] || '';
        inp.placeholder = s.title;
        let done = false;
        const finish = save => {
            if (done) return;
            done = true;
            if (save) {
                const t = inp.value.trim();
                if (t) SNAME[id] = t; else delete SNAME[id];
                saveSettings();
            }
            inp.remove();
            render();
            if (save && id === sel) refreshDetail();
        };
        inp.addEventListener('keydown', ev => {
            ev.stopPropagation();
            if (ev.key === 'Enter') finish(true);
            else if (ev.key === 'Escape') finish(false);
        });
        inp.addEventListener('blur', () => finish(true));
        for (const t of ['click', 'dblclick', 'mousedown']) inp.addEventListener(t, ev => ev.stopPropagation());
        ttl.textContent = '';
        ttl.appendChild(inp);
        inp.focus();
    }

    function chkToggle(e) {
        e.stopPropagation();
        const id = e.target.dataset.id;
        const on = !CHK.marked.has(id);
        const find = ns => {
            for (const n of ns) {
                if (n.id === id) return n;
                const f = find(n.children);
                if (f) return f;
            }
            return null;
        };
        const s = find(TREE);
        if (!s) return;
        (function walk(n) {
            if (on) CHK.marked.add(n.id); else CHK.marked.delete(n.id);
            n.children.forEach(walk);
        })(s);
        render();
        saveSettings();
    }

    function syncGearFormula() {
        const parts = COST_FIELDS.filter(k => COST[k].on).map(k => `${k}×$${+COST[k].price}`);
        document.querySelector('#gearformula').textContent = parts.length ? `$ = (${parts.join(' + ')}) / 1M` : '$ = 0';
    }

    function syncGearInputs() {
        COST_FIELDS.forEach(k => {
            document.querySelector('#ck-' + k).checked = COST[k].on;
            document.querySelector('#pr-' + k).value = COST[k].price;
        });
        syncGearFormula();
    }

    // Aggregates per-model token totals across the whole tree from bymodel maps.
    // A node's bymodel already sums its whole subtree, so only roots are added.
    function modelTotals() {
        const totals = new Map();
        for (const n of TREE) {
            if (n.bymodel) for (const m of Object.keys(n.bymodel)) {
                const t = n.bymodel[m];
                let a = totals.get(m);
                if (!a) { a = {in: 0, out: 0, reason: 0, cw: 0, cr: 0}; totals.set(m, a); }
                a.in += t.in || 0; a.out += t.out || 0; a.reason += t.reason || 0;
                a.cw += t.cw || 0; a.cr += t.cr || 0;
            }
        }
        return totals;
    }

    function buildGearModels() {
        const wrap = document.querySelector('#gearmodels');
        const totals = modelTotals();
        const models = [...totals.keys()].sort();
        if (!models.length) { wrap.innerHTML = `<div class="mtot">${tr('gear.models.none')}</div>`; return; }
        wrap.innerHTML = models.map(m => {
            const t = totals.get(m);
            const fields = COST_FIELDS.filter(k => t[k] > 0);
            const rows = fields.map(k => {
                const ov = MCOST[m] && MCOST[m][k] != null ? MCOST[m][k] : COST[k].price;
                return `<span class="mrow2"><label for="mp-${esc(m)}-${k}" title="${esc(tr(costKey(k)))}">${esc(tr(costKey(k)))}</label><span class="cur">$</span><input type="number" step="0.01" min="0" data-m="${esc(m)}" data-k="${k}" id="mp-${esc(m)}-${k}" value="${ov}" title="$/1M"></span>`;
            }).join('');
            return `<div class="mcard"><span class="mname" title="${esc(m)}">${esc(m)}</span>${rows}<span class="mtot">${tr('gear.models.tok', {n: fmt(t.in + t.out + t.reason + t.cw + t.cr)})}</span></div>`;
        }).join('');
    }

    document.querySelector('#gearmodels').addEventListener('input', e => {
        const m = e.target.getAttribute('data-m'), k = e.target.getAttribute('data-k');
        if (!m || !k) return;
        if (!MCOST[m]) MCOST[m] = {};
        if (e.target.value === '') delete MCOST[m][k];
        else {
            const n = Number(e.target.value);
            MCOST[m][k] = Number.isFinite(n) ? n : 0;
        }
        if (!Object.keys(MCOST[m]).length) delete MCOST[m];
        applyCost();
    });

    function gearToggle() {
        const m = document.querySelector('#gearmenu');
        if (m.hidden) {
            syncGearInputs();
            syncGearStats();
            buildGearModels();
            m.hidden = false;
        } else m.hidden = true;
    }

    function applyCost() {
        syncGearFormula();
        render();
        refreshCalls();
        saveSettings();
        pushPrices();
    }

    // Prices are shared with the server (a file in the user's config dir) so
    // AI agents and scripts can change them via /api/prices; localStorage stays
    // the fallback when the server can't store them.
    const PRICES = {ver: null, timer: null, pending: false};

    function pushPrices() {
        PRICES.pending = true;
        clearTimeout(PRICES.timer);
        PRICES.timer = setTimeout(async () => {
            try {
                const r = await fetch('/api/prices', {method: 'POST', headers: {'Content-Type': 'application/json'},
                    body: JSON.stringify({replace: true, cost: COST, mcost: MCOST})});
                const j = await r.json();
                if (j && j.ok) PRICES.ver = j.ver;
            } catch (e) { /* server storage unavailable — localStorage keeps them */ }
            PRICES.pending = false;
        }, 400);
    }

    // pullPrices takes the server's prices when it has them; on first run it
    // hands the server what this browser has saved so far.
    async function pullPrices() {
        let j;
        try { j = await (await fetch('/api/prices')).json(); } catch (e) { return; }
        if (!j || PRICES.pending) return;
        if (!j.saved) {
            PRICES.ver = j.ver;
            if (JSON.stringify(COST) !== JSON.stringify(COST_DEF) || Object.keys(MCOST).length) pushPrices();
            return;
        }
        PRICES.ver = j.ver;
        const c = mergeCost(j.cost);
        Object.keys(COST).forEach(k => delete COST[k]);
        Object.assign(COST, c);
        MCOST = mergeMCost(j.mcost);
        saveSettings();
        syncGearInputs();
        if (!document.querySelector('#gearmenu').hidden) buildGearModels();
        render();
        refreshCalls();
    }

    document.querySelector('#gearbtn').addEventListener('click', gearToggle);
    COST_FIELDS.forEach(k => {
        document.querySelector('#ck-' + k).addEventListener('change', e => {
            COST[k].on = e.target.checked;
            applyCost();
        });
        document.querySelector('#pr-' + k).addEventListener('input', e => {
            const n = e.target.value === '' ? null : Number(e.target.value);
            COST[k].price = n != null && Number.isFinite(n) ? n : 0;
            applyCost();
        });
    });
    document.querySelector('#gearreset').addEventListener('click', () => {
        resetCost();
        syncGearInputs();
        buildGearModels();
        applyCost();
    });
    document.addEventListener('click', e => {
        const m = document.querySelector('#gearmenu');
        if (m.hidden || e.target.closest('.gearwrap') || e.target.closest('#browsedlg')) return;
        m.hidden = true;
    });
    syncGearFormula();
