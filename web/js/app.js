import { api, esc, fmtBytes, fmtRelative, openModal, closeModal, toast, applyTheme, getStoredTheme, getUIPrefs, applyUIPrefs } from './api.js';
export { applyTheme, getStoredTheme, effectiveTheme } from './api.js';
import { icon } from './icons.js';
import { renderCalendar } from './views/calendar.js';
import { renderDiscover } from './views/discover.js';
import { renderSeries, openAddShowModal } from './views/series.js';
import { renderDetail } from './views/detail.js';
import { renderWanted } from './views/wanted.js';
import { renderQueue, stopQueuePolling } from './views/queue.js';
import { renderHistory } from './views/history.js';
import { renderMovies } from './views/movies.js';
import { renderMovieDetail } from './views/movie_detail.js';
import { renderLibraryType } from './views/library_view.js';
import { renderSettings } from './views/settings.js';

// Media root fallback, replaced by /api/health (media_root) once hydrated.
window.__flintarrMediaRoot = '/mnt/media';
window.__flintarrTransmissionWebURL = '';
window.__flintarrAuthMode = 'none';

// Hydrate UI preferences from the localStorage mirror before first paint so
// sidebar library visibility does not flash.
try {
  const cached = localStorage.getItem('flintarr_ui_prefs');
  if (cached) window.__flintarrUIPrefs = JSON.parse(cached);
} catch {
  // storage unavailable or corrupt mirror — fall back to defaults
}
applyUIPrefs(window.__flintarrUIPrefs || {});

// Apply persisted theme immediately (inline head script already set dataset
// to avoid flash); keep meta theme-color in sync and follow OS changes.
applyTheme();
if (window.matchMedia) {
  window.matchMedia('(prefers-color-scheme: change)').addEventListener('change', () => {
    if (getStoredTheme() === 'system') applyTheme('system');
  });
}

// Hydrate static shell SVG icons
document.querySelectorAll('[data-ico]').forEach((el) => {
  const size = Number(el.dataset.icoSize) || 16;
  el.innerHTML = icon(el.dataset.ico, size);
});

const viewRoot = document.getElementById('view-root');
const pageTitle = document.getElementById('page-title');

let lastHealth = null;

function parseRoute() {
  const rawHash = window.location.hash || '';
  const hash = (!rawHash || rawHash === '#' || rawHash === '#/')
    ? `#/${getUIPrefs().default_route || 'calendar'}`
    : rawHash;
  const clean = hash.replace(/^#\/?/, '');
  const parts = clean.split('/').filter(Boolean);
  return { name: parts[0] || 'calendar', param: parts[1] ? decodeURIComponent(parts[1]) : '' };
}

function setActiveNav(routeName) {
  document.querySelectorAll('#main-nav a').forEach((a) => {
    a.classList.toggle('active', a.dataset.route === routeName);
  });
  const moreRoutes = new Set(['wanted', 'movies', 'library-book', 'library-comic', 'library-music', 'history', 'settings']);
  document.querySelectorAll('#mobile-nav [data-route]').forEach((el) => {
    const r = el.dataset.route;
    el.classList.toggle('active', r === routeName || (r === 'more' && moreRoutes.has(routeName)));
  });
}

async function renderRoute() {
  stopQueuePolling();
  const r = parseRoute();
  const navKey = r.name === 'library' && r.param
    ? `library-${r.param}`
    : (r.name === 'series' && r.param ? 'series' : r.name);
  setActiveNav(navKey);
  window.scrollTo({ top: 0, behavior: 'instant' });

  switch (r.name) {
    case 'calendar':
      pageTitle.textContent = 'Calendar';
      await renderCalendar(viewRoot);
      break;
    case 'discover':
      pageTitle.textContent = 'Discover';
      await renderDiscover(viewRoot);
      break;
    case 'series':
      if (r.param) {
        pageTitle.textContent = 'Series Detail';
        await renderDetail(viewRoot, r.param);
      } else {
        pageTitle.textContent = 'Series';
        await renderSeries(viewRoot);
      }
      break;
    case 'wanted':
      pageTitle.textContent = 'Wanted';
      await renderWanted(viewRoot);
      break;
    case 'queue':
      pageTitle.textContent = 'Queue';
      await renderQueue(viewRoot);
      break;
    case 'history':
      pageTitle.textContent = 'History & Logs';
      await renderHistory(viewRoot);
      break;
    case 'movies':
      if (r.param) {
        pageTitle.textContent = 'Movie Detail';
        await renderMovieDetail(viewRoot, r.param);
      } else {
        pageTitle.textContent = 'Movies';
        await renderMovies(viewRoot);
      }
      break;
    case 'library': {
      const libType = r.param || 'book';
      const titles = { book: 'Books', comic: 'Comics', music: 'Music' };
      pageTitle.textContent = titles[libType] || (libType.charAt(0).toUpperCase() + libType.slice(1));
      await renderLibraryType(viewRoot, libType);
      break;
    }
    case 'settings':
      pageTitle.textContent = 'Settings';
      await renderSettings(viewRoot);
      break;
    default:
      window.location.hash = '#/calendar';
  }
}

async function refreshHealth() {
  try {
    const h = await api('/api/health');
    lastHealth = h;
    window.__flintarrMediaRoot = (h.media_root || '/mnt/media').replace(/\/+$/, '');
    window.__flintarrTransmissionWebURL = h.transmission_web_url || '';
    window.__flintarrAuthMode = h.auth_mode || 'none';
    if (h.ui_prefs) applyUIPrefs(h.ui_prefs);

    const versionPill = document.getElementById('brand-version');
    if (versionPill) {
      versionPill.textContent = h.version ? h.version : '';
      versionPill.hidden = !h.version;
    }

    document.getElementById('dot-tx').className = `dot ${h.transmission_ok ? 'ok' : 'bad'}`;
    document.getElementById('dot-nas').className = `dot ${h.media_mounted ? 'ok' : 'bad'}`;
    document.getElementById('nav-series-count').textContent = String(h.total_series ?? 0);

    const wBadge = document.getElementById('nav-wanted-count');
    const mWanted = document.getElementById('mob-wanted-badge');
    const miss = Number(h.wanted_missing || 0);
    wBadge.textContent = String(miss);
    wBadge.hidden = miss === 0;
    if (mWanted) {
      mWanted.textContent = miss > 99 ? '99+' : String(miss);
      mWanted.hidden = miss === 0;
    }

    const gauge = document.getElementById('disk-gauge');
    if (h.disk && h.disk.mounted && h.disk.total_bytes > 0) {
      gauge.hidden = false;
      document.getElementById('disk-free').textContent = `${fmtBytes(h.disk.free_bytes)} free`;
      document.getElementById('disk-pct').textContent = `${h.disk.used_pct}%`;
      const bar = document.getElementById('disk-bar');
      bar.style.width = `${h.disk.used_pct}%`;
      bar.style.background = h.disk.used_pct >= 92 ? 'var(--red)' : (h.disk.used_pct >= 84 ? 'var(--amber)' : 'var(--accent)');
    } else {
      gauge.hidden = true;
    }

    const cacheEl = document.getElementById('health-cache');
    if (h.cache_refreshing) {
      cacheEl.textContent = 'Cache: refreshing…';
    } else if (h.cache_refreshed_at && !h.cache_refreshed_at.startsWith('0001-')) {
      cacheEl.textContent = `Synced ${fmtRelative(h.cache_refreshed_at)}`;
    } else {
      cacheEl.textContent = 'Cache: pending';
    }
  } catch {
    // ignore transient error
  }
  try {
    const q = await api('/api/queue');
    const active = (q.torrents || []).filter((t) => t.status === 4 || t.percent_done < 1).length;
    const badge = document.getElementById('nav-queue-count');
    const mQueue = document.getElementById('mob-queue-badge');
    badge.textContent = String(active);
    badge.hidden = active === 0;
    if (mQueue) {
      mQueue.textContent = String(active);
      mQueue.hidden = active === 0;
    }
  } catch {
    // ignore
  }
}

async function runPollFeeds(btn) {
  if (btn) btn.disabled = true;
  toast('Running FlexGet RSS poll…', 'info');
  try {
    const resp = await api('/api/actions/poll', { method: 'POST' });
    toast(`FlexGet poll finished (${resp.result?.duration || 'ok'})`, 'ok');
    refreshHealth();
    if (parseRoute().name === 'history') renderRoute();
  } catch (err) {
    toast(`Poll failed: ${err.message}`, 'err');
  } finally {
    if (btn) btn.disabled = false;
  }
}

async function runRefreshMeta(btn) {
  if (btn) btn.disabled = true;
  try {
    await api('/api/actions/refresh', { method: 'POST' });
    toast('Metadata & disk sync started', 'ok');
    refreshHealth();
    setTimeout(() => { refreshHealth(); renderRoute(); }, 6000);
  } catch (err) {
    toast(err.message, 'err');
  } finally {
    if (btn) btn.disabled = false;
  }
}

function openMobileMenu() {
  const parsed = parseRoute();
  const r = parsed.name === 'library' && parsed.param ? `library-${parsed.param}` : parsed.name;
  const h = lastHealth || {};
  const miss = Number(h.wanted_missing || 0);
  const diskOK = h.disk && h.disk.mounted && h.disk.total_bytes > 0;
  const pct = diskOK ? h.disk.used_pct : 0;
  const barCol = pct >= 92 ? 'var(--red)' : (pct >= 84 ? 'var(--amber)' : 'var(--accent)');
  const enabledLibs = new Set(getUIPrefs().enabled_libraries || []);

  const modal = openModal(`
    <div class="modal" style="width:min(460px,100%)">
      <div class="modal-head">
        <h2>${icon('menu', 18)} Menu & Status</h2>
        <button class="btn btn-ghost btn-icon btn-sm" data-close-modal aria-label="Close">${icon('x', 16)}</button>
      </div>
      <div class="modal-body">
        <div class="mobile-drawer-grid">
          <a href="#/wanted" class="drawer-tile ${r === 'wanted' ? 'active' : ''}" data-drawer-nav>
            ${icon('target', 18)} <span>Wanted</span>
            ${miss > 0 ? `<span class="badge">${miss}</span>` : ''}
          </a>
          ${enabledLibs.has('movies') ? `
          <a href="#/movies" class="drawer-tile ${r === 'movies' ? 'active' : ''}" data-drawer-nav>
            ${icon('film', 18)} <span>Movies</span>
          </a>` : ''}
          ${enabledLibs.has('book') ? `
          <a href="#/library/book" class="drawer-tile ${r === 'library-book' ? 'active' : ''}" data-drawer-nav>
            ${icon('book', 18)} <span>Books</span>
          </a>` : ''}
          ${enabledLibs.has('comic') ? `
          <a href="#/library/comic" class="drawer-tile ${r === 'library-comic' ? 'active' : ''}" data-drawer-nav>
            ${icon('layers', 18)} <span>Comics</span>
          </a>` : ''}
          ${enabledLibs.has('music') ? `
          <a href="#/library/music" class="drawer-tile ${r === 'library-music' ? 'active' : ''}" data-drawer-nav>
            ${icon('music', 18)} <span>Music</span>
          </a>` : ''}
          <a href="#/history" class="drawer-tile ${r === 'history' ? 'active' : ''}" data-drawer-nav>
            ${icon('clock', 18)} <span>History</span>
          </a>
          <a href="#/settings" class="drawer-tile ${r === 'settings' ? 'active' : ''}" data-drawer-nav>
            ${icon('settings', 18)} <span>Settings</span>
          </a>
        </div>

        <div style="display:grid;grid-template-columns:1fr 1fr;gap:8px;margin-bottom:14px">
          <button class="btn btn-secondary" id="mob-act-poll">${icon('zap', 15)} Poll Feeds</button>
          <button class="btn btn-secondary" id="mob-act-sync">${icon('refresh', 15)} Sync Meta</button>
        </div>

        <div class="card" style="margin-bottom:0;background:var(--surface-2)">
          <div style="display:flex;justify-content:space-between;gap:12px;margin-bottom:10px">
            <div class="health-row"><span class="dot ${h.transmission_ok ? 'ok' : 'bad'}"></span> Transmission</div>
            <div class="health-row"><span class="dot ${h.media_mounted ? 'ok' : 'bad'}"></span> Media NAS</div>
          </div>
          ${diskOK ? `
            <div class="disk-gauge">
              <div class="disk-meta">
                <span>${icon('hardDrive', 12)} ${fmtBytes(h.disk.free_bytes)} free</span>
                <span>${pct}% used</span>
              </div>
              <div class="progress"><div style="width:${pct}%;background:${barCol}"></div></div>
            </div>
          ` : ''}
          <div class="health-meta" style="margin-top:8px">
            ${h.total_series ?? 0} series (${h.monitored_count ?? 0} monitored) · ${h.cache_refreshed_at && !h.cache_refreshed_at.startsWith('0001-') ? `Synced ${fmtRelative(h.cache_refreshed_at)}` : 'Sync pending'}
          </div>
        </div>
      </div>
    </div>
  `);

  modal.querySelectorAll('[data-drawer-nav]').forEach((a) => {
    a.addEventListener('click', () => closeModal());
  });
  modal.querySelector('#mob-act-poll').addEventListener('click', (e) => {
    closeModal();
    runPollFeeds(e.currentTarget);
  });
  modal.querySelector('#mob-act-sync').addEventListener('click', (e) => {
    closeModal();
    runRefreshMeta(e.currentTarget);
  });
}

async function openQuickJump() {
  const modal = openModal(`
    <div class="modal" style="width:min(540px,100%)">
      <div class="modal-head">
        <h2>${icon('search', 17)} Quick Jump</h2>
        <button class="btn btn-ghost btn-icon btn-sm" data-close-modal aria-label="Close">${icon('x', 16)}</button>
      </div>
      <div class="modal-body">
        <input class="input" id="qj-input" style="width:100%" placeholder="Jump to any series, movie, page, or action…" autofocus />
        <div id="qj-list" style="margin-top:10px;display:flex;flex-direction:column;gap:6px"></div>
      </div>
    </div>
  `);
  const input = modal.querySelector('#qj-input');
  const listEl = modal.querySelector('#qj-list');
  setTimeout(() => input.focus(), 30);

  const enabledLibs = new Set(getUIPrefs().enabled_libraries || []);
  const staticItems = [
    { ico: 'calendar', label: 'Release Calendar', sub: 'Page', run: () => { window.location.hash = '#/calendar'; } },
    { ico: 'compass', label: 'Discover (Mini-Seerr)', sub: 'Page', run: () => { window.location.hash = '#/discover'; } },
    { ico: 'target', label: 'Wanted & Blocklist', sub: 'Page', run: () => { window.location.hash = '#/wanted'; } },
    { ico: 'download', label: 'Download Queue', sub: 'Page', run: () => { window.location.hash = '#/queue'; } },
    { ico: 'clock', label: 'History & Live Logs', sub: 'Page', run: () => { window.location.hash = '#/history'; } },
    ...(enabledLibs.has('movies') ? [
      { ico: 'film', label: 'Movies', sub: 'Page', run: () => { window.location.hash = '#/movies'; } },
    ] : []),
    ...(enabledLibs.has('book') ? [
      { ico: 'book', label: 'Books', sub: 'Library', run: () => { window.location.hash = '#/library/book'; } },
    ] : []),
    ...(enabledLibs.has('comic') ? [
      { ico: 'layers', label: 'Comics', sub: 'Library', run: () => { window.location.hash = '#/library/comic'; } },
    ] : []),
    ...(enabledLibs.has('music') ? [
      { ico: 'music', label: 'Music', sub: 'Library', run: () => { window.location.hash = '#/library/music'; } },
    ] : []),
    { ico: 'settings', label: 'Settings & Indexers', sub: 'Page', run: () => { window.location.hash = '#/settings'; } },
    { ico: 'plus', label: 'Add Show or Movie', sub: 'Action', run: () => document.getElementById('btn-add-show')?.click() },
    ...(enabledLibs.has('movies') ? [
      { ico: 'film', label: 'Add Movie', sub: 'Action', run: () => openAddShowModal(() => {
        refreshHealth();
        renderRoute();
      }, 'movie') },
    ] : []),
    { ico: 'zap', label: 'Poll FlexGet Feeds Now', sub: 'Action', run: () => runPollFeeds() },
  ];

  let allItems = [...staticItems];
  try {
    const [seriesData, movieData] = await Promise.all([
      api('/api/series').catch(() => ({ series: [] })),
      api('/api/library/movie').catch(() => ({ items: [] })),
    ]);
    const seriesItems = (seriesData.series || []).map((s) => ({
      ico: 'tv',
      label: s.title,
      sub: `${s.monitored ? 'Monitored' : 'Paused'} · ${s.on_disk_count} files`,
      search: `${s.title} ${(s.alternate_names || []).join(' ')} ${(s.tags || []).join(' ')}`.toLowerCase(),
      run: () => { window.location.hash = `#/series/${encodeURIComponent(s.id)}`; },
    }));
    const movieItems = (enabledLibs.has('movies') ? (movieData.items || []) : []).map((m) => ({
      ico: 'film',
      label: m.title,
      sub: `Movie${m.year ? ` · ${m.year}` : ''}${m.on_disk ? ' · On Disk' : ''}`,
      search: `${m.title} ${m.year || ''} ${(m.tags || []).join(' ')} ${m.folder || ''}`.toLowerCase(),
      run: () => { window.location.hash = `#/movies/${encodeURIComponent(m.id)}`; },
    }));
    allItems = [...seriesItems, ...movieItems, ...staticItems];
  } catch {
    // keep static items
  }

  let current = [];
  function draw() {
    const q = input.value.trim().toLowerCase();
    current = (q
      ? allItems.filter((it) => (it.search || it.label.toLowerCase()).includes(q))
      : allItems).slice(0, 10);
    listEl.innerHTML = current.map((it, i) => `
      <button class="btn btn-secondary" style="justify-content:space-between;width:100%;font-weight:500" data-qj="${i}">
        <span style="display:flex;align-items:center;gap:8px;min-width:0;overflow:hidden"><span style="color:var(--accent)">${icon(it.ico, 15)}</span><span class="trunc">${esc(it.label)}</span></span>
        <span style="font-size:11.5px;color:var(--muted);flex-shrink:0">${esc(it.sub)}</span>
      </button>
    `).join('') || `<div class="empty" style="padding:18px">No matches</div>`;
    listEl.querySelectorAll('[data-qj]').forEach((b) => {
      b.addEventListener('click', () => {
        const fn = current[Number(b.dataset.qj)].run;
        closeModal();
        fn();
      });
    });
  }

  input.addEventListener('input', draw);
  input.addEventListener('keydown', (e) => {
    if (e.key === 'Enter' && current.length) {
      e.preventDefault();
      const fn = current[0].run;
      closeModal();
      fn();
    }
  });
  draw();
}

document.getElementById('btn-quick-jump').addEventListener('click', openQuickJump);
document.getElementById('btn-quick-jump-mob').addEventListener('click', openQuickJump);
document.getElementById('mob-menu-btn').addEventListener('click', openMobileMenu);

window.addEventListener('keydown', (e) => {
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
    e.preventDefault();
    openQuickJump();
  } else if (e.key === '/' && !['INPUT', 'TEXTAREA', 'SELECT'].includes(document.activeElement?.tagName)) {
    e.preventDefault();
    openQuickJump();
  }
});

document.getElementById('btn-add-show')?.addEventListener('click', () => {
  const onMovies = parseRoute().name === 'movies';
  openAddShowModal((added) => {
    refreshHealth();
    if (added?.id && !onMovies) {
      window.location.hash = `#/series/${encodeURIComponent(added.id)}`;
    } else {
      renderRoute();
    }
  }, onMovies ? 'movie' : 'anime');
});

document.getElementById('btn-poll-now').addEventListener('click', (e) => runPollFeeds(e.currentTarget));
document.getElementById('btn-refresh-meta').addEventListener('click', (e) => runRefreshMeta(e.currentTarget));

window.addEventListener('hashchange', renderRoute);
window.addEventListener('flintarr:queue-changed', refreshHealth);
window.addEventListener('flintarr:prefs-changed', (e) => {
  applyUIPrefs(e.detail || {});
  refreshHealth();
});

refreshHealth();
setInterval(refreshHealth, 30000);
renderRoute();
