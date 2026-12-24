import { api, esc, pad2, loadingHTML, toast } from '../api.js';
import { icon } from '../icons.js';
import { openSearchModal } from './search_modal.js';

let subTab = 'missing'; // 'missing' | 'cutoff' | 'blocklist'

function movieImdb(item) {
  return (item.external_ids && item.external_ids.imdb) || item.imdb_id || '';
}

function movieFolder(item) {
  return item.folder || (item.year ? `${item.title} (${item.year})` : (item.title || ''));
}

function moviePoster(item, cls = 'mini-poster') {
  return item.poster_url
    ? `<img class="${cls}" src="${esc(item.poster_url)}" alt="" loading="lazy" />`
    : `<div class="mini-poster-fallback">${esc(item.title || 'Movie')}</div>`;
}

export async function renderWanted(root) {
  root.innerHTML = loadingHTML('Loading Wanted & Blocklist…');
  let wantedData, blkData;
  try {
    [wantedData, blkData] = await Promise.all([api('/api/wanted'), api('/api/blocklist')]);
  } catch (err) {
    root.innerHTML = `<div class="card empty">Failed to load Wanted: ${esc(err.message)}</div>`;
    return;
  }

  const missing = wantedData.missing || [];
  const cutoff = wantedData.cutoff_unmet || [];
  const missingMovies = wantedData.missing_items || [];
  const cutoffMovies = wantedData.cutoff_items || [];
  const blocklist = blkData.blocklist || [];

  const missingTotal = missing.length + missingMovies.length;
  const cutoffTotal = cutoff.length + cutoffMovies.length;

  function draw() {
    root.innerHTML = `
      <div class="toolbar">
        <div class="pill-group" id="wanted-tabs">
          <button class="pill ${subTab === 'missing' ? 'active' : ''}" data-wt="missing">${icon('target', 13)} Missing (${missingTotal})</button>
          <button class="pill ${subTab === 'cutoff' ? 'active' : ''}" data-wt="cutoff">${icon('arrowUp', 13)} Upgrades (${cutoffTotal})</button>
          <button class="pill ${subTab === 'blocklist' ? 'active' : ''}" data-wt="blocklist">${icon('ban', 13)} Blocklist (${blocklist.length})</button>
        </div>
        <button class="btn btn-secondary btn-sm" id="wt-refresh">${icon('refresh', 13)} Refresh</button>
      </div>
      <div id="wanted-body"></div>
    `;

    root.querySelectorAll('[data-wt]').forEach((b) => {
      b.addEventListener('click', () => {
        subTab = b.dataset.wt;
        draw();
      });
    });
    root.querySelector('#wt-refresh').addEventListener('click', () => renderWanted(root));

    const body = root.querySelector('#wanted-body');

    if (subTab === 'missing') {
      if (!missing.length && !missingMovies.length) {
        body.innerHTML = `<div class="card empty">All caught up — zero missing monitored episodes or movies.</div>`;
        return;
      }
      let html = '';
      if (missingMovies.length) {
        html += `
          <div class="muted" style="font-size:12px;font-weight:600;margin:0 0 6px;display:flex;align-items:center;gap:6px">${icon('film', 13)} Movies (${missingMovies.length})</div>
          <div class="item-list" style="margin-bottom:14px">
            ${missingMovies.map((mi, idx) => `
              <div class="item-card">
                <div class="item-card-main">
                  ${moviePoster(mi)}
                  <div class="item-card-info">
                    <div class="item-card-title">
                      <a href="#/movies/${encodeURIComponent(mi.id)}" style="color:var(--accent)">${esc(mi.title)}</a>
                      ${mi.year ? `<span class="mono muted" style="margin-left:6px;font-weight:400">(${esc(mi.year)})</span>` : ''}
                    </div>
                    <div class="item-card-meta">
                      <span class="tag tag-missing mono">Movie</span>
                      ${mi.quality_title || mi.quality ? `<span class="tag tag-accent">${esc(mi.quality_title || mi.quality)}</span>` : ''}
                      ${mi.release_date ? `<span class="mono">${esc(mi.release_date)}</span>` : ''}
                    </div>
                    ${mi.folder ? `<div class="ep-file mono">${esc(mi.folder)}</div>` : ''}
                  </div>
                </div>
                <div class="item-card-actions">
                  <button class="btn btn-primary btn-sm" data-auto-mov-miss="${idx}" title="Auto-grab top scored release">${icon('zap', 13)} Auto</button>
                  <button class="btn btn-secondary btn-sm" data-pick-mov-miss="${idx}">${icon('search', 13)} Pick</button>
                </div>
              </div>
            `).join('')}
          </div>
        `;
      }
      if (missing.length) {
        html += `
          ${missingMovies.length ? `<div class="muted" style="font-size:12px;font-weight:600;margin:0 0 6px;display:flex;align-items:center;gap:6px">${icon('tv', 13)} Episodes (${missing.length})</div>` : ''}
          <div class="item-list">
            ${missing.map((m, idx) => `
              <div class="item-card">
                <div class="item-card-main">
                  ${m.poster_url
                    ? `<img class="mini-poster" src="${esc(m.poster_url)}" alt="" loading="lazy" />`
                    : `<div class="mini-poster-fallback">${esc(m.series_title)}</div>`}
                  <div class="item-card-info">
                    <div class="item-card-title">
                      <a href="#/series/${encodeURIComponent(m.series_id)}" style="color:var(--accent)">${esc(m.series_title)}</a>
                    </div>
                    <div class="item-card-meta">
                      <span class="tag tag-missing mono">S${pad2(m.season)}E${pad2(m.number)}</span>
                      ${m.title ? `<span style="color:var(--text-soft)">${esc(m.title)}</span>` : ''}
                    </div>
                    <div class="item-card-meta num">
                      <span class="tag tag-paused">${m.kind === 'shows' ? 'TV' : 'Anime'}</span>
                      <span class="mono">${esc(m.air_date || '—')}</span>
                    </div>
                  </div>
                </div>
                <div class="item-card-actions">
                  <button class="btn btn-primary btn-sm" data-auto-miss="${idx}" title="Auto-grab top scored release">${icon('zap', 13)} Auto-Grab</button>
                  <button class="btn btn-secondary btn-sm" data-pick-miss="${idx}">${icon('search', 13)} Pick</button>
                  <button class="btn btn-ghost btn-icon btn-sm" data-dismiss-miss="${idx}" title="Ignore episode" aria-label="Dismiss">${icon('x', 14)}</button>
                </div>
              </div>
            `).join('')}
          </div>
        `;
      }
      body.innerHTML = html;
      body.querySelectorAll('[data-auto-mov-miss]').forEach((btn) => {
        btn.addEventListener('click', () => runMovieAutoGrab(btn, missingMovies[Number(btn.dataset.autoMovMiss)]));
      });
      body.querySelectorAll('[data-pick-mov-miss]').forEach((btn) => {
        btn.addEventListener('click', () => openMovieSearch(missingMovies[Number(btn.dataset.pickMovMiss)]));
      });
      body.querySelectorAll('[data-auto-miss]').forEach((btn) => {
        btn.addEventListener('click', () => runAutoGrab(btn, missing[Number(btn.dataset.autoMiss)]));
      });
      body.querySelectorAll('[data-pick-miss]').forEach((btn) => {
        btn.addEventListener('click', () => openItemSearch(missing[Number(btn.dataset.pickMiss)]));
      });
      body.querySelectorAll('[data-dismiss-miss]').forEach((btn) => {
        btn.addEventListener('click', async () => {
          const item = missing[Number(btn.dataset.dismissMiss)];
          btn.disabled = true;
          try {
            await api(`/api/series/${encodeURIComponent(item.series_id)}/monitor`, {
              method: 'POST',
              body: { season: item.season, episode: item.number, monitored: false },
            });
            toast(`Ignored ${item.series_title} S${pad2(item.season)}E${pad2(item.number)}`, 'ok');
            renderWanted(root);
          } catch (err) {
            btn.disabled = false;
            toast(err.message, 'err');
          }
        });
      });
      return;
    }

    if (subTab === 'cutoff') {
      if (!cutoff.length && !cutoffMovies.length) {
        body.innerHTML = `<div class="card empty">All monitored files on disk meet your quality target.</div>`;
        return;
      }
      let html = '';
      if (cutoffMovies.length) {
        html += `
          <div class="muted" style="font-size:12px;font-weight:600;margin:0 0 6px;display:flex;align-items:center;gap:6px">${icon('film', 13)} Movies (${cutoffMovies.length})</div>
          <div class="item-list" style="margin-bottom:14px">
            ${cutoffMovies.map((mi, idx) => {
              const curQ = mi.quality_title || mi.current_quality || mi.quality || '';
              const tgtQ = mi.target_quality || '';
              return `
                <div class="item-card">
                  <div class="item-card-main">
                    ${moviePoster(mi)}
                    <div class="item-card-info">
                      <div class="item-card-title">
                        <a href="#/movies/${encodeURIComponent(mi.id)}" style="color:var(--accent)">${esc(mi.title)}</a>
                        ${mi.year ? `<span class="mono muted" style="margin-left:6px;font-weight:400">(${esc(mi.year)})</span>` : ''}
                      </div>
                      <div class="item-card-meta">
                        <span class="tag tag-paused">Movie</span>
                        ${curQ ? `<span class="tag tag-unaired">${esc(curQ)}</span>` : ''}
                        ${tgtQ && tgtQ !== curQ ? `<span>→</span><span class="tag tag-downloaded">${esc(tgtQ)}</span>` : `<span class="tag tag-unaired">Cutoff Unmet</span>`}
                      </div>
                      ${mi.folder ? `<div class="ep-file mono">${esc(mi.folder)}</div>` : ''}
                    </div>
                  </div>
                  <div class="item-card-actions">
                    <button class="btn btn-primary btn-sm" data-auto-mov-cut="${idx}">${icon('zap', 13)} Upgrade</button>
                    <button class="btn btn-secondary btn-sm" data-pick-mov-cut="${idx}">${icon('search', 13)} Pick</button>
                  </div>
                </div>
              `;
            }).join('')}
          </div>
        `;
      }
      if (cutoff.length) {
        html += `
          ${cutoffMovies.length ? `<div class="muted" style="font-size:12px;font-weight:600;margin:0 0 6px;display:flex;align-items:center;gap:6px">${icon('tv', 13)} Episodes (${cutoff.length})</div>` : ''}
          <div class="item-list">
            ${cutoff.map((c, idx) => `
              <div class="item-card">
                <div class="item-card-main">
                  ${c.poster_url
                    ? `<img class="mini-poster" src="${esc(c.poster_url)}" alt="" loading="lazy" />`
                    : `<div class="mini-poster-fallback">${esc(c.series_title)}</div>`}
                  <div class="item-card-info">
                    <div class="item-card-title">
                      <a href="#/series/${encodeURIComponent(c.series_id)}" style="color:var(--accent)">${esc(c.series_title)}</a>
                      <span class="mono muted" style="margin-left:6px">S${pad2(c.season)}E${pad2(c.number)}</span>
                    </div>
                    <div class="item-card-meta">
                      <span class="tag tag-unaired">${esc(c.current_quality)}</span>
                      <span>→</span>
                      <span class="tag tag-downloaded">${esc(c.target_quality)}</span>
                    </div>
                    ${c.filename ? `<div class="ep-file mono">${esc(c.filename)}</div>` : ''}
                  </div>
                </div>
                <div class="item-card-actions">
                  <button class="btn btn-primary btn-sm" data-auto-cut="${idx}">${icon('zap', 13)} Upgrade</button>
                  <button class="btn btn-secondary btn-sm" data-pick-cut="${idx}">${icon('search', 13)} Pick</button>
                </div>
              </div>
            `).join('')}
          </div>
        `;
      }
      body.innerHTML = html;
      body.querySelectorAll('[data-auto-mov-cut]').forEach((btn) => {
        btn.addEventListener('click', () => runMovieAutoGrab(btn, cutoffMovies[Number(btn.dataset.autoMovCut)]));
      });
      body.querySelectorAll('[data-pick-mov-cut]').forEach((btn) => {
        btn.addEventListener('click', () => openMovieSearch(cutoffMovies[Number(btn.dataset.pickMovCut)]));
      });
      body.querySelectorAll('[data-auto-cut]').forEach((btn) => {
        btn.addEventListener('click', () => runAutoGrab(btn, cutoff[Number(btn.dataset.autoCut)]));
      });
      body.querySelectorAll('[data-pick-cut]').forEach((btn) => {
        btn.addEventListener('click', () => openItemSearch(cutoff[Number(btn.dataset.pickCut)]));
      });
      return;
    }

    // Blocklist tab
    if (!blocklist.length) {
      body.innerHTML = `<div class="card empty">Blocklist is empty. Block bad or stalled hashes from Queue or Interactive Search.</div>`;
      return;
    }
    body.innerHTML = `
      <div class="item-list">
        ${blocklist.map((b) => `
          <div class="item-card">
            <div class="item-card-info">
              <div class="item-card-title" style="font-size:13.5px">${esc(b.title)}</div>
              <div class="item-card-meta num">
                <span class="tag tag-missing">${esc(b.reason || 'blocked')}</span>
                <span class="mono">${esc((b.hash || '').slice(0, 12))}…</span>
                <span class="mono">${esc((b.added_at || '').slice(0, 10))}</span>
              </div>
            </div>
            <div class="item-card-actions">
              <button class="btn btn-ghost btn-sm" data-unblk="${esc(b.hash)}">Unblock</button>
            </div>
          </div>
        `).join('')}
      </div>
    `;
    body.querySelectorAll('[data-unblk]').forEach((btn) => {
      btn.addEventListener('click', async () => {
        btn.disabled = true;
        try {
          await api(`/api/blocklist/${encodeURIComponent(btn.dataset.unblk)}`, { method: 'DELETE' });
          toast('Removed from Blocklist', 'ok');
          renderWanted(root);
        } catch (err) {
          btn.disabled = false;
          toast(err.message, 'err');
        }
      });
    });
  }

  async function runAutoGrab(btn, item) {
    btn.disabled = true;
    const orig = btn.innerHTML;
    btn.textContent = 'Searching…';
    try {
      const resp = await api('/api/auto-grab', {
        method: 'POST',
        body: {
          query: item.search_query,
          kind: item.kind,
          imdb_id: item.imdb_id || '',
          series_id: item.series_id,
          season: item.season,
          episode: item.number,
          download_dir: item.download_dir,
        },
      });
      btn.innerHTML = `${icon('check', 13)} +${resp.grabbed?.score ?? 0}`;
      toast(`Auto-grabbed (${resp.grabbed?.indexer}): ${resp.grabbed?.title}`, 'ok');
      window.dispatchEvent(new CustomEvent('flintarr:queue-changed'));
    } catch (err) {
      btn.disabled = false;
      btn.innerHTML = orig;
      toast(`Auto-grab failed: ${err.message}`, 'err');
    }
  }

  async function runMovieAutoGrab(btn, item) {
    if (!item) return;
    btn.disabled = true;
    const orig = btn.innerHTML;
    btn.textContent = 'Searching…';
    const q = item.year ? `${item.title} ${item.year}` : item.title;
    try {
      const resp = await api('/api/auto-grab', {
        method: 'POST',
        body: {
          query: q,
          kind: 'movie',
          imdb_id: movieImdb(item),
          movie_title: movieFolder(item),
        },
      });
      btn.innerHTML = `${icon('check', 13)} ${resp.grabbed?.score != null ? `+${resp.grabbed.score}` : 'Sent'}`;
      toast(`Auto-grabbed (${resp.grabbed?.indexer}): ${resp.grabbed?.title}`, 'ok');
      window.dispatchEvent(new CustomEvent('flintarr:queue-changed'));
    } catch (err) {
      btn.disabled = false;
      btn.innerHTML = orig;
      toast(`Auto-grab failed: ${err.message}`, 'err');
    }
  }

  function openItemSearch(item) {
    openSearchModal({
      title: `${item.series_title} S${pad2(item.season)}E${pad2(item.number)}`,
      query: item.search_query,
      kind: item.kind,
      imdb: item.imdb_id || '',
      seriesId: item.series_id,
      season: item.season,
      episode: item.number,
      downloadDir: item.download_dir,
    });
  }

  function openMovieSearch(item) {
    if (!item) return;
    const folder = movieFolder(item);
    const imdb = movieImdb(item);
    const q = item.year ? `${item.title} ${item.year}` : item.title;
    openSearchModal({
      title: `Movie: ${folder}`,
      query: q,
      kind: 'movie',
      imdb,
      imdbId: imdb,
      movieTitle: folder,
      downloadDir: item.download_dir || '',
    });
  }

  draw();
}
