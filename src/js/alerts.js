    // contents: attention alerts: per-poll state changes, sounds and the sound picker, alert buttons
    // --- attention alerts ---
    // Each poll compares the sessions' live states (node.state) with the
    // previous poll's. A session that starts asking a question (ask) or waiting
    // for a permission (perm), or a root session whose whole subtree went idle
    // (done), gets an ATTN mark: a sound plays once and its row stays
    // highlighted until clicked. A mark also goes away once its reason is gone (the human answered
    // in the terminal, a new turn started). The first poll after page load only
    // records the baseline.
    const ALERT_KEY = 'alerts';
    const ATTN_KEY = 'alerts.attn';
    const ATTN_PRIO = {done: 1, ask: 2, perm: 3};
    const ATTN_TIP = {ask: 'node.attn.ask', perm: 'node.attn.perm', done: 'node.attn.done'};
    const ALERT = {sound: true, blink: true, tone: 'chimes', vol: 60};
    // alert sounds, softest first: 'chimes' plays the files in /sounds/, the rest
    // are synthesized. Each synth plays a per-kind pattern of notes (BEEPS) from
    // its base pitch, a step apart; gain is calibrated for 100% volume.
    const SND = [
        {id: 'chimes'},
        {id: 'whisper', base: 440, step: .32, gain: .18, voice: () => tone({attack: .06, decay: .5})},
        {id: 'drop', base: 587, step: .26, gain: .25, voice: () => tone({attack: .02, decay: .35, sweep: .92})},
        {id: 'marimba', base: 392, step: .2, gain: .45, voice: () => tone({attack: .004, decay: .35, partials: [[1, 1], [4, .08]]})},
        {id: 'glass', base: 1047, step: .22, gain: .12, voice: () => tone({attack: .005, decay: .9})},
        {id: 'kalimba', base: 659, step: .18, gain: .35, voice: () => tone({attack: .002, decay: .45, partials: [[1, 1], [5.4, .12]]})},
        {id: 'bubble', base: 500, step: .14, gain: .25, voice: () => tone({attack: .005, decay: .12, sweep: 2})},
        {id: 'chime', base: 784, step: .22, gain: .2, voice: () => tone({attack: .003, decay: .7, partials: [[1, 1], [2.76, .25]]})},
        {id: 'pluck', base: 523, step: .18, gain: .4, voice: () => pluck({decay: .6})},
        {id: 'warmbell', base: 660, step: .25, gain: .18, voice: () => fmbell({ratio: 1.4, index: 1.2, decay: 1})},
        {id: 'woodblock', base: 880, step: .14, gain: .5, voice: () => tone({attack: .001, decay: .07, partials: [[1, 1], [2.3, .4]]})},
        {id: 'beep', base: 880, step: .16, gain: .25, voice: () => tone({wave: 'triangle', attack: .005, decay: .18})},
        {id: 'brightbell', base: 880, step: .2, gain: .16, voice: () => fmbell({ratio: 3.5, index: 2.5, decay: .9})},
        {id: 'xylophone', base: 1047, step: .13, gain: .35, voice: () => tone({attack: .001, decay: .18, partials: [[1, 1], [3, .3], [6.2, .1]]})},
        {id: 'ping', base: 1568, step: .11, gain: .25, voice: () => tone({attack: .002, decay: .12})},
        {id: 'buzzer', base: 1100, step: .11, gain: .09, voice: () => tone({wave: 'sawtooth', attack: .004, decay: .1})},
        {id: 'alarm', base: 1320, step: .1, gain: .1, voice: () => tone({wave: 'square', attack: .004, decay: .08})},
    ];
    const SND_LABEL = {
        chimes: 'snd.chimes', whisper: 'snd.whisper', drop: 'snd.drop', marimba: 'snd.marimba', glass: 'snd.glass',
        kalimba: 'snd.kalimba', bubble: 'snd.bubble', chime: 'snd.chime', pluck: 'snd.pluck', warmbell: 'snd.warmbell',
        woodblock: 'snd.woodblock', beep: 'snd.beep', brightbell: 'snd.brightbell', xylophone: 'snd.xylophone',
        ping: 'snd.ping', buzzer: 'snd.buzzer', alarm: 'snd.alarm',
    };
    // settings saved by earlier versions: soft/sharp, then levels 1..5
    const SND_OLD = {soft: 'chimes', sharp: 'alarm', 1: 'chimes', 2: 'drop', 3: 'beep', 4: 'buzzer', 5: 'alarm'};
    // notes per alert kind: [pitch relative to the sound's base, start in steps]
    const BEEPS = {
        ask: [[1, 0], [4 / 3, 1]],
        perm: [[1, 0], [1, 1], [1, 2]],
        done: [[1, 0], [1.25, 1], [1.5, 2]],
    };

    // voices: (ctx, out, freq, t, gain) => schedules one note into out

    // tone: oscillator partials with an attack/decay envelope, optionally gliding by sweep
    function tone({wave = 'sine', attack = .01, decay = .3, partials = [[1, 1]], sweep = 0}) {
        return (c, out, f, t, g) => {
            for (const [mul, amp] of partials) {
                const o = c.createOscillator(), e = c.createGain();
                o.type = wave;
                o.frequency.setValueAtTime(f * mul, t);
                if (sweep) o.frequency.exponentialRampToValueAtTime(f * mul * sweep, t + decay);
                e.gain.setValueAtTime(0, t);
                e.gain.linearRampToValueAtTime(g * amp, t + attack);
                e.gain.exponentialRampToValueAtTime(.0001, t + attack + decay);
                o.connect(e).connect(out);
                o.start(t);
                o.stop(t + attack + decay + .05);
            }
        };
    }

    // pluck: a short noise burst through a resonant band-pass, like a plucked string
    function pluck({decay = .5}) {
        return (c, out, f, t, g) => {
            const len = Math.floor(c.sampleRate * .02), buf = c.createBuffer(1, len, c.sampleRate), d = buf.getChannelData(0);
            for (let i = 0; i < len; i++) d[i] = (Math.random() * 2 - 1) * (1 - i / len);
            const src = c.createBufferSource(), bp = c.createBiquadFilter(), e = c.createGain();
            src.buffer = buf;
            bp.type = 'bandpass';
            bp.frequency.value = f;
            bp.Q.value = 30;
            e.gain.setValueAtTime(g * 6, t);
            e.gain.exponentialRampToValueAtTime(.0001, t + decay);
            src.connect(bp).connect(e).connect(out);
            src.start(t);
        };
    }

    // fmbell: frequency modulation at a non-integer ratio gives a metallic shimmer
    function fmbell({ratio, index, decay}) {
        return (c, out, f, t, g) => {
            const car = c.createOscillator(), mod = c.createOscillator(), mg = c.createGain(), e = c.createGain();
            car.frequency.value = f;
            mod.frequency.value = f * ratio;
            mg.gain.setValueAtTime(f * index, t);
            mg.gain.exponentialRampToValueAtTime(1, t + decay);
            mod.connect(mg).connect(car.frequency);
            e.gain.setValueAtTime(0, t);
            e.gain.linearRampToValueAtTime(g, t + .005);
            e.gain.exponentialRampToValueAtTime(.0001, t + decay);
            car.connect(e).connect(out);
            car.start(t);
            mod.start(t);
            car.stop(t + decay + .05);
            mod.stop(t + decay + .05);
        };
    }

    let actx = null;
    let ATTN = {}; // session id -> 'ask' | 'perm' | 'done'
    let LIVE = null; // session id -> state at the previous poll; root ids also as '^' + id -> subtree state
    const SOUNDS = {};
    // the browser refuses to play until the human interacts with the page (autoplay policy)
    let sndBlocked = typeof navigator !== 'undefined' && !!navigator.userActivation && !navigator.userActivation.hasBeenActive;

    function loadAlerts() {
        if (typeof localStorage === 'undefined') return;
        try {
            const a = JSON.parse(localStorage.getItem(ALERT_KEY));
            if (a) {
                ALERT.sound = a.sound !== false;
                ALERT.blink = a.blink !== false;
                ALERT.tone = SND.some(x => x.id === a.tone) ? a.tone : SND_OLD[a.tone] || 'chimes';
                ALERT.vol = Number.isFinite(a.vol) ? Math.min(100, Math.max(5, a.vol)) : 60;
            }
            ATTN = JSON.parse(localStorage.getItem(ATTN_KEY)) || {};
        } catch (e) { }
    }

    function saveAlerts() {
        if (typeof localStorage === 'undefined') return;
        try {
            localStorage.setItem(ALERT_KEY, JSON.stringify(ALERT));
            localStorage.setItem(ATTN_KEY, JSON.stringify(ATTN));
        } catch (e) { }
    }

    function topAttn(a, b) {
        return !a || (b && ATTN_PRIO[b] > ATTN_PRIO[a]) ? b : a;
    }

    const isWorking = s => s === 'busy' || s === 'ask' || s === 'perm';

    // subtreeState: 'busy' while any session of the subtree works or waits for the human, else the root's own state
    function subtreeState(n) {
        const any = (function walk(x) {
            return isWorking(x.state) || x.children.some(walk);
        })(n);
        return any ? 'busy' : n.state || '';
    }

    function scanAlerts(tree) {
        const cur = {}, nodes = [];
        (function walk(ns, root) {
            for (const n of ns) {
                cur[n.id] = n.state || '';
                nodes.push(n);
                if (root) cur['^' + n.id] = subtreeState(n);
                walk(n.children, false);
            }
        })(tree, true);
        let ring = null;
        if (LIVE) {
            for (const n of nodes) {
                const s = cur[n.id], p = LIVE[n.id] || '';
                if (s !== p && (s === 'ask' || s === 'perm')) {
                    ATTN[n.id] = s;
                    ring = topAttn(ring, s);
                }
                const rk = '^' + n.id;
                if (rk in cur && cur[rk] === 'idle' && isWorking(LIVE[rk])) {
                    ATTN[n.id] = 'done';
                    ring = topAttn(ring, 'done');
                }
            }
        }
        for (const [id, kind] of Object.entries(ATTN)) {
            const s = cur[id];
            if (s === undefined || (kind !== 'done' && s !== kind) || (kind === 'done' && isWorking(s))) delete ATTN[id];
        }
        LIVE = cur;
        saveAlerts();
        if (ring && ALERT.sound) playAlert(ring);
    }

    function playAlert(kind) {
        const snd = SND.find(x => x.id === ALERT.tone);
        if (snd && snd.voice && playSynth(kind, snd)) return;
        const a = SOUNDS[kind] || (SOUNDS[kind] = new Audio('/sounds/' + kind + '.oga'));
        a.volume = ALERT.vol / 100;
        a.currentTime = 0;
        const p = a.play();
        if (p && p.catch) p.catch(() => {
            // autoplay policy: no sound until the human interacts with the page
            sndBlocked = true;
            syncAlertBtns();
        });
    }

    // playSynth: a synthesized sound via Web Audio; false when the browser has none (falls back to the chime files)
    function playSynth(kind, snd) {
        const AC = typeof AudioContext !== 'undefined' ? AudioContext : null;
        if (!AC) return false;
        actx = actx || new AC();
        if (actx.state === 'suspended') actx.resume();
        if (actx.state === 'suspended' && navigator.userActivation && !navigator.userActivation.hasBeenActive) {
            // autoplay policy: no sound until the human interacts with the page
            sndBlocked = true;
            syncAlertBtns();
            return true;
        }
        const out = actx.createGain(), voice = snd.voice(), t0 = actx.currentTime + .02;
        out.gain.value = ALERT.vol / 100;
        out.connect(actx.destination);
        for (const [r, i] of BEEPS[kind]) voice(actx, out, snd.base * r, t0 + i * snd.step, snd.gain);
        return true;
    }

    // nodeAttn: the mark a row shows — its own, or, when collapsed, the strongest one hidden inside
    function nodeAttn(s, open) {
        if (!ALERT.blink) return null;
        let inner = null;
        if (!open) (function walk(ns) {
            for (const k of ns) {
                inner = topAttn(inner, ATTN[k.id]);
                walk(k.children);
            }
        })(s.children);
        const own = ATTN[s.id] || null;
        return {kind: topAttn(own, inner), own};
    }

    function dismissAttn(id) {
        if (!ATTN[id]) return;
        delete ATTN[id];
        saveAlerts();
        render();
    }

    function syncAlertBtns() {
        const sb = document.querySelector('#sndbtn'), bb = document.querySelector('#blinkbtn');
        sb.checked = ALERT.sound;
        bb.checked = ALERT.blink;
        const sl = document.querySelector('#sndchk'), bl = document.querySelector('#blinkchk');
        const blocked = sndBlocked && ALERT.sound, gear = document.querySelector('#gearbtn');
        sl.classList.toggle('blocked', blocked);
        sl.title = blocked ? tr('alert.sound.blocked') : tr(ALERT.sound ? 'alert.sound.on' : 'alert.sound.off');
        // the gear menu is closed most of the time: the gear itself turns amber
        gear.classList.toggle('blocked', blocked);
        gear.title = blocked ? tr('alert.sound.blocked') : tr('gear.title');
        bl.title = tr(ALERT.blink ? 'alert.blink.on' : 'alert.blink.off');
        document.querySelector('#sndonlbl').textContent = tr('alert.sound.lbl');
        document.querySelector('#blinkonlbl').textContent = tr('alert.blink.lbl');
    }

    // buildSoundPicker: the settings' sound list and volume; rebuilt on language change only,
    // not in syncAlertBtns — that runs on the first click and would close an open dropdown
    function buildSoundPicker() {
        document.querySelector('#gearsound').textContent = tr('gear.sound');
        const sel = document.querySelector('#sndsel');
        sel.title = tr('gear.sound.tip');
        sel.innerHTML = SND.map(x => `<option value="${x.id}">${esc(tr(SND_LABEL[x.id]))}</option>`).join('');
        sel.value = ALERT.tone;
        document.querySelector('#sndplay').title = tr('gear.sound.play');
        document.querySelector('#sndvollbl').textContent = tr('gear.sound.vol');
        document.querySelector('#sndvol').value = ALERT.vol;
        document.querySelector('#sndvolv').textContent = ALERT.vol + '%';
    }

    document.querySelector('#sndbtn').addEventListener('change', () => {
        ALERT.sound = !ALERT.sound;
        saveAlerts();
        syncAlertBtns();
        if (ALERT.sound) playAlert('ask'); // a sample: proves sound reaches the speakers
    });
    document.querySelector('#sndsel').addEventListener('change', e => {
        ALERT.tone = e.target.value;
        saveAlerts();
        playAlert('ask'); // a sample of the chosen sound
    });
    document.querySelector('#sndplay').addEventListener('click', () => playAlert('ask'));
    document.querySelector('#sndvol').addEventListener('input', e => {
        ALERT.vol = Number(e.target.value);
        document.querySelector('#sndvolv').textContent = ALERT.vol + '%';
        saveAlerts();
    });
    document.querySelector('#sndvol').addEventListener('change', () => playAlert('ask'));
    document.querySelector('#blinkbtn').addEventListener('change', () => {
        ALERT.blink = !ALERT.blink;
        saveAlerts();
        syncAlertBtns();
        render();
    });
    // any interaction unlocks audio for the page
    ['pointerdown', 'keydown'].forEach(ev => document.addEventListener(ev, () => {
        if (!sndBlocked) return;
        sndBlocked = false;
        syncAlertBtns();
    }, true));
    loadAlerts();
