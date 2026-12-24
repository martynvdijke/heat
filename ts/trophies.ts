import './theme';
import i18n from './i18n';
interface Achievement {
    id: string;
    name: string;
    desc: string;
    icon: string;
    tier: string;
    req: number;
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

const raceWinAchievements: Achievement[] = [
    { id: 'win1', name: 'First Victory', desc: 'Win your first race', icon: 'fa-flag', tier: 'bronze', req: 1 },
    { id: 'win3', name: 'Hat Trick', desc: 'Win 3 races', icon: 'fa-hat-wizard', tier: 'silver', req: 3 },
    { id: 'win5', name: 'Pole Master', desc: 'Win 5 races', icon: 'fa-star', tier: 'silver', req: 5 },
    { id: 'win10', name: 'Dominant', desc: 'Win 10 races', icon: 'fa-crown', tier: 'gold', req: 10 },
    { id: 'win25', name: 'Legend', desc: 'Win 25 races', icon: 'fa-trophy', tier: 'platinum', req: 25 },
    { id: 'win50', name: 'GOAT', desc: 'Win 50 races', icon: 'fa-gem', tier: 'special', req: 50 }
];

const podiumAchievements: Achievement[] = [
    { id: 'podium1', name: 'First Podium', desc: 'Finish on podium', icon: 'fa-person-rowing', tier: 'bronze', req: 1 },
    { id: 'podium5', name: 'Consistent', desc: '5 podiums', icon: 'fa-medal', tier: 'silver', req: 5 },
    { id: 'podium10', name: 'Elite', desc: '10 podiums', icon: 'fa-award', tier: 'gold', req: 10 },
    { id: 'podium25', name: 'Champ', desc: '25 podiums', icon: 'fa-crown', tier: 'platinum', req: 25 }
];

const speedAchievements: Achievement[] = [
    { id: 'fl1', name: 'Speed Demon', desc: 'Set 1 fastest lap', icon: 'fa-bolt', tier: 'bronze', req: 1 },
    { id: 'fl3', name: 'Lightning', desc: 'Set 3 fastest laps', icon: 'fa-bolt', tier: 'silver', req: 3 },
    { id: 'fl5', name: 'Rocket', desc: 'Set 5 fastest laps', icon: 'fa-rocket', tier: 'gold', req: 5 },
    { id: 'fl10', name: 'Supersonic', desc: 'Set 10 fastest laps', icon: 'fa-meteor', tier: 'platinum', req: 10 }
];

function clearStatus(): void {
    const status = document.getElementById('trophies-status');
    if (!status) return;
    status.className = 'alert d-none';
    status.innerHTML = '';
}

function showStatus(message: string, variant: 'danger' | 'info' | 'warning', retry?: () => void): void {
    const status = document.getElementById('trophies-status');
    if (!status) return;
    status.className = `alert alert-${variant}`;
    const retryLabel = escapeHtml(tr('common.retry', 'Retry'));
    status.innerHTML = `
        <div class="d-flex flex-wrap align-items-center justify-content-between gap-3">
            <span><i class="fa-solid fa-triangle-exclamation me-2" aria-hidden="true"></i>${escapeHtml(message)}</span>
            ${retry ? `<button type="button" class="btn btn-sm btn-outline-${variant === 'danger' ? 'danger' : 'secondary'}" id="trophies-retry-btn">${retryLabel}</button>` : ''}
        </div>`;
    if (retry) {
        document.getElementById('trophies-retry-btn')?.addEventListener('click', () => {
            clearStatus();
            retry();
        });
    }
}

function setDriverSelectLoading(loading: boolean): void {
    const select = document.getElementById('driver-select') as HTMLSelectElement | null;
    if (!select) return;
    select.disabled = loading;
    if (loading) {
        select.innerHTML = `<option value="">${escapeHtml(tr('trophies.loading_drivers', 'Loading drivers...'))}</option>`;
    }
}

async function loadDrivers(): Promise<void> {
    const select = document.getElementById('driver-select') as HTMLSelectElement | null;
    if (!select) return;
    const previous = select.value;
    setDriverSelectLoading(true);
    clearStatus();

    try {
        const res = await fetch('/api/racers');
        if (!res.ok) throw new Error(`racers failed: ${res.status}`);
        const racers = await res.json();
        const list: Array<{ id: number; name: string }> = Array.isArray(racers) ? racers : [];

        select.innerHTML = `<option value="">${escapeHtml(tr('trophies.select_driver_placeholder', 'Select Driver'))}</option>`;
        list.forEach((r) => {
            const opt = document.createElement('option');
            opt.value = String(r.id);
            opt.textContent = r.name;
            select.appendChild(opt);
        });
        select.disabled = false;

        if (list.length === 0) {
            showStatus(tr('trophies.no_drivers', 'No drivers yet.'), 'info');
            return;
        }

        const initial = list.find(r => String(r.id) === previous) || list[0];
        select.value = String(initial.id);
        void loadAchievements(initial.id);
    } catch (err) {
        console.error('Failed to load drivers:', err);
        select.disabled = true;
        select.innerHTML = `<option value="">${escapeHtml(tr('trophies.select_driver_placeholder', 'Select Driver'))}</option>`;
        showStatus(tr('trophies.load_drivers_error', 'Could not load drivers.'), 'danger', () => { void loadDrivers(); });
    }
}

async function loadAchievements(driverId: number): Promise<void> {
    try {
        const statsRes = await fetch(`/api/racer-stats?id=${driverId}`);
        if (!statsRes.ok) throw new Error(`racer stats failed: ${statsRes.status}`);
        const statsData = await statsRes.json();
        const stats = statsData.stats || {};

        const wins = stats.gold || stats.wins || 0;
        const podiums = (stats.gold || 0) + (stats.silver || 0) + (stats.bronze || 0);
        const fastestLaps = stats.fastest_laps || 0;

        let badges = 0;
        if (wins >= 1) badges++;
        if (wins >= 3) badges++;
        if (wins >= 5) badges++;
        if (podiums >= 1) badges++;
        if (podiums >= 5) badges++;
        if (fastestLaps >= 1) badges++;
        if (fastestLaps >= 3) badges++;

        document.getElementById('total-trophies')!.textContent = String(wins);
        document.getElementById('total-badges')!.textContent = String(badges);
        document.getElementById('completion-rate')!.textContent = Math.round((badges / 14) * 100) + '%';

        renderTrophyGrid('race-wins-grid', raceWinAchievements, wins);
        renderTrophyGrid('podium-grid', podiumAchievements, podiums);
        renderTrophyGrid('speed-grid', speedAchievements, fastestLaps);
        renderSpecialAchievements(wins, podiums, fastestLaps);
        clearStatus();
    } catch (err) {
        console.error('Failed to load achievements:', err);
        showStatus(tr('trophies.load_error', 'Could not load achievements.'), 'danger', () => {
            void loadAchievements(driverId);
        });
    }
}

function achievementName(a: { id: string; name: string }): string {
    return tr(`trophies.ach.${a.id}.name`, a.name);
}

function achievementDesc(a: { id: string; desc: string }): string {
    return tr(`trophies.ach.${a.id}.desc`, a.desc);
}

function renderTrophyGrid(gridId: string, achievements: Achievement[], current: number): void {
    const grid = document.getElementById(gridId)!;
    grid.innerHTML = achievements.map(a => {
        const achieved = current >= a.req;
        const progress = Math.min((current / a.req) * 100, 100);

        return `
            <div class="trophy-card ${achieved ? '' : 'locked'}">
                <div class="achievement-badge ${a.tier}">
                    <i class="fa-solid ${a.icon}" aria-hidden="true"></i>
                </div>
                <h5 class="mb-1">${escapeHtml(achievementName(a))}</h5>
                <p class="small text-muted mb-2">${escapeHtml(achievementDesc(a))}</p>
                ${!achieved ? `
                    <div class="progress-bar-mini">
                        <div class="progress-fill" style="width: ${progress}%"></div>
                    </div>
                    <small class="text-muted">${current}/${a.req}</small>
                ` : '<i class="fa-solid fa-check-circle text-success" aria-hidden="true"></i>'}
            </div>
        `;
    }).join('');
}

function renderSpecialAchievements(wins: number, podiums: number, fastestLaps: number): void {
    const special: Array<{ id: string; name: string; desc: string; icon: string; tier: string; achieved: boolean }> = [
        { id: 'perfect_season', name: 'Perfect Season', desc: 'Win every race', icon: 'fa-crown', tier: 'special', achieved: wins >= 5 },
        { id: 'track_master', name: 'Track Master', desc: 'Win at 5 tracks', icon: 'fa-map', tier: 'platinum', achieved: wins >= 5 },
        { id: 'comeback_kid', name: 'Comeback Kid', desc: 'Win from last', icon: 'fa-arrow-up', tier: 'gold', achieved: false },
        { id: 'hat_trick', name: 'Hat Trick', desc: 'Win 3 in a row', icon: 'fa-gem', tier: 'gold', achieved: wins >= 3 },
        { id: 'points_leader', name: 'Points Leader', desc: 'Lead championship', icon: 'fa-chart-line', tier: 'silver', achieved: wins > 0 },
        { id: 'most_laps', name: 'Most Laps Led', desc: 'Lead 50 laps', icon: 'fa-road', tier: 'silver', achieved: fastestLaps >= 3 }
    ];
    void podiums;

    document.getElementById('special-grid')!.innerHTML = special.map(a => `
        <div class="trophy-card ${a.achieved ? '' : 'locked'}">
            <div class="achievement-badge ${a.tier}">
                <i class="fa-solid ${a.icon}" aria-hidden="true"></i>
            </div>
            <h5 class="mb-1">${escapeHtml(achievementName(a))}</h5>
            <p class="small text-muted">${escapeHtml(achievementDesc(a))}</p>
            ${a.achieved ? '<i class="fa-solid fa-check-circle text-success" aria-hidden="true"></i>' : ''}
        </div>
    `).join('');
}

document.getElementById('driver-select')!.addEventListener('change', (e: Event) => {
    const target = e.target as HTMLSelectElement;
    if (target.value) void loadAchievements(parseInt(target.value, 10));
});

void loadDrivers();
