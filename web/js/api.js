export function apiUrl(path) {
  if (!path.startsWith('/')) return path;
  const base = (window.__flintarrBasePath || '').replace(/\/+$/, '');
  return base + path;
}

export async function api(path, opts = {}) {
  const init = {
    method: opts.method || 'GET',
    headers: { ...(opts.headers || {}) },
  };
  if (opts.body !== undefined) {
    init.headers['Content-Type'] = 'application/json';
    init.body = JSON.stringify(opts.body);
  }
  const resp = await fetch(apiUrl(path), init);
  if (resp.status === 401 && !path.startsWith('/api/auth/login')) {
    if (window.__flintarrAuthMode === 'token') {
      try {
        if (!sessionStorage.getItem('flintarr:auth-reload')) {
          sessionStorage.setItem('flintarr:auth-reload', '1');
          window.location.reload();
        }
      } catch {
        // storage unavailable — just throw below
      }
    }
    throw new Error('Authentication required');
  }
  const text = await resp.text();
  let data = null;
  try {
    data = text ? JSON.parse(text) : null;
  } catch {
    data = { raw: text };
  }
  if (!resp.ok) {
    throw new Error((data && data.error) || `HTTP ${resp.status}`);
  }
  return data;
}

const THEME_COLORS = { dark: '#090d13', light: '#f4f6fa' };

export function getStoredTheme() {
  try {
    return localStorage.getItem('flintarr_theme') || 'dark';
  } catch {
    return 'dark';
  }
}

export function effectiveTheme(theme = getStoredTheme()) {
  if (theme === 'system') {
    return window.matchMedia && window.matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark';
  }
  return theme === 'light' ? 'light' : 'dark';
}

export function applyTheme(theme = getStoredTheme()) {
  const t = ['dark', 'light', 'system'].includes(theme) ? theme : 'dark';
  document.documentElement.dataset.theme = t;
  const meta = document.querySelector('meta[name="theme-color"]');
  if (meta) meta.setAttribute('content', THEME_COLORS[effectiveTheme(t)] || THEME_COLORS.dark);
}

export function esc(s) {
  return String(s ?? '')
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&#39;');
}

export function pad2(n) {
  return String(Number(n) || 0).padStart(2, '0');
}

export function loadingHTML(msg = 'Loading…') {
  return `<div class="loading"><div class="spinner"></div><div>${esc(msg)}</div></div>`;
}

export function fmtBytes(b) {
  if (!b || b <= 0) return '—';
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
  let i = 0;
  let v = b;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v.toFixed(i === 0 ? 0 : 1)} ${units[i]}`;
}

export function fmtSpeed(bps) {
  if (!bps || bps <= 0) return '0 B/s';
  return `${fmtBytes(bps)}/s`;
}

export function fmtETA(sec) {
  if (sec === undefined || sec === null || sec < 0) return '∞';
  if (sec < 60) return `${sec}s`;
  const m = Math.floor(sec / 60);
  if (m < 60) return `${m}m ${sec % 60}s`;
  const h = Math.floor(m / 60);
  return `${h}h ${m % 60}m`;
}

export function fmtRelative(iso) {
  if (!iso) return '';
  const d = new Date(iso);
  if (isNaN(d)) return iso;
  const diff = d.getTime() - Date.now();
  const abs = Math.abs(diff);
  const mins = Math.round(abs / 60000);
  const hrs = Math.round(abs / 3600000);
  const days = Math.round(abs / 86400000);
  const label = mins < 60 ? `${mins}m` : hrs < 48 ? `${hrs}h` : `${days}d`;
  return diff >= 0 ? `in ${label}` : `${label} ago`;
}

const DEFAULT_UI_PREFS = {
  default_route: 'calendar',
  calendar_week_start: 'monday',
  time_format: '24h',
  enabled_libraries: ['movies', 'book', 'comic', 'music'],
};

const OPTIONAL_LIBRARY_SELECTORS = {
  movies: '#main-nav a[data-route="movies"]',
  book: '#main-nav a[data-route="library-book"]',
  comic: '#main-nav a[data-route="library-comic"]',
  music: '#main-nav a[data-route="library-music"]',
};

export function getUIPrefs() {
  return { ...DEFAULT_UI_PREFS, ...(window.__flintarrUIPrefs || {}) };
}

export function applyUIPrefs(prefs) {
  const raw = prefs && typeof prefs === 'object' ? prefs : {};
  const merged = { ...DEFAULT_UI_PREFS, ...raw };
  const normalized = {
    default_route: typeof merged.default_route === 'string' && merged.default_route ? merged.default_route : DEFAULT_UI_PREFS.default_route,
    calendar_week_start: merged.calendar_week_start === 'sunday' ? 'sunday' : 'monday',
    time_format: merged.time_format === '12h' ? '12h' : '24h',
    enabled_libraries: Array.isArray(merged.enabled_libraries)
      ? merged.enabled_libraries.filter((k) => Object.prototype.hasOwnProperty.call(OPTIONAL_LIBRARY_SELECTORS, k))
      : [...DEFAULT_UI_PREFS.enabled_libraries],
  };
  window.__flintarrUIPrefs = normalized;
  try {
    localStorage.setItem('flintarr_ui_prefs', JSON.stringify(normalized));
  } catch {
    // storage unavailable
  }
  const enabledSet = new Set(normalized.enabled_libraries);
  for (const [key, selector] of Object.entries(OPTIONAL_LIBRARY_SELECTORS)) {
    document.querySelectorAll(selector).forEach((el) => {
      el.hidden = !enabledSet.has(key);
    });
  }
  return normalized;
}

export function fmtLocalTime(iso) {
  if (!iso) return '';
  const d = new Date(iso);
  if (isNaN(d)) return '';
  const hour12 = getUIPrefs().time_format === '12h';
  return d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12 });
}

export function fmtDateISO(d) {
  const y = d.getFullYear();
  const m = String(d.getMonth() + 1).padStart(2, '0');
  const day = String(d.getDate()).padStart(2, '0');
  return `${y}-${m}-${day}`;
}

export function toast(msg, kind = 'info') {
  const root = document.getElementById('toast-root');
  if (!root) return;
  const el = document.createElement('div');
  el.className = `toast ${kind}`;
  el.textContent = msg;
  root.appendChild(el);
  setTimeout(() => el.remove(), 4200);
}

let escListener = null;

export function openModal(html) {
  const root = document.getElementById('modal-root');
  root.innerHTML = `<div class="modal-backdrop" id="active-modal">${html}</div>`;
  const bd = document.getElementById('active-modal');
  const modalBox = bd.querySelector('.modal');
  if (modalBox && !modalBox.querySelector('.modal-sheet-handle')) {
    modalBox.insertAdjacentHTML('afterbegin', '<div class="modal-sheet-handle"></div>');
  }
  document.body.style.overflow = 'hidden';
  bd.addEventListener('click', (e) => {
    if (e.target === bd || e.target.closest('[data-close-modal]')) closeModal();
  });
  if (escListener) window.removeEventListener('keydown', escListener);
  escListener = (e) => {
    if (e.key === 'Escape') closeModal();
  };
  window.addEventListener('keydown', escListener);
  return bd;
}

export function closeModal() {
  const root = document.getElementById('modal-root');
  if (root) root.innerHTML = '';
  document.body.style.overflow = '';
  if (escListener) {
    window.removeEventListener('keydown', escListener);
    escListener = null;
  }
}
