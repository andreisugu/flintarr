import { api, esc, loadingHTML, fmtBytes, openModal, closeModal, toast } from '../api.js';
import { icon } from '../icons.js';
import { openSearchModal } from './search_modal.js';

const STATUS_META = {
  on_disk: ['On Disk', 'tag-downloaded'],
  downloading: ['Downloading', 'tag-downloading'],
  missing: ['Missing', 'tag-missing'],
  upcoming: ['Upcoming', 'tag-unaired'],
};

function sidecarLabel(sc) {
  if (typeof sc === 'string') return sc;
  if (sc && typeof sc === 'object') return sc.filename || sc.name || sc.rel_path || sc.lang || 'sidecar';
  return String(sc);
}

function profileIdOf(p) {
  return typeof p === 'string' ? p : (p?.id || '');
}

function profileNameOf(p) {
  return typeof p === 'string' ? p : (p?.name || p?.id || '');
}

export async function renderMovieDetail(root, movieId) {
  root.innerHTML = loadingHTML('Loading movie details…');
  let data;
  try {
    data = await api(`/api/library/movie/${encodeURIComponent(movieId)}`);
  } catch (err) {
    root.innerHTML = `<div class="card empty">Failed to load movie: ${esc(err.message)}<a class="btn btn-secondary" href="#/movies">${icon('arrowLeft', 14)} Back to Movies</a></div>`;
    return;
  }

  const m = data.item || {};
  const profiles = data.profiles || [];
  const webdavOK = !!data.webdav_enabled;
  const external = m.external_ids || {};
  const imdb = external.imdb || m.imdb_id || '';
  const folder = m.folder || (m.year ? `${m.title} (${m.year})` : (m.title || ''));
  const files = m.files || [];
  const [statusLabel, statusClass] = STATUS_META[m.status]
    || (m.on_disk ? STATUS_META.on_disk : STATUS_META.missing);

  const pageTitle = document.getElementById('page-title');
  if (pageTitle) pageTitle.textContent = m.title || 'Movie Detail';

  const safePosterBG = m.poster_url ? m.poster_url.replaceAll('"', '%22').replaceAll("'", '%27') : '';
  const profileLabel = profiles.length
    ? (profiles.find((p) => profileIdOf(p) === m.profile_id) ? profileNameOf(profiles.find((p) => profileIdOf(p) === m.profile_id)) : (m.profile_id || 'Default'))
    : (m.profile_id || 'Default');
  const minAvailLabel = (m.min_availability || 'released').replaceAll('_', ' ');
  const ratingTag = m.rating
    ? `<span class="tag tag-unaired">${icon('star', 11)} ${esc(m.rating)}</span>`
    : '';
  const imdbLink = imdb
    ? `<a class="tag tag-paused" href="https://www.imdb.com/title/${encodeURIComponent(imdb)}/" target="_blank" rel="noopener noreferrer" title="Open on IMDb">IMDb ${icon('external', 11)}</a>`
    : '';
  const torrentPct = m.status === 'downloading' && m.active_torrent
    ? ` · ${Math.round((m.active_torrent.percent_done || 0) * 100)}%`
    : '';

  root.innerHTML = `
    <div style="margin-bottom:12px">
      <a class="btn btn-ghost btn-sm" href="#/movies">${icon('arrowLeft', 14)} Back to Movies</a>
    </div>

    <div class="detail-hero">
      ${safePosterBG ? `<div class="detail-hero-bg" style="background-image:url('${esc(safePosterBG)}')"></div>` : ''}
      <div class="detail-hero-scrim"></div>
      <div class="detail-hero-inner">
        <div class="detail-poster">
          ${m.poster_url
            ? `<img src="${esc(m.poster_url)}" alt="" />`
            : `<div class="poster-fallback">${esc(m.title || 'Movie')}</div>`}
        </div>
        <div class="detail-head-info">
          <h2 class="detail-title">${esc(m.title || 'Movie')}${m.year ? ` <span class="muted" style="font-weight:400">(${esc(m.year)})</span>` : ''}</h2>
          <div class="detail-meta-row">
            <span class="tag ${statusClass}">${esc(statusLabel)}${torrentPct}</span>
            ${m.cutoff_unmet ? `<span class="tag tag-unaired">Cutoff Unmet</span>` : ''}
            ${m.monitored ? '' : `<span class="tag tag-paused">Paused</span>`}
            ${ratingTag}
            ${imdbLink}
            ${m.quality_title || m.quality ? `<span class="tag tag-accent">${esc(m.quality_title || m.quality)}</span>` : ''}
          </div>
          ${(m.tags && m.tags.length) ? `
            <div class="detail-kv">
              <span>Tags:</span> ${m.tags.map((t) => `<span class="tag tag-accent">#${esc(t)}</span>`).join('')}
            </div>
          ` : ''}
        </div>
        <div class="detail-rest">
          ${m.overview ? `<p class="detail-overview">${esc(m.overview)}</p>` : ''}
          <div class="detail-specs">
            <div class="spec-chip">
              <div class="spec-label">Status</div>
              <div class="spec-val">${esc(statusLabel)}${torrentPct}${m.cutoff_unmet ? ' · Upgrade available' : ''}</div>
            </div>
            <div class="spec-chip">
              <div class="spec-label">On Disk</div>
              <div class="spec-val num">${files.length} file${files.length === 1 ? '' : 's'} · ${fmtBytes(m.total_bytes)}</div>
            </div>
            <div class="spec-chip">
              <div class="spec-label">Profile / Quality</div>
              <div class="spec-val">${esc(profileLabel)}${m.quality ? ` · ${esc(m.quality)}` : ''}</div>
            </div>
            <div class="spec-chip">
              <div class="spec-label">Min Availability</div>
              <div class="spec-val" style="text-transform:capitalize">${esc(minAvailLabel)}${m.release_date ? ` · ${esc(m.release_date)}` : ''}</div>
            </div>
            <div class="spec-chip" title="${esc(window.__flintarrMediaRoot || '/mnt/media')}/Movies/${esc(folder)}">
              <div class="spec-label">Folder</div>
              <div class="spec-val mono">${esc(folder)}</div>
            </div>
            ${m.download_dir ? `
              <div class="spec-chip" title="${esc(m.download_dir)}">
                <div class="spec-label">Download Dir</div>
                <div class="spec-val mono">${esc(m.download_dir)}</div>
              </div>
            ` : ''}
          </div>
          ${(m.must_contain && m.must_contain.length) ? `
            <div class="detail-kv"><span>Must Contain:</span> ${m.must_contain.map((x) => `<code>${esc(x)}</code>`).join('')}</div>
          ` : ''}
          ${(m.must_not_contain && m.must_not_contain.length) ? `
            <div class="detail-kv"><span>Must Not Contain:</span> ${m.must_not_contain.map((x) => `<code>${esc(x)}</code>`).join('')}</div>
          ` : ''}
          ${m.notes ? `
            <div class="detail-kv"><span>Notes:</span> <span style="color:var(--text-soft)">${esc(m.notes)}</span></div>
          ` : ''}
          <div class="detail-actions">
            <button class="btn btn-primary btn-sm" id="md-btn-autograb">${icon(m.cutoff_unmet ? 'arrowUp' : 'zap', 14)} ${m.cutoff_unmet ? 'Auto-Upgrade' : 'Auto-Grab'}</button>
            <button class="btn btn-secondary btn-sm" id="md-btn-search">${icon('search', 14)} Interactive Search</button>
            ${imdb && m.on_disk ? `<button class="btn btn-secondary btn-sm" id="md-btn-subs">${icon('subtitles', 14)} Subtitles</button>` : ''}
            <button class="btn btn-secondary btn-sm" id="md-btn-rename">${icon('tag', 14)} Rename Preview</button>
            <button class="btn btn-secondary btn-sm" id="md-btn-edit">${icon('edit', 14)} Edit</button>
            <button class="btn btn-danger btn-sm" id="md-btn-delete" aria-label="Remove movie">${icon('trash', 14)} <span class="hide-mobile">Remove</span></button>
          </div>
        </div>
      </div>
    </div>

    <div class="card">
      <div class="card-head">
        <div>
          <h3 class="card-title">${icon('hardDrive', 16)} Files on Disk (${files.length})</h3>
          <div class="card-sub mono">${esc(folder)}</div>
        </div>
        <div class="muted num" style="font-size:12px">${fmtBytes(m.total_bytes)}</div>
      </div>
      ${files.length === 0
        ? `<div class="empty" style="padding:18px">No movie files on disk yet.</div>`
        : `<div class="item-list">
            ${files.map((f) => {
              const sidecars = Array.isArray(f.sidecars) ? f.sidecars : [];
              return `
                <div class="item-card" style="background:var(--surface-2);flex-direction:column;align-items:stretch;gap:6px">
                  <div style="display:flex;justify-content:space-between;gap:10px;flex-wrap:wrap">
                    <div class="item-card-info" style="min-width:0">
                      <div class="item-card-title" style="font-size:13px;word-break:break-all">${esc(f.filename || f.rel_path || 'video')}</div>
                      ${f.rel_path && f.rel_path !== f.filename ? `<div class="ep-file mono">${esc(f.rel_path)}</div>` : ''}
                    </div>
                    <div class="item-card-meta num" style="flex-shrink:0;display:flex;gap:5px;flex-wrap:wrap;align-items:center">
                      ${f.quality_title || f.quality ? `<span class="tag tag-accent">${esc(f.quality_title || f.quality)}</span>` : ''}
                      ${f.source ? `<span class="tag tag-paused">${esc(f.source)}</span>` : ''}
                      ${f.proper ? `<span class="tag tag-violet">PROPER</span>` : ''}
                      <span class="mono" style="color:var(--text-soft)">${fmtBytes(f.size)}</span>
                    </div>
                  </div>
                  <div style="display:flex;gap:5px;flex-wrap:wrap;align-items:center">
                    <span class="tag ${sidecars.length ? 'tag-downloaded' : 'tag-paused'}">${icon('subtitles', 11)} ${sidecars.length} sidecar${sidecars.length === 1 ? '' : 's'}</span>
                    ${sidecars.map((sc) => `<span class="tag tag-paused mono" style="font-weight:500">${esc(sidecarLabel(sc))}</span>`).join('')}
                  </div>
                </div>
              `;
            }).join('')}
          </div>`}
    </div>
  `;

  // Auto-Grab / Auto-Upgrade
  root.querySelector('#md-btn-autograb').addEventListener('click', async (e) => {
    const btn = e.currentTarget;
    const orig = btn.innerHTML;
    btn.disabled = true;
    btn.textContent = 'Searching…';
    try {
      const q = m.year ? `${m.title} ${m.year}` : m.title;
      const resp = await api('/api/auto-grab', {
        method: 'POST',
        body: { query: q, kind: 'movie', imdb_id: imdb, movie_title: folder },
      });
      toast(`Auto-grabbed (${resp.grabbed?.indexer || 'indexer'}${resp.grabbed?.score != null ? `, +${resp.grabbed.score}` : ''}): ${resp.grabbed?.title || m.title}`, 'ok');
      window.dispatchEvent(new CustomEvent('flintarr:queue-changed'));
      await renderMovieDetail(root, movieId);
    } catch (err) {
      btn.disabled = false;
      btn.innerHTML = orig;
      toast(`Auto-grab failed: ${err.message}`, 'err');
    }
  });

  // Interactive Search
  root.querySelector('#md-btn-search').addEventListener('click', () => {
    const q = m.year ? `${m.title} ${m.year}` : m.title;
    openSearchModal({
      title: `Movie: ${folder}`,
      query: q,
      kind: 'movie',
      imdb,
      imdbId: imdb,
      movieTitle: folder,
      downloadDir: m.download_dir || '',
    });
  });

  // Subtitles
  const subsBtn = root.querySelector('#md-btn-subs');
  if (subsBtn) {
    subsBtn.addEventListener('click', async () => {
      const rel = files[0]?.rel_path || files[0]?.filename || '';
      const modal = openModal(`
        <div class="modal" style="width:min(620px,100%)">
          <div class="modal-head">
            <h2>${icon('subtitles', 17)} Subtitles · ${esc(m.title)}${m.year ? ` (${esc(m.year)})` : ''}</h2>
            <button class="btn btn-ghost btn-icon btn-sm" data-close-modal aria-label="Close">${icon('x', 16)}</button>
          </div>
          <div class="modal-body" id="mv-sub-body">${loadingHTML('Querying OpenSubtitles…')}</div>
          <div class="modal-foot"><button class="btn btn-ghost" data-close-modal>Close</button></div>
        </div>
      `);
      const body = modal.querySelector('#mv-sub-body');
      try {
        const resp = await api(`/api/subtitles?kind=movie&imdb_id=${encodeURIComponent(imdb)}&imdb=${encodeURIComponent(imdb)}`);
        const list = resp.subtitles || [];
        if (!list.length) {
          body.innerHTML = `<div class="empty">No subtitles found on OpenSubtitles for ${esc(imdb)}.</div>`;
          return;
        }
        body.innerHTML = `
          <div class="detail-kv" style="margin-bottom:10px"><span>Video: <code>${esc(rel || '—')}</code></span></div>
          <div class="item-list">
            ${list.slice(0, 20).map((sb, i) => `
              <div class="item-card" style="flex-direction:row;align-items:center">
                <div class="item-card-info">
                  <div style="display:flex;align-items:center;gap:8px;flex-wrap:wrap">
                    <span class="tag ${sb.lang === 'eng' ? 'tag-downloaded' : 'tag-accent'}">${esc(sb.lang)}</span>
                    <span class="mono">#${esc(sb.id)}</span>
                    <span class="mono muted">${esc(sb.encoding || 'UTF-8')}</span>
                    ${sb.release ? `<span class="muted trunc" style="font-size:11.5px">${esc(sb.release)}</span>` : ''}
                  </div>
                </div>
                <button class="btn btn-primary btn-sm" data-dl-sub="${i}">${icon('download', 13)} Save .srt</button>
              </div>
            `).join('')}
          </div>
        `;
        body.querySelectorAll('[data-dl-sub]').forEach((db) => {
          db.addEventListener('click', async () => {
            const sb = list[Number(db.dataset.dlSub)];
            db.disabled = true;
            db.textContent = 'Saving…';
            try {
              const r = await api('/api/subtitles/download', {
                method: 'POST',
                body: { url: sb.url, lang: sb.lang, movie_rel_path: rel, movie_id: m.id },
              });
              db.innerHTML = `${icon('check', 13)} Saved`;
              toast(`Saved subtitle (${fmtBytes(r.bytes)}) → ${r.saved_to}`, 'ok');
            } catch (err) {
              db.disabled = false;
              db.innerHTML = `${icon('download', 13)} Save .srt`;
              toast(err.message, 'err');
            }
          });
        });
      } catch (err) {
        body.innerHTML = `<div class="empty">Subtitle lookup failed: ${esc(err.message)}</div>`;
      }
    });
  }

  // Rename Preview
  root.querySelector('#md-btn-rename').addEventListener('click', async () => {
    const modal = openModal(`
      <div class="modal">
        <div class="modal-head">
          <h2>${icon('tag', 17)} Preview Rename</h2>
          <button class="btn btn-ghost btn-icon btn-sm" data-close-modal aria-label="Close">${icon('x', 16)}</button>
        </div>
        <div class="modal-body" id="md-rn-body">${loadingHTML('Scanning files & checking active seeds…')}</div>
        <div class="modal-foot">
          <button class="btn btn-ghost" data-close-modal>Cancel</button>
          <button class="btn btn-primary" id="md-rn-exec" disabled>Rename</button>
        </div>
      </div>
    `);
    const body = modal.querySelector('#md-rn-body');
    const execBtn = modal.querySelector('#md-rn-exec');
    try {
      const resp = await api(`/api/library/movie/${encodeURIComponent(m.id)}/rename-preview`);
      const items = resp.items || [];
      const ready = items.filter((i) => !i.seeding);
      const targetName = `${m.title || 'Title'} (${m.year || 'Year'}) ${m.quality_title || 'Bluray-1080p'}.mkv`;
      if (!items.length) {
        body.innerHTML = `<div class="empty">All files on disk already match clean naming.</div>`;
        return;
      }
      const canRun = (resp.webdav_enabled !== false) && ready.length > 0;
      execBtn.disabled = !canRun;
      execBtn.textContent = `Rename ${ready.length} File${ready.length === 1 ? '' : 's'}`;
      body.innerHTML = `
        <div class="muted" style="font-size:12.5px;margin-bottom:10px">
          Target format: <code>${esc(targetName)}</code>. Actively seeding torrents are automatically skipped so seeding is never interrupted.
        </div>
        ${resp.webdav_enabled === false ? `<div class="alert-banner" style="margin-bottom:10px"><div class="alert-banner-msg"><span style="color:var(--amber);margin-top:2px">${icon('alert', 16)}</span><div>WebDAV is not configured — renaming is unavailable until WebDAV is enabled in Settings.</div></div></div>` : ''}
        <div class="item-list">
          ${items.map((it) => `
            <div class="item-card ${it.seeding ? 'rejected' : ''}" style="flex-direction:column;align-items:stretch;gap:6px">
              <div>${it.seeding ? `<span class="tag tag-unaired">Seeding · Skip</span>` : `<span class="tag tag-downloaded">Ready</span>`}</div>
              <div class="mono" style="font-size:11.5px;word-break:break-all;color:var(--muted)">− ${esc(it.old_rel_path)}</div>
              <div class="mono" style="font-size:11.5px;word-break:break-all;color:var(--green)">+ ${esc(it.new_rel_path)}</div>
            </div>
          `).join('')}
        </div>
      `;
      execBtn.addEventListener('click', async () => {
        execBtn.disabled = true;
        execBtn.textContent = 'Renaming via WebDAV…';
        try {
          const res = await api(`/api/library/movie/${encodeURIComponent(m.id)}/rename`, { method: 'POST' });
          const errList = Array.isArray(res.errors) ? res.errors : [];
          let msg = `Renamed ${res.renamed || 0} file(s)`;
          if (res.skipped_seeding) msg += ` (${res.skipped_seeding} seeding skipped)`;
          if (errList.length) msg += ` · ${errList.length} error${errList.length === 1 ? '' : 's'}`;
          toast(msg, res.ok !== false && errList.length === 0 ? 'ok' : 'err');
          if (errList.length) console.warn('Movie rename errors:', errList);
          closeModal();
          await renderMovieDetail(root, movieId);
        } catch (err) {
          execBtn.disabled = false;
          execBtn.textContent = `Rename ${ready.length} File(s)`;
          toast(err.message, 'err');
        }
      });
    } catch (err) {
      body.innerHTML = `<div class="empty">Preview failed: ${esc(err.message)}</div>`;
    }
  });

  // Edit
  root.querySelector('#md-btn-edit').addEventListener('click', () => {
    const qualityOpts = ['2160p', '1080p', '720p-1080p', '720p', 'any'];
    const currentQ = m.quality || '';
    const allQualities = currentQ && !qualityOpts.includes(currentQ) ? [currentQ, ...qualityOpts] : qualityOpts;
    const minAvail = m.min_availability || 'released';
    const modal = openModal(`
      <div class="modal">
        <div class="modal-head">
          <h2>${icon('edit', 17)} Edit · ${esc(m.title)}${m.year ? ` (${esc(m.year)})` : ''}</h2>
          <button class="btn btn-ghost btn-icon btn-sm" data-close-modal aria-label="Close">${icon('x', 16)}</button>
        </div>
        <div class="modal-body">
          <div class="form-grid">
            <div class="field">
              <label>Folder Name</label>
              <input class="input" id="ed-folder" value="${esc(folder)}" />
            </div>
            <div class="field">
              <label style="justify-content:flex-start;cursor:pointer">
                <span class="switch"><input type="checkbox" id="ed-monitored" ${m.monitored ? 'checked' : ''} /><span class="switch-track"></span></span>
                <span>Monitored</span>
              </label>
            </div>
            <div class="field">
              <label>Quality Profile</label>
              <select class="select" id="ed-profile">
                <option value="">Default</option>
                ${profiles.map((p) => {
                  const pid = profileIdOf(p);
                  return `<option value="${esc(pid)}" ${m.profile_id === pid ? 'selected' : ''}>${esc(profileNameOf(p))}</option>`;
                }).join('')}
              </select>
            </div>
            <div class="field">
              <label>Preferred Quality</label>
              <select class="select" id="ed-quality">
                <option value="" ${!currentQ ? 'selected' : ''}>Default (from profile)</option>
                ${allQualities.map((q) => `<option value="${esc(q)}" ${currentQ === q ? 'selected' : ''}>${esc(q)}</option>`).join('')}
              </select>
            </div>
            <div class="field">
              <label>Minimum Availability</label>
              <select class="select" id="ed-avail">
                <option value="released" ${minAvail === 'released' ? 'selected' : ''}>Released</option>
                <option value="in_cinemas" ${minAvail === 'in_cinemas' ? 'selected' : ''}>In Cinemas</option>
                <option value="announced" ${minAvail === 'announced' ? 'selected' : ''}>Announced</option>
              </select>
            </div>
            <div class="field">
              <label>Release Date</label>
              <input class="input" id="ed-release-date" type="date" value="${esc((m.release_date || '').slice(0, 10))}" />
            </div>
            <div class="field">
              <label>Tags (comma separated)</label>
              <input class="input" id="ed-tags" value="${esc((m.tags || []).join(', '))}" placeholder="e.g. favorites, 4k" />
            </div>
            <div class="field">
              <label>Must Contain</label>
              <input class="input mono" id="ed-must" value="${esc((m.must_contain || []).join(', '))}" placeholder="e.g. Multi" />
            </div>
            <div class="field">
              <label>Must Not Contain</label>
              <input class="input mono" id="ed-mustnot" value="${esc((m.must_not_contain || []).join(', '))}" placeholder="e.g. CAM, HDCAM" />
            </div>
            <div class="field full">
              <label>Notes</label>
              <textarea class="textarea" id="ed-notes" placeholder="Optional notes…">${esc(m.notes || '')}</textarea>
            </div>
          </div>
        </div>
        <div class="modal-foot">
          <button class="btn btn-ghost" data-close-modal>Cancel</button>
          <button class="btn btn-primary" id="ed-save">${icon('check', 15)} Save</button>
        </div>
      </div>
    `);

    modal.querySelector('#ed-save').addEventListener('click', async (e) => {
      const btn = e.currentTarget;
      btn.disabled = true;
      btn.textContent = 'Saving…';
      try {
        const splitList = (v) => v.split(/[\n,]/).map((x) => x.trim()).filter(Boolean);
        const body = {
          folder: modal.querySelector('#ed-folder').value.trim(),
          monitored: modal.querySelector('#ed-monitored').checked,
          profile_id: modal.querySelector('#ed-profile').value,
          quality: modal.querySelector('#ed-quality').value,
          min_availability: modal.querySelector('#ed-avail').value,
          release_date: modal.querySelector('#ed-release-date').value,
          tags: splitList(modal.querySelector('#ed-tags').value),
          must_contain: splitList(modal.querySelector('#ed-must').value),
          must_not_contain: splitList(modal.querySelector('#ed-mustnot').value),
          notes: modal.querySelector('#ed-notes').value.trim(),
        };
        await api(`/api/library/movie/${encodeURIComponent(m.id)}`, { method: 'PUT', body });
        toast(`Saved "${m.title}"`, 'ok');
        closeModal();
        await renderMovieDetail(root, movieId);
      } catch (err) {
        btn.disabled = false;
        btn.innerHTML = `${icon('check', 15)} Save`;
        toast(`Save failed: ${err.message}`, 'err');
      }
    });
  });

  // Remove
  root.querySelector('#md-btn-delete').addEventListener('click', async () => {
    if (!confirm(`Remove "${m.title}" from the Flintarr movie library?\n(Files on disk will NOT be deleted.)`)) return;
    try {
      await api(`/api/library/movie/${encodeURIComponent(m.id)}`, { method: 'DELETE' });
      toast(`Removed "${m.title}" from library (files on disk untouched)`, 'ok');
      window.location.hash = '#/movies';
    } catch (err) {
      toast(err.message, 'err');
    }
  });
}
