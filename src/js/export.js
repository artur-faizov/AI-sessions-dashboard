    // contents: export of the visible sessions to a folder, folder browser
    // ---- export to folder / folder picker ----
    const EXP_DIR_KEY = 'export.dir';
    let expSel = new Set();
    let expList = []; // what the session list showed when the dialog opened: what you see is what you export
    let browseCb = null, browseCur = '';
    let expSize = {seq: 0, state: 'busy', sizes: {}, partial: false}; // export file size per root id (dry-run export)

    function fmtBytes(b) {
        if (b < 1024) return b + ' B';
        if (b < 1024 * 1024) return (b / 1024).toFixed(0) + ' KB';
        if (b < 1024 * 1024 * 1024) return (b / 1024 / 1024).toFixed(1) + ' MB';
        return (b / 1024 / 1024 / 1024).toFixed(2) + ' GB';
    }

    function expNames() {
        const names = {};
        (function walk(ns) { for (const n of ns) { if (SNAME[n.id]) names[n.id] = SNAME[n.id]; walk(n.children); } })(TREE);
        return names;
    }

    // expSizeLoad asks the server how big each export file would be: a dry-run
    // export builds the files exactly as a real one but writes nothing.
    async function expSizeLoad() {
        const ids = expRows().map(n => n.id);
        const seq = expSize.seq + 1;
        expSize = {seq, state: ids.length ? 'busy' : 'ok', sizes: {}, partial: false};
        expSizeRender();
        if (!ids.length) return;
        let res;
        try {
            const r = await fetch('/api/export', {
                method: 'POST', headers: {'Content-Type': 'application/json'},
                body: JSON.stringify({ids, names: expNames(), dryRun: true})
            });
            res = await r.json();
        } catch (e) { res = {}; }
        if (seq !== expSize.seq) return; // the dialog was reopened meanwhile
        expSize = {seq, state: res.sizes ? 'ok' : 'err', sizes: res.sizes || {}, partial: !!(res.errors && res.errors.length)};
        expRender();
    }

    // expSizeRender shows the total size of the selected sessions; sessions
    // whose file could not be built make it a lower bound.
    function expSizeRender() {
        const el = document.querySelector('#expsize');
        const sel = expRows().filter(n => expSel.has(n.id));
        if (expSize.state === 'err' || !sel.length) { el.textContent = ''; return; }
        if (expSize.state === 'busy') { el.textContent = tr('exp.size.calc'); return; }
        const total = sel.reduce((a, n) => a + (expSize.sizes[n.id] || 0), 0);
        const part = sel.some(n => !(n.id in expSize.sizes));
        el.textContent = tr(part ? 'exp.size.min' : 'exp.size', {s: fmtBytes(total), n: sel.length});
    }

    function expRows() { return expList; }

    function expOpen() {
        expList = SHOWN_ROOTS.slice();
        const rows = expRows();
        expSel = new Set(rows.map(n => n.id));
        let dir = '';
        try { dir = localStorage.getItem(EXP_DIR_KEY) || ''; } catch (e) { }
        document.querySelector('#expdir').value = dir;
        expMsg('', false);
        expRender();
        expSizeLoad();
        const dlg = document.querySelector('#expdlg');
        dlg.hidden = false;
        anchorTo(dlg, dlg.querySelector('.ovl-box'), document.querySelector('#expbtn'));
    }

    function expClose() { document.querySelector('#expdlg').hidden = true; }

    function expMsg(t, err) {
        const m = document.querySelector('#expmsg');
        m.textContent = t;
        m.classList.toggle('err', !!err);
    }

    function expRender() {
        const rows = expRows();
        document.querySelector('#explist').innerHTML = rows.length ? rows.map(n => {
            const nm = SNAME[n.id] || (n.agent ? displayTitle(n.title, n.agent) : n.title);
            const sub = (CHK.marked.has(n.id) ? '★ ' : '') + (n.children.length ? tr('exp.subs', {n: n.children.length}) + ' · ' : '') + when(n.updated)
                + (n.id in expSize.sizes ? ' · ' + fmtBytes(expSize.sizes[n.id]) : '');
            return `<label class="ovl-item"><input type="checkbox" data-id="${esc(n.id)}"${expSel.has(n.id) ? ' checked' : ''}><span>${esc(nm)}</span><span class="sub">${esc(sub)}</span></label>`;
        }).join('') : `<div class="empty">${esc(tr('exp.empty'))}</div>`;
        document.querySelectorAll('#explist input').forEach(cb => cb.addEventListener('change', () => {
            if (cb.checked) expSel.add(cb.dataset.id); else expSel.delete(cb.dataset.id);
            expSizeRender();
        }));
        expSizeRender();
    }

    async function expGo() {
        const dir = document.querySelector('#expdir').value.trim();
        if (!dir) { expMsg(tr('exp.err.dir'), true); return; }
        if (!expSel.size) { expMsg(tr('exp.err.none'), true); return; }
        const ids = expRows().map(n => n.id).filter(id => expSel.has(id));
        const names = expNames();
        const go = document.querySelector('#expgo');
        go.disabled = true;
        expMsg(tr('exp.running', {n: ids.length}), false);
        let res;
        try {
            const r = await fetch('/api/export', {
                method: 'POST', headers: {'Content-Type': 'application/json'},
                body: JSON.stringify({ids, dir, names})
            });
            res = await r.json();
        } catch (e) { res = {ok: false, error: String(e)}; }
        go.disabled = false;
        try { localStorage.setItem(EXP_DIR_KEY, dir); } catch (e) { }
        if (!res.written) { expMsg(res.error || tr('exp.err.unknown'), true); return; }
        const lines = [tr('exp.done', {w: res.written.length, s: res.skipped.length, e: res.errors.length})];
        for (const e of res.errors) lines.push(e.id + ': ' + e.error);
        expMsg(lines.join('\n'), res.errors.length > 0);
    }

    async function browseLoad(path) {
        let j;
        try {
            const r = await fetch('/api/browse?path=' + encodeURIComponent(path || ''));
            j = await r.json();
        } catch (e) { j = {error: String(e)}; }
        const list = document.querySelector('#brlist');
        if (j.error) {
            document.querySelector('#brpath').textContent = j.error;
            if (!browseCur) list.innerHTML = '';
            return;
        }
        browseCur = j.path;
        document.querySelector('#brpath').textContent = j.path;
        const row = (p, label) => `<div class="ovl-item" data-p="${esc(p)}">${esc(label)}</div>`;
        list.innerHTML = (j.parent ? row(j.parent, '..') : '')
            + j.dirs.map(d => row(j.path.replace(/[\\/]+$/, '') + '/' + d, d + '/')).join('');
        list.querySelectorAll('.ovl-item').forEach(it => it.addEventListener('click', () => browseLoad(it.dataset.p)));
    }

    function browseOpen(start, cb) {
        browseCb = cb;
        browseCur = '';
        document.querySelector('#browsedlg').hidden = false;
        browseLoad(start);
    }

    function browseClose() { document.querySelector('#browsedlg').hidden = true; }

    function browsePick() {
        const cb = browseCb, p = browseCur;
        browseClose();
        if (cb && p) cb(p);
    }

    document.querySelector('#expall').addEventListener('click', () => { expSel = new Set(expRows().map(n => n.id)); expRender(); });
    document.querySelector('#expnone').addEventListener('click', () => { expSel = new Set(); expRender(); });
    document.querySelector('#expgo').addEventListener('click', expGo);
    document.querySelector('#brpick').addEventListener('click', browsePick);
    document.querySelector('#expbrowse').addEventListener('click', () =>
        browseOpen(document.querySelector('#expdir').value.trim(), p => { document.querySelector('#expdir').value = p; }));
