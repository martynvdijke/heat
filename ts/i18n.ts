export interface I18nModule {
  t(key: string, params?: Record<string, string | number>): string;
  load(lang?: string): Promise<void>;
  apply(): void;
  switchLang(lang: string): Promise<void>;
  getCurrentLang(): string;
}

interface Translations {
  [key: string]: string;
}

const i18nModule = ((): I18nModule => {
  let translations: Translations = {};
  let english: Translations = {};
  let currentLang = 'en';

  function translate(key: string): string | undefined {
    if (Object.prototype.hasOwnProperty.call(translations, key)) {
      return translations[key];
    }
    if (Object.prototype.hasOwnProperty.call(english, key)) {
      return english[key];
    }
    return undefined;
  }

  function interpolate(text: string, params?: Record<string, string | number>): string {
    if (!params) return text;
    return text.replace(/\{(\w+)\}/g, (match, name: string) => {
      return Object.prototype.hasOwnProperty.call(params, name) ? String(params[name]) : match;
    });
  }

  async function ensureEnglish(): Promise<void> {
    if (Object.keys(english).length > 0) return;
    try {
      const res = await fetch('/api/translations?lang=en');
      if (res.ok) {
        const data = await res.json() as Translations;
        english = data;
      }
    } catch {
      /* keep running with whatever the chosen language provided */
    }
  }

  function load(lang?: string): Promise<void> {
    let url = '/api/translations';
    if (lang) url += '?lang=' + lang;
    return fetch(url)
      .then(r => r.json())
      .then(async (data: Translations) => {
        const loadedLang = data._lang || lang || 'en';
        if (loadedLang !== 'en') {
          // Merge English underneath so a missing translation falls back to
          // the English text instead of showing a raw key.
          await ensureEnglish();
          translations = { ...english, ...data };
        } else {
          english = data;
          translations = data;
        }
        currentLang = loadedLang;
        document.documentElement.lang = currentLang;
        apply();
      })
      .catch(() => {});
  }

  function t(key: string, params?: Record<string, string | number>): string {
    const value = translate(key);
    return interpolate(value === undefined ? key : value, params);
  }

  function applyText(attr: string, update: (el: Element, value: string) => void): void {
    document.querySelectorAll(`[${attr}]`).forEach(el => {
      const key = el.getAttribute(attr);
      if (!key) return;
      const value = translate(key);
      // No translation: keep the existing English text in the markup.
      if (value === undefined) return;
      update(el, value);
    });
  }

  function apply(): void {
    applyText('data-i18n', (el, value) => { el.textContent = value; });
    applyText('data-i18n-placeholder', (el, value) => {
      (el as HTMLInputElement).placeholder = value;
    });
    applyText('data-i18n-title', (el, value) => {
      el.setAttribute('title', value);
    });
    applyText('data-i18n-aria-label', (el, value) => {
      el.setAttribute('aria-label', value);
    });
  }

  function switchLang(lang: string): Promise<void> {
    return fetch('/api/language', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ lang: lang }),
    }).then(() => load(lang));
  }

  function getCurrentLang(): string {
    return currentLang;
  }

  load();

  return { t, load, apply, switchLang, getCurrentLang };
})();

const i18n: I18nModule = i18nModule;

// Expose globally for HTML event handlers (onclick etc.)
(window as any).i18n = i18n;

export default i18n;
