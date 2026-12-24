import { api, esc, loadingHTML, fmtBytes, toast } from '../api.js';
import { icon } from '../icons.js';
import { openSearchModal } from './search_modal.js';
import { openAddShowModal } from './series.js';

let filter = 'all';
let sortBy = 'title';
let searchText = '';
let bulkMode = false;
let selectedIDs = new Set();

const STATUS_META = {
  on_disk: ['On Disk', 'tag-downloaded'],
  downloading: ['Downloading', 'tag-downloading'],
  missing: ['Missing', 'tag-missing'],
  upcoming: ['Upcoming', 'tag-unaired'],
};

function statusFor(m) {
  if (STATUS_META[m.status]) return STATUS_META[m.status];
  if (m.on_disk) return STATUS_META.on_disk;
  return STATUS_META.missing;
}

export async function renderMovies(root) {
  root.innerHTML = loadingHTML('Loading movie library…');
  let data;
  try {
    data = await api('/api/library/movie');
  } catch (err) {
    root.innerHTML = `<div class="card empty">Failed to load movie library: ${esc(err.message)}</div>`;
    return;
  }

  const all = data.items || [];
  const untracked = data.untracked_disk || [];
  const counts = {
    all: all.length,
    monitored: all.filter((m) => m.monitored).length,
    missing: all.filter((m) => m.status === 'missing').length,
    cutoff: all.filter((m) => m.cutoff_unmet).length,
    on_disk: all.filter((m) => m.on_disk || m.status === 'on_disk').length,
    upcoming: all.filter((m) => m.status === 'upcoming').length,
  };

  function renderBulkBar() {
    const bar = root.querySelector('#mv-bulk-slot');
    if (!bulkMode) {
      bar.innerHTML = '';
      return;
    }
    bar.innerHTML = `
      <div class="bulk-bar">
        <div style="font-size:13px"><strong>Bulk Edit</strong> · <span class="num">${selectedIDs.size} selected</span></div>
        <div class="toolbar-row">
          <button class="btn btn-secondary btn-sm" id="mv-bk-all">All Visible</button>
          <button class="btn btn-secondary btn-sm" id="mv-bk-none">Clear</button>
          <button class="btn btn-primary btn-sm" id="mv-bk-monitor" ${selectedIDs.size === 0 ? 'disabled' : ''}>${icon('bell', 13)} Monitor</button>
          <button class="btn btn-secondary btn-sm" id="mv-bk-pause" ${selectedIDs.size === 0 ? 'disabled' : ''}>${icon('bellOff', 13)} Pause</button>
          <select class="select" id="mv-bk-quality" style="min-height:32px;padding:4px 8px;font-size:12.5px" aria-label="Set quality">
            <option value="">Quality…</option>
            <option value="2160p">2160p</option>
            <option value="1080p">1080p</option>
            <option value="720p-1080p">720p-1080p</option>
            <option value="720p">720p</option>
            <option value="any">Any</option>
          </select>
          <select class="select" id="mv-bk-avail" style="min-height:32px;padding:4px 8px;font-size:12.5px" aria-label="Set minimum availability">
            <option value="">Min Availability…</option>
            <option value="released">Released</option>
            <option value="in_cinemas">In Cinemas</option>
            <option value="announced">Announced</option>
          </select>
          <button class="btn btn-ghost btn-sm" id="mv-bk-exit">Done</button>
        </div>
      </div>
    `;
    bar.querySelector('#mv-bk-exit').addEventListener('click', () => {
      bulkMode = false;
      selectedIDs.clear();
      root.querySelector('#mv-bulk-btn').classList.remove('active');
      draw();
    });
    bar.querySelector('#mv-bk-none').addEventListener('click', () => { selectedIDs.clear(); draw(); });
    bar.querySelector('#mv-bk-all').addEventListener('click', () => {
      root.querySelectorAll('[data-movie-id]').forEach((c) => selectedIDs.add(c.dataset.movieId));
      draw();
    });
    bar.querySelector('#mv-bk-monitor').addEventListener('click', () => applyBulk({ monitored: true }));
    bar.querySelector('#mv-bk-pause').addEventListener('click', () => applyBulk({ monitored: false }));
    bar.querySelector('#mv-bk-quality').addEventListener('change', (e) => {
      if (e.target.value) applyBulk({ quality: e.target.value });
    });
    bar.querySelector('#mv-bk-avail').addEventListener('change', (e) => {
      if (e.target.value) applyBulk({ min_availability: e.target.value });
    });
  }

  async function applyBulk(patch) {
    if (!selectedIDs.size) return;
    const ids = Array.from(selectedIDs);
    try {
      const resp = await api('/api/library/movie/bulk', {
        method: 'POST',
        body: { ids, ...patch },
      });
      const updated = Number(resp?.updated ?? ids.length);
      toast(`Updated ${updated} movie${updated === 1 ? '' : 's'}`, 'ok');
      selectedIDs.clear();
      await renderMovies(root);
    } catch (err) {
      toast(`Bulk update failed: ${err.message}`, 'err');
    }
  }

  function draw() {
    renderBulkBar();
    let list = all.filter((m) => {
      if (filter === 'monitored' && !m.monitored) return false;
      if (filter === 'missing' && m.status !== 'missing') return false;
      if (filter === 'cutoff' && !m.cutoff_unmet) return false;
      if (filter === 'on_disk' && !(m.on_disk || m.status === 'on_disk')) return false;
      if (filter === 'upcoming' && m.status !== 'upcoming') return false;
      if (searchText) {
        const hay = `${m.title} ${m.year || ''} ${m.folder || ''} ${(m.tags || []).join(' ')}`.toLowerCase();
        if (!hay.includes(searchText.toLowerCase())) return false;
      }
      return true;
    });

    const statusRank = { on_disk: 0, downloading: 1, missing: 2, upcoming: 3 };
    list.sort((a, b) => {
      if (sortBy === 'year') {
        if ((b.year || 0) !== (a.year || 0)) return (b.year || 0) - (a.year || 0);
      } else if (sortBy === 'size') {
        if ((b.total_bytes || 0) !== (a.total_bytes || 0)) return (b.total_bytes || 0) - (a.total_bytes || 0);
      } else if (sortBy === 'added') {
        const ta = a.added_at ? new Date(a.added_at).getTime() : 0;
        const tb = b.added_at ? new Date(b.added_at).getTime() : 0;
        if (tb !== ta) return tb - ta;
      } else if (sortBy === 'status') {
        const ra = statusRank[a.status] ?? 9;
        const rb = statusRank[b.status] ?? 9;
        if (ra !== rb) return ra - rb;
      }
      return (a.title || '').localeCompare(b.title || '');
    });

    const grid = root.querySelector('#mv-grid');
    if (!list.length) {
      grid.innerHTML = `<div class="card empty" style="grid-column:1/-1">No movies match this filter. Use <strong>+ Add Movie</strong> or the quick search above.</div>`;
      return;
    }
    grid.innerHTML = list.map((m) => {
      const sel = bulkMode && selectedIDs.has(m.id);
      const [stLabel, stClass] = statusFor(m);
      const qualityLabel = m.quality_title || m.quality || '';
      const rating = m.rating ? `<span style="color:var(--amber);display:inline-flex;align-items:center;gap:3px">${icon('star', 11)} ${esc(m.rating)}</span>` : '';
      const subParts = [m.year ? esc(m.year) : '', rating].filter(Boolean).join(' · ');
      return `
        <div class="poster-card ${m.monitored ? '' : 'paused'} ${sel ? 'selected' : ''}" data-movie-id="${esc(m.id)}">
          <div class="poster-wrap">
            ${m.poster_url
              ? `<img src="${esc(m.poster_url)}" alt="" loading="lazy" />`
              : `<div class="poster-fallback">${esc(m.title)}</div>`}
            <div class="poster-badges">
              <span style="display:inline-flex;gap:4px;flex-wrap:wrap">
                <span class="tag ${stClass}">${esc(stLabel)}</span>
                ${m.cutoff_unmet ? `<span class="tag tag-unaired">Cutoff</span>` : ''}
              </span>
              ${qualityLabel ? `<span class="tag tag-accent" title="${esc(qualityLabel)}">${esc(qualityLabel)}</span>` : ''}
            </div>
            ${bulkMode ? `<input type="checkbox" class="poster-check" ${sel ? 'checked' : ''} aria-label="Select ${esc(m.title)}" />` : ''}
          </div>
          <div class="poster-body">
            <div class="poster-title">${esc(m.title)}</div>
            <div class="poster-next">${subParts || '&nbsp;'}</div>
            <div class="poster-sub">
              <span>${fmtBytes(m.total_bytes)}</span>
              <span>${m.files?.length ? `${m.files.length} file${m.files.length === 1 ? '' : 's'}` : (m.status === 'downloading' ? 'Downloading' : '—')}</span>
            </div>
          </div>
        </div>
      `;
    }).join('');

    grid.querySelectorAll('[data-movie-id]').forEach((card) => {
      card.addEventListener('click', () => {
        const id = card.dataset.movieId;
        if (bulkMode) {
          if (selectedIDs.has(id)) selectedIDs.delete(id);
          else selectedIDs.add(id);
          draw();
          return;
        }
        window.location.hash = `#/movies/${encodeURIComponent(id)}`;
      });
    });
  }

  const untrackedPreview = untracked.slice(0, 3)
    .map((u) => esc(u.title ? `${u.title}${u.year ? ` (${u.year})` : ''}` : u.folder))
    .join(', ');

  root.innerHTML = `
    ${untracked.length > 0 ? `
      <div class="alert-banner" id="mv-import-banner">
        <div class="alert-banner-msg">
          <span style="color:var(--amber);margin-top:2px">${icon('hardDrive', 16)}</span>
          <div>Found <strong>${untracked.length}</strong> untracked movie${untracked.length === 1 ? '' : 's'} on disk${untrackedPreview ? ` (${untrackedPreview}${untracked.length > 3 ? ', …' : ''})` : ''}. Import into Flintarr to manage, upgrade, and monitor them?</div>
        </div>
        <button class="btn btn-primary btn-sm" id="mv-import-btn">${icon('download', 14)} Import into Flintarr</button>
      </div>
    ` : ''}

    <div class="toolbar">
      <div class="pill-group" id="mv-pills">
        <button class="pill ${filter === 'all' ? 'active' : ''}" data-f="all">All (${counts.all})</button>
        <button class="pill ${filter === 'monitored' ? 'active' : ''}" data-f="monitored">Monitored (${counts.monitored})</button>
        <button class="pill ${filter === 'missing' ? 'active' : ''}" data-f="missing">Missing (${counts.missing})</button>
        <button class="pill ${filter === 'cutoff' ? 'active' : ''}" data-f="cutoff">Cutoff Unmet (${counts.cutoff})</button>
        <button class="pill ${filter === 'on_disk' ? 'active' : ''}" data-f="on_disk">On Disk (${counts.on_disk})</button>
        <button class="pill ${filter === 'upcoming' ? 'active' : ''}" data-f="upcoming">Upcoming (${counts.upcoming})</button>
      </div>
      <div class="series-controls">
        <input class="input" id="mv-filter-q" value="${esc(searchText)}" placeholder="Filter movies…" />
        <select class="select" id="mv-sort" aria-label="Sort movies">
          <option value="title" ${sortBy === 'title' ? 'selected' : ''}>Title</option>
          <option value="year" ${sortBy === 'year' ? 'selected' : ''}>Year</option>
          <option value="size" ${sortBy === 'size' ? 'selected' : ''}>Size</option>
          <option value="added" ${sortBy === 'added' ? 'selected' : ''}>Added</option>
          <option value="status" ${sortBy === 'status' ? 'selected' : ''}>Status</option>
        </select>
        <button class="btn btn-secondary btn-sm" id="mv-autograb-all">${icon('zap', 13)} <span class="hide-mobile">Auto-Grab Wanted</span><span class="show-mobile-only">Auto-Grab</span></button>
        <button class="btn btn-primary btn-sm" id="mv-add-movie">${icon('plus', 13)} Add Movie</button>
        <button class="pill ${bulkMode ? 'active' : ''}" id="mv-bulk-btn">${icon('checkSquare', 13)} Bulk Edit</button>
      </div>
    </div>
    <div id="mv-bulk-slot"></div>

    <details class="card" id="mv-quick-card">
      <summary style="cursor:pointer;font-weight:600;font-size:13.5px;display:flex;align-items:center;gap:7px;user-select:none">
        ${icon('search', 15)} Quick Search &amp; Direct Grab
        <span class="muted" style="font-weight:400;font-size:12px">Configured Indexers · Magnet</span>
      </summary>
      <div style="margin-top:12px">
        <div style="display:flex;gap:8px;margin-bottom:10px;flex-wrap:wrap">
          <input class="input" id="mv-q" style="flex:1;min-width:180px" placeholder="Search movie title…" />
          <button class="btn btn-primary" id="mv-search-cat">${icon('search', 15)} Search</button>
          <button class="btn btn-secondary" id="mv-search-multi">${icon('layers', 14)} Multi-Indexer</button>
        </div>
        <div id="mv-results"></div>
        <details style="margin-top:12px;padding-top:10px;border-top:1px solid var(--border)">
          <summary style="cursor:pointer;font-size:12.5px;color:var(--muted);font-weight:600;user-select:none">Direct Magnet / .torrent Grab</summary>
          <div class="form-grid" style="margin-top:10px">
            <input class="input" id="mv-title" placeholder="Folder Title (Year)" />
            <input class="input" id="mv-magnet" placeholder="magnet:? or .torrent URL…" />
          </div>
          <div style="margin-top:8px;display:flex;justify-content:flex-end">
            <button class="btn btn-secondary btn-sm" id="mv-grab-magnet">${icon('download', 13)} Send to Downloader</button>
          </div>
        </details>
      </div>
    </details>

    <div id="mv-grid" class="poster-grid"></div>
  `;

  const qInput = root.querySelector('#mv-q');
  const resBox = root.querySelector('#mv-results');

  async function doQuickSearch() {
    const q = qInput.value.trim();
    if (!q) return;
    resBox.innerHTML = loadingHTML('Searching configured movie indexers…');
    try {
      const resp = await api(`/api/movies/search?q=${encodeURIComponent(q)}`);
      const catalog = resp.catalog_movies || [];
      const rels = resp.releases || [];
      let html = '';
      if (catalog.length) {
        html += `<div class="movie-grid" style="margin-bottom:8px">${catalog.slice(0, 6).map((m, i) => `
          <div class="movie-card" style="background:var(--surface-2)">
            ${m.poster_url ? `<img src="${esc(m.poster_url)}" alt="" />` : `<div class="poster-fallback" style="border-radius:7px">${esc(m.title)}</div>`}
            <div class="movie-card-body">
              <div style="font-weight:600;line-height:1.28">${esc(m.title)} <span class="muted" style="font-weight:400">(${esc(m.year || '')})</span></div>
              <div style="font-size:12px;color:var(--amber);display:flex;align-items:center;gap:4px">${icon('star', 12)} ${esc(m.rating || '—')} <span class="muted">· ${esc(m.runtime || '?')}m</span></div>
              <div style="display:flex;gap:5px;flex-wrap:wrap;margin-top:auto;padding-top:4px">
                ${(m.torrents || []).slice(0, 3).map((t, ti) => `
                  <button class="btn btn-primary btn-sm" data-cat-m="${i}" data-cat-t="${ti}" title="${esc(t.size_human)} · ${t.seeders} seeds">${icon('download', 12)} ${esc(t.quality || 'DL')}</button>
                `).join('')}
                <button class="btn btn-ghost btn-sm" data-cat-track="${i}">${icon('plus', 12)} Add</button>
              </div>
            </div>
          </div>
        `).join('')}</div>`;
      }
      if (!catalog.length && rels.length) {
        html += `<div class="muted" style="margin-bottom:8px;font-size:12px">Top ${Math.min(8, rels.length)} multi-indexer hits:</div>`;
        html += `<div class="item-list">${rels.slice(0, 8).map((r, ri) => `
          <div class="item-card" style="background:var(--surface-2)">
            <div class="item-card-info">
              <div class="item-card-title" style="font-size:13px">${esc(r.title)}</div>
              <div class="item-card-meta num">${esc(r.indexer)} · ${esc(r.size_human)} · ${r.seeders} seeds</div>
            </div>
            <div class="item-card-actions">
              <button class="btn btn-primary btn-sm" data-rel-grab="${ri}">${icon('download', 13)} Grab</button>
            </div>
          </div>
        `).join('')}</div>`;
      }
      if (!catalog.length && !rels.length) {
        html = `<div class="empty" style="padding:14px">No movie results found for "${esc(q)}". Configure indexers in Settings → Indexers or via --indexers.</div>`;
      }
      resBox.innerHTML = html;

      resBox.querySelectorAll('[data-cat-m]').forEach((b) => {
        b.addEventListener('click', async () => {
          const m = catalog[Number(b.dataset.catM)];
          const t = m.torrents[Number(b.dataset.catT)];
          b.disabled = true;
          try {
            const g = await api('/api/grab', {
              method: 'POST',
              body: { url: t.download_url, movie_title: `${m.title} (${m.year})`, label: t.title },
            });
            b.innerHTML = `${icon('check', 12)} Sent`;
            toast(`Grabbed ${m.title} → ${g.download_dir}`, 'ok');
            window.dispatchEvent(new CustomEvent('flintarr:queue-changed'));
          } catch (err) {
            b.disabled = false;
            toast(err.message, 'err');
          }
        });
      });

      resBox.querySelectorAll('[data-cat-track]').forEach((b) => {
        b.addEventListener('click', async () => {
          const m = catalog[Number(b.dataset.catTrack)];
          b.disabled = true;
          try {
            await api('/api/library/movie', {
              method: 'POST',
              body: {
                title: m.title,
                year: m.year || 0,
                imdb_id: m.imdb_id || '',
                poster_url: m.poster_url || '',
                overview: m.overview || '',
                rating: m.rating ?? null,
                quality: '1080p',
                monitored: true,
                min_availability: 'released',
                auto_grab_now: false,
              },
            });
            toast(`Added "${m.title}" to Movie Library`, 'ok');
            await renderMovies(root);
          } catch (err) {
            b.disabled = false;
            toast(err.message, 'err');
          }
        });
      });

      resBox.querySelectorAll('[data-rel-grab]').forEach((b) => {
        b.addEventListener('click', async () => {
          const r = rels[Number(b.dataset.relGrab)];
          b.disabled = true;
          try {
            const g = await api('/api/grab', {
              method: 'POST',
              body: { url: r.download_url, movie_title: q, label: r.title },
            });
            b.innerHTML = `${icon('check', 13)} Sent`;
            toast(`Grabbed → ${g.download_dir}`, 'ok');
            window.dispatchEvent(new CustomEvent('flintarr:queue-changed'));
          } catch (err) {
            b.disabled = false;
            toast(err.message, 'err');
          }
        });
      });
    } catch (err) {
      resBox.innerHTML = `<div class="empty" style="padding:14px">Search error: ${esc(err.message)}</div>`;
    }
  }

  root.querySelector('#mv-search-cat').addEventListener('click', doQuickSearch);
  qInput.addEventListener('keydown', (e) => { if (e.key === 'Enter') doQuickSearch(); });
  root.querySelector('#mv-search-multi').addEventListener('click', () => {
    const title = qInput.value.trim() || 'Movie';
    openSearchModal({ title: `Movie: ${title}`, query: title, kind: 'movie', movieTitle: title });
  });

  root.querySelector('#mv-grab-magnet').addEventListener('click', async (e) => {
    const title = root.querySelector('#mv-title').value.trim();
    const url = root.querySelector('#mv-magnet').value.trim();
    if (!title || !url) return toast('Enter both a Movie Title and Magnet/.torrent URL', 'err');
    const btn = e.currentTarget;
    btn.disabled = true;
    try {
      const resp = await api('/api/grab', { method: 'POST', body: { url, movie_title: title, label: title } });
      toast(`Movie sent to Transmission → ${resp.download_dir}`, 'ok');
      root.querySelector('#mv-magnet').value = '';
      window.dispatchEvent(new CustomEvent('flintarr:queue-changed'));
    } catch (err) {
      toast(err.message, 'err');
    } finally {
      btn.disabled = false;
    }
  });

  const importBtn = root.querySelector('#mv-import-btn');
  if (importBtn) {
    importBtn.addEventListener('click', async () => {
      importBtn.disabled = true;
      importBtn.textContent = 'Importing…';
      try {
        const resp = await api('/api/library/movie/import', { method: 'POST' });
        const n = Number(resp?.imported ?? (resp?.items || []).length);
        toast(`Imported ${n} movie${n === 1 ? '' : 's'} into Flintarr`, 'ok');
        await renderMovies(root);
      } catch (err) {
        importBtn.disabled = false;
        importBtn.innerHTML = `${icon('download', 14)} Import into Flintarr`;
        toast(`Import failed: ${err.message}`, 'err');
      }
    });
  }

  root.querySelector('#mv-add-movie').addEventListener('click', () => {
    openAddShowModal(() => renderMovies(root), 'movie');
  });

  root.querySelector('#mv-autograb-all').addEventListener('click', async (e) => {
    const btn = e.currentTarget;
    const origHTML = btn.innerHTML;
    btn.disabled = true;
    btn.textContent = 'Grabbing…';
    try {
      const resp = await api('/api/library/movie/grab-all', { method: 'POST' });
      const grabbedCount = Array.isArray(resp.grabbed) ? resp.grabbed.length : Number(resp.grabbed || 0);
      const checked = Number(resp.checked || 0);
      const errList = Array.isArray(resp.errors) ? resp.errors : [];
      let msg = `Auto-grab: ${grabbedCount} grabbed / ${checked} checked`;
      if (errList.length) msg += ` · ${errList.length} error${errList.length === 1 ? '' : 's'}`;
      toast(msg, grabbedCount > 0 ? 'ok' : (errList.length ? 'err' : 'info'));
      if (grabbedCount > 0) window.dispatchEvent(new CustomEvent('flintarr:queue-changed'));
      await renderMovies(root);
    } catch (err) {
      btn.disabled = false;
      btn.innerHTML = origHTML;
      toast(`Auto-grab failed: ${err.message}`, 'err');
    }
  });

  root.querySelector('#mv-bulk-btn').addEventListener('click', (e) => {
    bulkMode = !bulkMode;
    if (!bulkMode) selectedIDs.clear();
    e.currentTarget.classList.toggle('active', bulkMode);
    draw();
  });

  root.querySelectorAll('#mv-pills [data-f]').forEach((btn) => {
    btn.addEventListener('click', () => {
      filter = btn.dataset.f;
      root.querySelectorAll('#mv-pills [data-f]').forEach((b) => b.classList.toggle('active', b === btn));
      draw();
    });
  });
  root.querySelector('#mv-filter-q').addEventListener('input', (e) => {
    searchText = e.target.value;
    draw();
  });
  root.querySelector('#mv-sort').addEventListener('change', (e) => {
    sortBy = e.target.value;
    draw();
  });

  draw();
}
