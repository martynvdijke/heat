import './theme';
export {}; // make this a module

const nextParam = new URLSearchParams(window.location.search).get('next') || '';

function postLoginTarget(): string {
    // Only same-origin absolute paths are accepted as a return target.
    if (nextParam.startsWith('/') && !nextParam.startsWith('//') && !nextParam.startsWith('/\\')) {
        return nextParam;
    }
    return '/admin.html';
}

function showError(message: string): void {
    const existing = document.getElementById('login-error');
    if (existing) {
        existing.textContent = message;
        return;
    }
    const d = document.createElement('div');
    d.id = 'login-error';
    d.className = 'alert alert-danger mt-3';
    d.setAttribute('role', 'alert');
    d.textContent = message;
    document.getElementById('login-form')!.appendChild(d);
}

async function init(): Promise<void> {
    try {
        const res = await fetch('/api/check-setup');
        if (!res.ok) return;
        const data = await res.json();
        if (!data.setup) {
            window.location.href = '/setup';
            return;
        }
    } catch {
        // Leave the login form usable even if the setup check fails.
    }
    try {
        const oidcRes = await fetch('/api/auth/oidc/config');
        if (oidcRes.ok) {
            const oidc = await oidcRes.json();
            if (oidc.enabled) {
                document.getElementById('oidc-login-btn')!.style.display = '';
            }
        }
    } catch {
        // OIDC button stays hidden
    }
}

document.getElementById('login-form')?.addEventListener('submit', async (e: Event) => {
    e.preventDefault();
    const form = e.target as HTMLFormElement;
    const submitBtn = form.querySelector('button[type="submit"]') as HTMLButtonElement | null;
    if (submitBtn?.disabled) return;

    const fd = new FormData(form);
    if (submitBtn) submitBtn.disabled = true;
    try {
        const res = await fetch('/api/login', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({
                username: fd.get('username'),
                password: fd.get('password')
            })
        });

        if (res.ok) {
            window.location.href = postLoginTarget();
            return;
        }
        showError('Invalid credentials');
    } catch {
        showError('Could not reach the server. Please check your connection and try again.');
    } finally {
        if (submitBtn) submitBtn.disabled = false;
    }
});

void init();
