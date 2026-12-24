import './theme';
import { connectWithRetry, type HeatSocket } from './ws';
import { showToast } from './toast';

interface PlayerRacer {
    id: number; name: string; profile_picture: string; car_color: string;
    car_name: string; points: number; rank: number; position: number;
}

let playerToken = '';
let playerRacerId = 0;
let playerRacerName = '';
let playerCarColor = '';
let playerCurrentLap = 1;
let playerSocket: HeatSocket | null = null;
let playerElapsedMs = 0;
let playerRaceState = 'stopped';
let playerClockSyncAt = 0;
let lastStatusErrorAt = 0;

function formatElapsed(ms: number): string {
    const totalSec = Math.max(0, Math.floor(ms / 1000));
    const h = Math.floor(totalSec / 3600);
    const m = Math.floor((totalSec % 3600) / 60);
    const s = totalSec % 60;
    if (h > 0) return `${h}:${m.toString().padStart(2, '0')}:${s.toString().padStart(2, '0')}`;
    return `${m.toString().padStart(2, '0')}:${s.toString().padStart(2, '0')}`;
}

function updatePlayerTimer(): void {
    const el = document.getElementById('my-timer');
    if (!el) return;
    let ms = playerElapsedMs;
    if (playerRaceState === 'racing' && playerClockSyncAt > 0) {
        ms += performance.now() - playerClockSyncAt;
    }
    el.textContent = formatElapsed(ms);
}

function applyPlayerRaceState(payload: any): void {
    if (!payload) return;
    if (typeof payload.current_lap === 'number') playerCurrentLap = payload.current_lap;
    if (typeof payload.elapsed_ms === 'number') playerElapsedMs = payload.elapsed_ms;
    if (typeof payload.state === 'string') playerRaceState = payload.state;
    playerClockSyncAt = performance.now();
    const lapEl = document.getElementById('my-lap');
    if (lapEl) lapEl.textContent = String(playerCurrentLap);
    updatePlayerTimer();
}

async function loadPlayerRaceState(): Promise<void> {
    try {
        const res = await fetch('/api/race/state');
        if (!res.ok) return;
        applyPlayerRaceState(await res.json());
    } catch {
        // Non-fatal: live updates still arrive over the WebSocket.
    }
}

async function playerLoadRacers(): Promise<void> {
    const select = document.getElementById('player-select') as HTMLSelectElement | null;
    if (!select) return;
    const errorBox = document.getElementById('player-load-error');
    const errorText = document.getElementById('player-load-error-text');
    try {
        const res = await fetch('/api/racers');
        if (!res.ok) throw new Error(`Failed to load drivers (${res.status})`);
        const racers: PlayerRacer[] = await res.json();
        select.innerHTML = '<option value="">Select your driver...</option>';
        racers.forEach(r => {
            const opt = document.createElement('option');
            opt.value = r.id.toString();
            opt.textContent = `${r.name} (${r.car_name})`;
            select.appendChild(opt);
        });
        if (errorBox) errorBox.classList.add('d-none');
    } catch {
        if (errorText) errorText.textContent = 'Could not load drivers. Check your connection and try again.';
        if (errorBox) errorBox.classList.remove('d-none');
    }
}

async function playerLogin(): Promise<void> {
    const select = document.getElementById('player-select') as HTMLSelectElement;
    const deviceName = (document.getElementById('device-name') as HTMLInputElement).value;
    const button = document.getElementById('player-login-btn') as HTMLButtonElement | null;
    if (button?.disabled) return;
    const racerId = parseInt(select.value);
    if (!racerId) { showToast('Please select a driver', 'warning'); return; }

    if (button) button.disabled = true;
    try {
        const res = await fetch('/api/player/login', {
            method: 'POST', headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ racer_id: racerId, device_name: deviceName || 'Phone' })
        });
        if (!res.ok) {
            let message = 'Login failed';
            try {
                const err = await res.json();
                if (err?.error) message = err.error;
            } catch { /* non-JSON error */ }
            showToast(message, 'error');
            return;
        }
        const data = await res.json();
        playerToken = data.token;
        playerRacerId = data.racer_id;
        playerRacerName = data.racer_name;
        localStorage.setItem('player_token', playerToken);
        localStorage.setItem('player_racer_id', playerRacerId.toString());
        showDashboard();
        connectWebSocket();
    } catch {
        showToast('Could not reach the server. Please try again.', 'error');
    } finally {
        if (button) button.disabled = false;
    }
}

function setConnectionStatus(state: 'connected' | 'connecting' | 'reconnecting'): void {
    const el = document.getElementById('connection-status');
    if (!el) return;
    el.setAttribute('data-connected', state === 'connected' ? 'true' : 'false');
    if (state === 'connected') {
        el.innerHTML = '<i aria-hidden="true" class="fa-solid fa-circle me-1" style="color:#4caf50;font-size:8px;"></i>Connected';
    } else {
        const label = state === 'connecting' ? 'Connecting…' : 'Reconnecting…';
        el.innerHTML = `<i aria-hidden="true" class="fa-solid fa-circle me-1" style="color:#ff9800;font-size:8px;"></i>${label}`;
    }
}

function showDashboard(): void {
    document.getElementById('login-screen')!.style.display = 'none';
    document.getElementById('dashboard-screen')!.style.display = 'block';
    document.getElementById('my-name')!.textContent = playerRacerName;
    setConnectionStatus('connecting');

    // Get car color (non-critical)
    fetch('/api/racers')
        .then(r => { if (!r.ok) throw new Error(); return r.json(); })
        .then((racers: PlayerRacer[]) => {
            const me = racers.find(r => r.id === playerRacerId);
            if (me) {
                playerCarColor = me.car_color;
                document.getElementById('my-color')!.style.background = me.car_color;
            }
        })
        .catch(() => { /* color falls back to default */ });
    void refreshStatus();
    void loadPlayerRaceState();
    updatePlayerTimer();
}

function playerLogout(): void {
    fetch('/api/player/logout', { method: 'POST', headers: { 'X-Player-Token': playerToken } })
        .catch(() => { /* still sign out locally */ });
    localStorage.removeItem('player_token');
    localStorage.removeItem('player_racer_id');
    playerToken = '';
    if (playerSocket) playerSocket.close();
    document.getElementById('login-screen')!.style.display = 'block';
    document.getElementById('dashboard-screen')!.style.display = 'none';
}

async function refreshStatus(): Promise<void> {
    if (!playerToken) return;
    try {
        const res = await fetch('/api/player/status', { headers: { 'X-Player-Token': playerToken } });
        if (!res.ok) return;
        const data = await res.json();
        const r = data.racer;
        document.getElementById('my-pos')!.textContent = r.position;
        document.getElementById('hand-count')!.textContent = data.heat_cards.hand;
        document.getElementById('deck-count')!.textContent = data.heat_cards.deck;
        document.getElementById('discard-count')!.textContent = data.heat_cards.discard;
        document.getElementById('engine-count')!.textContent = data.heat_cards.engine;

        // Render hand cards visually
        const handDiv = document.getElementById('hand-cards')!;
        const handCount = data.heat_cards.hand;
        handDiv.innerHTML = Array(handCount).fill(0).map(() =>
            `<div class="heat-card">H</div>`
        ).join('') || '<small class="opacity-50">No cards in hand</small>';
    } catch {
        const now = Date.now();
        if (now - lastStatusErrorAt > 15000) {
            lastStatusErrorAt = now;
            showToast('Could not refresh your status.', 'error');
        }
    }
}

async function runPlayerAction(
    selector: string,
    run: () => Promise<Response>,
    onSuccess?: () => void
): Promise<void> {
    const btn = document.querySelector<HTMLButtonElement>(selector);
    if (btn?.disabled) return;
    if (btn) btn.disabled = true;
    try {
        const res = await run();
        if (!res.ok) throw new Error('Request failed');
        if (onSuccess) onSuccess();
        await refreshStatus();
    } catch {
        showToast('Action failed. Please try again.', 'error');
    } finally {
        if (btn) btn.disabled = false;
    }
}

// Heat Card Actions
async function addHeatToEngine(): Promise<void> {
    await runPlayerAction('button[onclick="addHeatToEngine()"]', () => fetch('/api/player/heat', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ token: playerToken, card_type: 'heat', location: 'engine', count: 1 })
    }));
}

async function addStress(): Promise<void> {
    await runPlayerAction('button[onclick="addStress()"]', () => fetch('/api/player/heat', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ token: playerToken, card_type: 'stress', location: 'engine', count: 1 })
    }));
}

async function discardHeat(): Promise<void> {
    await runPlayerAction('button[onclick="discardHeat()"]', () => fetch('/api/player/heat', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ token: playerToken, card_type: 'heat', location: 'discard', count: 1 })
    }));
}

async function drawCard(): Promise<void> {
    await runPlayerAction('button[onclick="drawCard()"]', () => fetch('/api/player/heat', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ token: playerToken, card_type: 'heat', location: 'hand', count: 1 })
    }));
}

// Gear
async function reportGear(gear: number): Promise<void> {
    await runPlayerAction(`button[onclick="reportGear(${gear})"]`, () => fetch('/api/player/gear', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ token: playerToken, lap: playerCurrentLap, gear, stress: 0 })
    }), () => {
        document.querySelectorAll('.gear-btn').forEach(b => b.classList.remove('active', 'btn-warning'));
        const btn = document.querySelector<HTMLElement>(`.gear-btn[data-gear="${gear}"]`);
        btn?.classList.add('active', 'btn-warning');
        addLapEntry(`Gear ${gear}`, 'gear');
    });
}

async function reportStress(amount: number): Promise<void> {
    await runPlayerAction(`button[onclick="reportStress(${amount})"]`, () => fetch('/api/player/gear', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ token: playerToken, lap: playerCurrentLap, gear: 0, stress: amount })
    }), () => {
        addLapEntry(`+${amount} Stress`, 'stress');
    });
}

// Turbo
async function useTurbo(): Promise<void> {
    const btn = document.getElementById('turbo-btn') as HTMLButtonElement | null;
    if (!btn || btn.disabled) return;
    btn.disabled = true;
    try {
        const res = await fetch('/api/player/turbo', {
            method: 'POST', headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ token: playerToken, lap: playerCurrentLap })
        });
        if (!res.ok) throw new Error('Turbo request failed');
        btn.classList.add('used');
        document.getElementById('turbo-count')!.textContent = 'Used';
        addLapEntry('Turbo used!', 'turbo');
    } catch {
        btn.disabled = false;
        showToast('Failed to use turbo. Please try again.', 'error');
    }
}

// Lap History
function addLapEntry(text: string, type: string): void {
    const history = document.getElementById('my-lap-history')!;
    if (history.querySelector('.opacity-50')) history.innerHTML = '';
    const entry = document.createElement('div');
    entry.className = 'd-flex justify-content-between align-items-center py-1 border-bottom border-secondary border-opacity-25';
    const badge = type === 'gear' ? 'info' : type === 'stress' ? 'warning' : 'success';
    entry.innerHTML = `<span><small>Lap ${playerCurrentLap}</small></span><span class="badge bg-${badge}">${text}</span>`;
    history.prepend(entry);
}

// WebSocket for live updates
function connectWebSocket(): void {
    const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
    const url = `${protocol}//${window.location.host}/ws`;
    const protocols = playerToken ? ['heat', 'heat.token.' + playerToken] : ['heat'];

    function showPlayerNotify(message: string): void {
        let el = document.getElementById('player-notify');
        if (el) {
            el.textContent = message;
            el.hidden = false;
            el.style.display = 'block';
            setTimeout(() => { if (el) el.hidden = true; }, 5000);
        } else {
            showToast(message, 'info');
        }
    }

    playerSocket = connectWithRetry(url, {
        protocols,
        topics: ['flags', 'racers', 'commentary', 'weather', 'race_state', 'standings', 'game_mechanics', 'sound', 'lap_replay', 'telemetry'],
        onStatusChange: (status) => {
            setConnectionStatus(status === 'open' ? 'connected' : 'reconnecting');
        },
        onMessage: (msg) => {
            if (msg.type === 'racers') {
                const me = (msg.payload as PlayerRacer[]).find((r) => r.id === playerRacerId);
                if (me) {
                    document.getElementById('my-pos')!.textContent = String(me.position);
                    playerCarColor = me.car_color;
                }
            } else if (msg.type === 'self_service' && msg.payload?.racer_id === playerRacerId) {
                // Our own action confirmed
            } else if (msg.type === 'notify') {
                showPlayerNotify(msg.payload.message);
                try { playerSocket?.send({ type: 'notify_ack', id: msg.payload.id }); } catch { /* ignore */ }
            } else if (msg.type === 'race_state') {
                applyPlayerRaceState(msg.payload);
            } else if (msg.type === 'race_radio') {
                showPlayerNotify(`📻 ${msg.payload.racer_name}: ${msg.payload.message}`);
            } else if (msg.type === 'hello' || msg.type === 'resync') {
                if (msg.snapshot?.race_state) applyPlayerRaceState(msg.snapshot.race_state);
            }
        },
    });
}

// Retry button for the initial driver list fetch
document.getElementById('player-retry-btn')?.addEventListener('click', () => {
    void playerLoadRacers();
});

setInterval(updatePlayerTimer, 1000);

// Inline onclick attributes in player.html call these module functions.
Object.assign(window, {
    playerLogin,
    playerLogout,
    addHeatToEngine,
    addStress,
    discardHeat,
    drawCard,
    reportGear,
    reportStress,
    useTurbo,
});

// Auto-login check
const savedToken = localStorage.getItem('player_token');
const savedRacerId = localStorage.getItem('player_racer_id');
if (savedToken && savedRacerId) {
    fetch('/api/player/validate', { headers: { 'X-Player-Token': savedToken } })
        .then(res => {
            if (res.ok) {
                playerToken = savedToken;
                playerRacerId = parseInt(savedRacerId);
                return res.json();
            }
            throw new Error('Invalid token');
        })
        .then(data => {
            playerRacerName = data.racer_name;
            showDashboard();
            connectWebSocket();
        })
        .catch(() => {
            localStorage.removeItem('player_token');
            localStorage.removeItem('player_racer_id');
            void playerLoadRacers();
        });
} else {
    void playerLoadRacers();
}
