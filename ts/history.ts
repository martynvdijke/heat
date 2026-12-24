import './theme';
import './i18n';
import { escapeHtml } from './toast';

interface RaceResult {
    racer_id: number;
    racer_name: string;
    position: number;
    points: number;
    fastest_lap: boolean;
}

interface RaceHistoryEntry {
    id: number;
    name: string;
    race_date: string;
    country: string;
    track: string;
    track_id: string;
    total_laps: number;
    race_type?: string;
    results?: RaceResult[];
}

interface Season {
    id: number;
    name: string;
    start_date: string;
    end_date: string;
    status: string;
}

interface WinnerInfo {
    name: string;
    points: number;
}

const state = {
    races: [] as RaceHistoryEntry[],
    seasons: [] as Season[],
    results: new Map<number, RaceResult[]>(),
    winnerKeys: new Map<number, string>(),
    seasonId: '',
    trackKey: '',
    query: '',
    token: 0,
    controller: null as AbortController | null,
    searchTimer: null as ReturnType<typeof setTimeout> | null,
};

function el<T extends HTMLElement>(id: string): T | null {
    return document.getElementById(id) as T | null;
}

function trackKeyOf(r: RaceHistoryEntry): string {
    return r.track_id || r.track || r.country || `race-${r.id}`;
}

function trackLabelOf(r: RaceHistoryEntry): string {
    return r.track || r.country || '—';
}

function raceNameOf(r: RaceHistoryEntry): string {
    return r.name || r.track || r.country || `Race #${r.id}`;
}

function setStatus(message: string): void {
    const status = el('history-status');
    if (status) status.textContent = message;
}

function showOnly(section: 'loading' | 'error' | 'empty' | 'results'): void {
    el('history-loading')?.classList.toggle('d-none', section !== 'loading');
    el('history-error')?.classList.toggle('d-none', section !== 'error');
    el('history-empty')?.classList.toggle('d-none', section !== 'empty');
    el('history-results')?.classList.toggle('d-none', section !== 'results');
}

function parseUrlState(): void {
    const params = new URLSearchParams(window.location.search);
    state.seasonId = params.get('season') || '';
    state.trackKey = params.get('track') || '';
    state.query = params.get('q') || '';

    const seasonSelect = el<HTMLSelectElement>('filter-season');
    const trackSelect = el<HTMLSelectElement>('filter-track');
    const searchInput = el<HTMLInputElement>('filter-search');
    if (seasonSelect) seasonSelect.value = state.seasonId;
    if (trackSelect) trackSelect.value = state.trackKey;
    if (searchInput) searchInput.value = state.query;
}

function syncUrlState(): void {
    const params = new URLSearchParams(window.location.search);
    if (state.seasonId) params.set('season', state.seasonId);
    else params.delete('season');
    if (state.trackKey) params.set('track', state.trackKey);
    else params.delete('track');
    if (state.query) params.set('q', state.query);
    else params.delete('q');
    const qs = params.toString();
    history.replaceState(null, '', `${window.location.pathname}${qs ? `?${qs}` : ''}`);
}

function populateSeasons(): void {
    const select = el<HTMLSelectElement>('filter-season');
    if (!select) return;
    select.innerHTML = '<option value="">All seasons</option>';
    state.seasons.forEach((s) => {
        const opt = document.createElement('option');
        opt.value = String(s.id);
        opt.textContent = `${s.name}${s.status ? ` (${s.status})` : ''}`;
        select.appendChild(opt);
    });
    select.value = state.seasonId;
    if (select.value !== state.seasonId) {
        state.seasonId = '';
        select.value = '';
    }
}

function populateTracks(): void {
    const select = el<HTMLSelectElement>('filter-track');
    if (!select) return;
    const tracks = new Map<string, string>();
    state.races.forEach((r) => {
        const key = trackKeyOf(r);
        if (!tracks.has(key)) tracks.set(key, r.track || r.country || `Race #${r.id}`);
    });
    const sorted = Array.from(tracks.entries()).sort((a, b) => a[1].localeCompare(b[1]));
    select.innerHTML = '<option value="">All tracks</option>';
    sorted.forEach(([key, label]) => {
        const opt = document.createElement('option');
        opt.value = key;
        opt.textContent = label;
        select.appendChild(opt);
    });
    select.value = state.trackKey;
    if (select.value !== state.trackKey) {
        state.trackKey = '';
        select.value = '';
    }
}

function seasonRange(seasonId: string): { start: string; end: string } | null {
    if (!seasonId) return null;
    const season = state.seasons.find((s) => String(s.id) === seasonId);
    if (!season) return null;
    return { start: season.start_date || '', end: season.end_date || '' };
}

function matchesFilters(r: RaceHistoryEntry): boolean {
    const range = seasonRange(state.seasonId);
    if (range) {
        if (range.start && r.race_date && r.race_date < range.start) return false;
        if (range.end && r.race_date && r.race_date > range.end) return false;
    }
    if (state.trackKey && trackKeyOf(r) !== state.trackKey) return false;
    const q = state.query.trim().toLowerCase();
    if (q) {
        const results = state.results.get(r.id) || [];
        const haystack = [
            r.name,
            r.track,
            r.country,
            r.race_date,
            r.race_type || '',
            r.track_id,
            ...results.map((x) => x.racer_name),
        ].join(' ').toLowerCase();
        if (!haystack.includes(q)) return false;
    }
    return true;
}

function winnerCellHtml(race: RaceHistoryEntry): string {
    const results = state.results.get(race.id);
    if (!results || results.length === 0) {
        return '<span class="text-muted">—</span>';
    }
    const sorted = [...results].sort((a, b) => a.position - b.position);
    const winner = sorted.find((r) => r.position === 1) || sorted[0];
    if (!winner) return '<span class="text-muted">—</span>';
    const fl = sorted.find((r) => r.fastest_lap);
    const flHtml = fl && fl.racer_id !== winner.racer_id
        ? `<span class="d-block small text-muted">Fastest lap: ${escapeHtml(fl.racer_name)}</span>`
        : '';
    return `<span class="fw-semibold">${escapeHtml(winner.racer_name)}</span>` +
        `<span class="small text-muted"> · ${Number(winner.points) || 0} pts</span>${flHtml}`;
}

function renderResults(): void {
    const filtered = state.races.filter(matchesFilters);
    const tbody = el<HTMLTableSectionElement>('history-body');
    const countEl = el('history-count');
    const tracksEl = el('history-tracks-count');
    const countriesEl = el('history-countries-count');

    if (countEl) countEl.textContent = String(filtered.length);
    if (tracksEl) {
        const tracks = new Set(filtered.map((r) => trackKeyOf(r)));
        tracksEl.textContent = String(tracks.size);
    }
    if (countriesEl) {
        const countries = new Set(filtered.map((r) => r.country).filter(Boolean));
        countriesEl.textContent = String(countries.size);
    }

    if (filtered.length === 0) {
        showOnly('empty');
        if (tbody) tbody.innerHTML = '';
        setStatus('No races match the selected filters.');
        return;
    }

    if (tbody) {
        tbody.innerHTML = filtered.map((r) => {
            const typeLabel = r.race_type === 'oneoff' ? 'One-off' : 'Season';
            const typeClass = r.race_type === 'oneoff' ? 'bg-info text-dark' : 'bg-secondary';
            const laps = Number(r.total_laps) > 0 ? String(r.total_laps) : '—';
            return `<tr data-race-id="${r.id}">
                <td class="text-nowrap">${escapeHtml(r.race_date || '—')}</td>
                <td><strong>${escapeHtml(raceNameOf(r))}</strong></td>
                <td>${escapeHtml(trackLabelOf(r))}${r.track && r.country ? `<span class="text-muted small"> · ${escapeHtml(r.country)}</span>` : ''}</td>
                <td class="text-end">${escapeHtml(laps)}</td>
                <td data-winner-id="${r.id}">${winnerCellHtml(r)}</td>
                <td><span class="badge ${typeClass}">${typeLabel}</span></td>
                <td class="text-end">
                    <a class="btn btn-sm btn-outline-primary" href="/replay.html" aria-label="Open replay for ${escapeHtml(raceNameOf(r))}">
                        <i class="fa-solid fa-play me-1" aria-hidden="true"></i>Replay
                    </a>
                </td>
            </tr>`;
        }).join('');
    }

    showOnly('results');
    setStatus(`Showing ${filtered.length} ${filtered.length === 1 ? 'race' : 'races'}.`);
}

function updateWinnerCell(raceId: number): void {
    const cell = document.querySelector(`[data-winner-id="${raceId}"]`);
    if (!cell) return;
    const race = state.races.find((r) => r.id === raceId);
    if (!race) return;
    cell.innerHTML = winnerCellHtml(race);
}

async function fetchRaceDetails(races: RaceHistoryEntry[], token: number): Promise<void> {
    const queue = resultLimitQueue(races, 4, async (race) => {
        if (token !== state.token) return;
        if (state.results.has(race.id)) {
            updateWinnerCell(race.id);
            return;
        }
        try {
            const res = await fetch(`/api/race-history?id=${encodeURIComponent(String(race.id))}`, {
                credentials: 'same-origin',
                signal: state.controller?.signal,
            });
            if (!res.ok) return;
            const data = await res.json();
            if (token !== state.token) return;
            const entry: RaceHistoryEntry | undefined = Array.isArray(data) ? data[0] : data;
            if (!entry) return;
            const results = Array.isArray(entry.results) ? entry.results : [];
            state.results.set(race.id, results);
            if (state.query.trim()) {
                renderResults();
            } else {
                updateWinnerCell(race.id);
            }
        } catch {
            // Per-race detail failure is non-fatal; the row simply has no winner yet.
        }
    });
    await queue;
}

async function resultLimitQueue<T>(items: T[], limit: number, fn: (item: T) => Promise<void>): Promise<void> {
    let index = 0;
    const workers = Array.from({ length: Math.min(limit, items.length) }, async () => {
        while (index < items.length) {
            const current = items[index++];
            await fn(current);
        }
    });
    await Promise.all(workers);
}

async function loadSeasons(): Promise<void> {
    try {
        const res = await fetch('/api/seasons', { credentials: 'same-origin' });
        if (!res.ok) return;
        const data = await res.json();
        state.seasons = Array.isArray(data) ? data : [];
    } catch {
        state.seasons = [];
    }
    populateSeasons();
    if (state.races.length > 0) renderResults();
}

async function loadRaces(): Promise<void> {
    const token = ++state.token;
    state.controller?.abort();
    state.controller = new AbortController();
    state.results.clear();
    showOnly('loading');
    setStatus('Loading race history…');

    try {
        const res = await fetch('/api/race-history', {
            credentials: 'same-origin',
            signal: state.controller.signal,
        });
        if (!res.ok) throw new Error(`Request failed with status ${res.status}`);
        const data = await res.json();
        if (token !== state.token) return;
        state.races = Array.isArray(data) ? data : [];
        populateTracks();
        renderResults();
        void fetchRaceDetails(state.races, token);
    } catch (err) {
        if (err instanceof DOMException && err.name === 'AbortError') return;
        if (token !== state.token) return;
        const message = el('history-error-message');
        if (message) message.textContent = 'Could not load race history. Please try again.';
        showOnly('error');
        setStatus('Failed to load race history.');
    }
}

function bindControls(): void {
    const form = el<HTMLFormElement>('history-filters');
    form?.addEventListener('submit', (e) => e.preventDefault());

    el<HTMLSelectElement>('filter-season')?.addEventListener('change', (e) => {
        state.seasonId = (e.target as HTMLSelectElement).value;
        syncUrlState();
        renderResults();
    });

    el<HTMLSelectElement>('filter-track')?.addEventListener('change', (e) => {
        state.trackKey = (e.target as HTMLSelectElement).value;
        syncUrlState();
        renderResults();
    });

    el<HTMLInputElement>('filter-search')?.addEventListener('input', (e) => {
        const value = (e.target as HTMLInputElement).value;
        state.query = value;
        if (state.searchTimer) clearTimeout(state.searchTimer);
        state.searchTimer = setTimeout(() => {
            syncUrlState();
            renderResults();
        }, 200);
    });

    el<HTMLButtonElement>('filter-reset')?.addEventListener('click', () => {
        state.seasonId = '';
        state.trackKey = '';
        state.query = '';
        const seasonSelect = el<HTMLSelectElement>('filter-season');
        const trackSelect = el<HTMLSelectElement>('filter-track');
        const searchInput = el<HTMLInputElement>('filter-search');
        if (seasonSelect) seasonSelect.value = '';
        if (trackSelect) trackSelect.value = '';
        if (searchInput) searchInput.value = '';
        syncUrlState();
        renderResults();
    });

    el<HTMLButtonElement>('history-retry')?.addEventListener('click', () => {
        void loadRaces();
    });
}

parseUrlState();
bindControls();
void loadSeasons();
void loadRaces();
