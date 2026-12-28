import './theme';
import { showToast, escapeHtml } from './toast';
import { normalizeHex } from './color';

interface AdminRacer {
    id: number;
    name: string;
    profile_picture: string;
    car_color: string;
    car_name: string;
    points: number;
    rank: number;
    position: number;
}

interface AdminTrack {
    id: string;
    name: string;
    country: string;
    length_km: number;
    lap_record: string;
    use_map_image: boolean;
    map_image_url: string;
    refresh_geojson: boolean;
    extension_id: number;
    module_id: number;
    is_board_game: boolean;
}

interface AdminExtension {
    id: number;
    name: string;
    is_base: boolean;
}

interface AdminModule {
    id: number;
    extension_id: number;
    name: string;
}

interface AdminStats {
    id: number;
    racer_id: number;
    races: number;
    wins: number;
    gold: number;
    silver: number;
    bronze: number;
    fastest_laps: number;
    dnf: number;
    dns: number;
    spins: number;
    overheated: number;
}

let adminRacers: AdminRacer[] = [];
let adminTracks: AdminTrack[] = [];
let allTracks: AdminTrack[] = [];
let qualificationOrder: AdminRacer[] = [];
let shuffleInterval: ReturnType<typeof setInterval> | null = null;
let racerStats: AdminStats[] = [];
let driverShares: Record<number, string> = {};
let trackExtensions: AdminExtension[] = [];
let trackModules: AdminModule[] = [];
const boardGameTrackIds: Set<string> = new Set();
declare const bootstrap: any;

const modals: Record<string, any> = {};

function getModal(id: string): any {
    if (!modals[id]) modals[id] = new bootstrap.Modal(document.getElementById(id)!);
    return modals[id];
}

async function init(): Promise<void> {
    await Promise.all([
        loadRaceInfo(),
        loadTracks(),
        loadRacers(),
        loadTrackMeta(),
    ]);
}

async function loadTrackMeta(): Promise<void> {
    try {
        const [extRes, modRes, bgRes] = await Promise.all([
            fetch('/api/extensions'),
            fetch('/api/modules'),
            fetch('/api/board-game/tracks'),
        ]);
        trackExtensions = await extRes.json();
        trackModules = await modRes.json();
        const bg = await bgRes.json();
        boardGameTrackIds.clear();
        (bg.track_ids || []).forEach((id: string) => boardGameTrackIds.add(id));
        populateTrackMetaSelects();
    } catch (e) { console.error('Failed to load track metadata', e); }
}

function populateTrackMetaSelects(): void {
    const extSel = document.getElementById('track-extension') as HTMLSelectElement;
    const modSel = document.getElementById('track-module') as HTMLSelectElement;
    if (!extSel || !modSel) return;
    const currentMod = modSel.value;
    extSel.innerHTML = trackExtensions.map(e =>
        `<option value="${e.id}">${escapeHtml(e.name)}${e.is_base ? ' (Base)' : ''}</option>`).join('');
    modSel.innerHTML = '<option value="0">None (not module-specific)</option>' +
        trackModules.map(m => {
            const ext = trackExtensions.find(e => e.id === m.extension_id);
            return `<option value="${m.id}">${escapeHtml(m.name)}${ext ? ' (' + escapeHtml(ext.name) + ')' : ''}</option>`;
        }).join('');
    if (currentMod) modSel.value = currentMod;
    modSel.onchange = () => {
        const m = trackModules.find(x => x.id === parseInt(modSel.value));
        if (m && extSel) extSel.value = String(m.extension_id);
    };
}

async function loadTracks(): Promise<void> {
    try {
        // Full catalog for management (track list, board game editor); the race-day
        // selector only offers tracks the group owns.
        const [fullRes, ownedRes] = await Promise.all([
            fetch('/api/tracks'),
            fetch('/api/tracks?owned=1'),
        ]);
        const tracks: AdminTrack[] = await fullRes.json();
        const owned: AdminTrack[] = await ownedRes.json();
        adminTracks = tracks;
        allTracks = tracks;
        populateRaceTrackSelect(owned);
        renderTrackList();
        renderBoardGameEditor();
    } catch (e) { console.error('Failed to load tracks', e); }
}

function populateRaceTrackSelect(tracks: AdminTrack[]): void {
    const selector = document.getElementById('track-select') as HTMLSelectElement;
    const boardGame = tracks.filter(t => t.is_board_game);
    const custom = tracks.filter(t => !t.is_board_game);
    selector.innerHTML = '<option value="">Choose a circuit...</option>';
    if (boardGame.length) {
        selector.innerHTML += '<optgroup label="Board Game">' +
            boardGame.map(t => `<option value="${t.id}">${t.country} - ${t.name}</option>`).join('') +
            '</optgroup>';
    }
    if (custom.length) {
        selector.innerHTML += '<optgroup label="Custom">' +
            custom.map(t => `<option value="${t.id}">${t.country} - ${t.name}</option>`).join('') +
            '</optgroup>';
    }
}

function renderBoardGameEditor(): void {
    const container = document.getElementById('board-game-track-list');
    if (!container) return;
    container.innerHTML = allTracks.map(t => `
        <div class="col-md-4 col-lg-3">
            <div class="form-check">
                <input class="form-check-input" type="checkbox" value="${t.id}" id="bg-${t.id}"
                    ${boardGameTrackIds.has(t.id) ? 'checked' : ''}>
                <label class="form-check-label" for="bg-${t.id}">${escapeHtml(t.name)}</label>
            </div>
        </div>
    `).join('');
}

async function saveBoardGameTracks(): Promise<void> {
    const checks = Array.from(document.querySelectorAll<HTMLInputElement>('#board-game-track-list input:checked'));
    const trackIds = checks.map(c => c.value);
    try {
        const res = await fetch('/api/board-game/tracks', {
            method: 'PUT',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ track_ids: trackIds }),
        });
        if (!res.ok) throw new Error('Failed to save board game tracks');
        boardGameTrackIds.clear();
        trackIds.forEach(id => boardGameTrackIds.add(id));
        showToast('Board game tracks saved', 'success');
        loadTracks();
    } catch (e: any) {
        showToast('Failed to save: ' + (e.message || 'Unknown error'), 'error');
    }
}

function renderTrackList(): void {
    const pane = document.getElementById('tracks-pane');
    if (!pane || !pane.classList.contains('active')) return;
    const list = document.getElementById('track-list')!;
    list.innerHTML = allTracks.map(t => `
        <tr>
            <td class="ps-4"><code>${escapeHtml(t.id)}</code></td>
            <td class="fw-bold">${escapeHtml(t.name)}</td>
            <td>${escapeHtml(t.country)}</td>
            <td>${t.length_km} km</td>
            <td>
                ${t.use_map_image ? '<span class="badge bg-info text-dark">Image Map</span>' : '<span class="badge bg-secondary">GeoJSON</span>'}
                ${t.refresh_geojson ? '<i class="fa-solid fa-sync fa-spin ms-1 text-success small" title="Live Refresh On"></i>' : ''}
            </td>
            <td>
                ${t.is_board_game ? '<span class="badge bg-success">Board Game</span>' : '<span class="badge bg-secondary">Custom</span>'}
                ${t.module_id ? '<span class="badge bg-warning text-dark ms-1">Module</span>' : ''}
            </td>
            <td class="text-end pe-4">
                <button class="btn btn-sm btn-outline-primary" onclick="editTrack('${t.id}')"><i class="fa-solid fa-pen"></i></button>
                <button class="btn btn-sm btn-outline-danger" onclick="deleteTrack('${t.id}')"><i class="fa-solid fa-trash"></i></button>
            </td>
        </tr>
    `).join('');
}

function applyTrackPreset(id: string): void {
    const t = adminTracks.find(x => x.id === id);
    if (!t) return;
    const form = document.getElementById('race-form') as HTMLFormElement;
    (form.elements.namedItem('country') as HTMLInputElement).value = t.country;
    (form.elements.namedItem('track') as HTMLInputElement).value = t.name;
    (form.elements.namedItem('track_id') as HTMLInputElement).value = t.id;
    (form.elements.namedItem('laps') as HTMLInputElement).value = '50';
}

async function loadRaceInfo(): Promise<void> {
    try {
        const res = await fetch('/api/race-info');
        const data = await res.json();
        const form = document.getElementById('race-form') as HTMLFormElement;
        (form.elements.namedItem('country') as HTMLInputElement).value = data.country || '';
        (form.elements.namedItem('track') as HTMLInputElement).value = data.track || '';
        (form.elements.namedItem('laps') as HTMLInputElement).value = data.laps || 0;
        (form.elements.namedItem('track_id') as HTMLInputElement).value = data.track_id || '';
        (form.elements.namedItem('next_race_date') as HTMLInputElement).value = data.next_race_date || '';
    } catch (e) { console.error('Failed to load race info', e); }
}

async function loadRacers(): Promise<void> {
    try {
        const [racersRes, sharesRes] = await Promise.all([
            fetch('/api/racers'),
            fetch('/api/driver-shares').catch(() => new Response('[]'))
        ]);
        adminRacers = await racersRes.json();
        driverShares = {};
        if (sharesRes.ok) {
            const shares: any[] = await sharesRes.json();
            for (const s of shares) {
                driverShares[s.racer_id] = s.token;
            }
        }
        renderRacerList();
    } catch (e) { console.error('Failed to load racers', e); }
}

function renderRacerList(): void {
    const pane = document.getElementById('racers-pane');
    if (!pane || !pane.classList.contains('active')) return;
    const list = document.getElementById('racer-list')!;
    list.innerHTML = adminRacers.map(r => {
            const token = driverShares[r.id];
            const shareLink = token ? `${window.location.origin}/driver.html?token=${token}` : '';
            return `
            <tr>
                <td class="ps-4 fw-bold">#${r.rank}</td>
                <td>
                    <div class="d-flex align-items-center">
                        <img src="${r.profile_picture}" class="rounded-circle me-3" width="32" height="32" style="object-fit: cover" onerror="this.src='/static/images/helmet.svg'">
                        <div><div class="fw-bold">${escapeHtml(r.name)}</div></div>
                    </div>
                </td>
                <td><span class="color-dot" style="background:${normalizeHex(r.car_color)}"></span> ${escapeHtml(r.car_name)}</td>
                <td><span class="badge bg-dark">${r.points} pts</span></td>
                <td class="small text-muted">${r.position}</td>
                <td>
                    ${shareLink
                        ? `<button class="btn btn-sm btn-outline-success" onclick="copyShareLink(${r.id})" title="Copy share link"><i class="fa-solid fa-link"></i></button>`
                        : `<button class="btn btn-sm btn-outline-secondary" onclick="generateShareLink(${r.id})" title="Generate share link"><i class="fa-solid fa-share-nodes"></i></button>`
                    }
                </td>
                <td class="text-end pe-4">
                    <button class="btn btn-sm btn-outline-primary" onclick="editRacer(${r.id})"><i class="fa-solid fa-pen"></i></button>
                    <button class="btn btn-sm btn-outline-danger" onclick="deleteRacer(${r.id})"><i class="fa-solid fa-trash"></i></button>
                </td>
            </tr>
        `}).join('');
}

async function generateShareLink(racerId: number): Promise<void> {
    try {
        const res = await fetch('/api/driver-share?racer_id=' + racerId, { method: 'POST' });
        if (res.ok) {
            loadRacers();
        } else {
            const err = await res.json();
            showToast('Failed to generate link: ' + (err.error || 'Unknown error'), 'error');
        }
    } catch (e: any) {
        showToast('Error: ' + e.message, 'error');
    }
}

async function copyShareLink(racerId: number): Promise<void> {
    const token = driverShares[racerId];
    if (!token) return;
    const link = `${window.location.origin}/driver.html?token=${token}`;
    try {
        await navigator.clipboard.writeText(link);
        showToast('Share link copied to clipboard!', 'success');
    } catch {
        const input = document.createElement('input');
        input.value = link;
        document.body.appendChild(input);
        input.select();
        document.execCommand('copy');
        document.body.removeChild(input);
        showToast('Share link copied!', 'success');
    }
}

interface Quote {
    id: number;
    text: string;
    author: string;
}

async function loadQuotes(): Promise<void> {
    try {
        const res = await fetch('/api/quotes');
        const quotes: Quote[] = await res.json();
        loadedQuotes = quotes;
        const list = document.getElementById('quote-list')!;
        list.innerHTML = quotes.map(q => `
            <tr>
                <td class="ps-4"><em>"${escapeHtml(q.text)}"</em></td>
                <td class="fw-bold">${escapeHtml(q.author)}</td>
                <td class="text-end pe-4">
                    <button class="btn btn-sm btn-outline-primary" onclick="editQuote(${q.id})"><i class="fa-solid fa-pen"></i></button>
                    <button class="btn btn-sm btn-outline-danger" onclick="deleteQuote(${q.id})"><i class="fa-solid fa-trash"></i></button>
                </td>
            </tr>
        `).join('');
    } catch (e) { console.error('Failed to load quotes', e); }
}

async function loadTeams(): Promise<void> {
    try {
        const res = await fetch('/api/html/teams');
        const html = await res.text();
        const wrapper = document.createElement('table');
        wrapper.innerHTML = html;
        const newTbody = wrapper.firstElementChild as HTMLElement;
        if (newTbody) {
            document.getElementById('team-list')!.replaceWith(newTbody);
            if (typeof (window as any).htmx !== 'undefined') {
                (window as any).htmx.process(newTbody);
            }
        }
    } catch (e) { console.error('Failed to load teams', e); }
}

async function loadRacerStats(): Promise<void> {
    try {
        const res = await fetch('/api/racer-stats?source=legacy');
        const data: AdminStats[] = await res.json();
        racerStats = data;
        renderStatsList();
    } catch (e) { console.error('Failed to load racer stats', e); }
}

async function loadUmamiSettings(): Promise<void> {
    try {
        const res = await fetch('/api/umami-settings');
        const data = await res.json();
        (document.getElementById('umami-url') as HTMLInputElement).value = data.url || '';
        (document.getElementById('umami-website-id') as HTMLInputElement).value = data.website_id || '';
        (document.getElementById('umami-enabled') as HTMLInputElement).checked = data.enabled;
    } catch (e) { console.error('Failed to load umami settings', e); }
}

document.getElementById('umami-form')?.addEventListener('submit', async (e: Event) => {
    e.preventDefault();
    const data = {
        url: (document.getElementById('umami-url') as HTMLInputElement).value,
        website_id: (document.getElementById('umami-website-id') as HTMLInputElement).value,
        enabled: (document.getElementById('umami-enabled') as HTMLInputElement).checked
    };
    const res = await fetch('/api/umami-settings', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(data)
    });
    if (res.ok) showToast('Analytics settings saved!', 'success');
});

const WLED_PRESET_FLAGS = ['safety', 'red', 'blue', 'yellow', 'chequered', 'blackwhite', 'clear', 'startlights'];

async function loadWLEDSettings(): Promise<void> {
    try {
        const res = await fetch('/api/wled-settings');
        const data = await res.json();
        (document.getElementById('wled-url') as HTMLInputElement).value = data.url || '';
        (document.getElementById('wled-enabled') as HTMLInputElement).checked = !!data.enabled;
        const presets = data.presets || {};
        for (const flag of WLED_PRESET_FLAGS) {
            const el = document.getElementById(`wled-preset-${flag}`) as HTMLInputElement | null;
            if (el) el.value = presets[flag] ? String(presets[flag]) : '';
        }
    } catch (e) { console.error('Failed to load WLED settings', e); }
}

async function saveWLEDSettings(): Promise<void> {
    const presets: Record<string, number> = {};
    for (const flag of WLED_PRESET_FLAGS) {
        const el = document.getElementById(`wled-preset-${flag}`) as HTMLInputElement | null;
        const val = parseInt(el?.value || '0') || 0;
        if (val > 0) presets[flag] = val;
    }
    const data = {
        url: (document.getElementById('wled-url') as HTMLInputElement).value,
        enabled: (document.getElementById('wled-enabled') as HTMLInputElement).checked,
        presets
    };
    const res = await fetch('/api/wled-settings', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(data)
    });
    if (res.ok) showToast('WLED settings saved!', 'success');
    else showToast('Failed to save WLED settings', 'error');
}

async function testWLED(): Promise<void> {
    const res = await fetch('/api/wled-settings/test', { method: 'POST' });
    if (res.ok) showToast('Test color sent!', 'success');
    else showToast('WLED test failed', 'error');
}

async function loadTelegramSettings(): Promise<void> {
    try {
        const res = await fetch('/api/telegram-settings');
        const data = await res.json();
        const tokenEl = document.getElementById('telegram-token') as HTMLInputElement | null;
        if (tokenEl) {
            tokenEl.value = '';
            tokenEl.placeholder = data.has_bot_token ? '•••••••• (saved) — leave blank to keep' : '123456:ABC-DEF...';
        }
        (document.getElementById('telegram-chat-id') as HTMLInputElement).value = data.default_chat_id || '';
        (document.getElementById('telegram-enabled') as HTMLInputElement).checked = !!data.enabled;
        (document.getElementById('telegram-notify-results') as HTMLInputElement).checked = !!data.notify_results;
        (document.getElementById('telegram-notify-next') as HTMLInputElement).checked = !!data.notify_next_race;
        (document.getElementById('telegram-reminder-days') as HTMLInputElement).value = data.reminder_days || '7,1';
        (document.getElementById('telegram-reminder-hour') as HTMLInputElement).value = String(data.reminder_hour ?? 18);
        const subsEl = document.getElementById('telegram-subscribers');
        if (subsEl) subsEl.textContent = String(data.subscribers || 0);
    } catch (e) { console.error('Failed to load Telegram settings', e); }
}

async function saveTelegramSettings(): Promise<void> {
    const data = {
        bot_token: (document.getElementById('telegram-token') as HTMLInputElement).value,
        default_chat_id: (document.getElementById('telegram-chat-id') as HTMLInputElement).value,
        enabled: (document.getElementById('telegram-enabled') as HTMLInputElement).checked,
        notify_results: (document.getElementById('telegram-notify-results') as HTMLInputElement).checked,
        notify_next_race: (document.getElementById('telegram-notify-next') as HTMLInputElement).checked,
        reminder_days: (document.getElementById('telegram-reminder-days') as HTMLInputElement).value,
        reminder_hour: parseInt((document.getElementById('telegram-reminder-hour') as HTMLInputElement).value || '18', 10) || 0
    };
    const res = await fetch('/api/telegram-settings', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(data)
    });
    if (res.ok) showToast('Telegram settings saved!', 'success');
    else showToast('Failed to save Telegram settings', 'error');
}

async function testTelegram(): Promise<void> {
    const res = await fetch('/api/telegram-settings/test', { method: 'POST' });
    if (res.ok) {
        showToast('Test message sent!', 'success');
    } else {
        const err = await res.json().catch(() => ({ error: 'Telegram test failed' }));
        showToast('Telegram test failed: ' + (err.error || ''), 'error');
    }
}

async function loadNotificationSettings(): Promise<void> {    try {
        const res = await fetch('/api/notification-settings');
        const data = await res.json();
        (document.getElementById('gotify-url') as HTMLInputElement).value = data.gotify_url || '';
        (document.getElementById('gotify-token') as HTMLInputElement).value = data.gotify_token || '';
        (document.getElementById('notify-winner') as HTMLInputElement).checked = data.notify_winner;
        (document.getElementById('notify-podium') as HTMLInputElement).checked = data.notify_podium;
        (document.getElementById('notify-race-start') as HTMLInputElement).checked = data.notify_race_start;
        // FCM: the service account is write-only, so it is never filled back in.
        (document.getElementById('fcm-enabled') as HTMLInputElement).checked = !!data.fcm_enabled;
        (document.getElementById('firebase-project-id') as HTMLInputElement).value = data.firebase_project_id || '';
        (document.getElementById('firebase-api-key') as HTMLInputElement).value = data.firebase_api_key || '';
        (document.getElementById('firebase-app-id') as HTMLInputElement).value = data.firebase_app_id || '';
        (document.getElementById('firebase-messaging-sender-id') as HTMLInputElement).value = data.firebase_messaging_sender_id || '';
        (document.getElementById('fcm-service-account') as HTMLTextAreaElement).value = '';
        const hint = document.getElementById('fcm-service-account-hint');
        if (hint) {
            hint.textContent = data.has_fcm_service_account
                ? 'A service account is configured. Leave blank to keep it.'
                : 'Paste the whole service-account JSON file.';
        }
    } catch (e) { console.error('Failed to load notification settings', e); }
}

/// Reads the FCM fields shared by the toggle and the form.
function fcmFormData(): Record<string, unknown> {
    return {
        fcm_enabled: (document.getElementById('fcm-enabled') as HTMLInputElement).checked,
        firebase_project_id: (document.getElementById('firebase-project-id') as HTMLInputElement).value,
        firebase_api_key: (document.getElementById('firebase-api-key') as HTMLInputElement).value,
        firebase_app_id: (document.getElementById('firebase-app-id') as HTMLInputElement).value,
        firebase_messaging_sender_id: (document.getElementById('firebase-messaging-sender-id') as HTMLInputElement).value,
        fcm_service_account: (document.getElementById('fcm-service-account') as HTMLTextAreaElement).value
    };
}

async function saveNotifyToggle(): Promise<void> {
    try {
        const data = {
            gotify_url: (document.getElementById('gotify-url') as HTMLInputElement).value,
            gotify_token: (document.getElementById('gotify-token') as HTMLInputElement).value,
            notify_winner: (document.getElementById('notify-winner') as HTMLInputElement).checked,
            notify_podium: (document.getElementById('notify-podium') as HTMLInputElement).checked,
            notify_race_start: (document.getElementById('notify-race-start') as HTMLInputElement).checked,
            ...fcmFormData()
        };
        const res = await fetch('/api/notification-settings', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(data)
        });
        if (!res.ok) {
            const err = await res.text();
            showToast('Failed to save notification: ' + err, 'error');
        } else {
            showToast('Notification settings saved!', 'success');
        }
    } catch (e: any) {
        showToast('Error saving notification: ' + e.message, 'error');
    }
}

async function testNotification(this: HTMLButtonElement, event: MouseEvent): Promise<void> {
    const btn = event.target as HTMLButtonElement;
    btn.disabled = true;
    btn.innerHTML = '<i class="fa-solid fa-spinner fa-spin me-1"></i> Sending...';
    try {
        const res = await fetch('/api/test-notification', { method: 'POST' });
        if (res.ok) {
            showToast('Test notification sent successfully!', 'success');
        } else {
            const err = await res.text();
            showToast('Failed to send: ' + err, 'error');
        }
    } catch (e: any) {
        showToast('Error: ' + e.message, 'error');
    }
    btn.disabled = false;
    btn.innerHTML = '<i class="fa-solid fa-paper-plane me-1"></i> Send Test Notification';
}

function racerNameById(id: number): string {
    const r = adminRacers.find(r => r.id === id);
    return r ? r.name : `Racer #${id}`;
}

function renderStatsList(): void {
    const list = document.getElementById('stats-list')!;
    if (racerStats.length === 0) {
        list.innerHTML = '<tr><td colspan="11" class="text-center text-muted py-4">No stats yet. <button class="btn btn-sm btn-outline-primary ms-2" onclick="openStatsModal()"><i class="fa-solid fa-plus me-1"></i>Create Stats</button></td></tr>';
        return;
    }
    list.innerHTML = racerStats.map(s => `
        <tr>
            <td class="ps-4 fw-bold">${racerNameById(s.racer_id)}</td>
            <td>${s.races}</td>
            <td><span class="badge bg-warning text-dark">${s.gold || 0}</span> <span class="badge bg-secondary">${s.silver || 0}</span> <span class="badge" style="background:#cd7f32">${s.bronze || 0}</span></td>
            <td><span class="badge bg-info">${s.fastest_laps}</span></td>
            <td><span class="badge bg-danger">${s.dnf}</span></td>
            <td><span class="badge bg-dark">${s.dns}</span></td>
            <td><span class="badge bg-secondary">${s.spins}</span></td>
            <td><span class="badge" style="background:#e74c3c">${s.overheated}</span></td>
            <td class="text-end pe-4">
                <button class="btn btn-sm btn-outline-primary" onclick="editStats(${s.id})"><i class="fa-solid fa-pen"></i></button>
            </td>
        </tr>
    `).join('');
}

function openStatsModal(stat?: AdminStats): void {
    const select = document.getElementById('stats-racer-select') as HTMLSelectElement;
    const currentRacerId = stat ? stat.racer_id : 0;

    select.innerHTML = '<option value="">Select a driver...</option>' +
        adminRacers.map(r =>
            `<option value="${r.id}" ${r.id === currentRacerId ? 'selected' : ''}>${escapeHtml(r.name)}</option>`
        ).join('');

    // If the stats row references a racer that no longer exists (e.g. deleted
    // after a round finalize upserted its stats), keep the modal editable by
    // re-adding that racer as a selected option. Without this the submit guard
    // below would silently drop the save because no option matches.
    if (currentRacerId && !adminRacers.some(r => r.id === currentRacerId)) {
        select.insertAdjacentHTML('beforeend',
            `<option value="${currentRacerId}" selected>${escapeHtml(racerNameById(currentRacerId))}</option>`);
    }

    if (stat) {
        (document.getElementById('stats-id') as HTMLInputElement).value = String(stat.id);
        (document.getElementById('stats-racer-id') as HTMLInputElement).value = String(stat.racer_id);
        (document.getElementById('stats-races') as HTMLInputElement).value = String(stat.races);
        (document.getElementById('stats-gold') as HTMLInputElement).value = String(stat.gold || 0);
        (document.getElementById('stats-silver') as HTMLInputElement).value = String(stat.silver || 0);
        (document.getElementById('stats-bronze') as HTMLInputElement).value = String(stat.bronze || 0);
        (document.getElementById('stats-fastest-laps') as HTMLInputElement).value = String(stat.fastest_laps);
        (document.getElementById('stats-dnf') as HTMLInputElement).value = String(stat.dnf);
        (document.getElementById('stats-dns') as HTMLInputElement).value = String(stat.dns);
        (document.getElementById('stats-spins') as HTMLInputElement).value = String(stat.spins || 0);
        (document.getElementById('stats-overheated') as HTMLInputElement).value = String(stat.overheated || 0);
        (document.getElementById('statsModalLabel') as HTMLElement).textContent = 'Edit Stats: ' + racerNameById(stat.racer_id);
    } else {
        (document.getElementById('stats-form') as HTMLFormElement).reset();
        (document.getElementById('stats-id') as HTMLInputElement).value = '';
        (document.getElementById('stats-racer-id') as HTMLInputElement).value = '';
        (document.getElementById('statsModalLabel') as HTMLElement).textContent = 'Add New Stats';
    }

    getModal('statsModal').show();
}

function editStats(id: number): void {
    const stat = racerStats.find(s => s.id === id);
    if (!stat) return;
    openStatsModal(stat);
}

document.getElementById('stats-form')?.addEventListener('submit', async (e: Event) => {
    e.preventDefault();
    const select = document.getElementById('stats-racer-select') as HTMLSelectElement;
    const racerId = parseInt(select.value);
    if (!racerId) {
        showToast('Please select a driver', 'error');
        return;
    }

    const el = (id: string) => document.getElementById(id) as HTMLInputElement;
    const gold = parseInt(el('stats-gold')?.value) || 0;
    const data = {
        id: parseInt(el('stats-id')?.value) || 0,
        racer_id: racerId,
        races: parseInt(el('stats-races')?.value) || 0,
        wins: gold,
        gold: gold,
        silver: parseInt(el('stats-silver')?.value) || 0,
        bronze: parseInt(el('stats-bronze')?.value) || 0,
        fastest_laps: parseInt(el('stats-fastest-laps')?.value) || 0,
        dnf: parseInt(el('stats-dnf')?.value) || 0,
        dns: parseInt(el('stats-dns')?.value) || 0,
        spins: parseInt(el('stats-spins')?.value) || 0,
        overheated: parseInt(el('stats-overheated')?.value) || 0
    };

    const res = await fetch('/api/racer-stats', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(data)
    });
    if (res.ok) {
        getModal('statsModal').hide();
        loadRacerStats();
    } else {
        const err = await res.json();
        showToast('Failed to save stats: ' + (err.error || 'Unknown error'), 'error');
    }
});

document.getElementById('race-form')?.addEventListener('submit', async (e: Event) => {
    e.preventDefault();
    const form = e.target as HTMLFormElement;
    const data: Record<string, any> = {};
    for (const pair of new FormData(form)) {
        data[pair[0] as string] = pair[1];
    }
    data.laps = parseInt(data.laps);
    const res = await fetch('/api/race-info', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(data)
    });
    if (res.ok) showToast('Race data updated!', 'success');
});

document.getElementById('racer-form')?.addEventListener('submit', async (e: Event) => {
    e.preventDefault();
    const form = e.target as HTMLFormElement;
    const data: Record<string, any> = {};
    for (const pair of new FormData(form)) {
        data[pair[0] as string] = pair[1];
    }
    data.id = data.id ? parseInt(data.id) : 0;
    data.points = parseInt(data.points) || 0;
    data.rank = parseInt(data.rank) || 0;
    data.position = parseInt(data.position) || 0;
    if (!data.profile_picture) {
        data.profile_picture = '/static/images/helmet.svg';
    }

    const res = await fetch('/api/racers', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(data)
    });
    if (res.ok) {
        getModal('racerModal').hide();
        loadRacers();
    } else {
        const err = await res.json();
        showToast('Failed to save racer: ' + (err.error || 'Unknown error'), 'error');
    }
});

document.getElementById('quote-form')?.addEventListener('submit', async (e: Event) => {
    e.preventDefault();
    const form = e.target as HTMLFormElement;
    const data: Record<string, any> = {};
    for (const pair of new FormData(form)) {
        data[pair[0] as string] = pair[1];
    }
    data.id = data.id ? parseInt(data.id) : 0;
    const method = data.id ? 'PUT' : 'POST';

    const res = await fetch('/api/quotes', {
        method: method,
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(data)
    });
    if (res.ok) {
        getModal('quoteModal').hide();
        loadQuotes();
    }
});

document.getElementById('track-form')?.addEventListener('submit', async (e: Event) => {
    e.preventDefault();
    const form = e.target as HTMLFormElement;
    const data: Record<string, any> = {};
    for (const pair of new FormData(form)) {
        data[pair[0] as string] = pair[1];
    }
    data.id = (document.getElementById('track-id-visible') as HTMLInputElement).value;
    data.length_km = parseInt(data.length_km);
    data.use_map_image = (document.getElementById('use-map-image') as HTMLInputElement).checked;
    data.refresh_geojson = (document.getElementById('refresh-geojson') as HTMLInputElement).checked;
    data.extension_id = parseInt(data.extension_id) || 1;
    data.module_id = parseInt(data.module_id) || 0;

    const res = await fetch('/api/tracks', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(data)
    });
    if (res.ok) {
        getModal('trackModal').hide();
        loadTracks();
        loadTrackMeta();
    }
});

let lockedPositions = 0;

async function startQualification(): Promise<void> {
    const btn = document.querySelector('[onclick="startQualification()"]') as HTMLButtonElement;

    if (shuffleInterval) {
        clearInterval(shuffleInterval);
        shuffleInterval = null;
        btn.innerHTML = '<i class="fa-solid fa-play me-1"></i> Start Shuffle';
        return;
    }

    const speed = parseInt((document.getElementById('shuffle-speed') as HTMLInputElement).value);
    const gridDiv = document.getElementById('qualification-grid')!;
    const finalDiv = document.getElementById('final-grid')!;

    const res = await fetch('/api/racers');
    const currentRacers: AdminRacer[] = await res.json();

    if (currentRacers.length === 0) {
        showToast('No racers available for qualification!', 'info');
        return;
    }

    qualificationOrder = [...currentRacers].sort(() => Math.random() - 0.5);
    lockedPositions = 0;
    finalDiv.innerHTML = '<div class="text-center text-muted py-4"><i class="fa-solid fa-spinner fa-spin fa-2x mb-2"></i><p class="small mb-0">Shuffling positions...</p></div>';
    btn.innerHTML = '<i class="fa-solid fa-stop me-1"></i> Stop Shuffle';

    let shuffleCount = 0;
    shuffleInterval = setInterval(() => {
        for (let i = qualificationOrder.length - 1; i >= lockedPositions; i--) {
            const j = Math.floor(Math.random() * (i - lockedPositions + 1)) + lockedPositions;
            [qualificationOrder[i], qualificationOrder[j]] = [qualificationOrder[j], qualificationOrder[i]];
        }

        renderQualificationGrid(qualificationOrder, lockedPositions);
        shuffleCount++;

        if (shuffleCount % 5 === 0 && lockedPositions < qualificationOrder.length) {
            lockedPositions++;
            setTimeout(() => {
                if (shuffleInterval) renderQualificationGrid(qualificationOrder, lockedPositions);
            }, 50);
        }

        if (lockedPositions >= qualificationOrder.length) {
            clearInterval(shuffleInterval!);
            shuffleInterval = null;
            btn.innerHTML = '<i class="fa-solid fa-play me-1"></i> Start Shuffle';
            renderFinalGrid(qualificationOrder);
        }
    }, speed);
}

function renderQualificationGrid(order: AdminRacer[], locked: number): void {
    const gridDiv = document.getElementById('qualification-grid')!;
    const cols = parseInt((document.getElementById('grid-layout') as HTMLSelectElement).value);

    gridDiv.innerHTML = order.map((r, i) => {
        const isLocked = i < locked;
        const animationClass = !isLocked ? 'shuffle-animation' : 'locked-position';
        return `
            <div class="col-md-${12/cols}">
                <div class="qualification-card ${animationClass}" ${!isLocked ? 'style="animation-delay: ' + (i * 50) + 'ms"' : ''}>
                    <div class="d-flex align-items-center p-2 border rounded ${isLocked ? 'bg-success' : 'bg-dark'} text-white">
                        <span class="badge ${isLocked ? 'bg-warning' : 'bg-secondary'} text-dark me-2">
                            ${isLocked ? '<i class="fa-solid fa-lock me-1"></i>' : ''}P${i + 1}
                        </span>
                        <img src="${r.profile_picture}" class="rounded-circle me-2" width="32" height="32" style="object-fit: cover" onerror="this.src='/static/images/helmet.svg'">
                        <div class="flex-grow-1">
                            <div class="fw-bold small">${escapeHtml(r.name)}</div>
                            <div class="small opacity-75"><span class="color-dot" style="background:${normalizeHex(r.car_color)}"></span>${escapeHtml(r.car_name)}</div>
                        </div>
                        ${isLocked ? '<i class="fa-solid fa-check text-warning"></i>' : '<i class="fa-solid fa-arrows-rotate fa-spin text-muted"></i>'}
                    </div>
                </div>
            </div>
        `;
    }).join('') + `
        <div class="col-12 text-center mt-3">
            <div class="progress" style="height: 8px;">
                <div class="progress-bar bg-success" role="progressbar" style="width: ${Math.round((locked / order.length) * 100)}%"></div>
                <div class="progress-bar bg-warning progress-bar-striped progress-bar-animated" role="progressbar" style="width: ${Math.round(((order.length - locked) / order.length) * 100)}%"></div>
            </div>
            <small class="text-muted">Locked: ${locked}/${order.length} | Remaining: ${order.length - locked}</small>
        </div>
    `;
}

document.getElementById('grid-layout')?.addEventListener('change', function(this: HTMLSelectElement) {
    if (qualificationOrder.length > 0 && !shuffleInterval) {
        renderFinalGrid(qualificationOrder);
    }
});

function renderFinalGrid(order: AdminRacer[]): void {
    const finalDiv = document.getElementById('final-grid')!;
    qualificationOrder = order;

    finalDiv.innerHTML = order.map((r, i) => `
        <div class="d-flex align-items-center p-2 mb-2 border rounded ${i === 0 ? 'border-warning bg-warning bg-opacity-10' : ''}" style="animation: lockFlash 0.5s ease-in-out ${i * 0.1}s">
            <span class="badge ${i === 0 ? 'bg-warning text-dark' : 'bg-secondary'} me-2" style="width: 40px">P${i + 1}</span>
            <img src="${r.profile_picture}" class="rounded-circle me-2" width="32" height="32" style="object-fit: cover" onerror="this.src='/static/images/helmet.svg'">
            <div class="flex-grow-1">
                <div class="fw-bold small">${escapeHtml(r.name)}</div>
                <div class="small text-muted"><span class="color-dot" style="background:${normalizeHex(r.car_color)}"></span>${escapeHtml(r.car_name)}</div>
            </div>
            ${i === 0 ? '<i class="fa-solid fa-crown text-warning"></i>' : ''}
        </div>
    `).join('');
}

async function applyGridPositions(): Promise<void> {
    if (qualificationOrder.length === 0) {
        showToast('Please run qualification first!', 'error');
        return;
    }

    if (!confirm('Apply this grid order to the race? This will update racer ranks.')) return;

    const updates = qualificationOrder.map((racer, i) => ({
        id: racer.id,
        rank: i + 1
    }));

    await fetch('/api/racers/ranks', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(updates)
    });

    showToast('Grid positions applied!', 'success');
    loadRacers();
}

function resetQualification(): void {
    if (shuffleInterval) {
        clearInterval(shuffleInterval);
        shuffleInterval = null;
        const btn = document.querySelector('[onclick="startQualification()"]') as HTMLButtonElement;
        btn.innerHTML = '<i class="fa-solid fa-play me-1"></i> Start Shuffle';
    }
    qualificationOrder = [];
    lockedPositions = 0;
    document.getElementById('qualification-grid')!.innerHTML = `
        <div class="col-12 text-center text-muted py-5">
            <i class="fa-solid fa-shuffle fa-3x mb-3"></i>
            <p>Click "Start Shuffle" to begin qualification</p>
        </div>
    `;
    document.getElementById('final-grid')!.innerHTML = `
        <div class="text-center text-muted py-4">
            <i class="fa-solid fa-trophy fa-2x mb-2"></i>
            <p class="small mb-0">Final grid order will appear here</p>
        </div>
    `;
}

function previewGrid(): void {
    const cols = parseInt((document.getElementById('grid-layout') as HTMLSelectElement).value);
    const gridDiv = document.getElementById('qualification-grid')!;

    if (qualificationOrder.length === 0) {
        showToast('Please run qualification first!', 'error');
        return;
    }

    gridDiv.innerHTML = qualificationOrder.map((r, i) => `
        <div class="col-md-${12/cols}">
            <div class="border rounded p-3 text-center ${i === 0 ? 'bg-warning bg-opacity-10 border-warning' : ''}">
                <div class="mb-2">
                    <span class="badge ${i === 0 ? 'bg-warning text-dark' : 'bg-secondary'} fs-6">P${i + 1}</span>
                </div>
                <img src="${r.profile_picture}" class="rounded-circle mb-2" width="64" height="64" style="object-fit: cover" onerror="this.src='https://via.placeholder.com/64'">
                <div class="fw-bold">${escapeHtml(r.name)}</div>
                <div class="small text-muted"><span class="color-dot" style="background:${normalizeHex(r.car_color)}"></span>${escapeHtml(r.car_name)}</div>
                ${i === 0 ? '<i class="fa-solid fa-crown text-warning fa-2x mt-2"></i>' : ''}
            </div>
        </div>
    `).join('');
}

function openRacerModal(): void {
    (document.getElementById('racer-form') as HTMLFormElement).reset();
    (document.getElementById('racer-id') as HTMLInputElement).value = '';
    document.getElementById('racer-pic-preview')!.style.display = 'none';
    document.getElementById('racerModalLabel')!.textContent = 'Add New Racer';
    getModal('racerModal').show();
}

function updateCarPreview(color: string): void {
    const bar = document.getElementById('car-preview-bar');
    if (bar) bar.style.background = color;
}

function initColorSwatches(): void {
    const swatches = document.getElementById('color-swatches');
    if (!swatches) return;
    const colors = ['#d40000','#ff4d4d','#ff8700','#ffd700','#4dff88','#4d94ff','#005aff','#9b59b6','#e67e22','#333333','#a6a6a6','#ffffff'];
    swatches.innerHTML = colors.map(c =>
        `<button type="button" class="btn p-0 m-0" style="width:24px;height:24px;background:${c};border:2px solid #ddd;border-radius:4px;cursor:pointer" onclick="document.getElementById('car_color').value='${c}';document.getElementById('car_color_text').value='${c}';updateCarPreview('${c}')" title="${c}"></button>`
    ).join('');
}

document.addEventListener('DOMContentLoaded', initColorSwatches);

function editRacer(id: number): void {
    const r = adminRacers.find(x => x.id === id);
    if (!r) return;
    const form = document.getElementById('racer-form') as HTMLFormElement;
    (form.elements.namedItem('id') as HTMLInputElement).value = String(r.id);
    (form.elements.namedItem('name') as HTMLInputElement).value = r.name;
    (form.elements.namedItem('profile_picture') as HTMLInputElement).value = r.profile_picture;
    (form.elements.namedItem('car_name') as HTMLInputElement).value = r.car_name;
    const color = normalizeHex(r.car_color);
    (document.getElementById('car_color') as HTMLInputElement).value = color;
    (document.getElementById('car_color_text') as HTMLInputElement).value = color;
    updateCarPreview(color);
    (form.elements.namedItem('points') as HTMLInputElement).value = String(r.points);
    (form.elements.namedItem('rank') as HTMLInputElement).value = String(r.rank);
    (form.elements.namedItem('position') as HTMLInputElement).value = String(r.position);
    const preview = document.getElementById('racer-pic-preview') as HTMLImageElement;
    preview.src = r.profile_picture;
    preview.style.display = 'inline-block';
    document.getElementById('racerModalLabel')!.textContent = 'Edit Racer: ' + r.name;
    getModal('racerModal').show();
}

async function deleteRacer(id: number): Promise<void> {
    if (confirm('Delete this racer?')) {
        await fetch(`/api/racers?id=${id}`, { method: 'DELETE' });
        loadRacers();
    }
}

function openQuoteModal(): void {
    (document.getElementById('quote-form') as HTMLFormElement).reset();
    (document.getElementById('quote-id') as HTMLInputElement).value = '';
    document.getElementById('quoteModalLabel')!.textContent = 'Add Quote';
    getModal('quoteModal').show();
}

async function editQuote(id: number): Promise<void> {
    const q = loadedQuotes.find(x => x.id === id);
    if (!q) return;
    const form = document.getElementById('quote-form') as HTMLFormElement;
    (form.elements.namedItem('id') as HTMLInputElement).value = String(q.id);
    (form.elements.namedItem('text') as HTMLTextAreaElement).value = q.text;
    (form.elements.namedItem('author') as HTMLInputElement).value = q.author;
    document.getElementById('quoteModalLabel')!.textContent = 'Edit Quote';
    getModal('quoteModal').show();
}

async function deleteQuote(id: number): Promise<void> {
    if (confirm('Delete this quote?')) {
        await fetch(`/api/quotes?id=${id}`, { method: 'DELETE' });
        loadQuotes();
    }
}

async function suggestQuotes(): Promise<void> {
    const btn = document.getElementById('quote-ai-suggest-btn') as HTMLButtonElement | null;
    const original = btn ? btn.innerHTML : '';
    if (btn) {
        btn.disabled = true;
        btn.innerHTML = '<i class="fa-solid fa-spinner fa-spin me-1"></i> Thinking...';
    }
    try {
        const context = (document.getElementById('quote-text') as HTMLTextAreaElement)?.value || '';
        const res = await fetch('/api/quotes/ai-suggest', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ context: context.trim(), count: 3 })
        });
        if (!res.ok) {
            const err = await res.json().catch(() => ({} as any));
            showToast('AI suggestion failed: ' + (err.error || 'Unknown error'), 'error');
            return;
        }
        const data = await res.json();
        const suggestions: Array<{ text: string; author: string }> = data.suggestions || [];
        if (suggestions.length === 0) {
            showToast('AI returned no suggestions', 'error');
            return;
        }
        const pick = suggestions[Math.floor(Math.random() * suggestions.length)];
        (document.getElementById('quote-text') as HTMLTextAreaElement).value = pick.text;
        if (pick.author) {
            (document.getElementById('quote-author') as HTMLInputElement).value = pick.author;
        }
        showToast(`AI suggested ${suggestions.length} quote(s)`, 'success');
    } catch (e: any) {
        showToast('AI suggestion failed: ' + (e.message || 'Unknown error'), 'error');
    } finally {
        if (btn) {
            btn.disabled = false;
            btn.innerHTML = original;
        }
    }
}

async function uploadImage(input: HTMLInputElement): Promise<void> {
    const file = input.files?.[0];
    if (!file) return;
    const fd = new FormData();
    fd.append('image', file);
    try {
        const res = await fetch('/api/upload', { method: 'POST', body: fd });
        const data = await res.json();
        if (!res.ok) {
            showToast('Upload failed: ' + (data.error || 'Unknown error'), 'error');
            return;
        }
        (document.getElementById('profile_picture') as HTMLInputElement).value = data.url;
        const preview = document.getElementById('racer-pic-preview') as HTMLImageElement;
        preview.src = data.url;
        preview.style.display = 'inline-block';
    } catch (e: any) {
        showToast('Upload failed: ' + (e.message || 'Unknown error'), 'error');
    }
}

function openTrackModal(): void {
    (document.getElementById('track-form') as HTMLFormElement).reset();
    (document.getElementById('track-id') as HTMLInputElement).value = '';
    document.getElementById('trackModalLabel')!.textContent = 'Add New Track';
    populateTrackMetaSelects();
    getModal('trackModal').show();
}

function editTrack(id: string): void {
    const t = allTracks.find(x => x.id === id);
    if (!t) return;
    const form = document.getElementById('track-form') as HTMLFormElement;
    (form.elements.namedItem('id') as HTMLInputElement).value = t.id;
    (document.getElementById('track-id-visible') as HTMLInputElement).value = t.id;
    (form.elements.namedItem('name') as HTMLInputElement).value = t.name;
    (form.elements.namedItem('country') as HTMLInputElement).value = t.country;
    (form.elements.namedItem('length_km') as HTMLInputElement).value = String(t.length_km);
    (form.elements.namedItem('lap_record') as HTMLInputElement).value = t.lap_record || '';
    (document.getElementById('refresh-geojson') as HTMLInputElement).checked = t.refresh_geojson;
    (document.getElementById('use-map-image') as HTMLInputElement).checked = t.use_map_image;
    (document.getElementById('map-image-url') as HTMLInputElement).value = t.map_image_url || '';
    document.getElementById('map-image-settings')!.style.display = t.use_map_image ? 'block' : 'none';
    document.getElementById('trackModalLabel')!.innerText = 'Edit Track';
    populateTrackMetaSelects();
    (form.elements.namedItem('extension_id') as HTMLInputElement).value = String(t.extension_id || 1);
    (form.elements.namedItem('module_id') as HTMLInputElement).value = String(t.module_id || 0);
    getModal('trackModal').show();
}

async function uploadMapImage(input: HTMLInputElement): Promise<void> {
    if (!input.files || !input.files[0]) return;
    const formData = new FormData();
    formData.append('image', input.files[0]);
    try {
        const res = await fetch('/api/upload', { method: 'POST', body: formData });
        const data = await res.json();
        if (!res.ok) {
            showToast('Upload failed: ' + (data.error || 'Unknown error'), 'error');
            return;
        }
        (document.getElementById('map-image-url') as HTMLInputElement).value = data.url;
    } catch (e: any) {
        showToast('Upload failed: ' + (e.message || 'Unknown error'), 'error');
    }
}

async function loadAISettings(): Promise<void> {
    try {
        const res = await fetch('/api/ai-settings');
        const data = await res.json();
        (document.getElementById('ai-track-extract-url') as HTMLInputElement).value = data.track_extract_url || '';
        (document.getElementById('ai-text-gen-url') as HTMLInputElement).value = data.text_gen_url || '';
        (document.getElementById('ai-text-gen-model') as HTMLInputElement).value = data.text_gen_model || '';
        (document.getElementById('ai-api-key') as HTMLInputElement).value = data.api_key || '';
        (document.getElementById('ai-enabled') as HTMLInputElement).checked = data.enabled;
    } catch (e) { console.error('Failed to load AI settings', e); }
}

async function loadOTelSettings(): Promise<void> {
    try {
        const res = await fetch('/api/otel-settings');
        const data = await res.json();
        (document.getElementById('otel-endpoint') as HTMLInputElement).value = data.endpoint || '';
        (document.getElementById('otel-traces-enabled') as HTMLInputElement).checked = data.traces_enabled;
        (document.getElementById('otel-metrics-enabled') as HTMLInputElement).checked = data.metrics_enabled;
        (document.getElementById('otel-logs-enabled') as HTMLInputElement).checked = data.logs_enabled;
    } catch (e) { console.error('Failed to load OTel settings', e); }
}

document.getElementById('otel-form')?.addEventListener('submit', async (e: Event) => {
    e.preventDefault();
    const data = {
        endpoint: (document.getElementById('otel-endpoint') as HTMLInputElement).value,
        traces_enabled: (document.getElementById('otel-traces-enabled') as HTMLInputElement).checked,
        metrics_enabled: (document.getElementById('otel-metrics-enabled') as HTMLInputElement).checked,
        logs_enabled: (document.getElementById('otel-logs-enabled') as HTMLInputElement).checked
    };
    const res = await fetch('/api/otel-settings', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(data)
    });
    if (res.ok) showToast('Telemetry settings saved!', 'success');
    else {
        const err = await res.json();
        showToast('Failed to save telemetry settings: ' + (err.error || 'Unknown error'), 'error');
    }
});

document.getElementById('ai-settings-form')?.addEventListener('submit', async (e: Event) => {
    e.preventDefault();
    const data = {
        track_extract_url: (document.getElementById('ai-track-extract-url') as HTMLInputElement).value,
        text_gen_url: (document.getElementById('ai-text-gen-url') as HTMLInputElement).value,
        text_gen_model: (document.getElementById('ai-text-gen-model') as HTMLInputElement).value,
        api_key: (document.getElementById('ai-api-key') as HTMLInputElement).value,
        enabled: (document.getElementById('ai-enabled') as HTMLInputElement).checked
    };
    const res = await fetch('/api/ai-settings', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(data)
    });
    if (res.ok) showToast('AI settings saved!', 'success');
});

async function extractTrackFromAI(): Promise<void> {
    const btn = document.querySelector('[onclick="extractTrackFromAI()"]') as HTMLButtonElement;
    if (!btn) return;
    const originalText = btn.innerHTML;
    btn.innerHTML = '<i class="fa-solid fa-spinner fa-spin me-1"></i> Analyzing...';
    btn.disabled = true;

    try {
        const mapUrl = (document.getElementById('map-image-url') as HTMLInputElement).value;
        if (!mapUrl) {
            showToast('Please upload a map image first!', 'error');
            btn.innerHTML = originalText;
            btn.disabled = false;
            return;
        }

        const res = await fetch('/api/tracks/ai-extract', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ image_url: mapUrl })
        });
        if (!res.ok) {
            const err = await res.json();
            throw new Error(err.error || 'AI extraction failed');
        }
        const data = await res.json();
        showToast('AI successfully analyzed the track! GeoJSON has been generated. Save the track to apply it.', 'success');
        console.log('AI Extracted GeoJSON:', data);
    } catch (e: any) {
        showToast('AI extraction failed: ' + e.message, 'error');
    } finally {
        btn.innerHTML = originalText;
        btn.disabled = false;
    }
}

async function uploadAIImage(input: HTMLInputElement): Promise<void> {
    if (!input.files || !input.files[0]) return;
    const formData = new FormData();
    formData.append('image', input.files[0]);
    try {
        const res = await fetch('/api/upload', { method: 'POST', body: formData });
        const data = await res.json();
        if (!res.ok) {
            showToast('Upload failed: ' + (data.error || 'Unknown error'), 'error');
            return;
        }
        (document.getElementById('ai-extract-map-url') as HTMLInputElement).value = data.url;
        const preview = document.getElementById('ai-extract-preview')!;
        const img = document.getElementById('ai-extract-preview-img') as HTMLImageElement;
        img.src = data.url;
        preview.style.display = 'block';
    } catch (e: any) {
        showToast('Upload failed: ' + (e.message || 'Unknown error'), 'error');
    }
}

let extractedGeoJSON: any = null;

async function extractTrackFromAIStandalone(): Promise<void> {
    const btn = document.querySelector('[onclick="extractTrackFromAIStandalone()"]') as HTMLButtonElement;
    if (!btn) return;
    const originalText = btn.innerHTML;
    btn.innerHTML = '<i class="fa-solid fa-spinner fa-spin me-1"></i> Analyzing...';
    btn.disabled = true;

    try {
        const mapUrl = (document.getElementById('ai-extract-map-url') as HTMLInputElement).value;
        if (!mapUrl) {
            showToast('Please upload a map image first!', 'error');
            btn.innerHTML = originalText;
            btn.disabled = false;
            return;
        }

        const res = await fetch('/api/tracks/ai-extract', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ image_url: mapUrl })
        });
        if (!res.ok) {
            const err = await res.json();
            throw new Error(err.error || 'AI extraction failed');
        }
        const data = await res.json();
        extractedGeoJSON = data;
        const result = document.getElementById('ai-extract-result')!;
        const pre = document.getElementById('ai-extract-geojson')!;
        pre.textContent = JSON.stringify(data, null, 2);
        result.style.display = 'block';
    } catch (e: any) {
        showToast('AI extraction failed: ' + e.message, 'error');
    } finally {
        btn.innerHTML = originalText;
        btn.disabled = false;
    }
}

async function saveExtractedTrack(): Promise<void> {
    if (!extractedGeoJSON) {
        showToast('Please extract a track first!', 'error');
        return;
    }
    const trackId = (document.getElementById('ai-extract-track-id') as HTMLInputElement).value;
    if (!trackId) {
        showToast('Please enter a track ID!', 'error');
        return;
    }
    const res = await fetch('/api/tracks', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
            id: trackId,
            name: trackId,
            country: 'Unknown',
            length_km: 5,
            lap_record: '--',
            use_map_image: true,
            map_image_url: (document.getElementById('ai-extract-map-url') as HTMLInputElement).value,
            refresh_geojson: true
        })
    });
    if (res.ok) {
        showToast('Track saved!', 'success');
        loadTracks();
    } else {
        const err = await res.json();
        showToast('Failed to save track: ' + (err.error || 'Unknown error'), 'error');
    }
}

async function deleteTrack(id: string): Promise<void> {
    if (confirm('Delete this track?')) {
        await fetch(`/api/tracks?id=${id}`, { method: 'DELETE' });
        loadTracks();
    }
}

async function logout(): Promise<void> {
    await fetch('/api/logout', { method: 'POST' });
    window.location.href = '/login.html';
}

// Email settings
interface RacerEmail {
    id: number;
    racer_id: number;
    email: string;
}

async function loadEmailSettings(): Promise<void> {
    try {
        const res = await fetch('/api/email-settings');
        const data = await res.json();
        (document.getElementById('smtp-host') as HTMLInputElement).value = data.smtp_host || '';
        (document.getElementById('smtp-port') as HTMLInputElement).value = String(data.smtp_port || 587);
        (document.getElementById('smtp-username') as HTMLInputElement).value = data.username || '';
        (document.getElementById('smtp-password') as HTMLInputElement).value = data.password || '';
        (document.getElementById('smtp-from') as HTMLInputElement).value = data.from_addr || '';
        (document.getElementById('admin-email') as HTMLInputElement).value = data.admin_email || '';
        (document.getElementById('email-enabled') as HTMLInputElement).checked = data.enabled;
    } catch (e) { console.error('Failed to load email settings', e); }
}

document.getElementById('email-settings-form')?.addEventListener('submit', async (e: Event) => {
    e.preventDefault();
    const data = {
        smtp_host: (document.getElementById('smtp-host') as HTMLInputElement).value,
        smtp_port: parseInt((document.getElementById('smtp-port') as HTMLInputElement).value) || 587,
        username: (document.getElementById('smtp-username') as HTMLInputElement).value,
        password: (document.getElementById('smtp-password') as HTMLInputElement).value,
        from_addr: (document.getElementById('smtp-from') as HTMLInputElement).value,
        enabled: (document.getElementById('email-enabled') as HTMLInputElement).checked,
        admin_email: (document.getElementById('admin-email') as HTMLInputElement).value
    };
    const res = await fetch('/api/email-settings', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(data)
    });
    if (res.ok) showToast('Email settings saved!', 'success');
    else showToast('Failed to save email settings', 'error');
});

async function loadRacerEmails(): Promise<void> {
    try {
        const [racersRes, emailsRes] = await Promise.all([
            fetch('/api/racers'),
            fetch('/api/racer-emails')
        ]);
        const racers: AdminRacer[] = await racersRes.json();
        const emails: RacerEmail[] = await emailsRes.json();
        const container = document.getElementById('racer-email-list')!;
        container.innerHTML = racers.map(r => {
            const match = emails.find(e => e.racer_id === r.id);
            return `
                <div class="d-flex align-items-center mb-2 p-2 border rounded">
                    <img src="${escapeHtml(r.profile_picture)}" class="rounded-circle me-2" width="28" height="28" style="object-fit:cover" onerror="this.src='/static/images/helmet.svg'">
                    <span class="fw-bold me-auto small">${escapeHtml(r.name)}</span>
                    <input type="email" class="form-control form-control-sm" style="width:200px" placeholder="email@example.com" value="${escapeHtml(match?.email || '')}" data-racer-id="${r.id}" onchange="saveRacerEmailField(this)">
                </div>
            `;
        }).join('');
    } catch (e) { console.error('Failed to load racer emails', e); }
}

async function saveRacerEmailField(input: HTMLInputElement): Promise<void> {
    const racerId = parseInt(input.dataset.racerId || '0');
    if (!racerId) return;
    const email = input.value.trim();
    await fetch('/api/racer-emails', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ racer_id: racerId, email: email })
    });
}

// email-tab is handled via document delegation in the shown.bs.tab listener above

// Backup settings
interface BackupInfo {
    name: string;
    size: number;
    time: string;
}

async function loadBackupSettings(): Promise<void> {
    try {
        const res = await fetch('/api/backup-settings');
        const data = await res.json();
        (document.getElementById('backup-enabled') as HTMLInputElement).checked = data.enabled;
        (document.getElementById('backup-interval') as HTMLSelectElement).value = String(data.interval_hrs || 24);
        (document.getElementById('backup-retention') as HTMLInputElement).value = String(data.retention_count || 7);
    } catch (e) { console.error('Failed to load backup settings', e); }
}

async function loadBackupList(): Promise<void> {
    try {
        const res = await fetch('/api/backup/list');
        const backups: BackupInfo[] = await res.json();
        const list = document.getElementById('backup-list')!;
        if (backups.length === 0) {
            list.innerHTML = '<tr><td colspan="3" class="text-center text-muted py-4">No backups found.</td></tr>';
            return;
        }
        list.innerHTML = backups.slice().reverse().map(b => `
            <tr>
                <td class="ps-4"><code>${escapeHtml(b.name)}</code></td>
                <td>${(b.size / 1024).toFixed(1)} KB</td>
                <td class="text-end pe-4 small text-muted">${escapeHtml(b.time)}</td>
            </tr>
        `).join('');
    } catch (e) { console.error('Failed to load backup list', e); }
}

async function triggerManualBackup(): Promise<void> {
    const btn = document.getElementById('backup-manual-btn') as HTMLButtonElement;
    btn.disabled = true;
    btn.innerHTML = '<i class="fa-solid fa-spinner fa-spin me-1"></i> Backing up...';
    try {
        const res = await fetch('/api/backup/manual', { method: 'POST' });
        const result = document.getElementById('backup-result')!;
        result.classList.remove('d-none', 'alert-success', 'alert-danger');
        if (res.ok) {
            result.classList.add('alert-success');
            result.textContent = 'Backup created successfully!';
            loadBackupList();
        } else {
            const err = await res.json();
            result.classList.add('alert-danger');
            result.textContent = 'Backup failed: ' + (err.error || 'Unknown error');
        }
    } catch (e: any) {
        const result = document.getElementById('backup-result')!;
        result.classList.remove('d-none', 'alert-success', 'alert-danger');
        result.classList.add('alert-danger');
        result.textContent = 'Error: ' + e.message;
    } finally {
        btn.disabled = false;
        btn.innerHTML = '<i class="fa-solid fa-play me-1"></i> Backup Now';
    }
}

document.getElementById('backup-form')?.addEventListener('submit', async (e: Event) => {
    e.preventDefault();
    const data = {
        enabled: (document.getElementById('backup-enabled') as HTMLInputElement).checked,
        interval_hrs: parseInt((document.getElementById('backup-interval') as HTMLSelectElement).value) || 24,
        retention_count: parseInt((document.getElementById('backup-retention') as HTMLInputElement).value) || 7
    };
    const res = await fetch('/api/backup-settings', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(data)
    });
    if (res.ok) showToast('Backup settings saved!', 'success');
    else showToast('Failed to save backup settings', 'error');
});

// backup-tab is handled via document delegation in the shown.bs.tab listener above

// Document delegation: load subtab data when a subtab button is clicked.
// Bootstrap fires `shown.bs.tab` after the tab transition, but in some
// Bootstrap versions it may not reliably bubble to document; a click
// handler with setTimeout(0) ensures data loads after the tab pane
// becomes visible.

document.addEventListener('click', (event: MouseEvent) => {
    const btn = (event.target as HTMLElement).closest('.nav-pills .nav-link, #backup-tab, #email-tab') as HTMLElement;
    if (!btn) return;
    const id = btn.id;
    setTimeout(() => {
        if (id === 'stats-subtab') loadRacerStats();
        if (id === 'rounds-subtab') loadRoundsList();
        if (id === 'seasons-subtab') loadSeasons();
        if (id === 'teams-subtab') loadTeams();
        if (id === 'quotes-subtab') { loadQuotes(); loadTeams(); }
        if (id === 'tracks-subtab') renderTrackList();
        if (id === 'racers-subtab') renderRacerList();
        if (id === 'backup-tab') { loadBackupSettings(); loadBackupList(); }
        if (id === 'email-tab') { loadEmailSettings(); loadRacerEmails(); }
    }, 0);
});

// Event delegation for forms loaded dynamically by HTMX
document.body.addEventListener('submit', async (e: SubmitEvent) => {
    const form = (e.target as HTMLElement).closest('form') as HTMLFormElement | null;
    const formId = form?.getAttribute('id') || '';
    if (!form || !formId) return;

    if (formId === 'stats-form') {
        e.preventDefault();
        const select = document.getElementById('stats-racer-select') as HTMLSelectElement;
        const racerId = parseInt(select.value);
        if (!racerId) {
            showToast('Please select a driver', 'error');
            return;
        }
        const el = (id: string) => document.getElementById(id) as HTMLInputElement;
        const gold = parseInt(el('stats-gold')?.value) || 0;
        const data = {
            id: parseInt(el('stats-id')?.value) || 0,
            racer_id: racerId,
            races: parseInt(el('stats-races')?.value) || 0,
            wins: gold,
            gold: gold,
            silver: parseInt(el('stats-silver')?.value) || 0,
            bronze: parseInt(el('stats-bronze')?.value) || 0,
            fastest_laps: parseInt(el('stats-fastest-laps')?.value) || 0,
            dnf: parseInt(el('stats-dnf')?.value) || 0,
            dns: parseInt(el('stats-dns')?.value) || 0,
            spins: parseInt(el('stats-spins')?.value) || 0,
            overheated: parseInt(el('stats-overheated')?.value) || 0
        };
        const res = await fetch('/api/racer-stats', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(data)
        });
        if (res.ok) {
            getModal('statsModal').hide();
            loadRacerStats();
        } else {
            const err = await res.json();
            showToast('Failed to save stats: ' + (err.error || 'Unknown error'), 'error');
        }
    } else if (formId === 'notify-form') {
        e.preventDefault();
        const data = {
            gotify_url: (document.getElementById('gotify-url') as HTMLInputElement).value,
            gotify_token: (document.getElementById('gotify-token') as HTMLInputElement).value,
            notify_winner: (document.getElementById('notify-winner') as HTMLInputElement).checked,
            notify_podium: (document.getElementById('notify-podium') as HTMLInputElement).checked,
            notify_race_start: (document.getElementById('notify-race-start') as HTMLInputElement).checked,
            ...fcmFormData()
        };
        const res = await fetch('/api/notification-settings', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(data)
        });
        if (res.ok) {
            showToast('Notification settings saved!', 'success');
        } else {
            const err = await res.text();
            showToast('Failed to save notification: ' + err, 'error');
        }
    } else if (formId === 'fcm-form') {
        e.preventDefault();
        const res = await fetch('/api/notification-settings', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(fcmFormData())
        });
        if (res.ok) {
            showToast('FCM settings saved!', 'success');
            loadNotificationSettings();
        } else {
            const err = await res.text();
            showToast('Failed to save FCM settings: ' + err, 'error');
        }
    } else if (formId === 'umami-form') {
        e.preventDefault();
        const data = {
            url: (document.getElementById('umami-url') as HTMLInputElement).value,
            website_id: (document.getElementById('umami-website-id') as HTMLInputElement).value,
            enabled: (document.getElementById('umami-enabled') as HTMLInputElement).checked
        };
        const res = await fetch('/api/umami-settings', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(data)
        });
        if (res.ok) showToast('Analytics settings saved!', 'success');
    } else if (formId === 'otel-form') {
        e.preventDefault();
        const data = {
            endpoint: (document.getElementById('otel-endpoint') as HTMLInputElement).value,
            traces_enabled: (document.getElementById('otel-traces-enabled') as HTMLInputElement).checked,
            metrics_enabled: (document.getElementById('otel-metrics-enabled') as HTMLInputElement).checked,
            logs_enabled: (document.getElementById('otel-logs-enabled') as HTMLInputElement).checked
        };
        const res = await fetch('/api/otel-settings', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(data)
        });
        if (res.ok) showToast('Telemetry settings saved!', 'success');
        else {
            const err = await res.json();
            showToast('Failed to save telemetry settings: ' + (err.error || 'Unknown error'), 'error');
        }
    } else if (formId === 'ai-settings-form') {
        e.preventDefault();
        const data = {
            track_extract_url: (document.getElementById('ai-track-extract-url') as HTMLInputElement).value,
            api_key: (document.getElementById('ai-api-key') as HTMLInputElement).value,
            enabled: (document.getElementById('ai-enabled') as HTMLInputElement).checked
        };
        const res = await fetch('/api/ai-settings', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(data)
        });
        if (res.ok) showToast('AI settings saved!', 'success');
    } else if (formId === 'email-settings-form') {
        e.preventDefault();
        const data = {
            smtp_host: (document.getElementById('smtp-host') as HTMLInputElement).value,
            smtp_port: parseInt((document.getElementById('smtp-port') as HTMLInputElement).value) || 587,
            username: (document.getElementById('smtp-username') as HTMLInputElement).value,
            password: (document.getElementById('smtp-password') as HTMLInputElement).value,
            from_addr: (document.getElementById('smtp-from') as HTMLInputElement).value,
            enabled: (document.getElementById('email-enabled') as HTMLInputElement).checked,
            admin_email: (document.getElementById('admin-email') as HTMLInputElement).value
        };
        const res = await fetch('/api/email-settings', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(data)
        });
        if (res.ok) showToast('Email settings saved!', 'success');
        else showToast('Failed to save email settings', 'error');
    } else if (formId === 'backup-form') {
        e.preventDefault();
        const data = {
            enabled: (document.getElementById('backup-enabled') as HTMLInputElement).checked,
            interval_hrs: parseInt((document.getElementById('backup-interval') as HTMLSelectElement).value) || 24,
            retention_count: parseInt((document.getElementById('backup-retention') as HTMLInputElement).value) || 7
        };
        const res = await fetch('/api/backup-settings', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(data)
        });
        if (res.ok) showToast('Backup settings saved!', 'success');
        else showToast('Failed to save backup settings', 'error');
    } else if (formId === 'racer-form') {
        e.preventDefault();
        const data: Record<string, any> = {};
        for (const pair of new FormData(form)) {
            data[pair[0] as string] = pair[1];
        }
        data.id = data.id ? parseInt(data.id) : 0;
        data.points = parseInt(data.points) || 0;
        data.rank = parseInt(data.rank) || 0;
        data.position = parseInt(data.position) || 0;
        if (!data.profile_picture) {
            data.profile_picture = '/static/images/helmet.svg';
        }
        const res = await fetch('/api/racers', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(data)
        });
        if (res.ok) {
            getModal('racerModal').hide();
            loadRacers();
        } else {
            const err = await res.json();
            showToast('Failed to save racer: ' + (err.error || 'Unknown error'), 'error');
        }
    } else if (formId === 'quote-form') {
        e.preventDefault();
        const data: Record<string, any> = {};
        for (const pair of new FormData(form)) {
            data[pair[0] as string] = pair[1];
        }
        data.id = data.id ? parseInt(data.id) : 0;
        const res = await fetch('/api/quotes', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(data)
        });
        if (res.ok) {
            getModal('quoteModal').hide();
            loadQuotes();
        } else {
            const err = await res.json();
            showToast('Failed to save quote: ' + (err.error || 'Unknown error'), 'error');
        }
    } else if (formId === 'wled-form') {
        e.preventDefault();
        await saveWLEDSettings();
    } else if (formId === 'telegram-form') {
        e.preventDefault();
        await saveTelegramSettings();
    }
});

// Event delegation for action buttons loaded dynamically by HTMX.
document.body.addEventListener('click', async (e: MouseEvent) => {
    const btn = (e.target as HTMLElement).closest('#wled-test-btn, #telegram-test-btn') as HTMLElement | null;
    if (!btn) return;
    if (btn.id === 'wled-test-btn') await testWLED();
    else if (btn.id === 'telegram-test-btn') await testTelegram();
});

// Event delegation for notification toggle checkboxes loaded dynamically
document.body.addEventListener('change', async (e: Event) => {
    const el = e.target as HTMLElement;
    if (el.id === 'notify-winner' || el.id === 'notify-podium' || el.id === 'notify-race-start') {
        await saveNotifyToggle();
    }
});

// Load all config-pane settings when the Config main tab is first opened via HTMX.
document.body.addEventListener('htmx:afterOnLoad', (evt: any) => {
    const path = evt.detail?.requestConfig?.path || '';
    if (path === '/api/html/admin/config') {
        loadNotificationSettings();
        loadUmamiSettings();
        loadAISettings();
        loadOTelSettings();
        loadBackupSettings();
        loadBackupList();
        loadEmailSettings();
        loadRacerEmails();
        loadWLEDSettings();
        loadTelegramSettings();
        loadAuditLogs();
    }
});

// ---- Audit log viewer -----------------------------------------------------
let auditOffset = 0;
const auditLimit = 50;

function auditFilterParams(): URLSearchParams {
    const params = new URLSearchParams();
    const val = (id: string) => ((document.getElementById(id) as HTMLInputElement | null)?.value || '').trim();
    const actor = val('audit-filter-actor');
    const action = val('audit-filter-action');
    const entity = val('audit-filter-entity');
    const ip = val('audit-filter-ip');
    const status = val('audit-filter-status');
    if (actor) params.set('actor', actor);
    if (action) params.set('action', action);
    if (entity) params.set('entity_type', entity);
    if (ip) params.set('ip', ip);
    if (status) params.set('status', status);
    params.set('limit', String(auditLimit));
    params.set('offset', String(auditOffset));
    return params;
}

async function loadAuditLogs(): Promise<void> {
    const tbody = document.getElementById('audit-list');
    if (!tbody) return;
    try {
        const res = await fetch('/api/admin/audit?' + auditFilterParams().toString());
        if (!res.ok) throw new Error(String(res.status));
        const data = await res.json();
        const entries = Array.isArray(data.entries) ? data.entries : [];
        tbody.innerHTML = '';
        if (entries.length === 0) {
            tbody.innerHTML = '<tr><td colspan="8" class="text-center text-muted py-4">No audit entries match these filters.</td></tr>';
        }
        for (const e of entries) {
            const tr = document.createElement('tr');
            const cells = [
                String(e.created_at || '').replace('T', ' ').replace('Z', ''),
                (e.actor_type ? e.actor_type + ': ' : '') + (e.actor_username || e.actor_id || ''),
                e.ip || '',
                e.action || '',
                e.entity_type ? e.entity_type + (e.entity_id ? ' #' + e.entity_id : '') : '',
                e.summary || '',
                e.outcome || '',
                e.metadata || '',
            ];
            cells.forEach((text, i) => {
                const td = document.createElement('td');
                td.textContent = text;
                if (i === 7) td.className = 'small text-muted text-break';
                if (i === 6) {
                    const badge = document.createElement('span');
                    badge.className = 'badge ' + (e.outcome === 'success' ? 'bg-success' : e.outcome === 'denied' ? 'bg-warning text-dark' : 'bg-danger');
                    badge.textContent = text || 'unknown';
                    td.appendChild(badge);
                }
                tr.appendChild(td);
            });
            tbody.appendChild(tr);
        }
        const total = Number(data.total || 0);
        const totalEl = document.getElementById('audit-total');
        if (totalEl) totalEl.textContent = total + ' entries';
        const page = Math.floor(auditOffset / auditLimit) + 1;
        const pageInfo = document.getElementById('audit-page-info');
        if (pageInfo) pageInfo.textContent = 'Page ' + page;
        const prev = document.getElementById('audit-prev-btn') as HTMLButtonElement | null;
        const next = document.getElementById('audit-next-btn') as HTMLButtonElement | null;
        if (prev) prev.disabled = auditOffset <= 0;
        if (next) next.disabled = auditOffset + auditLimit >= total;
    } catch (err) {
        tbody.innerHTML = '<tr><td colspan="8" class="text-center text-danger py-4">Failed to load audit log.</td></tr>';
    }
}

function applyAuditFilters(): void {
    auditOffset = 0;
    loadAuditLogs();
}

function clearAuditFilters(): void {
    ['audit-filter-actor', 'audit-filter-action', 'audit-filter-entity', 'audit-filter-ip', 'audit-filter-status'].forEach(id => {
        const el = document.getElementById(id) as HTMLInputElement | null;
        if (el) el.value = '';
    });
    auditOffset = 0;
    loadAuditLogs();
}

function changeAuditPage(delta: number): void {
    auditOffset = Math.max(0, auditOffset + delta * auditLimit);
    loadAuditLogs();
}

let editingRoundId: number | null = null;
let editingRoundStatus: string = '';
let editingRoundTableWrap: HTMLElement | null = null;
let activeSeasonId: number | null = null;
let loadedQuotes: Quote[] = [];

async function getActiveSeasonId(): Promise<number> {
    if (activeSeasonId !== null) return activeSeasonId;
    try {
        const res = await fetch('/api/seasons');
        const seasons = await res.json();
        const active = Array.isArray(seasons) ? seasons.find((s: any) => s.status === 'active') : null;
        activeSeasonId = active ? active.id : 1;
    } catch {
        activeSeasonId = 1;
    }
    return activeSeasonId!;
}

function invalidateSeasonCache(): void {
    activeSeasonId = null;
}

// Fixed points ladder: P1-P6 score 9-6-4-3-2-1, everything else scores 0.
const ROUND_POINT_VALUES = [9, 6, 4, 3, 2, 1];

function pointsForPosition(position: number): number {
    if (position >= 1 && position <= ROUND_POINT_VALUES.length) {
        return ROUND_POINT_VALUES[position - 1];
    }
    return 0;
}

async function readApiError(res: Response): Promise<string> {
    try {
        const data = await res.json();
        if (data && typeof data.error === 'string' && data.error) return data.error;
    } catch {
        // No JSON body to read.
    }
    return res.statusText || `HTTP ${res.status}`;
}

async function loadRoundsList(): Promise<void> {
    try {
        if (editingRoundId !== null) return; // don't refresh while editing
        const sid = await getActiveSeasonId();
        const roundsRes = await fetch(`/api/rounds?season_id=${sid}`);
        const rounds = await roundsRes.json();
        const list = document.getElementById('rounds-list')!;
        if (!Array.isArray(rounds) || rounds.length === 0) {
            list.innerHTML = '<tr><td colspan="5" class="text-center text-muted py-4">No race results yet. Use <strong>Add Race Result</strong> to create one.</td></tr>';
            return;
        }
        list.innerHTML = rounds.map((r: any) => {
            const isFinal = r.status === 'final';
            const statusLabel = isFinal ? 'Applied' : 'Draft';
            const statusHint = isFinal ? 'Results are applied to driver totals' : 'Results are saved but not applied yet';
            return `<tr>
                <td class="ps-4 fw-bold">#${r.round || r.id}</td>
                <td>${escapeHtml(r.race_name || '')}</td>
                <td class="text-muted">${escapeHtml(r.race_date || '')}</td>
                <td><span class="badge ${isFinal ? 'bg-success' : 'bg-warning text-dark'}" title="${statusHint}">${statusLabel}</span></td>
                <td class="text-end pe-4 text-nowrap">
                    <button class="btn btn-sm btn-outline-primary me-1" onclick="editRound(${r.id})"><i class="fa-solid fa-pen me-1"></i>Edit</button>
                    <button class="btn btn-sm btn-outline-danger" onclick="deleteRound(${r.id})" title="Delete race result" aria-label="Delete race result"><i class="fa-solid fa-trash"></i></button>
                </td>
            </tr>`;
        }).join('');
    } catch (e) {
        console.error('Failed to load rounds', e);
    }
}

async function takeAdminRoundSnapshot(): Promise<void> {
    const entered = prompt('Race name:', `Round ${new Date().toLocaleDateString()}`);
    if (entered === null) return;
    const raceName = entered.trim();
    if (!raceName) {
        showToast('A race name is required.', 'error');
        return;
    }
    const sid = await getActiveSeasonId();
    const res = await fetch('/api/rounds', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': getCSRFToken() },
        body: JSON.stringify({ race_name: raceName, round: 0, season_id: sid })
    });
    if (!res.ok) {
        showToast('Could not add the race: ' + await readApiError(res), 'error');
        return;
    }
    const created = await res.json().catch(() => ({} as any));
    editingRoundId = null;
    showToast('Race added. Pick the finishing order, then save.', 'success');
    await loadRoundsList();
    if (created && created.id) {
        await editRound(created.id);
    }
}

async function deleteRound(id: number): Promise<void> {
    if (!confirm('Delete this race result? This cannot be undone.')) return;
    const res = await fetch(`/api/rounds?id=${id}`, { method: 'DELETE' });
    if (!res.ok) {
        showToast('Could not delete: ' + await readApiError(res), 'error');
        return;
    }
    showToast('Race result deleted.', 'success');
    loadRoundsList();
}

async function editRound(id: number): Promise<void> {
    try {
        const res = await fetch(`/api/rounds?id=${id}`);
        if (!res.ok) throw new Error(await readApiError(res));
        const round = await res.json();

        editingRoundId = id;
        editingRoundStatus = round.status === 'final' ? 'final' : 'draft';

        const scores: any[] = Array.isArray(round.scores) ? round.scores : [];
        const ordered = [...scores].sort((a, b) => (a.position || 999) - (b.position || 999));
        let total = Math.max(ordered.length, 1);
        for (const s of ordered) {
            const position = s.position || 0;
            // Anything at 900+ is the legacy "did not finish" marker, not a real place.
            if (position >= 1 && position < 900) {
                total = Math.max(total, position);
            }
        }

        const isFinal = editingRoundStatus === 'final';
        const statusBadge = `<span class="badge ${isFinal ? 'bg-success' : 'bg-warning text-dark'}">${isFinal ? 'Applied' : 'Draft'}</span>`;
        const helperNote = isFinal ? '' : ' Saving applies these points to the standings.';

        const rows = ordered.length === 0
            ? '<tr><td colspan="7" class="text-center text-muted py-3">No drivers found for this round.</td></tr>'
            : ordered.map((s: any) => {
                const isOut = !!s.dnf || !!s.dns;
                const points = isOut ? 0 : pointsForPosition(s.position);
                const driver = escapeHtml(s.racer_name || '');
                return `<tr data-score-id="${s.id}">
                    <td class="ps-2">
                        <select class="form-select form-select-sm round-score-pos" aria-label="Position for ${driver}">
                            ${roundPositionOptions(total, s.position)}
                        </select>
                    </td>
                    <td class="fw-semibold">${driver}</td>
                    <td class="text-center">
                        <span class="badge rounded-pill bg-body-secondary text-body fw-semibold round-score-pts" data-id="${s.id}" style="min-width:2rem" title="Points are set from the position">${points}</span>
                    </td>
                    <td class="text-center">
                        <input type="checkbox" class="form-check-input round-score-dnf" aria-label="DNF for ${driver}" ${s.dnf ? 'checked' : ''}>
                    </td>
                    <td class="text-center">
                        <input type="checkbox" class="form-check-input round-score-dns" aria-label="DNS for ${driver}" ${s.dns ? 'checked' : ''}>
                    </td>
                    <td class="text-center">
                        <input type="number" class="form-control form-control-sm round-score-spins text-center mx-auto" style="width:4.5rem" min="0" value="${s.spins || 0}" aria-label="Spins for ${driver}">
                    </td>
                    <td class="text-center">
                        <input type="number" class="form-control form-control-sm round-score-overheated text-center mx-auto" style="width:4.5rem" min="0" value="${s.overheated || 0}" aria-label="Overheated for ${driver}">
                    </td>
                </tr>`;
            }).join('');

        showRoundEditor(`
            <div class="p-3 p-md-4 bg-light">
                <div class="row g-3 align-items-end mb-2">
                    <div class="col-12 col-lg-6">
                        <label for="round-name-input" class="form-label small fw-semibold text-uppercase text-muted mb-1">Race name</label>
                        <input type="text" class="form-control" id="round-name-input" placeholder="e.g. Monaco Grand Prix" autocomplete="off">
                        <div class="form-text mt-1">Round #${round.round || id} &middot; ${statusBadge}</div>
                    </div>
                    <div class="col-12 col-lg-6">
                        <div class="d-flex flex-wrap gap-2 justify-content-lg-end">
                            <button type="button" class="btn btn-outline-secondary" onclick="cancelRoundEdit()">Cancel</button>
                            <button type="button" class="btn btn-success" id="round-save-btn" onclick="saveRoundResults(${id})"><i class="fa-solid fa-check me-1"></i>Save Results</button>
                        </div>
                    </div>
                </div>
                <p class="small text-muted mb-2">
                    <i class="fa-solid fa-calculator me-1"></i>Points are automatic: <strong>9-6-4-3-2-1</strong> for P1-P6. P7 and below, DNF and DNS score 0.${helperNote}
                </p>
                <div class="table-responsive">
                    <table class="table table-sm align-middle mb-0">
                        <thead>
                            <tr>
                                <th class="ps-2" style="width:7rem">Position</th>
                                <th>Driver</th>
                                <th class="text-center" style="width:5rem">Points</th>
                                <th class="text-center" style="width:3.5rem">DNF</th>
                                <th class="text-center" style="width:3.5rem">DNS</th>
                                <th class="text-center" style="width:5.5rem">Spins</th>
                                <th class="text-center" style="width:6.5rem">Overheated</th>
                            </tr>
                        </thead>
                        <tbody id="round-scores-body">
                            ${rows}
                        </tbody>
                    </table>
                </div>
            </div>`);

        // Bind the race name outside of the markup so odd characters stay intact.
        const nameInput = document.getElementById('round-name-input') as HTMLInputElement | null;
        if (!nameInput) throw new Error('Editor did not open');
        nameInput.value = round.race_name || '';

        const tbody = document.getElementById('round-scores-body');
        if (tbody) {
            tbody.querySelectorAll<HTMLTableRowElement>('tr[data-score-id]').forEach(row => syncRoundRow(row));
            tbody.addEventListener('change', (ev) => {
                const target = ev.target as HTMLElement;
                if (!target.matches('.round-score-pos, .round-score-dnf, .round-score-dns')) return;
                const row = target.closest('tr');
                if (row) syncRoundRow(row as HTMLTableRowElement);
            });
        }
    } catch (e: any) {
        closeRoundEditPanel();
        editingRoundId = null;
        editingRoundStatus = '';
        showToast('Could not open the race: ' + (e?.message || 'Unknown error'), 'error');
    }
}

// The editor sits above the list instead of inside the table, so the form stays
// put on narrow screens while the driver table scrolls sideways.
function showRoundEditor(html: string): void {
    const list = document.getElementById('rounds-list');
    const wrap = list?.closest('.table-responsive') as HTMLElement | null;
    const parent = wrap?.parentElement;
    if (!wrap || !parent) {
        if (list) list.innerHTML = '<tr><td colspan="5" class="text-danger p-3">Could not open this race.</td></tr>';
        return;
    }

    let host = document.getElementById('round-editor-host');
    if (!host) {
        host = document.createElement('div');
        host.id = 'round-editor-host';
        parent.insertBefore(host, wrap);
    }
    host.innerHTML = html;

    editingRoundTableWrap = wrap;
    wrap.classList.add('d-none');
}

function closeRoundEditPanel(): void {
    document.getElementById('round-editor-host')?.remove();
    if (editingRoundTableWrap) {
        editingRoundTableWrap.classList.remove('d-none');
        editingRoundTableWrap = null;
    }
}

function roundPositionOptions(total: number, current: number): string {
    const options: string[] = [];
    // Keep positions the select can't represent (unset, or the legacy DNF marker).
    if (current < 1 || current > total) {
        const label = current >= 1 && current < 900 ? `P${current}` : '&mdash;';
        options.push(`<option value="${current}" selected>${label}</option>`);
    }
    for (let i = 1; i <= total; i++) {
        options.push(`<option value="${i}"${i === current ? ' selected' : ''}>P${i}</option>`);
    }
    return options.join('');
}

function syncRoundRow(row: HTMLTableRowElement): void {
    const positionSelect = row.querySelector<HTMLSelectElement>('.round-score-pos');
    const dnf = row.querySelector<HTMLInputElement>('.round-score-dnf');
    const dns = row.querySelector<HTMLInputElement>('.round-score-dns');
    const pointsBadge = row.querySelector<HTMLElement>('.round-score-pts');

    const isOut = !!(dnf?.checked || dns?.checked);
    if (positionSelect) positionSelect.disabled = isOut;

    const position = parseInt(positionSelect?.value || '0', 10) || 0;
    const points = isOut ? 0 : pointsForPosition(position);
    if (pointsBadge) pointsBadge.textContent = String(points);
}

async function saveRoundResults(id: number, options: { finalize?: boolean } = {}): Promise<void> {
    const nameInput = document.getElementById('round-name-input') as HTMLInputElement | null;
    const raceName = (nameInput?.value || '').trim();
    if (!raceName) {
        showToast('Give the race a name before saving.', 'error');
        nameInput?.focus();
        return;
    }

    const saveBtn = document.getElementById('round-save-btn') as HTMLButtonElement | null;
    if (saveBtn) saveBtn.disabled = true;

    // A round that was already applied is updated in place; a draft gets applied on save.
    const shouldFinalize = options.finalize ?? (editingRoundStatus !== 'final');

    try {
        const nameRes = await fetch(`/api/rounds/name?id=${id}`, {
            method: 'PATCH',
            headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': getCSRFToken() },
            body: JSON.stringify({ race_name: raceName })
        });
        if (!nameRes.ok) throw new Error(await readApiError(nameRes));

        const scores = buildScoresFromEditForm();
        if (scores.length > 0) {
            const scoresRes = await fetch(`/api/rounds?id=${id}`, {
                method: 'PATCH',
                headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': getCSRFToken() },
                body: JSON.stringify(scores)
            });
            if (!scoresRes.ok) throw new Error(await readApiError(scoresRes));
        }

        if (shouldFinalize) {
            const finalRes = await fetch(`/api/rounds/finalize?id=${id}`, {
                method: 'PATCH',
                headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': getCSRFToken() }
            });
            if (!finalRes.ok) throw new Error(await readApiError(finalRes));
        }

        editingRoundId = null;
        editingRoundStatus = '';
        closeRoundEditPanel();
        showToast(shouldFinalize ? 'Results saved and points applied.' : 'Results updated.', 'success');
        await loadRoundsList();
    } catch (e: any) {
        showToast('Could not save results: ' + (e?.message || 'Unknown error'), 'error');
    } finally {
        if (saveBtn && document.body.contains(saveBtn)) saveBtn.disabled = false;
    }
}

// Kept for compatibility with any older callers; the editor uses saveRoundResults().
async function saveRoundDraft(id: number): Promise<void> {
    await saveRoundResults(id, { finalize: false });
}

async function finalizeRound(id: number): Promise<void> {
    await saveRoundResults(id, { finalize: true });
}

function cancelRoundEdit(): void {
    editingRoundId = null;
    editingRoundStatus = '';
    closeRoundEditPanel();
    loadRoundsList();
}

function buildScoresFromEditForm(): any[] {
    const rows = document.querySelectorAll<HTMLTableRowElement>('#round-scores-body tr[data-score-id]');
    return Array.from(rows).map(row => {
        const positionSelect = row.querySelector<HTMLSelectElement>('.round-score-pos');
        const dnf = row.querySelector<HTMLInputElement>('.round-score-dnf');
        const dns = row.querySelector<HTMLInputElement>('.round-score-dns');
        const spins = row.querySelector<HTMLInputElement>('.round-score-spins');
        const overheated = row.querySelector<HTMLInputElement>('.round-score-overheated');

        const position = parseInt(positionSelect?.value || '0', 10) || 0;
        const isDnf = !!dnf?.checked;
        const isDns = !!dns?.checked;

        const payload: any = {
            position,
            points: isDnf || isDns ? 0 : pointsForPosition(position),
            dnf: isDnf,
            dns: isDns,
            spins: parseInt(spins?.value || '0', 10) || 0,
            overheated: parseInt(overheated?.value || '0', 10) || 0
        };

        const scoreId = parseInt(row.getAttribute('data-score-id') || '0', 10);
        if (scoreId > 0) payload.id = scoreId;

        return payload;
    });
}

function getCSRFToken(): string {
    // CSRF token is stored as a meta tag or cookie by the backend
    // Fallback to reading from a cookie or return empty string
    const meta = document.querySelector('meta[name="csrf-token"]');
    return meta ? meta.getAttribute('content') || '' : '';
}

async function loadSeasons(): Promise<void> {
    try {
        const res = await fetch('/api/seasons');
        const seasons = await res.json();
        const list = document.getElementById('seasons-list')!;
        if (!Array.isArray(seasons) || seasons.length === 0) {
            list.innerHTML = '<tr><td colspan="5" class="text-center text-muted py-4">No seasons yet.</td></tr>';
            return;
        }
        list.innerHTML = seasons.map((s: any) => `
            <tr>
                <td class="ps-4 fw-bold">${s.name}</td>
                <td>${s.start_date}</td>
                <td>${s.end_date || '-'}</td>
                <td><span class="badge ${s.status === 'active' ? 'bg-success' : 'bg-secondary'}">${s.status}</span></td>
                <td class="text-end pe-4">
                    ${s.status === 'active'
                        ? `<button class="btn btn-sm btn-outline-warning" onclick="archiveSeason(${s.id})"><i class="fa-solid fa-box-archive"></i></button>`
                        : ''}
                    <button class="btn btn-sm btn-outline-danger" onclick="deleteSeason(${s.id})"><i class="fa-solid fa-trash"></i></button>
                </td>
            </tr>
        `).join('');

        const select = document.getElementById('season-rounds-select') as HTMLSelectElement;
        select.innerHTML = '<option value="">Select a season...</option>' +
            seasons.map((s: any) => `<option value="${s.id}">${s.name} (${s.status})</option>`).join('');
    } catch (e) {
        console.error('Failed to load seasons', e);
    }
}

async function createSeason(): Promise<void> {
    const name = prompt('Season name:', `Season ${new Date().getFullYear()}`);
    if (!name) return;
    const res = await fetch('/api/seasons', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ name })
    });
    if (res.ok) {
        showToast('Season created!', 'info');
        invalidateSeasonCache();
        loadSeasons();
    } else {
        showToast('Failed to create season', 'error');
    }
}

async function archiveSeason(id: number): Promise<void> {
    if (!confirm('Archive this season? This will end it.')) return;
    const res = await fetch(`/api/seasons/archive?id=${id}`, { method: 'POST' });
    if (res.ok) {
        showToast('Season archived!', 'info');
        invalidateSeasonCache();
        loadSeasons();
    } else {
        showToast('Failed to archive season', 'error');
    }
}

async function deleteSeason(id: number): Promise<void> {
    if (!confirm('Delete this season? All associated rounds will also be deleted.')) return;
    await fetch(`/api/rounds?season_id=${id}`, { method: 'DELETE' });
    await fetch(`/api/seasons?id=${id}`, { method: 'DELETE' });
    loadSeasons();
}

async function loadSeasonRounds(seasonId: string): Promise<void> {
    if (!seasonId) return;
    const res = await fetch(`/api/rounds?season_id=${seasonId}`);
    const rounds = await res.json();
    const list = document.getElementById('season-rounds-list')!;
    if (!Array.isArray(rounds) || rounds.length === 0) {
        list.innerHTML = '<tr><td colspan="3" class="text-center text-muted py-4">No rounds in this season.</td></tr>';
        return;
    }
    list.innerHTML = rounds.map((r: any) => `
        <tr>
            <td class="ps-4 fw-bold">#${r.round}</td>
            <td>${r.race_name}</td>
            <td>${r.race_date}</td>
        </tr>
    `).join('');
}

// --- Admin main tab navigation: URL hash persistence + keyboard support ---
function adminTabButtons(): HTMLButtonElement[] {
    return Array.from(document.querySelectorAll<HTMLButtonElement>('#admin-nav [role="tab"][data-tab-id]'));
}

function syncAdminTabs(tabId: string, updateUrl = false): void {
    const buttons = adminTabButtons();
    const active = buttons.find(b => b.dataset.tabId === tabId);
    if (!active) return;
    buttons.forEach(btn => {
        const isActive = btn === active;
        btn.classList.toggle('active', isActive);
        btn.setAttribute('aria-selected', isActive ? 'true' : 'false');
        btn.tabIndex = isActive ? 0 : -1;
    });
    const panel = document.getElementById('admin-tab-container');
    if (panel) panel.setAttribute('aria-labelledby', active.id);
    if (updateUrl) history.replaceState(null, '', '#' + tabId);
}

function mountedAdminTab(): string {
    return document.getElementById('admin-tab-container')?.getAttribute('data-tab-mounted') || 'race-day';
}

function restoreAdminTabFromHash(): void {
    const buttons = adminTabButtons();
    if (!buttons.length) return;
    const hash = decodeURIComponent(window.location.hash.replace(/^#/, ''));
    const tab = buttons.find(b => b.dataset.tabId === hash);
    const mounted = mountedAdminTab();
    if (!tab) {
        syncAdminTabs(mounted);
        return;
    }
    const tabId = tab.dataset.tabId!;
    if (tabId !== mounted) {
        // Clicking lets HTMX load that tab's fragment; the click handler syncs the hash.
        tab.click();
    } else {
        syncAdminTabs(tabId);
    }
}

document.addEventListener('click', (event: MouseEvent) => {
    const tab = (event.target as HTMLElement | null)?.closest('#admin-nav [role="tab"][data-tab-id]') as HTMLButtonElement | null;
    if (!tab) return;
    syncAdminTabs(tab.dataset.tabId!, true);
});

document.addEventListener('keydown', (event: KeyboardEvent) => {
    const current = (event.target as HTMLElement | null)?.closest('#admin-nav [role="tab"][data-tab-id]') as HTMLButtonElement | null;
    if (!current) return;
    const tabs = adminTabButtons();
    const index = tabs.indexOf(current);
    if (index === -1) return;
    let nextIndex = index;
    switch (event.key) {
        case 'ArrowRight':
            nextIndex = (index + 1) % tabs.length;
            break;
        case 'ArrowLeft':
            nextIndex = (index - 1 + tabs.length) % tabs.length;
            break;
        case 'Home':
            nextIndex = 0;
            break;
        case 'End':
            nextIndex = tabs.length - 1;
            break;
        default:
            return;
    }
    event.preventDefault();
    const next = tabs[nextIndex];
    next.focus();
    next.click();
});

document.body.addEventListener('htmx:afterOnLoad', (evt: any) => {
    const path = evt.detail?.requestConfig?.path || '';
    const match = /^\/api\/html\/admin\/([^/?#]+)$/.exec(path);
    if (!match) return;
    const tabId = match[1];
    const tab = adminTabButtons().find(b => b.dataset.tabId === tabId);
    if (tab) syncAdminTabs(tabId, true);
});

window.addEventListener('hashchange', () => {
    const hash = decodeURIComponent(window.location.hash.replace(/^#/, ''));
    const tab = adminTabButtons().find(b => b.dataset.tabId === hash);
    if (!tab) return;
    if (hash !== mountedAdminTab()) {
        tab.click();
    } else {
        syncAdminTabs(hash);
    }
});

function initAdminTabs(): void {
    restoreAdminTabFromHash();
}

if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', () => setTimeout(initAdminTabs, 0));
} else {
    setTimeout(initAdminTabs, 0);
}

// Expose functions globally for inline onclick handlers in innerHTML and templates
(window as any).logout = logout;
(window as any).uploadImage = uploadImage;
(window as any).openTrackModal = openTrackModal;
(window as any).openStatsModal = openStatsModal;
(window as any).startQualification = startQualification;
(window as any).resetQualification = resetQualification;
(window as any).previewGrid = previewGrid;
(window as any).applyGridPositions = applyGridPositions;
(window as any).loadRoundsList = loadRoundsList;
(window as any).takeAdminRoundSnapshot = takeAdminRoundSnapshot;
(window as any).deleteRound = deleteRound;
(window as any).editRound = editRound;
(window as any).saveRoundResults = saveRoundResults;
(window as any).saveRoundDraft = saveRoundDraft;
(window as any).finalizeRound = finalizeRound;
(window as any).cancelRoundEdit = cancelRoundEdit;
(window as any).archiveSeason = archiveSeason;
(window as any).deleteSeason = deleteSeason;
(window as any).createSeason = createSeason;
(window as any).loadSeasonRounds = loadSeasonRounds;
(window as any).editRacer = editRacer;
(window as any).deleteRacer = deleteRacer;
(window as any).generateShareLink = generateShareLink;
(window as any).copyShareLink = copyShareLink;
(window as any).editTrack = editTrack;
(window as any).deleteTrack = deleteTrack;
(window as any).saveBoardGameTracks = saveBoardGameTracks;
(window as any).extractTrackFromAI = extractTrackFromAI;
(window as any).extractTrackFromAIStandalone = extractTrackFromAIStandalone;
(window as any).editQuote = editQuote;
(window as any).deleteQuote = deleteQuote;
(window as any).suggestQuotes = suggestQuotes;
(window as any).editStats = editStats;
(window as any).loadRacerStats = loadRacerStats;
(window as any).loadSeasons = loadSeasons;
(window as any).loadQuotes = loadQuotes;
(window as any).loadTeams = loadTeams;
(window as any).renderRacerList = renderRacerList;
(window as any).renderTrackList = renderTrackList;
(window as any).loadAuditLogs = loadAuditLogs;
(window as any).applyAuditFilters = applyAuditFilters;
(window as any).clearAuditFilters = clearAuditFilters;
(window as any).changeAuditPage = changeAuditPage;
init();
