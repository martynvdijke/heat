import './theme';
import { showToast } from './toast';
import { StartLightsEngine } from './startlights-core';
import { CommentaryTicker } from './commentary';
import { connectWithRetry, type HeatSocket } from './ws';

interface ControllerRacer {
    id: number;
    name: string;
    profile_picture: string;
    car_color: string;
    car_name: string;
    points: number;
    rank: number;
    position: number;
}

let raceState = 'stopped';
let elapsedMs = 0;
let totalLaps = 0;
let controllerRacers: ControllerRacer[] = [];
let currentLap = 0;
let lapRecords: any[] = [];
let hasLapData = false;
let serverStandings: any[] = [];
let raceActionPending = false;

const lastErrorToastAt = new Map<string, number>();
function notifyError(key: string, message: string): void {
    const now = Date.now();
    if (now - (lastErrorToastAt.get(key) || 0) < 15000) return;
    lastErrorToastAt.set(key, now);
    showToast(message, 'error');
}

// --- Inline Start Lights Widget ---
function widgetSetLightState(lightNum: number, state: 'off' | 'red' | 'green'): void {
    const bulb = document.querySelector(`#controller-start-lights #start-light-${lightNum} .start-light-bulb`);
    if (!bulb) return;
    bulb.className = 'start-light-bulb';
    if (state === 'red') {
        bulb.classList.add('red');
    } else if (state === 'green') {
        bulb.classList.add('green');
    }
}

function widgetShowMessage(_text: string, _subtext = ''): void {
    // The inline widget only shows a status line; message text is not rendered.
}

function widgetShowStatusBar(text: string): void {
    const bar = document.getElementById('start-status-bar');
    if (bar) bar.textContent = text;
}

const startLightsEngine = new StartLightsEngine({
    setLightState: widgetSetLightState,
    showMessage: widgetShowMessage,
    showStatusBar: widgetShowStatusBar
});

function updateAbortButton(): void {
    const btn = document.getElementById('abort-start-lights') as HTMLButtonElement | null;
    if (!btn) return;
    btn.disabled = !startLightsEngine.isRunning;
}

let controllerSocket: HeatSocket | null = null;
let controllerCommentary: CommentaryTicker | null = null;

const presenceMap = new Map<string, { role: string; racer_id?: number }>();

function renderPresenceSummary(): void {
    const el = document.getElementById('presence-summary');
    if (!el) return;
    let players = 0;
    let controllers = 0;
    let spectators = 0;
    for (const v of presenceMap.values()) {
        if (v.role === 'player') players++;
        else if (v.role === 'controller') controllers++;
        else spectators++;
    }
    el.textContent = `${players} player${players !== 1 ? 's' : ''} \u00b7 ${controllers} controller${controllers !== 1 ? 's' : ''} \u00b7 ${spectators} spectator${spectators !== 1 ? 's' : ''}`;
}

function connectControllerWebSocket(): void {
    const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
    const url = `${protocol}//${window.location.host}/ws`;
    controllerSocket = connectWithRetry(url, {
        topics: ['flags', 'racers', 'commentary', 'weather', 'race_state', 'standings', 'game_mechanics', 'sound', 'lap_replay', 'telemetry', 'presence', 'race_radio'],
        onOpen: () => { (window as any).__controllerWsConnected = true; },
        onStatusChange: (s) => { (window as any).__controllerWsConnected = (s === 'open'); },
        onMessage: (msg) => {
            if (msg.type === 'flag' && msg.payload?.flag === 'startlights') {
                try { startLightsEngine.handleCommand(msg.payload); } catch { /* ignore */ }
                updateAbortButton();
            } else if (msg.type === 'commentary') {
                controllerCommentary?.handleEnvelope(msg);
            } else if (msg.type === 'presence') {
                const p = msg.payload;
                const cid = p?.connection_id as string | undefined;
                if (cid) {
                    if (p.event === 'join') {
                        presenceMap.set(cid, { role: p.role, racer_id: p.racer_id });
                    } else if (p.event === 'leave') {
                        presenceMap.delete(cid);
                    }
                    renderPresenceSummary();
                }
            } else if (msg.type === 'racers') {
                controllerRacers = msg.payload;
                renderStandings();
                populateDriverSelect();
            } else if (msg.type === 'race_state') {
                applyRaceState(msg.payload);
            } else if (msg.type === 'standings') {
                applyStandings(msg.payload);
            } else if (msg.type === 'race_radio') {
                const radio = msg.payload;
                if (radio) showToast(`📻 ${radio.racer_name || 'Race control'}: ${radio.message}`, 'info');
            } else if (msg.type === 'hello' || msg.type === 'resync') {
                if (msg.snapshot?.racers) {
                    controllerRacers = msg.snapshot.racers;
                    renderStandings();
                    populateDriverSelect();
                }
                applyRaceState(msg.snapshot?.race_state);
                applyStandings(msg.snapshot?.standings);
                if (msg.snapshot?.flags) {
                    for (const f of msg.snapshot.flags as any[]) {
                        const flag = f.flag ?? f.type ?? '';
                        if (flag === 'safety') { safetyActive = true; redFlagActive = false; }
                        else if (flag === 'red') { redFlagActive = true; safetyActive = false; }
                        else if (flag === 'clear' || flag === 'green') { safetyActive = false; redFlagActive = false; }
                    }
                    // refresh flag UI if buttons exist
                    const safetyBtn = document.querySelector('[data-action="toggleSafetyCar"]') as HTMLButtonElement | null;
                    if (safetyBtn) {
                        safetyBtn.classList.toggle('active-flag', safetyActive);
                        safetyBtn.setAttribute('aria-pressed', String(safetyActive));
                        safetyBtn.innerHTML = safetyActive ? '<i class="fa-solid fa-car-side me-2" aria-hidden="true"></i>Safety ON' : '<i class="fa-solid fa-car-side me-2" aria-hidden="true"></i>Safety OFF';
                    }
                    const redBtn = document.querySelector('[data-action="toggleRedFlag"]') as HTMLButtonElement | null;
                    if (redBtn) {
                        redBtn.classList.toggle('active-flag', redFlagActive);
                        redBtn.setAttribute('aria-pressed', String(redFlagActive));
                        redBtn.innerHTML = redFlagActive ? '<i class="fa-solid fa-circle-exclamation me-2" aria-hidden="true"></i>Red Flag ON' : '<i class="fa-solid fa-circle-exclamation me-2" aria-hidden="true"></i>Red Flag OFF';
                    }
                }
            } else if (msg.type === 'error') {
                console.warn((msg as any).message ?? msg);
            }
        },
    });
}

// Keep the Abort button state in sync with the engine phase.
setInterval(updateAbortButton, 500);

function formatElapsed(ms: number): string {
    const total = Math.floor((ms || 0) / 1000);
    const h = Math.floor(total / 3600);
    const m = Math.floor((total % 3600) / 60);
    const s = total % 60;
    const mm = m.toString().padStart(2, '0');
    const ss = s.toString().padStart(2, '0');
    return h > 0 ? `${h}:${mm}:${ss}` : `${mm}:${ss}`;
}

// Server-authoritative race state: the controller no longer runs its own clock.
function applyRaceState(s: { state: string; elapsed_ms: number; current_lap: number; total_laps: number } | undefined): void {
    if (!s) return;
    raceState = s.state;
    currentLap = s.current_lap;
    elapsedMs = s.elapsed_ms || 0;
    totalLaps = s.total_laps || 0;
    const timerEl = document.getElementById('race-timer');
    if (timerEl) timerEl.textContent = formatElapsed(elapsedMs);
    updateStatus();
}

function applyStandings(list: any[] | undefined): void {
    if (!Array.isArray(list)) return;
    serverStandings = list;
    renderStandings();
}

async function postRaceAction(action: string): Promise<void> {
    if (raceActionPending) return;
    raceActionPending = true;
    const buttons = Array.from(document.querySelectorAll<HTMLButtonElement>(
        '[data-action="startRace"], [data-action="pauseRace"], [data-action="stopRace"]'
    ));
    buttons.forEach((b) => { b.disabled = true; });
    const body: Record<string, unknown> = { action };
    if (action === 'start') {
        const laps = parseInt((document.getElementById('race-laps') as HTMLInputElement | null)?.value || '');
        if (laps > 0) body.total_laps = laps;
    }
    try {
        const res = await fetch('/api/race/state', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(body)
        });
        if (!res.ok) {
            let message = 'Race control action failed';
            try {
                const err = await res.json();
                if (err?.error) message = `Race control: ${err.error}`;
            } catch { /* ignore non-JSON errors */ }
            showToast(message, 'error');
            return;
        }
        applyRaceState(await res.json());
    } catch {
        showToast('Race control action failed', 'error');
    } finally {
        raceActionPending = false;
        buttons.forEach((b) => { b.disabled = false; });
    }
}

async function loadControllerData(): Promise<void> {
    try {
        const [racersRes, tracksRes] = await Promise.all([
            fetch('/api/racers'),
            fetch('/api/tracks?owned=1')
        ]);
        if (!racersRes.ok || !tracksRes.ok) throw new Error('Failed to load controller data');
        controllerRacers = await racersRes.json();
        const tracks = await tracksRes.json();
        renderStandings();
        populateDriverSelect();
        const trackSelect = document.getElementById('track-select') as HTMLSelectElement;
        const boardGame = tracks.filter((t: any) => t.is_board_game);
        const custom = tracks.filter((t: any) => !t.is_board_game);
        const appendGroup = (label: string, list: any[]) => {
            if (!list.length) return;
            const group = document.createElement('optgroup');
            group.label = label;
            list.forEach((t: any) => {
                const opt = document.createElement('option');
                opt.value = t.id;
                opt.textContent = `${t.country} - ${t.name}`;
                group.appendChild(opt);
            });
            trackSelect.appendChild(group);
        };
        appendGroup('Board Game', boardGame);
        appendGroup('Custom', custom);

        loadWeatherChip();
        loadLapRecords();
        loadNextRace();
        renderWeatherSchedule();
    } catch {
        notifyError('controller-load', 'Could not load race data.');
        const list = document.getElementById('standings-list');
        if (list) {
            list.innerHTML = `<p class="text-center opacity-75 py-2">Could not load race data. <button type="button" class="btn btn-sm btn-outline-secondary" id="controller-retry-btn">Retry</button></p>`;
            document.getElementById('controller-retry-btn')?.addEventListener('click', () => {
                void loadControllerData();
            }, { once: true });
        }
    }
}

async function loadLapRecords(): Promise<void> {
    try {
        const res = await fetch('/api/lap-records?race_id=0');
        if (!res.ok) throw new Error('Failed to load lap records');
        lapRecords = await res.json();
        hasLapData = Array.isArray(lapRecords) && lapRecords.length > 0;
    } catch {
        hasLapData = false;
        notifyError('lap-records', 'Could not load lap records.');
    }
    renderStandings();
}

// Gap to leader per driver: completed laps = max lap_number for the driver;
// leader laps = max lap_number where position == 1. LEAD for the leader,
// +N for gap >= 1, empty when on the same lap as the leader.
function computeGaps(): Map<number, string> {
    const gaps = new Map<number, string>();
    if (!hasLapData) return gaps;
    const completed = new Map<number, number>();
    let leaderLaps = 0;
    let leaderRacerId = -1;
    for (const rec of lapRecords) {
        const cur = completed.get(rec.racer_id) ?? 0;
        if (rec.lap_number > cur) completed.set(rec.racer_id, rec.lap_number);
        if (rec.position === 1 && rec.lap_number > leaderLaps) {
            leaderLaps = rec.lap_number;
            leaderRacerId = rec.racer_id;
        }
    }
    if (leaderRacerId === -1) {
        for (const [rid, laps] of completed) {
            if (laps > leaderLaps) { leaderLaps = laps; leaderRacerId = rid; }
        }
    }
    for (const r of controllerRacers) {
        const done = completed.get(r.id) ?? 0;
        const gap = leaderLaps - done;
        if (r.id === leaderRacerId) gaps.set(r.id, 'LEAD');
        else if (gap >= 1) gaps.set(r.id, `+${gap}`);
        else gaps.set(r.id, '');
    }
    return gaps;
}

function renderStandings(): void {
    const sorted = [...controllerRacers].sort((a, b) => a.position - b.position);
    const serverGaps = new Map<number, string>();
    for (const s of serverStandings) serverGaps.set(s.racer_id, s.gap ?? '');
    const localGaps = serverStandings.length ? null : computeGaps();
    const showGaps = serverStandings.length > 0 || hasLapData;
    document.getElementById('standings-list')!.innerHTML = sorted.map((r, i) => {
        const gap = serverGaps.size ? (serverGaps.get(r.id) ?? '') : (localGaps?.get(r.id) ?? '');
        return `
        <div class="driver-row ${i === 0 ? 'active' : ''}">
            <div class="position-btn btn ${r.position === 1 ? 'btn-warning' : r.position <= 3 ? 'btn-secondary' : 'btn-outline-light'} me-2">
                ${r.position}
            </div>
            <img src="${r.profile_picture}" class="rounded-circle me-2" width="32" height="32" onerror="this.style.display='none'">
            <div class="flex-grow-1">
                <div class="fw-bold small">${r.name}</div>
                <small class="opacity-50">${r.car_name}</small>
            </div>
            ${showGaps ? `<span class="gap-cell ${gap === 'LEAD' ? 'gap-lead' : ''}" title="Gap to leader">${gap}</span>` : ''}
            <button class="btn btn-sm btn-outline-info ms-1" onclick="triggerBlueFlag(${r.id}, '${r.name}')" title="Blue Flag" aria-label="Blue flag">
                <i class="fa-solid fa-flag" aria-hidden="true"></i>
            </button>
            <button class="btn btn-sm btn-outline-secondary ms-1" onclick="triggerBlackWhiteFlag(${r.id}, '${r.name}')" title="Black & White Flag" aria-label="Black and white flag">
                <i class="fa-solid fa-flag-checkered" aria-hidden="true"></i>
            </button>
            <button class="btn btn-sm btn-outline-secondary ms-1" onclick="moveUp(${r.id})" title="Move up" aria-label="Move driver up">
                <i class="fa-solid fa-chevron-up" aria-hidden="true"></i>
            </button>
            <button class="btn btn-sm btn-outline-secondary ms-1" onclick="moveDown(${r.id})" title="Move down" aria-label="Move driver down">
                <i class="fa-solid fa-chevron-down" aria-hidden="true"></i>
            </button>
        </div>
    `;
    }).join('');
}

function startRace(): void {
    postRaceAction('start');
}

function pauseRace(): void {
    // The Pause button toggles between pause and resume.
    postRaceAction(raceState === 'paused' ? 'resume' : 'pause');
}

function stopRace(): void {
    postRaceAction('stop');
}

function confirmStopRace(): void {
    if (raceActionPending) return;
    if (confirm('Stop the race? The timer will end and race control returns to ready.')) {
        stopRace();
    }
}

function updateStatus(): void {
    const dot = document.getElementById('status-dot')!;
    const status = document.getElementById('race-status')!;
    const state = document.getElementById('race-state')!;
    dot.className = 'status-indicator';
    switch (raceState) {
        case 'racing':
            dot.classList.add('racing');
            status.textContent = 'RACING';
            state.textContent = 'GREEN FLAG';
            break;
        case 'paused':
            dot.classList.add('ready');
            status.textContent = 'PAUSED';
            state.textContent = 'YELLOW FLAG';
            break;
        default:
            dot.classList.add('stopped');
            status.textContent = 'STOPPED';
            state.textContent = 'READY';
    }
    document.getElementById('current-lap')!.textContent = String(currentLap);
}

function shuffleGrid(): void {
    const shuffled = [...controllerRacers].sort(() => Math.random() - 0.5);
    shuffled.forEach((r, i) => {
        r.rank = i + 1;
        r.position = 100 - i;
    });
    fetch('/api/racers', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(controllerRacers)
    }).then(() => renderStandings());
}

function moveUp(id: number): void {
    const racer = controllerRacers.find(r => r.id === id);
    if (racer && racer.position > 1) {
        const targetPos = racer.position - 1;
        const other = controllerRacers.find(o => o.id !== id && o.position === targetPos);
        if (other) {
            other.position = racer.position;
            racer.position = targetPos;
        }
        savePositions();
    }
}

function moveDown(id: number): void {
    const racer = controllerRacers.find(r => r.id === id);
    if (racer) {
        const targetPos = racer.position + 1;
        const other = controllerRacers.find(o => o.id !== id && o.position === targetPos);
        if (other) {
            other.position = racer.position;
            racer.position = targetPos;
        }
        savePositions();
    }
}

function savePositions(): void {
    fetch('/api/racers', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(controllerRacers)
    }).then(() => renderStandings());
}

let safetyActive = false;
let redFlagActive = false;

function toggleSafetyCar(btn: HTMLButtonElement): void {
    safetyActive = !safetyActive;
    btn.classList.toggle('active-flag', safetyActive);
    btn.setAttribute('aria-pressed', String(safetyActive));
    btn.innerHTML = safetyActive
        ? '<i class="fa-solid fa-car-side me-2" aria-hidden="true"></i>Safety ON'
        : '<i class="fa-solid fa-car-side me-2" aria-hidden="true"></i>Safety OFF';
    void broadcastMessage({ type: 'flag', flag: safetyActive ? 'safety' : 'clear', state: safetyActive ? 'on' : 'off' });
}

function toggleRedFlag(btn: HTMLButtonElement): void {
    redFlagActive = !redFlagActive;
    btn.classList.toggle('active-flag', redFlagActive);
    btn.setAttribute('aria-pressed', String(redFlagActive));
    btn.innerHTML = redFlagActive
        ? '<i class="fa-solid fa-circle-exclamation me-2" aria-hidden="true"></i>Red Flag ON'
        : '<i class="fa-solid fa-circle-exclamation me-2" aria-hidden="true"></i>Red Flag OFF';
    void broadcastMessage({ type: 'flag', flag: redFlagActive ? 'red' : 'clear', state: redFlagActive ? 'on' : 'off' });
}

function triggerYellowFlag(): void {
    void broadcastMessage({ type: 'flag', flag: 'yellow', state: 'on' });
    setTimeout(() => broadcastMessage({ type: 'flag', flag: 'yellow', state: 'off' }), 5000);
}

function triggerChequeredFlag(): void {
    void broadcastMessage({ type: 'flag', flag: 'chequered', state: 'on' });
    setTimeout(() => broadcastMessage({ type: 'flag', flag: 'chequered', state: 'off' }), 8000);
}

function populateDriverSelect(): void {
    const select = document.getElementById('flag-driver-select') as HTMLSelectElement;
    if (select) {
        select.innerHTML = '<option value="">Select driver...</option>' +
            controllerRacers.map(r => `<option value="${r.id}">${r.name}</option>`).join('');
    }
    const commentarySelect = document.getElementById('commentary-racer-select') as HTMLSelectElement;
    if (commentarySelect) {
        commentarySelect.innerHTML = '<option value="">Driver...</option>' +
            controllerRacers.map(r => `<option value="${r.id}">${r.name}</option>`).join('');
    }
}

async function sendCommentary(): Promise<void> {
    const messageInput = document.getElementById('commentary-message') as HTMLInputElement;
    const message = (messageInput?.value || '').trim();
    if (!message) {
        showToast('Enter a commentary message', 'warning');
        return;
    }
    const select = document.getElementById('commentary-racer-select') as HTMLSelectElement;
    const racerId = select ? parseInt(select.value) : 0;
    const lap = parseInt((document.getElementById('record-lap-number') as HTMLInputElement)?.value || '0') || 0;
    try {
        const res = await fetch('/api/commentary', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ race_id: 0, lap, racer_id: racerId || undefined, message })
        });
        if (!res.ok) throw new Error('Failed to send commentary');
        if (messageInput) messageInput.value = '';
        if (select) select.value = '';
        showToast('Commentary sent', 'success');
    } catch {
        showToast('Failed to send commentary', 'error');
    }
}

async function sendBlueFlag(): Promise<void> {
    const select = document.getElementById('flag-driver-select') as HTMLSelectElement;
    const id = parseInt(select.value);
    if (!id) { showToast('Select a driver first', 'warning'); return; }
    const name = select.options[select.selectedIndex]?.text || '';
    await broadcastMessage({ type: 'flag', flag: 'blue', racer_id: id, racer_name: name });
}

async function sendBlackWhiteFlag(): Promise<void> {
    const select = document.getElementById('flag-driver-select') as HTMLSelectElement;
    const id = parseInt(select.value);
    if (!id) { showToast('Select a driver first', 'warning'); return; }
    const name = select.options[select.selectedIndex]?.text || '';
    await broadcastMessage({ type: 'flag', flag: 'blackwhite', racer_id: id, racer_name: name });
}

let wledEnabled = false;
let wledArmed = false;

function renderWLEDButton(): void {
    const btn = document.getElementById('wled-arm-btn') as HTMLButtonElement | null;
    if (!btn) return;
    btn.disabled = !wledEnabled;
    btn.classList.toggle('active-flag', wledArmed);
    btn.setAttribute('aria-label', 'Toggle WLED light sync');
    btn.setAttribute('aria-pressed', String(wledArmed));
    btn.innerHTML = wledArmed
        ? '<i class="fa-solid fa-lightbulb me-2" aria-hidden="true"></i>WLED Sync ON'
        : '<i class="fa-solid fa-lightbulb me-2" aria-hidden="true"></i>WLED Sync OFF';
}

function loadWLEDStatus(): void {
    fetch('/api/wled/status')
        .then(res => {
            if (!res.ok) throw new Error('WLED status failed');
            return res.json();
        })
        .then((data: { enabled: boolean; armed: boolean }) => {
            wledEnabled = !!data.enabled;
            wledArmed = !!data.armed;
            renderWLEDButton();
        })
        .catch(() => {
            notifyError('wled-status', 'Could not load WLED sync status.');
        });
}

let wledPending = false;
async function toggleWLED(): Promise<void> {
    if (wledPending) return;
    if (!wledEnabled) {
        showToast('Enable WLED in admin settings first', 'warning');
        return;
    }
    wledPending = true;
    const btn = document.getElementById('wled-arm-btn') as HTMLButtonElement | null;
    wledArmed = !wledArmed;
    renderWLEDButton();
    if (btn) btn.disabled = true;
    try {
        const res = await fetch('/api/wled/arm', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ armed: wledArmed })
        });
        if (!res.ok) throw new Error('WLED arm failed');
    } catch {
        wledArmed = !wledArmed;
        showToast('Failed to toggle WLED sync', 'error');
    } finally {
        wledPending = false;
        renderWLEDButton();
    }
}

function triggerBlueFlag(id: number, name: string): void {
    void broadcastMessage({ type: 'flag', flag: 'blue', racer_id: id, racer_name: name });
}

function triggerBlackWhiteFlag(id: number, name: string): void {
    void broadcastMessage({ type: 'flag', flag: 'blackwhite', racer_id: id, racer_name: name });
}

async function saveRaceSettings(): Promise<void> {
    const track = (document.getElementById('track-select') as HTMLSelectElement).value;
    const laps = parseInt((document.getElementById('race-laps') as HTMLInputElement).value) || 53;
    const name = (document.getElementById('race-name') as HTMLInputElement).value;
    try {
        const res = await fetch('/api/race-info', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({
                track_id: track || 'monza',
                laps: laps,
                name: name,
                is_oneoff: (document.getElementById('race-type') as HTMLSelectElement).value === 'oneoff'
            })
        });
        if (!res.ok) throw new Error('Failed to save race settings');
        await loadNextRace();
        showToast('Race settings saved', 'success');
    } catch {
        showToast('Failed to save race settings', 'error');
    }
}

// Next-race countdown
function renderNextRace(nextRaceDate: string): void {
    const line = document.getElementById('next-race-line');
    if (!line) return;
    if (!nextRaceDate) { line.hidden = true; line.textContent = ''; return; }
    const date = new Date(`${nextRaceDate}T00:00:00`);
    if (isNaN(date.getTime())) { line.hidden = true; line.textContent = ''; return; }
    const today = new Date();
    today.setHours(0, 0, 0, 0);
    const diffDays = Math.round((date.getTime() - today.getTime()) / 86400000);
    let when: string;
    if (diffDays === 0) when = 'today';
    else if (diffDays === 1) when = 'tomorrow';
    else if (diffDays > 1) when = `in ${diffDays} days`;
    else when = `${Math.abs(diffDays)} days ago`;
    line.textContent = `Next race: ${nextRaceDate} · ${when}`;
    line.hidden = false;
}

async function loadNextRace(): Promise<void> {
    try {
        const res = await fetch('/api/race-info');
        if (!res.ok) throw new Error('Failed to load next race');
        const info = await res.json();
        renderNextRace(info.next_race_date || '');
    } catch {
        notifyError('next-race', 'Could not load next race schedule.');
    }
}

async function saveRaceResult(): Promise<void> {
    const raceType = (document.getElementById('race-type') as HTMLSelectElement).value;
    const results = controllerRacers.map(r => ({
        racer_id: r.id,
        racer_name: r.name,
        position: r.position,
        points: getPointsForPosition(r.position),
        fastestLap: r.position === 1,
        finished: true
    }));
    try {
        const res = await fetch('/api/race-history', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({
                name: (document.getElementById('race-name') as HTMLInputElement).value || `Race ${new Date().toLocaleDateString()}`,
                race_date: new Date().toISOString().split('T')[0],
                country: ((document.getElementById('track-select') as HTMLSelectElement).selectedOptions[0]?.text?.split(' - ')[0]) || 'Unknown',
                track: ((document.getElementById('track-select') as HTMLSelectElement).selectedOptions[0]?.text?.split(' - ')[1]) || 'Unknown',
                track_id: (document.getElementById('track-select') as HTMLSelectElement).value || 'monza',
                total_laps: parseInt((document.getElementById('race-laps') as HTMLInputElement).value) || 53,
                race_type: raceType,
                results: results
            })
        });
        if (!res.ok) throw new Error('Failed to save race history');
        showToast('Race saved to history!', 'success');
        stopRace();
    } catch {
        notifyError('save-result', 'Failed to save race to history.');
    }
}

function discardRace(): void {
    if (confirm('Discard this race? All progress will be lost.')) {
        stopRace();
    }
}

async function archiveCurrentSeason(): Promise<void> {
    try {
        const res = await fetch('/api/seasons');
        if (!res.ok) throw new Error('Failed to load seasons');
        const seasons = await res.json();
        const active = Array.isArray(seasons) ? seasons.find((s: any) => s.status === 'active') : null;
        if (!active) {
            if (!confirm('No active season found. Create a new one?')) return;
            const name = prompt('Season name:', `Season ${new Date().getFullYear()}`);
            if (!name) return;
            const createRes = await fetch('/api/seasons', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ name })
            });
            if (!createRes.ok) { showToast('Failed to create season', 'error'); return; }
            showToast('Season created! You can now archive it when ready.', 'success');
            return;
        }
        if (!confirm(`Archive "${active.name}"? This will end the season.`)) return;
        const archiveRes = await fetch(`/api/seasons/archive?id=${active.id}`, { method: 'POST' });
        if (archiveRes.ok) {
            showToast(`Season "${active.name}" archived!`, 'success');
        } else {
            showToast('Failed to archive season', 'error');
        }
    } catch {
        showToast('Failed to archive season', 'error');
    }
}

async function takeRoundSnapshot(): Promise<void> {
    try {
        const name = (document.getElementById('race-name') as HTMLInputElement).value || `Round ${new Date().toLocaleDateString()}`;
        const res = await fetch('/api/rounds', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ race_name: name, round: 0 })
        });
        if (res.ok) {
            showToast('Round snapshot saved!', 'success');
        } else {
            let message = 'Unknown error';
            try {
                const err = await res.json();
                if (err?.error) message = err.error;
            } catch { /* ignore */ }
            showToast('Failed: ' + message, 'error');
        }
    } catch {
        showToast('Failed to save round snapshot', 'error');
    }
}

function getPointsForPosition(pos: number): number {
    const points = [9, 6, 4, 3, 2, 1];
    return points[pos - 1] || 0;
}

function broadcastMessage(msg: Record<string, unknown>): Promise<void> {
    return fetch('/api/flags', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(msg)
    })
        .then((res) => {
            if (!res.ok) throw new Error('Flag broadcast failed');
        })
        .catch(() => {
            notifyError('flag-broadcast', 'Could not send race control update.');
        });
}

// Weather
const weatherNames: Record<string, string> = { dry: '☀️ Dry', damp: '🌧️ Damp', wet: '🌧️ Wet', torrential: '⛈️ Torrential' };

function renderWeatherChip(condition: string): void {
    const chip = document.getElementById('weather-chip-text');
    if (chip) chip.textContent = weatherNames[condition] || condition;
}

async function loadWeatherChip(): Promise<void> {
    try {
        const res = await fetch('/api/weather?race_id=0');
        if (!res.ok) throw new Error('Failed to load weather');
        const weather = await res.json();
        if (Array.isArray(weather) && weather.length) {
            renderWeatherChip(weather[weather.length - 1].condition);
        }
    } catch {
        notifyError('weather-chip', 'Could not load current weather.');
    }
}

async function setWeather(): Promise<void> {
    const condition = (document.getElementById('weather-condition') as HTMLSelectElement).value;
    const lapStart = parseInt((document.getElementById('weather-lap-start') as HTMLInputElement).value) || 1;
    const lapEndInput = document.getElementById('weather-lap-end') as HTMLInputElement | null;
    let lapEnd = lapEndInput ? parseInt(lapEndInput.value) || 999 : 999;
    if (lapEnd < lapStart) lapEnd = lapStart;
    const gripMap: Record<string, number> = { dry: 1.0, damp: 0.85, wet: 0.7, torrential: 0.5 };

    try {
        const res = await fetch('/api/weather', {
            method: 'POST', headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ race_id: 0, condition, lap_start: lapStart, lap_end: lapEnd, grip_modifier: gripMap[condition] || 1.0 })
        });
        if (!res.ok) throw new Error('Failed to set weather');
        document.getElementById('current-weather')!.textContent = `Current: ${weatherNames[condition] || condition}`;
        renderWeatherChip(condition);
        renderWeatherSchedule();
        showToast('Weather updated', 'success');
    } catch {
        showToast('Failed to set weather', 'error');
    }
}

async function renderWeatherSchedule(): Promise<void> {
    const el = document.getElementById('weather-schedule');
    if (!el) return;
    try {
        const res = await fetch('/api/weather?race_id=0');
        if (!res.ok) throw new Error('Failed to load weather schedule');
        const entries: any[] = await res.json();
        if (!Array.isArray(entries) || entries.length === 0) { el.textContent = ''; return; }
        const sorted = [...entries].sort((a: any, b: any) => a.lap_start - b.lap_start);
        const currentLapVal = parseInt((document.getElementById('record-lap-number') as HTMLInputElement)?.value || '1') || 1;
        const active = sorted.filter((e: any) => e.lap_start <= currentLapVal && (e.lap_end === 999 || currentLapVal < e.lap_end));
        const upcoming = sorted.filter((e: any) => e.lap_start > currentLapVal);
        const parts: string[] = [];
        if (active.length) parts.push(`Active: ${active.map((e: any) => `${weatherNames[e.condition] || e.condition} (${e.lap_start}–${e.lap_end === 999 ? '∞' : e.lap_end})`).join(', ')}`);
        if (upcoming.length) parts.push(`Upcoming: ${upcoming.map((e: any) => `${weatherNames[e.condition] || e.condition} at lap ${e.lap_start}`).join(', ')}`);
        el.textContent = parts.join(' · ') || sorted.map((e: any) => `${weatherNames[e.condition] || e.condition} ${e.lap_start}–${e.lap_end === 999 ? '∞' : e.lap_end}`).join(' · ');
    } catch {
        notifyError('weather-schedule', 'Could not load weather schedule.');
    }
}

// Turbo tracking
async function refreshTurboLog(): Promise<void> {
    try {
        const res = await fetch('/api/turbo-logs');
        if (!res.ok) throw new Error('Failed to load turbo logs');
        const logs = await res.json();
        const list = document.getElementById('turbo-list');
        if (!list) return;
        if (!logs.length) {
            list.innerHTML = '<p class="text-center opacity-50">No turbo used yet</p>';
            return;
        }
        list.innerHTML = logs.map((l: any) =>
            `<div class="d-flex justify-content-between py-1 border-bottom border-secondary border-opacity-25">
                <span>${getRacerName(l.racer_id)}</span>
                <span class="badge bg-success">Lap ${l.lap} x${l.times_used}</span>
            </div>`
        ).join('');
    } catch {
        notifyError('turbo-log', 'Could not refresh turbo log.');
    }
}

function getRacerName(id: number): string {
    const r = controllerRacers.find(r => r.id === id);
    return r ? r.name : `#${id}`;
}

// Gear log
async function refreshGearLog(): Promise<void> {
    try {
        const res = await fetch('/api/gear-shifts');
        if (!res.ok) throw new Error('Failed to load gear shifts');
        const shifts = await res.json();
        const log = document.getElementById('gear-log');
        if (!log) return;
        if (!shifts.length) {
            log.innerHTML = '<p class="text-center opacity-50">No shifts reported</p>';
            return;
        }
        const recent = shifts.slice(-20).reverse();
        log.innerHTML = recent.map((s: any) =>
            `<div class="d-flex justify-content-between py-1 border-bottom border-secondary border-opacity-25">
                <span>${getRacerName(s.racer_id)}</span>
                <span>Lap ${s.lap}: Gear ${s.gear} ${s.stress ? `+${s.stress} Stress` : ''}</span>
            </div>`
        ).join('');
    } catch {
        notifyError('gear-log', 'Could not refresh gear shift log.');
    }
}

// Lap recording
async function recordCurrentLap(): Promise<void> {
    const lapNum = parseInt((document.getElementById('record-lap-number') as HTMLInputElement).value) || 1;

    const records = controllerRacers.map(r => ({
        racer_id: r.id, position: r.position, gear_used: 0, heat_generated: 0, turbo_used: false
    }));

    try {
        const res = await fetch('/api/lap-records/batch', {
            method: 'POST', headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ race_id: 0, lap: lapNum, records })
        });
        if (!res.ok) throw new Error('Failed to record lap');
        (document.getElementById('record-lap-number') as HTMLInputElement).value = (lapNum + 1).toString();
        document.getElementById('current-lap')!.textContent = lapNum.toString();
        await loadLapRecords();
    } catch {
        showToast('Failed to record lap', 'error');
    }
}

// Race events
async function addRaceEvent(): Promise<void> {
    const eventType = (document.getElementById('event-type-select') as HTMLSelectElement).value;
    const racerSelect = document.getElementById('event-racer-select') as HTMLSelectElement;
    const racerId = parseInt(racerSelect.value);
    if (!racerId) { showToast('Select a driver', 'warning'); return; }
    const lap = parseInt((document.getElementById('record-lap-number') as HTMLInputElement).value) || 1;

    try {
        const res = await fetch('/api/race-events', {
            method: 'POST', headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ race_id: 0, lap, event_type: eventType, racer_id: racerId })
        });
        if (!res.ok) throw new Error('Failed to add race event');
        await refreshRaceEvents();
    } catch {
        showToast('Failed to add race event', 'error');
    }
}

async function refreshRaceEvents(): Promise<void> {
    try {
        const res = await fetch('/api/race-events?race_id=0');
        if (!res.ok) throw new Error('Failed to load race events');
        const events = await res.json();
        const log = document.getElementById('race-event-log');
        if (!log) return;
        if (!events.length) {
            log.innerHTML = '<p class="text-center opacity-50">No events</p>';
            return;
        }
        const recent = events.slice(-10).reverse();
        const eventIcons: Record<string, string> = {
            overtake: '🏎️', crash: '💥', spin: '🔄', safety_car: '🚗', pit_stop: '🔧'
        };
        log.innerHTML = recent.map((e: any) =>
            `<div class="d-flex justify-content-between py-1 border-bottom border-secondary border-opacity-25">
                <span>${eventIcons[e.event_type] || '📌'} ${getRacerName(e.racer_id)}</span>
                <small class="opacity-75">Lap ${e.lap} - ${e.event_type}</small>
            </div>`
        ).join('');
    } catch {
        notifyError('race-events', 'Could not refresh race events.');
    }
}

// Player sessions
async function refreshPlayerSessions(): Promise<void> {
    try {
        const res = await fetch('/api/player-sessions');
        if (!res.ok) throw new Error('Failed to load player sessions');
        const sessions = await res.json();
        const div = document.getElementById('connected-players');
        if (!div) return;
        if (!Array.isArray(sessions) || !sessions.length) {
            div.innerHTML = '<p class="text-center opacity-50">No players connected</p>';
            return;
        }
        div.innerHTML = sessions.map((s: any) =>
            `<div class="d-flex justify-content-between py-1 border-bottom border-secondary border-opacity-25">
                <span><i class="fa-solid fa-user me-1" aria-hidden="true"></i>${s.racer_name}</span>
                <small class="opacity-75">${s.device_name || ''} ${s.last_seen ? '· ' + s.last_seen : ''}</small>
            </div>`
        ).join('');
    } catch {
        notifyError('player-sessions', 'Could not refresh connected players.');
    }
}

// Periodic refresh
setInterval(refreshTurboLog, 5000);
setInterval(refreshGearLog, 5000);
setInterval(refreshRaceEvents, 5000);
setInterval(refreshPlayerSessions, 5000);

// Sound FX
async function playSound(sound: string): Promise<void> {
    try {
        const res = await fetch('/api/sound', {
            method: 'POST', headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ sound })
        });
        if (!res.ok) throw new Error('Sound request failed');
    } catch {
        notifyError('sound', 'Could not play sound.');
    }
}

// Onclick delegation: map data-action attributes to module-scoped function calls
// Replaces previously inline onclick attributes in controller.html
const actionHandlers: Record<string, () => void | Promise<void>> = {
    startRace, pauseRace, stopRace: confirmStopRace,
    shuffleGrid, triggerYellowFlag, triggerChequeredFlag,
    takeRoundSnapshot, sendBlueFlag, sendBlackWhiteFlag,
    addRaceEvent, recordCurrentLap, setWeather,
    saveRaceSettings, saveRaceResult, archiveCurrentSeason, discardRace,
    sendCommentary,
    triggerStartLights: () => {
        const fn = (window as any).triggerStartLights;
        if (fn) return fn() as Promise<void>;
    },
    abortStartLights: () => {
        void broadcastMessage({ type: 'flag', flag: 'startlights', state: 'abort' });
        startLightsEngine.abortSequence();
        updateAbortButton();
    },
};

document.addEventListener('click', (e: Event) => {
    const target = (e.target as HTMLElement).closest('[data-action]') as HTMLElement;
    if (!target) return;
    const action = target.getAttribute('data-action');
    if (!action) return;

    if (action === 'toggleSafetyCar') {
        toggleSafetyCar(target as HTMLButtonElement);
        return;
    }
    if (action === 'toggleRedFlag') {
        toggleRedFlag(target as HTMLButtonElement);
        return;
    }
    if (action === 'toggleWLED') {
        void toggleWLED();
        return;
    }
    if (action === 'playSound') {
        void playSound(target.getAttribute('data-value') || 'engine');
        return;
    }

    const handler = actionHandlers[action];
    if (handler) {
        e.preventDefault();
        if (target.dataset.pending === '1') return;
        const result = handler();
        if (result && typeof (result as Promise<void>).then === 'function') {
            target.dataset.pending = '1';
            if (target instanceof HTMLButtonElement) target.disabled = true;
            Promise.resolve(result).finally(() => {
                delete target.dataset.pending;
                if (target instanceof HTMLButtonElement) target.disabled = false;
            });
        }
    }
});

function isTypingTarget(target: EventTarget | null): boolean {
    const el = target as HTMLElement | null;
    if (!el) return false;
    if (el.isContentEditable) return true;
    const tag = el.tagName;
    return tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT';
}

document.addEventListener('keydown', (e: KeyboardEvent) => {
    if (e.defaultPrevented || e.repeat || e.ctrlKey || e.metaKey || e.altKey) return;
    if (isTypingTarget(e.target)) return;
    const el = e.target as HTMLElement | null;
    if (el && el.closest('button, a, [role="button"]')) return;

    if (e.code === 'Space' || e.key === ' ') {
        e.preventDefault();
        if (raceState === 'racing' || raceState === 'paused') pauseRace();
        else startRace();
    } else if (e.key === 's' || e.key === 'S') {
        e.preventDefault();
        confirmStopRace();
    } else if (e.key === 'f' || e.key === 'F') {
        e.preventDefault();
        triggerYellowFlag();
        showToast('Yellow flag shown', 'info');
    }
});

// Expose handlers used by inline onclick attributes in rendered standings rows
(window as any).triggerBlueFlag = triggerBlueFlag;
(window as any).triggerBlackWhiteFlag = triggerBlackWhiteFlag;
(window as any).moveUp = moveUp;
(window as any).moveDown = moveDown;

// Live commentary feed in the Tracking card.
const commentaryFeedEl = document.getElementById('commentary-feed');
if (commentaryFeedEl) {
    controllerCommentary = new CommentaryTicker(commentaryFeedEl);
    controllerCommentary.start();
}

void loadControllerData();
connectControllerWebSocket();
loadWLEDStatus();
