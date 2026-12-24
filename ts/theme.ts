type Theme = 'light' | 'dark';

const THEME_KEY = 'theme';

function getStoredTheme(): Theme | null {
    try {
        const stored = localStorage.getItem(THEME_KEY);
        return stored === 'light' || stored === 'dark' ? stored : null;
    } catch {
        return null;
    }
}

function getSystemPreference(): Theme {
    return window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
}

function updateToggleIcons(theme: Theme): void {
    const themeIcon = document.querySelector('#theme-toggle i');
    if (themeIcon) {
        themeIcon.className = theme === 'dark' ? 'fa-solid fa-sun' : 'fa-solid fa-moon';
    }
}

function applyTheme(theme: Theme): void {
    document.documentElement.setAttribute('data-theme', theme);
    updateToggleIcons(theme);
    window.dispatchEvent(new CustomEvent('themechange', { detail: { theme } }));
}

function setTheme(theme: Theme): void {
    applyTheme(theme);
    try {
        localStorage.setItem(THEME_KEY, theme);
    } catch {
        /* private mode / storage disabled */
    }
}

function initTheme(): void {
    // Use the saved choice if there is one; otherwise follow the system and
    // do not persist it, so a later OS-level change still takes effect.
    const stored = getStoredTheme();
    applyTheme(stored || getSystemPreference());
    // Tell the inline fallback handler in base.html that the toggle is wired.
    document.documentElement.dataset.themeBound = '1';
}

function cycleTheme(): void {
    setTheme(getTheme() === 'light' ? 'dark' : 'light');
}

function getTheme(): Theme {
    return document.documentElement.getAttribute('data-theme') === 'dark' ? 'dark' : 'light';
}

initTheme();

const themeToggle = document.getElementById('theme-toggle');
if (themeToggle) {
    themeToggle.addEventListener('click', cycleTheme);
}

// Follow OS colour-scheme changes only while the user has not picked a theme.
const mediaQuery = window.matchMedia ? window.matchMedia('(prefers-color-scheme: dark)') : null;
if (mediaQuery) {
    const onSystemThemeChange = (event: MediaQueryListEvent): void => {
        if (getStoredTheme()) return;
        applyTheme(event.matches ? 'dark' : 'light');
    };
    if (typeof mediaQuery.addEventListener === 'function') {
        mediaQuery.addEventListener('change', onSystemThemeChange);
    } else if (typeof (mediaQuery as any).addListener === 'function') {
        (mediaQuery as any).addListener(onSystemThemeChange);
    }
}

export { initTheme, setTheme, cycleTheme, getTheme };
export type { Theme };
