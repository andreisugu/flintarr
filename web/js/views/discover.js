import { api, esc, loadingHTML, toast } from '../api.js';
import { icon } from '../icons.js';

let activeTab = 'anime_airing';

const TABS = [
  { id: 'anime_airing', ico: 'sparkles', label: 'Airing Anime' },
  { id: 'anime_upcoming', ico: 'clock', label: 'Next Season' },
  { id: 'anime_trending', ico: 'arrowUp', label: 'Trending Anime' },
  { id: 'tv_popular', ico: 'tv', label: 'Popular TV' },
  { id: 'movies_trending', ico: 'film', label: 'Popular Movies' },
];

export async function renderDiscover(root) {
  root.innerHTML = `
    <div class="toolbar">
      <div class="pill-group" id="disc-tabs">
        ${TABS.map((t) => `<button class="pill ${activeTab === t.id ? 'active' : ''}" data-dt="${t.id}">${icon(t.ico, 13)} ${t.label}</button>`).join('')}
      </div>
      <div class="muted hide-mobile" style="font-size:12px">AniList · TVMaze · Configured Catalog</div>
    </div>
    <div id="disc-body">${loadingHTML('Loading recommendations…')}</div>
  `;

  root.querySelectorAll('[data-dt]').forEach((btn) => {
    btn.addEventListener('click', () => {
      activeTab = btn.dataset.dt;
      renderDiscover(root);
    });
  });

  const body = root.querySelector('#disc-body');
  let data;
  try {
    data = await api(`/api/discover/browse?tab=${encodeURIComponent(activeTab)}`);
  } catch (err) {
    body.innerHTML = `<div class="card empty">Failed to load Discover feed: ${esc(err.message)}</div>`;
    return;
  }

  if (activeTab === 'movies_trending') {
    const movies = data.movies || [];
    if (!movies.length) {
      body.innerHTML = `<div class="card empty">No trending movies returned.</div>`;
      return;
    }
    body.innerHTML = `<div class="movie-grid">${movies.map((m, idx) => `
      <div class="movie-card">
        ${m.poster_url ? `<img src="${esc(m.poster_url)}" alt="" loading="lazy" />` : `<div class="poster-fallback" style="border-radius:7px">${esc(m.title)}</div>`}
        <div class="movie-card-body">
          <div style="font-weight:600;line-height:1.28">${esc(m.title)} <span class="muted" style="font-weight:400">(${m.year})</span></div>
          <div style="font-size:12px;color:var(--amber);display:flex;align-items:center;gap:4px">
            ${icon('star', 12)} <span>${m.rating || '—'}</span> <span class="muted">· ${m.runtime || '?'}m</span>
          </div>
          <div style="display:flex;gap:6px;flex-wrap:wrap;margin-top:auto;padding-top:4px">
            ${(m.torrents || []).slice(0, 2).map((t, ti) => `
              <button class="btn btn-primary btn-sm" data-dm="${idx}" data-dt="${ti}" title="${esc(t.size_human)} · ${t.seeders} seeds">${icon('download', 13)} ${esc(t.quality)}</button>
            `).join('')}
            <button class="btn btn-secondary btn-sm" data-dtrack="${idx}">${icon('plus', 13)} Track</button>
          </div>
        </div>
      </div>
    `).join('')}</div>`;

    body.querySelectorAll('[data-dm]').forEach((b) => {
      b.addEventListener('click', async () => {
        const m = movies[Number(b.dataset.dm)];
        const t = m.torrents[Number(b.dataset.dt)];
        b.disabled = true;
        try {
          const g = await api('/api/grab', {
            method: 'POST',
            body: { url: t.download_url, movie_title: `${m.title} (${m.year})`, label: t.title },
          });
          b.innerHTML = `${icon('check', 13)} Sent`;
          toast(`Grabbed ${m.title} → ${g.download_dir}`, 'ok');
          window.dispatchEvent(new CustomEvent('flintarr:queue-changed'));
        } catch (err) {
          b.disabled = false;
          toast(err.message, 'err');
        }
      });
    });
    body.querySelectorAll('[data-dtrack]').forEach((b) => {
      b.addEventListener('click', async () => {
        const m = movies[Number(b.dataset.dtrack)];
        b.disabled = true;
        try {
          await api('/api/movies/wanted', {
            method: 'POST',
            body: { title: m.title, year: m.year, imdb_id: m.imdb_id, poster_url: m.poster_url, rating: m.rating },
          });
          b.innerHTML = `${icon('check', 13)} Tracked`;
          toast(`Added "${m.title}" to Wanted Movies`, 'ok');
        } catch (err) {
          b.disabled = false;
          toast(err.message, 'err');
        }
      });
    });
    return;
  }

  const items = data.items || [];
  if (!items.length) {
    body.innerHTML = `<div class="card empty">No items found for this tab.</div>`;
    return;
  }

  body.innerHTML = `<div class="poster-grid">${items.map((it, idx) => `
    <div class="poster-card" style="cursor:default">
      <div class="poster-wrap">
        ${it.poster_url ? `<img src="${esc(it.poster_url)}" alt="" loading="lazy" />` : `<div class="poster-fallback">${esc(it.title)}</div>`}
        <div class="poster-badges">
          <span class="tag tag-accent">${it.kind === 'shows' ? 'TV' : 'Anime'}</span>
          ${it.in_library ? `<span class="tag tag-downloaded">${icon('check', 11)} Library</span>` : ''}
        </div>
      </div>
      <div class="poster-body">
        <div class="poster-title" title="${esc(it.title)}">${esc(it.title)}</div>
        ${it.subtitle ? `<div class="poster-next">${esc(it.subtitle)}</div>` : ''}
        <div class="poster-sub">
          <span>${it.year || 'TBA'}${it.episodes ? ` · ${it.episodes} ep` : ''}</span>
        </div>
        <div style="margin-top:6px">
          ${it.in_library
            ? `<a class="btn btn-secondary btn-sm" style="width:100%" href="#/series/${encodeURIComponent(it.series_id)}">Open</a>`
            : `<button class="btn btn-primary btn-sm" style="width:100%" data-quick-add="${idx}">${icon('plus', 13)} Add</button>`}
        </div>
      </div>
    </div>
  `).join('')}</div>`;

  body.querySelectorAll('[data-quick-add]').forEach((btn) => {
    btn.addEventListener('click', async () => {
      const it = items[Number(btn.dataset.quickAdd)];
      btn.disabled = true;
      btn.textContent = 'Adding…';
      try {
        const resp = await api('/api/series', {
          method: 'POST',
          body: {
            title: it.title,
            kind: it.kind,
            monitored: true,
            monitor_preset: 'future',
            alternate_names: it.suggested_aliases || [],
            active_season: 1,
            anilist_id: it.anilist_id || 0,
            tvmaze_id: it.tvmaze_id || 0,
            imdb_id: it.imdb_id || '',
          },
        });
        btn.innerHTML = `${icon('check', 13)} Added`;
        toast(`Added "${it.title}" (${(it.suggested_aliases || []).length} aliases)`, 'ok');
        window.dispatchEvent(new CustomEvent('flintarr:queue-changed'));
        if (resp.series?.id) {
          btn.outerHTML = `<a class="btn btn-secondary btn-sm" style="width:100%" href="#/series/${encodeURIComponent(resp.series.id)}">Open</a>`;
        }
      } catch (err) {
        btn.disabled = false;
        btn.innerHTML = `${icon('plus', 13)} Add`;
        toast(`Add failed: ${err.message}`, 'err');
      }
    });
  });
}
