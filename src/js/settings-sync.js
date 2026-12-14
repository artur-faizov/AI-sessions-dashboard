    // contents: copies the server-kept settings (JSON <script> in index.html) into localStorage before the other scripts run
    // Settings shared across ports. localStorage is per origin, so the
    // dashboard on another port (8788 when 8787 is taken) would start with
    // other filters, time span, alerts… The server keeps one copy in the user's
    // config dir (/api/settings) and inlines it into index.html as the JSON
    // <script id="aisd-settings">; this file runs before any other page script and
    // copies it into localStorage, so the code after it reads settings as before.
    (function () {
        const SYNC_KEYS = ['ttree-settings', 'alerts', 'alerts.attn', 'aisd.updcheck', 'db.off', 'export.dir', 'lang', 'theme', 'simple', 'split', 'collapsed', 'treegroup'];
        const synced = k => SYNC_KEYS.includes(k) || k.startsWith('db.path');
        let ls, srv;
        try { ls = window.localStorage; ls.length; } catch (e) { return; }
        try { srv = JSON.parse(document.getElementById('aisd-settings').textContent); } catch (e) { return; }
        if (!ls || !srv || typeof srv !== 'object') return;
        const proto = Storage.prototype, setItem = proto.setItem, removeItem = proto.removeItem;
        let pending = {}, timer = null, chain = Promise.resolve();

        function flush(unloading) {
            clearTimeout(timer);
            timer = null;
            const items = pending;
            pending = {};
            if (!Object.keys(items).length) return;
            const send = () => fetch('/api/settings', {method: 'POST', keepalive: unloading,
                headers: {'Content-Type': 'application/json'}, body: JSON.stringify({items})}).catch(() => {});
            // keep writes in order; on unload there is no time to wait
            if (unloading) send();
            else chain = chain.then(send);
        }

        function queue(k, v) {
            pending[k] = v;
            clearTimeout(timer);
            timer = setTimeout(() => flush(false), 300);
        }

        const local = () => {
            const out = {};
            for (let i = 0; i < ls.length; i++) {
                const k = ls.key(i);
                if (k !== null && synced(k)) out[k] = ls.getItem(k);
            }
            return out;
        };
        if (srv.saved) {
            // the server's copy wins: this port may hold another run's state
            const items = srv.items || {};
            try {
                for (const k of Object.keys(local())) if (!(k in items)) removeItem.call(ls, k);
                for (const k of Object.keys(items)) if (synced(k)) setItem.call(ls, k, items[k]);
            } catch (e) { /* storage full — the page reads what it can */ }
        } else {
            // first run: hand the server what this browser has saved so far
            const items = local();
            for (const k of Object.keys(items)) queue(k, items[k]);
        }
        proto.setItem = function (k, v) {
            setItem.call(this, k, v);
            if (this === ls && synced(String(k))) queue(String(k), String(v));
        };
        proto.removeItem = function (k) {
            removeItem.call(this, k);
            if (this === ls && synced(String(k))) queue(String(k), null);
        };
        addEventListener('pagehide', () => flush(true));
    })();
