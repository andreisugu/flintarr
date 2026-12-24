import { api, esc, pad2, loadingHTML, fmtBytes, fmtRelative, openModal, closeModal, toast } from '../api.js';
import { icon } from '../icons.js';

let filter = 'all';
let sortBy = 'next';
let searchText = '';
let bulkMode = false;
let selectedIDs = new Set();

export async function renderSeries(root) {
  root.innerHTML = loadingHTML('Loading series library…');
  let data;
  try {
    data = await api('/api/series');
  } catch (err) {
    root.innerHTML = `<div class="card empty">Failed to load series: ${esc(err.message)}</div>`;
    return;
  }

  const all = data.series || [];
  const counts = {
    all: all.length,
    monitored: all.filter((s) => s.monitored).length,
    anime: all.filter((s) => s.kind === 'anime').length,
    shows: all.filter((s) => s.kind === 'shows').length,
    paused: all.filter((s) => !s.monitored).length,
    alerts: all.filter((s) => s.new_season_alert || s.ended_alert).length,
  };

  function renderBulkBar() {
    const bar = root.querySelector('#bulk-bar-slot');
    if (!bulkMode) {
      bar.innerHTML = '';
      return;
    }
    bar.innerHTML = `
      <div class="bulk-bar">
        <div style="font-size:13px"><strong>Season Pass</strong> · <span class="num">${selectedIDs.size} selected</span></div>
        <div class="toolbar-row">
          <button class="btn btn-secondary btn-sm" id="bk-all">All Visible</button>
          <button class="btn btn-secondary btn-sm" id="bk-none">Clear</button>
          <button class="btn btn-primary btn-sm" id="bk-resume" ${selectedIDs.size === 0 ? 'disabled' : ''}>${icon('play', 13)} Monitor</button>
          <button class="btn btn-secondary btn-sm" id="bk-pause" ${selectedIDs.size === 0 ? 'disabled' : ''}>${icon('pause', 13)} Pause</button>
          <select class="select" id="bk-qual" style="min-height:32px;padding:4px 8px;font-size:12.5px">
            <option value="">Quality…</option>
            <option value="1080p">1080p</option>
            <option value="720p-1080p">720p-1080p</option>
          </select>
          <button class="btn btn-ghost btn-sm" id="bk-exit">Done</button>
        </div>
      </div>
    `;
    bar.querySelector('#bk-exit').addEventListener('click', () => {
      bulkMode = false;
      selectedIDs.clear();
      root.querySelector('#btn-season-pass').classList.remove('active');
      draw();
    });
    bar.querySelector('#bk-none').addEventListener('click', () => { selectedIDs.clear(); draw(); });
    bar.querySelector('#bk-all').addEventListener('click', () => {
      root.querySelectorAll('[data-series-id]').forEach((c) => selectedIDs.add(c.dataset.seriesId));
      draw();
    });
    bar.querySelector('#bk-resume').addEventListener('click', () => applyBulk({ monitored: true }));
    bar.querySelector('#bk-pause').addEventListener('click', () => applyBulk({ monitored: false }));
    bar.querySelector('#bk-qual').addEventListener('change', (e) => {
      if (e.target.value) applyBulk({ quality: e.target.value });
    });
  }

  async function applyBulk(patch) {
    if (!selectedIDs.size) return;
    try {
      const resp = await api('/api/series/bulk', {
        method: 'POST',
        body: { ids: Array.from(selectedIDs), ...patch },
      });
      toast(`Updated ${resp.updated} series (FlexGet validated)`, 'ok');
      selectedIDs.clear();
      renderSeries(root);
    } catch (err) {
      toast(`Bulk update failed: ${err.message}`, 'err');
    }
  }

  function draw() {
    renderBulkBar();
    let list = all.filter((s) => {
      if (filter === 'monitored' && !s.monitored) return false;
      if (filter === 'anime' && s.kind !== 'anime') return false;
      if (filter === 'shows' && s.kind !== 'shows') return false;
      if (filter === 'paused' && s.monitored) return false;
      if (filter === 'alerts' && !(s.new_season_alert || s.ended_alert)) return false;
      if (searchText) {
        const hay = `${s.title} ${(s.alternate_names || []).join(' ')} ${(s.tags || []).join(' ')} ${s.folder}`.toLowerCase();
        if (!hay.includes(searchText.toLowerCase())) return false;
      }
      return true;
    });

    list.sort((a, b) => {
      if (sortBy === 'next') {
        const ta = a.next_episode?.air_time ? new Date(a.next_episode.air_time).getTime() : Infinity;
        const tb = b.next_episode?.air_time ? new Date(b.next_episode.air_time).getTime() : Infinity;
        if (ta !== tb) return ta - tb;
      } else if (sortBy === 'missing') {
        if (b.missing_count !== a.missing_count) return b.missing_count - a.missing_count;
      } else if (sortBy === 'size') {
        if (b.total_bytes !== a.total_bytes) return b.total_bytes - a.total_bytes;
      }
      return a.title.localeCompare(b.title);
    });

    const grid = root.querySelector('#series-grid');
    if (!list.length) {
      grid.innerHTML = `<div class="card empty" style="grid-column:1/-1">No shows match this filter.</div>`;
      return;
    }
    grid.innerHTML = list.map((s) => {
      const sel = bulkMode && selectedIDs.has(s.id);
      const alertText = s.new_season_alert
        ? `New S${pad2(s.new_season_alert.detected_season)}`
        : (s.ended_alert ? 'Ended' : '');
      const statusBadge = !s.monitored
        ? `<span class="tag tag-paused">Paused</span>`
        : s.meta_status === 'airing'
          ? `<span class="tag tag-downloaded">Airing</span>`
          : `<span class="tag tag-accent">${s.kind === 'shows' ? 'TV' : 'Anime'}</span>`;
      const nextStr = s.next_episode?.air_time
        ? `S${pad2(s.next_episode.season)}E${pad2(s.next_episode.number)} · ${fmtRelative(s.next_episode.air_time)}`
        : (s.season_count > 0 ? `${s.season_count} season${s.season_count === 1 ? '' : 's'}` : (s.begin ? `From ${esc(s.begin)}` : 'No schedule'));
      return `
        <div class="poster-card ${s.monitored ? '' : 'paused'} ${sel ? 'selected' : ''}" data-series-id="${esc(s.id)}">
          <div class="poster-wrap">
            ${s.poster_url
              ? `<img src="${esc(s.poster_url)}" alt="" loading="lazy" />`
              : `<div class="poster-fallback">${esc(s.title)}</div>`}
            <div class="poster-badges">
              ${statusBadge}
              ${s.missing_count > 0 ? `<span class="tag tag-missing">${s.missing_count} miss</span>` : ''}
            </div>
            ${bulkMode ? `<input type="checkbox" class="poster-check" ${sel ? 'checked' : ''} />` : ''}
            ${alertText && !bulkMode ? `<div class="poster-alert">${icon('alert', 12)} ${esc(alertText)}</div>` : ''}
          </div>
          <div class="poster-body">
            <div class="poster-title">${esc(s.title)}</div>
            <div class="poster-next">${esc(nextStr)}</div>
            <div class="poster-sub">
              <span>${s.on_disk_count} eps</span>
              <span>${fmtBytes(s.total_bytes)}</span>
            </div>
          </div>
        </div>
      `;
    }).join('');

    grid.querySelectorAll('[data-series-id]').forEach((card) => {
      card.addEventListener('click', () => {
        const id = card.dataset.seriesId;
        if (bulkMode) {
          if (selectedIDs.has(id)) selectedIDs.delete(id);
          else selectedIDs.add(id);
          draw();
          return;
        }
        window.location.hash = `#/series/${encodeURIComponent(id)}`;
      });
    });
  }

  root.innerHTML = `
    <div class="toolbar">
      <div class="pill-group" id="series-pills">
        <button class="pill ${filter === 'all' ? 'active' : ''}" data-f="all">All (${counts.all})</button>
        <button class="pill ${filter === 'monitored' ? 'active' : ''}" data-f="monitored">Active (${counts.monitored})</button>
        <button class="pill ${filter === 'anime' ? 'active' : ''}" data-f="anime">Anime (${counts.anime})</button>
        <button class="pill ${filter === 'shows' ? 'active' : ''}" data-f="shows">TV (${counts.shows})</button>
        <button class="pill ${filter === 'paused' ? 'active' : ''}" data-f="paused">Paused (${counts.paused})</button>
        ${counts.alerts > 0 ? `<button class="pill ${filter === 'alerts' ? 'active' : ''}" data-f="alerts">${icon('alert', 13)} Alerts (${counts.alerts})</button>` : ''}
      </div>
      <div class="series-controls">
        <input class="input" id="series-q" value="${esc(searchText)}" placeholder="Filter library…" />
        <select class="select" id="series-sort" aria-label="Sort series">
          <option value="next" ${sortBy === 'next' ? 'selected' : ''}>Next Airing</option>
          <option value="title" ${sortBy === 'title' ? 'selected' : ''}>Title A–Z</option>
          <option value="missing" ${sortBy === 'missing' ? 'selected' : ''}>Missing</option>
          <option value="size" ${sortBy === 'size' ? 'selected' : ''}>Disk Size</option>
        </select>
        <button class="pill ${bulkMode ? 'active' : ''}" id="btn-season-pass">${icon('checkSquare', 13)} Bulk</button>
      </div>
    </div>
    <div id="bulk-bar-slot"></div>
    <div id="series-grid" class="poster-grid"></div>
  `;

  root.querySelector('#btn-season-pass').addEventListener('click', (e) => {
    bulkMode = !bulkMode;
    if (!bulkMode) selectedIDs.clear();
    e.currentTarget.classList.toggle('active', bulkMode);
    draw();
  });
  root.querySelectorAll('#series-pills [data-f]').forEach((btn) => {
    btn.addEventListener('click', () => {
      filter = btn.dataset.f;
      root.querySelectorAll('#series-pills [data-f]').forEach((b) => b.classList.toggle('active', b === btn));
      draw();
    });
  });
  root.querySelector('#series-q').addEventListener('input', (e) => {
    searchText = e.target.value;
    draw();
  });
  root.querySelector('#series-sort').addEventListener('change', (e) => {
    sortBy = e.target.value;
    draw();
  });

  draw();
}

export function openAddShowModal(onAdded, initialKind = 'anime') {
  const allowedKinds = ['anime', 'shows', 'movie'];
  let kind = allowedKinds.includes(initialKind) ? initialKind : 'anime';
  let pickedMovie = null;

  const modal = openModal(`
    <div class="modal">
      <div class="modal-head">
        <h2>${icon('plus', 17)} <span id="add-modal-title">Add New Show</span></h2>
        <button class="btn btn-ghost btn-icon btn-sm" data-close-modal aria-label="Close">${icon('x', 16)}</button>
      </div>
      <div class="modal-body">
        <div class="pill-group" id="add-kind-pills" style="margin-bottom:10px">
          <button class="pill ${kind === 'anime' ? 'active' : ''}" data-k="anime">Anime (AniList)</button>
          <button class="pill ${kind === 'shows' ? 'active' : ''}" data-k="shows">TV Show (TVMaze)</button>
          <button class="pill ${kind === 'movie' ? 'active' : ''}" data-k="movie">Movie (IMDb &amp; AniList)</button>
        </div>
        <div style="display:flex;gap:8px;margin-bottom:10px">
          <input class="input" id="add-search" style="flex:1;min-width:0" placeholder="Search AniList or TVMaze…" />
          <button class="btn btn-primary" id="add-search-btn">${icon('search', 15)} Search</button>
        </div>
        <div id="add-discover-results"></div>
        <div id="add-form-box" class="card" style="margin-top:14px;margin-bottom:0;background:var(--surface-2)">
          <div id="add-form-title" style="font-weight:600;margin-bottom:10px;font-size:13.5px">Show Settings</div>
          <div class="form-grid">
            <div class="field">
              <label id="f-title-label">Title</label>
              <input class="input" id="f-title" placeholder="Show Title" />
            </div>
            <div class="field" data-series-only>
              <label>Folder on NAS</label>
              <input class="input" id="f-folder" placeholder="Auto from title" />
            </div>
            <div class="field" data-series-only>
              <label>Monitor (Sonarr Preset)</label>
              <select class="select" id="f-preset">
                <option value="future" selected>Future Episodes (recommended)</option>
                <option value="latest">Latest Season</option>
                <option value="all">All Seasons</option>
                <option value="none">None (unmonitored)</option>
              </select>
            </div>
            <div class="field" data-series-only>
              <label>Ignore Before (optional watermark)</label>
              <input class="input" id="f-begin" placeholder="e.g. S02E01" />
            </div>
            <div class="field" data-series-only>
              <label>Quality Override</label>
              <select class="select" id="f-quality">
                <option value="">Default (1080p anime / 720p-1080p TV)</option>
                <option value="1080p">1080p only</option>
                <option value="720p-1080p">720p-1080p</option>
                <option value="720p">720p only</option>
              </select>
            </div>
            <div class="field" data-series-only>
              <label>Preferred Release Group</label>
              <input class="input" id="f-group" placeholder="e.g. SubGroup" />
            </div>
            <div class="field full" data-series-only>
              <label>Alternate Names / Romaji Aliases (one per line)</label>
              <textarea class="textarea" id="f-aliases" placeholder="Auto-populated from AniList…"></textarea>
            </div>
            <div class="field" data-movie-only hidden>
              <label>Release Year</label>
              <input class="input" id="f-year" type="number" min="1888" max="2100" placeholder="e.g. 2024" />
            </div>
            <div class="field" data-movie-only hidden>
              <label>Minimum Availability</label>
              <select class="select" id="f-movie-min-avail">
                <option value="released" selected>Released</option>
                <option value="in_cinemas">In Cinemas</option>
                <option value="announced">Announced</option>
              </select>
            </div>
            <div class="field" data-movie-only hidden>
              <label>Release Date (optional)</label>
              <input class="input" id="f-movie-release-date" type="date" />
            </div>
            <div class="field" data-movie-only hidden>
              <label>Preferred Quality</label>
              <select class="select" id="f-movie-quality">
                <option value="1080p" selected>1080p</option>
                <option value="2160p">2160p (4K)</option>
                <option value="720p">720p</option>
                <option value="any">Any</option>
              </select>
            </div>
            <div class="field full" data-movie-only hidden>
              <label style="justify-content:flex-start;cursor:pointer">
                <span class="switch"><input type="checkbox" id="f-movie-grab" checked /><span class="switch-track"></span></span>
                <span>Search &amp; grab immediately</span>
              </label>
              <div class="muted" style="font-size:11.5px">Runs auto-grab right after adding the movie to Wanted.</div>
            </div>
          </div>
          <input type="hidden" id="f-anilist" value="0" />
          <input type="hidden" id="f-tvmaze" value="0" />
          <input type="hidden" id="f-imdb" value="" />
        </div>
      </div>
      <div class="modal-foot">
        <button class="btn btn-ghost" data-close-modal>Cancel</button>
        <button class="btn btn-primary" id="add-submit">${icon('check', 15)} Add & Validate</button>
      </div>
    </div>
  `);

  const qIn = modal.querySelector('#add-search');
  const resBox = modal.querySelector('#add-discover-results');
  const submitBtn = modal.querySelector('#add-submit');

  function applyKindUI() {
    const isMovie = kind === 'movie';
    modal.querySelectorAll('[data-series-only]').forEach((el) => {
      el.hidden = isMovie;
      el.style.display = isMovie ? 'none' : '';
    });
    modal.querySelectorAll('[data-movie-only]').forEach((el) => {
      el.hidden = !isMovie;
      el.style.display = isMovie ? '' : 'none';
    });
    modal.querySelector('#f-title-label').textContent = isMovie ? 'Movie Title' : 'Title';
    modal.querySelector('#f-title').placeholder = isMovie ? 'Movie Title' : 'Show Title';
    modal.querySelector('#add-form-title').textContent = isMovie ? 'Movie Settings' : 'Show Settings';
    qIn.placeholder = isMovie
      ? 'Search IMDb or AniList Movies…'
      : (kind === 'anime' ? 'Search AniList…' : 'Search TVMaze…');
    modal.querySelector('#add-modal-title').textContent = isMovie
      ? 'Add Movie'
      : (kind === 'shows' ? 'Add TV Show' : 'Add New Show');
    submitBtn.innerHTML = `${icon('check', 15)} ${isMovie ? 'Add Movie' : 'Add & Validate'}`;
  }

  applyKindUI();

  modal.querySelectorAll('#add-kind-pills [data-k]').forEach((b) => {
    b.addEventListener('click', () => {
      kind = b.dataset.k;
      pickedMovie = null;
      modal.querySelectorAll('#add-kind-pills [data-k]').forEach((x) => x.classList.toggle('active', x === b));
      resBox.innerHTML = '';
      applyKindUI();
    });
  });

  async function doDiscover() {
    const q = qIn.value.trim();
    if (!q) return;
    const loadingMsg = kind === 'movie'
      ? 'Searching IMDb & AniList Movies…'
      : `Searching ${kind === 'anime' ? 'AniList' : 'TVMaze'}…`;
    resBox.innerHTML = loadingHTML(loadingMsg);
    try {
      const data = await api(`/api/discover?kind=${encodeURIComponent(kind)}&q=${encodeURIComponent(q)}`);
      const items = data.results || [];
      if (!items.length) {
        resBox.innerHTML = `<div class="empty" style="padding:16px">No results found.</div>`;
        return;
      }
      resBox.innerHTML = `<div class="discover-list">${items.slice(0, 6).map((it, idx) => {
        const metaParts = [];
        if (it.rating) metaParts.push(`${icon('star', 11)} ${esc(it.rating)}`);
        if (it.status) metaParts.push(esc(it.status));
        if (it.episodes) metaParts.push(`${it.episodes} eps`);
        const badges = kind === 'movie'
          ? `${it.in_library ? `<span class="tag tag-downloaded">In Library</span>` : ''}${it.in_wanted ? `<span class="tag tag-accent">Tracked</span>` : ''}`
          : '';
        return `
        <div class="discover-item">
          ${it.poster_url ? `<img src="${esc(it.poster_url)}" alt="" />` : `<div class="mini-poster-fallback" style="width:48px;height:70px">${esc(it.title)}</div>`}
          <div style="min-width:0">
            <div style="font-weight:600" class="trunc">${esc(it.title)} ${it.year ? `<span class="muted" style="font-weight:400">(${it.year})</span>` : ''}</div>
            ${it.subtitle ? `<div style="font-size:12px;color:var(--accent)" class="trunc">${esc(it.subtitle)}</div>` : ''}
            <div style="font-size:11.5px;color:var(--muted);margin-top:2px;display:flex;align-items:center;gap:4px;flex-wrap:wrap">${metaParts.join(' · ')}</div>
            ${badges ? `<div style="display:flex;gap:5px;flex-wrap:wrap;margin-top:4px">${badges}</div>` : ''}
          </div>
          <button class="btn btn-secondary btn-sm" data-pick="${idx}">Select</button>
        </div>
      `;
      }).join('')}</div>`;
      resBox.querySelectorAll('[data-pick]').forEach((btn) => {
        btn.addEventListener('click', () => {
          const it = items[Number(btn.dataset.pick)];
          modal.querySelector('#f-title').value = it.title || '';
          modal.querySelector('#f-folder').value = (it.title || '').replaceAll(':', ' -');
          modal.querySelector('#f-aliases').value = (it.suggested_aliases || []).join('\n');
          modal.querySelector('#f-anilist').value = String(it.anilist_id || 0);
          modal.querySelector('#f-tvmaze').value = String(it.tvmaze_id || 0);
          modal.querySelector('#f-imdb').value = it.imdb_id || '';
          if (kind === 'movie') {
            pickedMovie = it;
            const yearIn = modal.querySelector('#f-year');
            if (yearIn) yearIn.value = it.year ? String(it.year) : '';
            toast(`Selected "${it.title}"${it.year ? ` (${it.year})` : ''}`, 'ok');
          } else {
            pickedMovie = null;
            toast(`Selected "${it.title}" (${(it.suggested_aliases || []).length} aliases)`, 'ok');
          }
        });
      });
    } catch (err) {
      resBox.innerHTML = `<div class="empty" style="padding:16px">Search failed: ${esc(err.message)}</div>`;
    }
  }

  modal.querySelector('#add-search-btn').addEventListener('click', doDiscover);
  qIn.addEventListener('keydown', (e) => { if (e.key === 'Enter') doDiscover(); });

  submitBtn.addEventListener('click', async (e) => {
    const title = modal.querySelector('#f-title').value.trim();
    if (!title) {
      return toast(kind === 'movie' ? 'Enter or select a movie title first' : 'Enter or select a show title first', 'err');
    }
    const btn = e.currentTarget;
    btn.disabled = true;
    btn.textContent = kind === 'movie' ? 'Adding…' : 'Validating…';
    try {
      if (kind === 'movie') {
        const year = Number(modal.querySelector('#f-year').value) || 0;
        const picked = pickedMovie && pickedMovie.title === title ? pickedMovie : null;
        const body = {
          title,
          year: year || Number(picked?.year) || 0,
          imdb_id: picked?.imdb_id || modal.querySelector('#f-imdb').value.trim(),
          anilist_id: Number(picked?.anilist_id || modal.querySelector('#f-anilist').value) || 0,
          poster_url: picked?.poster_url || '',
          rating: picked?.rating ?? null,
          overview: picked?.overview || '',
          quality: modal.querySelector('#f-movie-quality').value,
          monitored: true,
          min_availability: modal.querySelector('#f-movie-min-avail').value || 'released',
          release_date: modal.querySelector('#f-movie-release-date').value || '',
          auto_grab_now: modal.querySelector('#f-movie-grab').checked,
        };
        const resp = await api('/api/library/movie', { method: 'POST', body });
        if (resp?.grabbed) {
          const indexer = resp.grabbed.indexer || 'indexer';
          toast(`Added & grabbed "${title}" → ${indexer}`, 'ok');
          window.dispatchEvent(new CustomEvent('flintarr:queue-changed'));
        } else if (resp?.grab_error) {
          toast(`Added "${title}" to Movie Library (auto-grab: ${resp.grab_error})`, 'info');
        } else {
          toast(`Added "${title}" to Movie Library`, 'ok');
        }
        closeModal();
        if (onAdded) onAdded(resp?.item || resp?.movie);
        return;
      }
      const aliases = modal.querySelector('#f-aliases').value
        .split(/[\n,]/)
        .map((s) => s.trim())
        .filter(Boolean);
      const resp = await api('/api/series', {
        method: 'POST',
        body: {
          title,
          kind,
          monitored: true,
          monitor_preset: modal.querySelector('#f-preset').value,
          folder: modal.querySelector('#f-folder').value.trim(),
          begin: modal.querySelector('#f-begin').value.trim(),
          quality: modal.querySelector('#f-quality').value,
          from_group: modal.querySelector('#f-group').value.trim(),
          alternate_names: aliases,
          anilist_id: Number(modal.querySelector('#f-anilist').value) || 0,
          tvmaze_id: Number(modal.querySelector('#f-tvmaze').value) || 0,
          imdb_id: modal.querySelector('#f-imdb').value.trim(),
        },
      });
      toast(`Added "${title}" (FlexGet check passed)`, 'ok');
      closeModal();
      if (onAdded) onAdded(resp.series);
    } catch (err) {
      btn.disabled = false;
      btn.innerHTML = `${icon('check', 15)} ${kind === 'movie' ? 'Add Movie' : 'Add & Validate'}`;
      toast(`Add failed: ${err.message}`, 'err');
    }
  });
}
