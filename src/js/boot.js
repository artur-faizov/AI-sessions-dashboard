    // contents: startup: load settings, static texts, data sources, first load, 1 s refresh timer, tree/detail splitter drag
    loadSettings();
    applyLangStatic();
    initDbField();
    load();
    setInterval(refreshTick, 1000);

    // draggable splitter between tree and details
    (() => {
        const sp = document.querySelector('#splitter'), main = document.querySelector('main'),
            detail = document.querySelector('#detail');
        let drag = false, pct = null;
        sp.addEventListener('mousedown', e => {
            drag = true;
            sp.classList.add('active');
            document.body.style.userSelect = 'none';
            e.preventDefault()
        });
        window.addEventListener('mousemove', e => {
            if (!drag) return;
            const r = main.getBoundingClientRect();
            pct = Math.round(Math.max(20, Math.min(80, (r.right - e.clientX) / r.width * 100)) * 10) / 10;
            main.style.setProperty('--detailw', pct + '%');
            main.style.setProperty('--detailmin', '0');
        });
        window.addEventListener('mouseup', () => {
            if (drag && pct != null) saveSplit(pct);
            pct = null;
            drag = false;
            sp.classList.remove('active');
            document.body.style.userSelect = ''
        });
        sp.addEventListener('dblclick', () => saveSplit(null));
    })();
