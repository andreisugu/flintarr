import { api, esc, loadingHTML, openModal, closeModal, toast } from '../api.js';
import { icon } from '../icons.js';

export function openSearchModal(opts) {
  const {
    title = 'Interactive Search',
    query = '',
    kind = 'anime',
    imdb = '',
    seriesId = '',
    season = 0,
    episode = 0,
    downloadDir = '',
    movieTitle = '',
  } = opts;

  const modal = openModal(`
    <div class="modal" style="width:min(940px,100%)">
      <div class="modal-head">
        <h2>${icon('search', 17)} ${esc(title)}</h2>
        <button class="btn btn-ghost btn-icon btn-sm" data-close-modal aria-label="Close">${icon('x', 16)}</button>
      </div>
      <div class="modal-body">
        <div style="display:flex;gap:8px;margin-bottom:8px">
          <input class="input" id="srch-q" style="flex:1;min-width:0" value="${esc(query)}" placeholder="Search enabled indexers…" />
          <button class="btn btn-primary" id="srch-go">${icon('search', 15)} <span class="hide-mobile">Search</span></button>
        </div>
        <div style="display:flex;gap:8px;flex-wrap:wrap;margin-bottom:10px">
          <select class="select" id="srch-kind" style="flex:1;min-width:120px">
            <option value="anime" ${kind === 'anime' ? 'selected' : ''}>Anime</option>
            <option value="shows" ${kind === 'shows' ? 'selected' : ''}>TV Shows</option>
            <option value="movie" ${kind === 'movie' ? 'selected' : ''}>Movies</option>
          </select>
          <select class="select" id="srch-idx" style="flex:1;min-width:130px">
            <option value="">All Indexers</option>
          </select>
          <input class="input" id="srch-filter" style="flex:1;min-width:130px" placeholder="Filter hits…" />
        </div>
        <div class="detail-kv" style="margin-bottom:8px">
          <span>Target: <code id="srch-target">${esc(downloadDir || (movieTitle ? `${window.__flintarrMediaRoot || '/mnt/media'}/Movies/${movieTitle}` : 'Auto'))}</code></span>
        </div>
        <div id="srch-sources" class="source-pills"></div>
        <div id="srch-results">${loadingHTML('Querying enabled indexers in parallel…')}</div>

        <div class="card" style="margin-top:16px;margin-bottom:0;background:var(--surface-2)">
          <div style="font-weight:600;font-size:13px;margin-bottom:8px">Paste Magnet / .torrent URL</div>
          <div style="display:flex;gap:8px;flex-wrap:wrap">
            <input class="input" id="srch-magnet" style="flex:1;min-width:180px" placeholder="magnet:?xt=urn:btih:... or https://...torrent" />
            <button class="btn btn-secondary" id="srch-magnet-grab">${icon('download', 14)} Send</button>
          </div>
        </div>
      </div>
      <div class="modal-foot">
        <button class="btn btn-ghost" data-close-modal>Close</button>
      </div>
    </div>
  `);

  let allReleases = [];
  const qInput = modal.querySelector('#srch-q');
  const kSelect = modal.querySelector('#srch-kind');
  const idxSelect = modal.querySelector('#srch-idx');
  const filterInput = modal.querySelector('#srch-filter');
  const resEl = modal.querySelector('#srch-results');
  const srcEl = modal.querySelector('#srch-sources');

  // Populate indexer dropdown dynamically from configured indexers (file + UI).
  api('/api/settings').then((cfg) => {
    const list = cfg?.indexer_catalog || [];
    for (const m of list) {
      const opt = document.createElement('option');
      opt.value = m.id;
      opt.textContent = m.name;
      idxSelect.appendChild(opt);
    }
  }).catch(() => {});

  async function runSearch() {
    resEl.innerHTML = loadingHTML('Querying enabled indexers in parallel…');
    srcEl.innerHTML = '';
    const params = new URLSearchParams({
      q: qInput.value.trim(),
      kind: kSelect.value,
    });
    if (idxSelect.value) params.set('indexer', idxSelect.value);
    if (imdb) params.set('imdb', imdb);
    if (seriesId) params.set('series_id', seriesId);
    if (season > 0) params.set('season', String(season));
    if (episode > 0) params.set('ep', String(episode));

    try {
      const data = await api(`/api/search?${params.toString()}`);
      allReleases = data.releases || [];
      srcEl.innerHTML = (data.sources || []).map((s) => `
        <span class="tag ${s.error ? 'tag-missing' : (s.count > 0 ? 'tag-downloaded' : 'tag-paused')}" title="${esc(s.error || '')}">
          ${esc(s.indexer)}: ${s.error ? 'err' : s.count}
        </span>
      `).join('');
      renderList();
    } catch (err) {
      resEl.innerHTML = `<div class="empty">Search failed: ${esc(err.message)}</div>`;
    }
  }

  function renderList() {
    const f = filterInput.value.trim().toLowerCase();
    const list = f ? allReleases.filter((r) => `${r.title} ${r.indexer} ${(r.matched_formats || []).join(' ')}`.toLowerCase().includes(f)) : allReleases;
    if (!list.length) {
      resEl.innerHTML = `<div class="empty">No releases matched. Try broadening the query or pasting a magnet below.</div>`;
      return;
    }
    resEl.innerHTML = `
      <div class="muted num" style="font-size:12px;margin-bottom:8px">${list.length} deduped release${list.length === 1 ? '' : 's'}</div>
      <div class="item-list">
        ${list.slice(0, 80).map((r, idx) => {
          const scoreCls = r.score >= 100 ? 'tag-downloaded' : (r.score < 0 ? 'tag-missing' : 'tag-unaired');
          const idxs = (r.indexers && r.indexers.length ? r.indexers : [r.indexer]).join(' + ');
          return `
            <div class="item-card ${r.rejected ? 'rejected' : ''}">
              <div class="item-card-info">
                <div class="item-card-title" style="font-size:13.5px">${esc(r.title)}</div>
                <div class="item-card-meta num">
                  <span class="tag ${scoreCls} mono">${r.score >= 0 ? `+${r.score}` : r.score}</span>
                  <span class="mono" style="color:var(--text-soft)">${esc(r.size_human || '—')}</span>
                  <span class="mono"><span style="color:var(--green)">${r.seeders}</span>/${r.leechers}</span>
                  <span class="tag tag-paused">${esc(idxs)}</span>
                  ${r.trusted ? `<span class="tag tag-downloaded">Trusted</span>` : ''}
                  ${(r.matched_formats || []).slice(0, 4).map((mf) => `<span class="tag tag-accent">${esc(mf)}</span>`).join('')}
                  ${r.reject_reason ? `<span class="tag tag-missing">${esc(r.reject_reason)}</span>` : ''}
                </div>
              </div>
              <div class="item-card-actions">
                ${r.info_hash ? `<button class="btn btn-ghost btn-icon btn-sm" data-blk-idx="${idx}" title="Blocklist hash" aria-label="Blocklist">${icon('ban', 14)}</button>` : ''}
                <button class="btn btn-primary btn-sm" data-grab-idx="${idx}">${icon('download', 13)} Grab</button>
              </div>
            </div>
          `;
        }).join('')}
      </div>
    `;
    resEl.querySelectorAll('[data-grab-idx]').forEach((btn) => {
      btn.addEventListener('click', async () => {
        const rel = list[Number(btn.dataset.grabIdx)];
        btn.disabled = true;
        btn.textContent = 'Sending…';
        try {
          await grabURL(rel.download_url, rel.title);
          btn.innerHTML = `${icon('check', 13)} Sent`;
        } catch (err) {
          btn.disabled = false;
          btn.innerHTML = `${icon('download', 13)} Grab`;
          toast(`Grab failed: ${err.message}`, 'err');
        }
      });
    });
    resEl.querySelectorAll('[data-blk-idx]').forEach((btn) => {
      btn.addEventListener('click', async () => {
        const rel = list[Number(btn.dataset.blkIdx)];
        btn.disabled = true;
        try {
          await api('/api/blocklist', {
            method: 'POST',
            body: { hash: rel.info_hash, title: rel.title, series_id: seriesId, season, episode, reason: 'Manual blocklist' },
          });
          rel.rejected = true;
          rel.reject_reason = 'Blocklisted';
          toast('Added to Blocklist', 'ok');
          renderList();
        } catch (err) {
          btn.disabled = false;
          toast(err.message, 'err');
        }
      });
    });
  }

  async function grabURL(url, label) {
    const payload = { url, label };
    if (downloadDir) payload.download_dir = downloadDir;
    else if (seriesId) {
      payload.series_id = seriesId;
      payload.season = season || 1;
    } else if (movieTitle) {
      payload.movie_title = movieTitle;
    }
    const resp = await api('/api/grab', { method: 'POST', body: payload });
    toast(`Sent to Transmission → ${resp.download_dir}`, 'ok');
    window.dispatchEvent(new CustomEvent('flintarr:queue-changed'));
  }

  modal.querySelector('#srch-go').addEventListener('click', runSearch);
  idxSelect.addEventListener('change', runSearch);
  qInput.addEventListener('keydown', (e) => { if (e.key === 'Enter') runSearch(); });
  filterInput.addEventListener('input', renderList);
  modal.querySelector('#srch-magnet-grab').addEventListener('click', async (e) => {
    const mag = modal.querySelector('#srch-magnet').value.trim();
    if (!mag) return toast('Paste a magnet or .torrent URL first', 'err');
    const btn = e.currentTarget;
    btn.disabled = true;
    try {
      await grabURL(mag, title);
      closeModal();
    } catch (err) {
      btn.disabled = false;
      toast(err.message, 'err');
    }
  });

  if (query || imdb) {
    runSearch();
  } else {
    resEl.innerHTML = `<div class="empty">Enter a search query above or paste a magnet link below.</div>`;
  }
}
