import './theme';
import i18n from './i18n';
interface Season {
    id: number;
    name: string;
    start_date: string;
    end_date: string;
    status: string;
    created_at: string;
}

interface RoundSnapshot {
    id: number;
    season_id: number;
    race_name: string;
    race_date: string;
    round: number;
    created_at: string;
    scores?: RoundScore[];
}

interface RoundScore {
    id: number;
    snapshot_id: number;
    racer_id: number;
    racer_name: string;
    points: number;
    position: number;
    spins?: number;
    overheated?: number;
}

function escapeHtml(value: unknown): string {
    return String(value == null ? '' : value).replace(/[&<>"']/g, (m) => ({
        '&': '&amp;',
        '<': '&lt;',
        '>': '&gt;',
        '"': '&quot;',
        "'": '&#39;',
    }[m] as string));
}

function interpolate(text: string, params?: Record<string, string | number>): string {
    if (!params) return text;
    return text.replace(/\{(\w+)\}/g, (match, name: string) => (
        Object.prototype.hasOwnProperty.call(params, name) ? String(params[name]) : match
    ));
}

function tr(key: string, fallback: string, params?: Record<string, string | number>): string {
    const value = i18n.t(key, params);
    return value === key ? interpolate(fallback, params) : value;
}

function renderLoading(): void {
    const container = document.getElementById('seasons-container');
    if (!container) return;
    container.innerHTML = `
        <div class="col-12 text-center text-muted py-5">
            <i class="fa-solid fa-calendar-days fa-3x mb-3" aria-hidden="true"></i>
            <p>${escapeHtml(tr('seasons.loading', 'Loading seasons...'))}</p>
        </div>`;
}

async function loadSeasonsPage(): Promise<void> {
    try {
        const seasonsRes = await fetch('/api/seasons');
        if (!seasonsRes.ok) throw new Error(`seasons failed: ${seasonsRes.status}`);
        const seasons: Season[] = await seasonsRes.json();
        const container = document.getElementById('seasons-container')!;

        if (!Array.isArray(seasons) || seasons.length === 0) {
            container.innerHTML = `
                <div class="col-12 text-center text-muted py-5">
                    <i class="fa-solid fa-calendar-xmark fa-3x mb-3" aria-hidden="true"></i>
                    <p>${escapeHtml(tr('seasons.empty', 'No seasons configured yet.'))}</p>
                </div>`;
            return;
        }

        const sorted = [...seasons].sort((a, b) => {
            if (a.status === 'active') return -1;
            if (b.status === 'active') return 1;
            return b.id - a.id;
        });

        let html = '';
        for (const season of sorted) {
            html += await renderSeasonCard(season);
        }
        container.innerHTML = html;
    } catch (err) {
        console.error('Failed to load seasons:', err);
        const container = document.getElementById('seasons-container');
        if (!container) return;
        container.innerHTML = `
            <div class="col-12 text-center text-muted py-5">
                <i class="fa-solid fa-triangle-exclamation fa-3x mb-3" aria-hidden="true"></i>
                <p>${escapeHtml(tr('seasons.load_error', 'Failed to load seasons.'))}</p>
                <button type="button" class="btn btn-sm btn-outline-danger" id="seasons-retry-btn">${escapeHtml(tr('common.retry', 'Retry'))}</button>
            </div>`;
        document.getElementById('seasons-retry-btn')?.addEventListener('click', () => {
            renderLoading();
            void loadSeasonsPage();
        });
    }
}

async function renderSeasonCard(season: Season): Promise<string> {
    const isActive = season.status === 'active';
    const statusBadge = isActive
        ? `<span class="badge bg-success ms-2">${escapeHtml(tr('season.active', 'Active'))}</span>`
        : `<span class="badge bg-secondary ms-2">${escapeHtml(tr('season.archived', 'Archived'))}</span>`;
    const dateRange = season.end_date
        ? `${escapeHtml(season.start_date)} — ${escapeHtml(season.end_date)}`
        : `${escapeHtml(season.start_date)} — ${escapeHtml(tr('seasons.present', 'Present'))}`;
    const collapseId = `season-${season.id}`;
    const expandedClass = isActive ? 'show' : '';

    let rounds: RoundSnapshot[] = [];
    let roundsError = false;
    try {
        const roundsRes = await fetch(`/api/rounds?season_id=${season.id}`);
        if (!roundsRes.ok) throw new Error(`rounds failed: ${roundsRes.status}`);
        const data = await roundsRes.json();
        rounds = Array.isArray(data) ? data : [];
    } catch {
        rounds = [];
        roundsError = true;
    }

    const roundsCount = Array.isArray(rounds) ? rounds.length : 0;
    let roundsHtml: string;
    if (roundsError) {
        roundsHtml = `<div class="d-flex flex-wrap align-items-center gap-2 text-muted"><span>${escapeHtml(tr('seasons.rounds_error', 'Could not load rounds for this season.'))}</span><button type="button" class="btn btn-sm btn-outline-secondary retry-rounds-btn" data-season-id="${season.id}">${escapeHtml(tr('common.retry', 'Retry'))}</button></div>`;
    } else if (roundsCount > 0) {
        roundsHtml = await renderRounds(rounds);
    } else {
        roundsHtml = `<p class="text-muted mb-0">${escapeHtml(tr('seasons.no_rounds', 'No rounds recorded for this season.'))}</p>`;
    }

    const roundsLabel = escapeHtml(tr('seasons.rounds_count', '{n} rounds', { n: roundsCount }));

    return `
        <div class="col-12">
            <div class="card border-0 shadow-sm ${isActive ? 'border-start border-success border-4' : ''}">
                <div class="card-header bg-transparent border-0 p-0">
                    <button class="btn btn-link w-100 text-start text-decoration-none d-flex justify-content-between align-items-center p-3"
                            type="button" data-bs-toggle="collapse" data-bs-target="#${collapseId}">
                        <div>
                            <h5 class="mb-0">
                                <i class="fa-solid ${isActive ? 'fa-fire text-danger' : 'fa-archive'} me-2" aria-hidden="true"></i>
                                ${escapeHtml(season.name)}
                                ${statusBadge}
                            </h5>
                            <small class="text-muted">${dateRange} &middot; ${roundsLabel}</small>
                        </div>
                        <i class="fa-solid fa-chevron-down collapse-icon" aria-hidden="true"></i>
                    </button>
                </div>
                <div class="collapse ${expandedClass}" id="${collapseId}">
                    <div class="card-body pt-0">
                        ${roundsHtml}
                    </div>
                </div>
            </div>
        </div>`;
}

async function renderRounds(rounds: RoundSnapshot[]): Promise<string> {
    const roundsWithScores = await Promise.all(
        rounds.map(async (r) => {
            try {
                const res = await fetch(`/api/rounds?id=${r.id}`);
                if (!res.ok) return r;
                return await res.json() as RoundSnapshot;
            } catch {
                return r;
            }
        })
    );

    return `
        <div class="table-responsive">
            <table class="table table-sm">
                <thead>
                    <tr>
                        <th>${escapeHtml(tr('seasons.table.round', 'R#'))}</th>
                        <th>${escapeHtml(tr('seasons.table.race', 'Race'))}</th>
                        <th>${escapeHtml(tr('seasons.table.date', 'Date'))}</th>
                        <th>${escapeHtml(tr('seasons.table.top_drivers', 'Top Drivers'))}</th>
                    </tr>
                </thead>
                <tbody>
                    ${roundsWithScores.map(r => {
                        const scores = (r.scores || []).slice(0, 5);
                        return `
                            <tr>
                                <td class="fw-bold">${escapeHtml(r.round)}</td>
                                <td>${escapeHtml(r.race_name)}</td>
                                <td class="text-nowrap">${escapeHtml(r.race_date)}</td>
                                <td>
                                    <div class="d-flex gap-3 flex-wrap">
                                        ${scores.map((s, i) => `
                                            <span class="${i === 0 ? 'text-warning fw-bold' : i === 1 ? 'text-secondary' : i === 2 ? 'bronze-text' : ''}">
                                                ${i === 0 ? '<i class="fa-solid fa-trophy me-1" aria-hidden="true"></i>' : ''}
                                                ${escapeHtml(s.racer_name)} <small>(${escapeHtml(s.points)})</small>
                                            </span>
                                        `).join('')}
                                    </div>
                                </td>
                            </tr>
                        `;
                    }).join('')}
                </tbody>
            </table>
        </div>`;
}

document.getElementById('seasons-container')?.addEventListener('click', (event) => {
    const trigger = (event.target as HTMLElement | null)?.closest('.retry-rounds-btn');
    if (!trigger) return;
    renderLoading();
    void loadSeasonsPage();
});

loadSeasonsPage();
