    // contents: filter dialog helpers, tree and call filter dialogs, highlight inputs
    function fmodalOpen(title, bodyHtml) {
        document.querySelector('#fmodal-head').innerHTML = `<span>${title}</span><span class="fcount" id="fcount"></span><button class="xbtn" onclick="fmodalClose()">✕</button>`;
        document.querySelector('#fmodal-body').innerHTML = bodyHtml;
        document.querySelector('#fmodal').hidden = false;
        anchorTo(document.querySelector('#fmodal'), document.querySelector('#fmodal-box'), document.querySelector('#call-fbtn'));
        updateFilterCount();
    }

    let fmodalKind = null;

    function fmodalClose() {
        document.querySelector('#fmodal').hidden = true;
        fmodalKind = null;
    }

    function numInput(id, val, ph, cls) {
        return `<input type="number" id="${id}" value="${val ?? ''}" placeholder="${ph}" min="0"${cls ? ` class="${cls}"` : ''}>`;
    }

    function rangeRow(label, minId, maxId, f, minK, maxK) {
        return `<div class="frow"><span class="flbl">${label}</span><span class="finputs">${numInput(minId, f[minK], tr('fmod.min'))} – ${numInput(maxId, f[maxK], tr('fmod.max'))}</span></div>`;
    }

    function msToHms(ms) {
        if (ms == null) return ['', '', ''];
        const t = Math.floor(ms / 1000);
        return [String(Math.floor(t / 3600)), String(Math.floor(t % 3600 / 60)), String(t % 60)];
    }

    function durRow(label, prefix, ms) {
        const [h, m, s] = msToHms(ms);
        return `<div class="frow"><span class="flbl">${label}</span><span class="finputs">${numInput(prefix + 'h', h, tr('fmod.h'), 'h')}${numInput(prefix + 'm', m, tr('fmod.m'), 'h')}${numInput(prefix + 's', s, tr('fmod.s'), 'h')}</span></div>`;
    }

    function ckList(id, values, set) {
        if (!values.length) return `<div class="cklist" id="${id}"><span class="num">${tr('fmod.no_values')}</span></div>`;
        return `<div class="cklist" id="${id}">` + values.map(v =>
            `<label><input type="checkbox" data-val="${esc(v)}"${set.has(v) ? ' checked' : ''}>${esc(v)}</label>`).join('') + '</div>';
    }

    function bindNum(id, f, key, apply) {
        const el = document.querySelector('#' + id);
        el.addEventListener('input', () => {
            const n = el.value === '' ? null : Number(el.value);
            f[key] = n != null && Number.isFinite(n) ? n : null;
            apply();
        });
    }

    function bindHms(prefix, f, key, apply) {
        const g = k => document.querySelector('#' + prefix + k);
        const h = () => {
            f[key] = hmsToMs(g('h').value, g('m').value, g('s').value);
            apply();
        };
        ['h', 'm', 's'].forEach(k => g(k).addEventListener('input', h));
    }

    function bindCk(id, set, apply) {
        const box = document.querySelector('#' + id);
        box.addEventListener('change', e => {
            if (e.target.checked) set.add(e.target.dataset.val);
            else set.delete(e.target.dataset.val);
            apply();
        });
        document.querySelectorAll(`.cktog[data-for="${id}"]`).forEach(b => b.addEventListener('click', () => {
            const on = b.dataset.act === 'all';
            set.clear();
            box.querySelectorAll('input[type=checkbox]').forEach(c => {
                c.checked = on;
                if (on) set.add(c.dataset.val);
            });
            apply();
        }));
    }

    function ckAllNone(id) {
        return `<span class="cktogs"><button class="cktog" data-for="${id}" data-act="all" title="${esc(tr('fmod.all.tip'))}">${tr('fmod.all')}</button><button class="cktog" data-for="${id}" data-act="none" title="${esc(tr('fmod.none.tip'))}">${tr('fmod.none')}</button></span>`;
    }

    function collectValues(fn) {
        const s = new Set();
        (function walk(ns) {
            for (const n of ns) {
                s.add(fn(n));
                walk(n.children);
            }
        })(TREE);
        return [...s].sort();
    }

    function applyTreeFilter() {
        render();
        updateFilterBtns();
        saveSettings();
    }

    // fillTreeExtra draws the session filters beyond name / projects / context /
    // favourites into the right column of the filter menu; it runs when the menu
    // opens, so the model and provider lists match the current data. The name
    // is the menu's own field (#namesel), so it is not repeated here.
    function fillTreeExtra() {
        const f = treeFilter;
        document.querySelector('#ftree-extra').innerHTML = `
        <div class="fsect">${tr('fmod.model')}${ckAllNone('ft-models')}</div>
        ${ckList('ft-models', collectValues(n => modelName(n.model)), f.models)}
        <div class="fsect">${tr('fmod.provider')}${ckAllNone('ft-provs')}</div>
        ${ckList('ft-provs', collectValues(nodeProvider), f.providers)}
        <div class="fsect">${tr('fmod.ranges')}</div>
        ${rangeRow(tr('calls.th.num'), 'ft-nummin', 'ft-nummax', f, 'numMin', 'numMax')}
        ${rangeRow(tr('ftree.ctx'), 'ft-ctxmin', 'ft-ctxmax', f, 'ctxMin', 'ctxMax')}
        ${rangeRow(tr('ftree.spent'), 'ft-spentmin', 'ft-spentmax', f, 'spentMin', 'spentMax')}
        ${durRow(tr('ftree.dur_min'), 'ft-dmin', f.durMin)}
        ${durRow(tr('ftree.dur_max'), 'ft-dmax', f.durMax)}
        <button class="freset" onclick="resetTreeFilter()">${tr('fmod.reset')}</button>`;
        const apply = applyTreeFilter;
        bindCk('ft-models', f.models, apply);
        bindCk('ft-provs', f.providers, apply);
        bindNum('ft-nummin', f, 'numMin', apply);
        bindNum('ft-nummax', f, 'numMax', apply);
        bindNum('ft-ctxmin', f, 'ctxMin', apply);
        bindNum('ft-ctxmax', f, 'ctxMax', apply);
        bindNum('ft-spentmin', f, 'spentMin', apply);
        bindNum('ft-spentmax', f, 'spentMax', apply);
        bindHms('ft-dmin', f, 'durMin', apply);
        bindHms('ft-dmax', f, 'durMax', apply);
    }

    function resetTreeFilter() {
        treeFilter = newTreeFilter();
        applyTreeFilter();
        fillTreeExtra();
    }

    function applyCallFilter() {
        refreshCalls();
        updateFilterBtns();
        saveSettings();
    }

    function openCallFilter() {
        const f = callFilter;
        fmodalKind = 'call';
        const view = segOptsHtml();
        fmodalOpen(tr('fcall.title'), `${view ? `
        <div class="fsect">${tr('calls.seg.head')}</div>
        <div class="fview">${view}</div>` : ''}
        <div class="fsect">${tr('fcall.text')}</div>
        <div class="frow"><span class="finputs"><input type="text" id="fc-text" value="${esc(f.text)}" placeholder="${tr('fcall.text.ph')}" style="width:100%"></span></div>
        <div class="fsect">${tr('fmod.ranges')}</div>
        ${rangeRow(tr('calls.th.num'), 'fc-nummin', 'fc-nummax', f, 'numMin', 'numMax')}
        ${rangeRow(tr('calls.th.ctx') + ' (k)', 'fc-ctxmin', 'fc-ctxmax', f, 'ctxMin', 'ctxMax')}
        ${rangeRow(tr('calls.th.delta') + ' (k)', 'fc-dmin', 'fc-dmax', f, 'deltaMin', 'deltaMax')}
        ${rangeRow(tr('calls.th.out') + ' (k)', 'fc-outmin', 'fc-outmax', f, 'outMin', 'outMax')}
        ${rangeRow(tr('calls.th.reason') + ' (k)', 'fc-rmin', 'fc-rmax', f, 'reasonMin', 'reasonMax')}
        ${rangeRow(tr('calls.th.in') + ' (k)', 'fc-inmin', 'fc-inmax', f, 'inMin', 'inMax')}
        ${rangeRow(tr('calls.th.cr') + ' (k)', 'fc-crmin', 'fc-crmax', f, 'crMin', 'crMax')}
        <button class="freset" onclick="resetCallFilter()">${tr('fmod.reset')}</button>`);
        const apply = applyCallFilter;
        document.querySelector('#fc-text').addEventListener('input', e => {
            f.text = e.target.value;
            apply();
        });
        [['fc-nummin', 'numMin'], ['fc-nummax', 'numMax'], ['fc-ctxmin', 'ctxMin'], ['fc-ctxmax', 'ctxMax'],
         ['fc-dmin', 'deltaMin'], ['fc-dmax', 'deltaMax'], ['fc-outmin', 'outMin'], ['fc-outmax', 'outMax'],
         ['fc-rmin', 'reasonMin'], ['fc-rmax', 'reasonMax'], ['fc-inmin', 'inMin'], ['fc-inmax', 'inMax'],
         ['fc-crmin', 'crMin'], ['fc-crmax', 'crMax']].forEach(([id, k]) => bindNum(id, f, k, apply));
    }

    function resetCallFilter() {
        callFilter = newCallFilter();
        applyCallFilter();
        openCallFilter();
    }

    const bindHl = (id, key) => document.querySelector(id).addEventListener('input', e => {
        const v = e.target.value === '' ? null : Number(e.target.value);
        HOT[key] = v != null && Number.isFinite(v) ? v : null;
        render();
        refreshCalls();
        saveSettings();
    });
    bindHl('#hlwarn', 'warn');
    bindHl('#hlcrit', 'crit');
    bindHl('#hlstart', 'start');

    document.querySelector('#hlapply').addEventListener('change', e => {
        HOT.apply = e.target.checked;
        render();
        refreshCalls();
        saveSettings();
    });
