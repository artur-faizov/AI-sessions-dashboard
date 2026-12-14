    // contents: shell command formatting, search-command detection, the CMD-LOGIC block, segment dialogs and collapsing, start-context bars and tiles
    // cmdLines puts every command chained with ;, && or || on its own line and
    // every pipe stage on a line of its own, the | ending the line before; separators inside quotes
    // or escaped (find … \;) are left alone, here-document bodies are kept as is.
    function cmdLines(s) {
        return cmdParts(s).map(p => p.doc ? p.text + '\n' : p.text).join('');
    }

    // cmdHtml is cmdLines for a <pre>: here-document bodies become blocks of
    // their own labelled with the program reading them, and the first word of
    // every shell line is highlighted.
    function cmdHtml(s) {
        const ps = cmdParts(s), fns = shellFns(s);
        return ps.map((p, i) => p.doc
            ? `<span class="heredoc"${p.prog ? ` data-prog="${esc(p.prog)}"` : ''}>${esc(p.text)}</span>`
            : cmdWords(ps[i + 1] && ps[i + 1].doc ? p.text.replace(/\n$/, '') : p.text, ps[i - 1] && ps[i - 1].doc, fns)).join('');
    }

    // cmdWords escapes shell text, wrapping each line's first word in a cmdw
    // span, red (bad) when the line is not a searchLine — a "key:" of a
    // non-shell input stays plain cmdw; afterDoc skips the first line, a
    // here-document's closing delimiter; fns are the command's shell functions.
    function cmdWords(t, afterDoc, fns) {
        return t.split('\n').map((l, i) => {
            const m = !(afterDoc && i === 0) && /^(\s*)([^\s;]+)(.*)$/.exec(l);
            const cls = !m || m[2].endsWith(':') || searchLine(l.trim(), fns) ? 'cmdw' : 'cmdw bad';
            return m ? `${esc(m[1])}<span class="${cls}">${esc(m[2])}</span>${esc(m[3])}` : esc(l);
        }).join('\n');
    }

    // CMD-LOGIC-START
    // heredocProg names the program a here-document opened at the end of the
    // shell text cmd is fed to: the first word of its last command, skipping
    // VAR=value, env and sudo.
    function heredocProg(cmd) {
        const ws = cmd.split(/[\n|;&]/).pop().trim().split(/\s+/)
            .filter(w => w && !/^\w+=/.test(w) && w !== 'env' && w !== 'sudo');
        return ws.length ? ws[0].split('/').pop() : '';
    }

    // cmdParts splits a command into shell text laid out by cmdLines and the
    // bodies of its here-documents ({doc: true, prog}), taken verbatim up to
    // the line holding only their delimiter.
    function cmdParts(s) {
        const parts = [];
        let out = '', q = '', docs = [];
        const flush = () => {
            if (out) parts.push({text: out});
            out = '';
        };
        for (let i = 0; i < s.length; i++) {
            const c = s[i];
            if (c === '\\' && q !== "'") {
                out += c + (s[++i] ?? '');
                continue;
            }
            if (!q && c === '<' && s[i + 1] === '<') {
                const m = /^<<(-?)[ \t]*(['"]?)([A-Za-z_][\w.-]*)\2/.exec(s.slice(i));
                if (m) {
                    docs.push({end: m[3], tab: !!m[1], prog: heredocProg(out)});
                    out += m[0];
                    i += m[0].length - 1;
                    continue;
                }
            }
            if (!q && c === '\n' && docs.length) {
                out += c;
                let j = i + 1;
                docs.forEach((d, k) => {
                    let body = '', end = null;
                    while (j < s.length && end === null) {
                        let e = s.indexOf('\n', j);
                        if (e < 0) e = s.length;
                        const line = s.slice(j, e);
                        j = e + 1;
                        if ((d.tab ? line.replace(/^\t+/, '') : line) === d.end) end = line;
                        else body += line + '\n';
                    }
                    flush();
                    parts.push({text: body.replace(/\n$/, ''), doc: true, prog: d.prog});
                    out += (end ?? '') + (k < docs.length - 1 ? '\n' : '');
                });
                docs = [];
                i = j - 2;
                continue;
            }
            if (q) {
                if (c === q) q = '';
            } else if (c === '"' || c === "'") q = c;
            else if (c === ';' || ((c === '&' || c === '|') && s[i + 1] === c)) {
                out = out.trimEnd() + (c === ';' ? ';\n' : ` ${c}${c}\n`);
                if (c !== ';') i++;
                while (s[i + 1] === ' ' || s[i + 1] === '\t') i++;
                continue;
            } else if (c === '|') {
                out = out.trimEnd() + ' |\n';
                while (s[i + 1] === ' ' || s[i + 1] === '\t') i++;
                continue;
            }
            out += c;
        }
        flush();
        return parts;
    }

    // SEARCH_CMDS are the programs that only look around: a command made of
    // nothing else is a search (searchCmd adds the rules for git, sed, find,
    // curl and date). SEARCH_TOOLS are the built-in tools that do the same
    // (Claude Code, opencode).
    const SEARCH_CMDS = new Set(['cd', 'grep', 'egrep', 'rg', 'sed', 'cat', 'ls', 'head', 'tail', 'find', 'wc', 'sort', 'uniq', 'cut', 'awk', 'tree', 'pwd', 'file', 'stat', 'echo', 'printf', 'git', '[', '[[', 'test', 'true', 'read', 'jq', 'date', 'curl', 'join', 'comm', 'paste', 'tr', 'column', 'diff', 'nl', 'basename', 'dirname', 'realpath']);
    const SEARCH_GIT = new Set(['log', 'show', 'diff', 'status', 'blame', 'grep', 'ls-files', 'ls-tree', 'rev-parse', 'show-ref', 'branch']);
    const SEARCH_TOOLS = new Set(['Read', 'Grep', 'Glob', 'LS', 'read', 'grep', 'glob', 'list']);

    // searchCmd reports whether the words w of one command only look around:
    // a SEARCH_CMDS program (or a shell function fns defined) that changes
    // nothing — git with a SEARCH_GIT subcommand (branch only listing), no
    // sed -i, find -delete/-exec, date -s, or curl sending a non-GET method,
    // uploading or saving to a file.
    function searchCmd(w, fns) {
        const p = w[0], args = w.slice(1);
        if (fns.has(p)) return true;
        if (!SEARCH_CMDS.has(p)) return false;
        if (p === 'git') {
            const k = w.findIndex((x, i) => i > 0 && !x.startsWith('-') && !/^-[Cc]$/.test(w[i - 1]));
            if (!SEARCH_GIT.has(w[k])) return false;
            return w[k] !== 'branch' || w.slice(k + 1).every(x => /^(-a|-r|-v|-vv|--all|--remotes|--list|--show-current|\d*>&?\S*)$/.test(x));
        }
        if (p === 'sed') return !args.some(x => /^-[a-zA-Z]*i/.test(x) || x.startsWith('--in-place'));
        if (p === 'find') return !args.some(x => /^-(delete|exec|execdir|ok|fprint)/.test(x));
        if (p === 'date') return !args.some(x => /^(-[a-zA-Z]*s|--set)/.test(x));
        if (p === 'curl') return !args.some((x, i) => {
            const next = args[i + 1] || '';
            if (/^(-T|--upload-file|-F|--form|-O|--remote-name|--remote-name-all)$/.test(x)) return true;
            if (/^(-o|--output)$/.test(x)) return next !== '/dev/null';
            if (/^(-X|--request)$/.test(x)) return next !== 'GET';
            return /^-X(?!GET$)\S/.test(x);
        });
        return true;
    }

    // searchOnly reports whether a tool call only searches: a built-in search
    // tool, or a command without here-documents whose every line is a
    // searchLine.
    function searchOnly(name, input) {
        if (SEARCH_TOOLS.has(name)) return true;
        if (!input) return false;
        const ps = cmdParts(input);
        if (ps.some(p => p.doc)) return false;
        const fns = shellFns(input);
        const lines = ps.map(p => p.text).join('').split('\n').map(l => l.trim()).filter(Boolean);
        return lines.length > 0 && lines.every(l => searchLine(l, fns));
    }

    // shellFns lists the shell functions a command defines (name(){ …).
    const shellFns = input => new Set([...input.matchAll(/(?:^|[\s;&|])(?:function\s+)?([A-Za-z_]\w*)\s*\(\)\s*\{/g)].map(m => m[1]));

    // searchLine reports whether one line laid out by cmdParts only looks
    // around: a searchCmd that writes nothing (no redirect to a file other than
    // /dev/null or under /tmp/). Shell keywords (for, do, done, if, …), VAR=
    // assignments and function headers name(){ before the command are
    // skipped, and the functions fns count as commands; every $(…) and <(…)
    // must be a searchCmd too.
    function searchLine(l, fns) {
        const subs = [...l.replace(/'[^']*'/g, "''").matchAll(/[$<]\((?!\()\s*([^);|&]*)/g)];
        if (subs.some(m => !searchCmd(m[1].replace(/"[^"]*"/g, '""').trim().split(/\s+/), fns))) return false;
        const bare = l.replace(/'[^']*'|"(?:\\.|[^"\\])*"/g, '""').replace(/\s*(;|&&|\|\||\|)$/, '');
        if (/(^|[^\d&])>>?(?!\s*(\/dev\/null|\/tmp\/|&))/.test(bare)) return false;
        if (/^for\s/.test(bare)) return true;
        let rest = bare, m;
        while ((m = /^(?:(?:do|then|else|elif|while|until|if|!|\{|\})(?:\s+|$)|(?:function\s+)?[A-Za-z_]\w*\s*\(\)\s*\{\s*|\w+=\$\((?!\()|\w+=\S*(?:\s+|$))/.exec(rest)) && m[0]) rest = rest.slice(m[0].length);
        if (!rest || /^(done|fi)(\s+\d*[<>]{1,2}&?\s*\S+)*$/.test(rest)) return true;
        return searchCmd(rest.split(/\s+/), fns);
    }

    // CMD-LOGIC-END

    // segDlgShow opens the details popup of a span; i is its SEGS index, or -1
    // for a wait before a call (whose call row then names the call it led to).
    function segDlgShow(x, i, ev) {
        if (ev) ev.stopPropagation();
        const call = CALLS.find(c => c.mid === x.mid);
        const open = i >= 0 && x.sub && find(TREE, x.sub);
        const row = (k, v) => `<div class="segkv"><span>${k}</span><span>${v}</span></div>`;
        setPopLink('#seglink', 'span', i >= 0 ? x.start : null); // a wait before a call is not in SEGS: no link
        document.querySelector('#seghead').innerHTML = `<i class="dsq ${x.kind}"></i>${esc(x.name || chartLabel(x.kind))}`;
        document.querySelector('#segbody').innerHTML = [
            row(tr('calls.seg.kind'), esc(chartLabel(x.kind))),
            x.err ? row(tr('calls.seg.status'), `<span class="segerr">${tr('calls.seg.err')}</span>`) : '',
            x.run ? row(tr('calls.seg.status'), `<span class="segrun">${tr('calls.seg.run')}</span>`) : '',
            row(tr('calls.seg.dur'), dur(x.end - x.start)),
            row(tr('calls.seg.from'), esc(when(x.start))),
            x.run ? '' : row(tr('calls.seg.to'), esc(when(x.end))),
            call ? row(i < 0 ? tr('calls.seg.led') : tr('calls.seg.call'), `#${call.n}`) : '',
            x.input ? `<div class="segkv"><span>${tr('calls.seg.cmd')}</span></div><pre class="segpre">${cmdHtml(x.input)}</pre>` : '',
            x.output ? `<div class="segkv"><span>${tr('calls.seg.reply')}</span></div><pre class="segpre">${esc(x.output)}</pre>` : '',
            open ? `<div class="ovl-row"><button class="fbtn" onclick="segDlgClose(); segOpen(${i})">${tr('calls.seg.open')} ↗</button></div>` : ''
        ].join('');
        document.querySelector('#segdlg').hidden = false;
    }

    function segDlgClose() {
        document.querySelector('#segdlg').hidden = true;
    }

    // Sub-rows follow SEG_COLLAPSED (the switch above the table, saved with the
    // settings); SEG_FLIP holds the calls opened anyway to show a chart click.
    // SEG_MIN hides sub-rows and AI calls shorter than sec seconds from the
    // table (the chart still draws them); saved with the settings.
    // Full mode only: simple mode shows the exchanges table (turnsTable) instead.
    let SEG_COLLAPSED = false, SEG_FLIP = new Set(), SEG_MIN = {on: true, sec: 5};
    // CHARTS_ON: the start-context tile and the timeline above the calls table;
    // hidden by default so both panes' tables start at the same height
    let CHARTS_ON = false;

    function chartsToggle() {
        CHARTS_ON = !CHARTS_ON;
        saveSettings();
        const b = document.querySelector('#chartbtn');
        if (b) b.classList.toggle('on', CHARTS_ON);
        refreshCalls();
    }

    function segMinSet(on, sec) {
        SEG_MIN = {on, sec: sec >= 0 ? sec : SEG_MIN.sec};
        saveSettings();
        refreshCalls();
    }

    const segIsOpen = mid => SEG_COLLAPSED === SEG_FLIP.has(mid);

    function segSetOpen(mid, on) {
        if (segIsOpen(mid) !== on) SEG_FLIP.has(mid) ? SEG_FLIP.delete(mid) : SEG_FLIP.add(mid);
    }

    function segAll(collapsed) {
        SEG_COLLAPSED = collapsed;
        SEG_FLIP = new Set();
        saveSettings();
        refreshCalls();
    }

    // Start context: the first call's context, what the model received before
    // the first prompt (system prompt, tool schemas, instructions, skills…).
    // startOver tells whether ctx tokens cross HOT.start (null/0 = off).
    const startOver = ctx => HOT.start > 0 && ctx > HOT.start * 1000;

    // startAlarm is the data-alarm attributes read by the #atip tooltip: the
    // big uppercase line and the hint under it.
    function startAlarm(ctx, sub) {
        const a = tr('start.alarm', {ctx: Math.round(ctx / 1000) + 'K', k: HOT.start});
        return ` data-alarm="${esc(a)}" data-alarm2="${esc(sub || tr('start.alarm.sub'))}"`;
    }

    const startBar = ctx => `<span class="startbar"${startAlarm(ctx)}></span>`;

    // START_CTX caches /api/context of first calls by mid: the reply, or null
    // when the source has none (404); START_REQ holds the requests in flight.
    // Only a read: a capture is never started from here.
    const START_CTX = new Map(), START_REQ = new Set();

    async function loadStartCtx() {
        const c = CALLS[0];
        if (!c || !c.mid || START_CTX.has(c.mid) || START_REQ.has(c.mid)) return;
        const mid = c.mid;
        START_REQ.add(mid);
        try {
            const r = await fetch('/api/context/' + encodeURIComponent(mid));
            if (r.ok) START_CTX.set(mid, await r.json());
            else if (r.status === 404) START_CTX.set(mid, null);
        } catch (e) { /* unreachable: retried on the next refresh */ }
        START_REQ.delete(mid);
        if (START_CTX.has(mid) && CALLS[0] && CALLS[0].mid === mid) refreshCalls();
    }

    // startTile is the square button with the first call's context pie (a
    // grey disk until or unless the composition is known) and its total;
    // a click opens the composition. Striped when above HOT.start.
    function startTile() {
        if (!CALLS.length) return '';
        const c = CALLS[0], raw = START_CTX.get(c.mid), j = raw ? startOnly(raw) : null, groups = j ? ctxGroups(j) : [], tot = j ? j.ctx : c.ctx;
        const pie = groups.length ? ctxPie(groups, Math.max(1, j.ctx || c.ctx), ctxKindName, true)
            : `<svg class="ctxpie mini" viewBox="0 0 200 200"><circle cx="100" cy="100" r="90" style="fill: var(--edge)"/></svg>`;
        const over = startOver(tot), tip = tr('start.tile.tip');
        return `<button class="ctxtile${over ? ' start' : ''}" onclick="ctxCall(0)"${over ? startAlarm(tot, tip) : ` title="${esc(tip)}"`}><span class="ctxtin"><span class="ctxtcap">${tr('start.cap')}</span><span class="ctxtpie">${pie}<b class="ctxtot">${fmt(tot)}</b></span></span></button>`;
    }

    // TILE_IN_CHART: callsCharts drew the tile next to the timeline, so the
    // segbar does not repeat it.
    let TILE_IN_CHART = false;

    // segSwitch is the row above the calls table: only the start-context tile
    // when the chart has no room for it. The view options (collapse tool runs,
    // hide short ones, segOptsHtml) are a section of the AI calls filter.
    function segSwitch() {
        const tile = TILE_IN_CHART || !CHARTS_ON ? '' : startTile();
        return tile ? `<div class="segbar">${tile}</div>` : '';
    }

    function segOptsHtml() {
        const segs = SEGS.some(x => x.mid);
        if (!segs && !CALLS.some(c => c.dur > 0)) return '';
        return `${segs ?`<label class="segsw" title="${tr('calls.seg.collapse.tip')}"><input type="checkbox"${SEG_COLLAPSED ? ' checked' : ''} onchange="segAll(this.checked)">${tr('calls.seg.collapse')}</label>` : ''}<label class="segsw" title="${tr('calls.seg.short.tip')}"><input type="checkbox"${SEG_MIN.on ? ' checked' : ''} onchange="segMinSet(this.checked, SEG_MIN.sec)">${tr('calls.seg.short')}<input type="number" class="segsec" min="0" step="1" value="${SEG_MIN.sec}" onclick="event.stopPropagation()" onchange="segMinSet(SEG_MIN.on, parseFloat(this.value))">${tr('calls.seg.short.unit')}</label>`;
    }

    // startOpen opens the start-context breakdown from its strip button, next
    // to the strip; the chart's tile opens the same, but needs the charts shown.
    function startOpen() {
        ctxCall(0);
        anchorTo(document.querySelector('#modal'), document.querySelector('#modal-box'), document.querySelector('#startbtn'));
    }

    // syncStartBtn shows the start-context button once the session has a call,
    // with the hazard look when that context is over the start threshold.
    function syncStartBtn() {
        const b = document.querySelector('#startbtn');
        if (!b) return;
        const c = CALLS[0];
        b.hidden = !c;
        if (!c) return;
        const raw = START_CTX.get(c.mid), tot = raw ? startOnly(raw).ctx : c.ctx;
        b.classList.toggle('start', startOver(tot));
    }

    function segOpen(i, ev) {
        if (ev) ev.stopPropagation();
        selectSession(SEGS[i].sub, {reveal: true, scroll: true, push: true});
    }
