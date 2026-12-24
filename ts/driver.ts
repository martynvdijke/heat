import './theme';
export {}; // make this a module

function escapeHtml(text: string | null | undefined): string {
    const div = document.createElement('div');
    div.textContent = text ?? '';
    return div.innerHTML;
}

function renderLoading(): void {
    document.getElementById('driver-content')!.innerHTML = `
        <div class="stats-card mx-auto loading" id="loading-state" role="status">
            <div class="p-5">
                <div class="text-center">
                    <div class="spinner-border text-danger mb-3" role="status" style="width: 3rem; height: 3rem;" aria-label="Loading"></div>
                    <p class="text-muted">Loading your stats...</p>
                </div>
            </div>
        </div>
    `;
}

function renderError(title: string, message: string, retryable = false): void {
    const container = document.getElementById('driver-content')!;
    container.innerHTML = `
        <div class="stats-card mx-auto error-card" role="alert">
            <div class="p-5">
                <i class="fa-solid fa-triangle-exclamation fa-3x text-danger mb-3" aria-hidden="true"></i>
                <h5>${escapeHtml(title)}</h5>
                <p class="text-muted mb-0">${escapeHtml(message)}</p>
                ${retryable ? '<button type="button" class="btn btn-danger mt-3" id="driver-retry-btn">Try again</button>' : ''}
            </div>
        </div>
    `;
    if (retryable) {
        document.getElementById('driver-retry-btn')?.addEventListener('click', () => {
            renderLoading();
            void init();
        }, { once: true });
    }
}

async function init(): Promise<void> {
    const params = new URLSearchParams(window.location.search);
    const token = params.get('token');

    if (!token) {
        renderError('Invalid Link', 'No access token provided. Please use the link from your email.');
        return;
    }

    try {
        const res = await fetch('/api/shared/driver-stats?token=' + encodeURIComponent(token));
        if (!res.ok) {
            renderError('Link Not Found', 'This share link is invalid or has expired. Please contact your race administrator.');
            return;
        }
        const data = await res.json();
        const r = data.racer;
        const s = data.stats;

        document.getElementById('driver-content')!.innerHTML = `
            <div class="stats-card mx-auto">
                <div class="driver-header">
                    <img src="${escapeHtml(r.profile_picture || '/static/images/helmet.svg')}" alt="${escapeHtml(r.name)}" onerror="this.src='/static/images/helmet.svg'">
                    <h2>${escapeHtml(r.name)}</h2>
                    <p class="mb-0 opacity-75"><span class="badge-stat bg-danger me-1">${escapeHtml(r.car_name || 'No Car')}</span></p>
                </div>
                <div class="p-3">
                    <h6 class="text-muted fw-bold px-3 pt-2 mb-0"><i class="fa-solid fa-trophy me-1 text-danger" aria-hidden="true"></i>Career Stats</h6>
                    <div class="stat-item">
                        <span class="stat-label"><i class="fa-solid fa-flag-checkered me-1 text-muted" aria-hidden="true"></i>Races</span>
                        <span class="stat-value">${s.races || 0}</span>
                    </div>
                    <div class="stat-item">
                        <span class="stat-label"><i class="fa-solid fa-trophy me-1" style="color:var(--gold, #d4a017)" aria-hidden="true"></i>Wins</span>
                        <span class="stat-value gold">${s.wins || 0}</span>
                    </div>
                    <div class="stat-item">
                        <span class="stat-label"><i class="fa-solid fa-medal me-1" style="color:var(--gold, #d4a017)" aria-hidden="true"></i>Gold</span>
                        <span class="stat-value gold">${s.gold || 0}</span>
                    </div>
                    <div class="stat-item">
                        <span class="stat-label"><i class="fa-solid fa-medal me-1" style="color:var(--silver, #8a8a8a)" aria-hidden="true"></i>Silver</span>
                        <span class="stat-value silver">${s.silver || 0}</span>
                    </div>
                    <div class="stat-item">
                        <span class="stat-label"><i class="fa-solid fa-medal me-1" style="color:var(--bronze, #cd7f32)" aria-hidden="true"></i>Bronze</span>
                        <span class="stat-value bronze">${s.bronze || 0}</span>
                    </div>
                    <div class="stat-item">
                        <span class="stat-label"><i class="fa-solid fa-bolt me-1 text-warning" aria-hidden="true"></i>Fastest Laps</span>
                        <span class="stat-value">${s.fastest_laps || 0}</span>
                    </div>
                    <div class="stat-item">
                        <span class="stat-label"><i class="fa-solid fa-star me-1" style="color:var(--primary, #d40000)" aria-hidden="true"></i>Total Points</span>
                        <span class="stat-value">${s.points || 0}</span>
                    </div>
                    <div class="stat-item">
                        <span class="stat-label"><i class="fa-solid fa-circle-xmark me-1 text-danger" aria-hidden="true"></i>DNF</span>
                        <span class="stat-value">${s.dnf || 0}</span>
                    </div>
                    <div class="stat-item">
                        <span class="stat-label"><i class="fa-solid fa-circle-minus me-1 text-muted" aria-hidden="true"></i>DNS</span>
                        <span class="stat-value">${s.dns || 0}</span>
                    </div>
                </div>
                <div class="version-footer">HEAT Racing Companion &mdash; {{VERSION}}</div>
            </div>
        `;
    } catch {
        renderError('Connection Problem', 'We could not load these stats right now. Check your connection and try again.', true);
    }
}

void init();
