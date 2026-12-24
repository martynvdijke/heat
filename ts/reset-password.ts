import './theme';
export {}; // make this a module

function showInvalid(): void {
    (document.getElementById('reset-form-wrap') as HTMLElement).style.display = 'none';
    (document.getElementById('reset-network-error') as HTMLElement).classList.add('d-none');
    (document.getElementById('reset-invalid') as HTMLElement).classList.remove('d-none');
}

function showNetworkError(): void {
    (document.getElementById('reset-form-wrap') as HTMLElement).style.display = 'none';
    (document.getElementById('reset-invalid') as HTMLElement).classList.add('d-none');
    (document.getElementById('reset-network-error') as HTMLElement).classList.remove('d-none');
}

function showError(message: string): void {
    const err = document.getElementById('reset-error')!;
    err.classList.remove('d-none');
    err.textContent = message;
}

async function validateToken(token: string): Promise<'valid' | 'invalid' | 'error'> {
    try {
        const res = await fetch('/api/reset-password/validate?token=' + encodeURIComponent(token));
        if (!res.ok) return 'invalid';
        const data = await res.json();
        return data.valid ? 'valid' : 'invalid';
    } catch {
        return 'error';
    }
}

function bindResetForm(token: string): void {
    const form = document.getElementById('reset-password-form') as HTMLFormElement | null;
    if (!form || form.dataset.bound === '1') return;
    form.dataset.bound = '1';
    form.addEventListener('submit', async (e: Event) => {
        e.preventDefault();
        const submitBtn = form.querySelector('button[type="submit"]') as HTMLButtonElement | null;
        if (submitBtn?.disabled) return;
        const password = (document.getElementById('password') as HTMLInputElement).value;
        const confirm = (document.getElementById('confirm-password') as HTMLInputElement).value;

        if (password.length < 8) {
            showError('Password must be at least 8 characters');
            return;
        }
        if (password !== confirm) {
            showError('Passwords do not match!');
            return;
        }

        if (submitBtn) submitBtn.disabled = true;
        try {
            const res = await fetch('/api/reset-password', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ token, password })
            });

            if (res.ok) {
                window.location.href = '/admin.html';
                return;
            }
            const data = await res.json().catch(() => ({}));
            showError(data.error || 'Failed to reset password. The link may be invalid or expired.');
        } catch {
            showError('Could not reach the server. Please check your connection and try again.');
        } finally {
            if (submitBtn) submitBtn.disabled = false;
        }
    });
}

async function init(): Promise<void> {
    const params = new URLSearchParams(window.location.search);
    const token = params.get('token') || '';

    if (!token) {
        showInvalid();
        return;
    }

    const status = await validateToken(token);
    if (status === 'invalid') {
        showInvalid();
        return;
    }
    if (status === 'error') {
        showNetworkError();
        return;
    }

    (document.getElementById('reset-invalid') as HTMLElement).classList.add('d-none');
    (document.getElementById('reset-network-error') as HTMLElement).classList.add('d-none');
    (document.getElementById('reset-form-wrap') as HTMLElement).style.display = '';
    bindResetForm(token);
}

document.getElementById('reset-retry-btn')?.addEventListener('click', () => {
    void init();
});

void init();
