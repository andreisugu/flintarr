import { api, esc, pad2, loadingHTML, fmtBytes, fmtRelative, openModal, closeModal, toast } from '../api.js';
import { icon } from '../icons.js';
import { openSearchModal } from './search_modal.js';

export async function renderDetail(root, seriesId) {
  root.innerHTML = loadingHTML('Loading show details…');
  let data;
  try {
    data = await api(`/api/series/${encodeURIComponent(seriesId)}`);
  } catch (err) {
    root.innerHTML = `<div class="card empty">Failed to load show: ${esc(err.message)}<a class="btn btn-secondary" href="#/series">${icon('arrowLeft', 14)} Back to Series</a></div>`;
    return;
  }

  const s = data.series;
  const m = data.meta || {};
  const disk = data.disk || {};
  const seasons = data.seasons || [];
  const profiles = data.profiles || [];
  const webdavOK = !!data.webdav_enabled;
  const imdb = s.imdb_id || m.imdb_id || '';
  const searchStem = (s.alternate_names && s.alternate_names.length && s.kind === 'anime')
    ? s.alternate_names[0]
    : s.title;

  const nextEp = m.next_episode;
  const pageTitle = document.getElementById('page-title');
  if (pageTitle) pageTitle.textContent = s.title;

  const monSeasonsCount = seasons.filter((sn) => sn.monitored !== undefined ? sn.monitored : !sn.ignored).length;
  const monSummary = !s.monitored
    ? 'Paused'
    : (seasons.length > 0
      ? `${monSeasonsCount} / ${seasons.length} season${seasons.length === 1 ? '' : 's'}`
      : 'All seasons');

  const safePosterBG = m.poster_url ? m.poster_url.replaceAll('"', '%22').replaceAll("'", '%27') : '';

  root.innerHTML = `
    <div style="margin-bottom:12px">
      <a class="btn btn-ghost btn-sm" href="#/series">${icon('arrowLeft', 14)} Library</a>
    </div>

    ${s.kind === 'anime' && m.new_season_alert ? `
      <div class="alert-banner">
        <div class="alert-banner-msg">
          <span style="color:var(--amber);margin-top:2px">${icon('alert', 16)}</span>
          <div><strong>New anime season airing:</strong> Season ${pad2(m.new_season_alert.detected_season)} (${esc(m.new_season_alert.season_title || m.new_season_alert.status)}). Update sequence-numbered fansub folder from Season ${pad2(s.active_season)}?</div>
        </div>
        <button class="btn btn-primary btn-sm" id="btn-bump-season">Use Season ${pad2(m.new_season_alert.detected_season)}</button>
      </div>
    ` : ''}

    ${m.ended_alert ? `
      <div class="alert-banner">
        <div class="alert-banner-msg">
          <span style="color:var(--amber);margin-top:2px">${icon('alert', 16)}</span>
          <div>Upstream metadata reports this show has <strong>ended</strong>. Pause monitoring to skip RSS checks?</div>
        </div>
        <button class="btn btn-secondary btn-sm" id="btn-pause-ended">${icon('pause', 13)} Pause</button>
      </div>
    ` : ''}

    <div class="detail-hero">
      ${safePosterBG ? `<div class="detail-hero-bg" style="background-image:url('${esc(safePosterBG)}')"></div>` : ''}
      <div class="detail-hero-scrim"></div>
      <div class="detail-hero-inner">
        <div class="detail-poster">
          ${m.poster_url
            ? `<img src="${esc(m.poster_url)}" alt="" />`
            : `<div class="poster-fallback">${esc(s.title)}</div>`}
        </div>
        <div class="detail-head-info">
          <h2 class="detail-title">${esc(s.title)}</h2>
          <div class="detail-meta-row">
            <span class="tag ${s.monitored ? 'tag-downloaded' : 'tag-paused'}">${s.monitored ? 'Monitored' : 'Paused'}</span>
            <span class="tag tag-accent">${s.kind === 'shows' ? 'TV' : 'Anime'}</span>
            ${m.xem_count > 0 ? `<span class="tag tag-violet" title="TheXEM scene/absolute numbering active">TheXEM</span>` : ''}
            ${m.status ? `<span class="tag tag-paused">${esc(m.status)}</span>` : ''}
            ${m.year ? `<span class="muted num" style="font-size:12.5px">${m.year}${m.network ? ` · ${esc(m.network)}` : ''}</span>` : ''}
          </div>
          ${nextEp?.air_time ? `<div style="margin-bottom:6px"><span class="tag tag-unaired">Next: S${pad2(nextEp.season)}E${pad2(nextEp.number)} · ${fmtRelative(nextEp.air_time)}</span></div>` : ''}
        </div>
        <div class="detail-rest">
          ${m.overview ? `<p class="detail-overview">${esc(m.overview)}</p>` : ''}
          <div class="detail-specs">
            <div class="spec-chip">
              <div class="spec-label">On Disk</div>
              <div class="spec-val num">${(disk.files || []).length} files · ${fmtBytes(disk.total_bytes)}</div>
            </div>
            <div class="spec-chip">
              <div class="spec-label">Monitoring</div>
              <div class="spec-val">${esc(monSummary)}${s.begin ? ` · ≥ ${esc(s.begin)}` : ''}</div>
            </div>
            <div class="spec-chip">
              <div class="spec-label">Profile / Quality</div>
              <div class="spec-val">${esc(s.profile_id || s.quality || 'Default')}</div>
            </div>
            <div class="spec-chip" title="${esc(window.__flintarrMediaRoot || '/mnt/media')}/${s.kind === 'shows' ? 'Shows' : 'Anime'}/${esc(s.folder)}">
              <div class="spec-label">Folder</div>
              <div class="spec-val mono">${esc(s.folder)}</div>
            </div>
          </div>
          ${(s.tags && s.tags.length) ? `
            <div class="detail-kv">
              <span>Tags:</span> ${s.tags.map((t) => `<span class="tag tag-accent">#${esc(t)}</span>`).join('')}
            </div>
          ` : ''}
          ${(s.alternate_names && s.alternate_names.length) ? `
            <div class="detail-kv">
              <span>Aliases:</span> ${s.alternate_names.map((a) => `<code>${esc(a)}</code>`).join('')}
            </div>
          ` : ''}
          <div class="detail-actions">
            <button class="btn btn-primary btn-sm" id="btn-edit-show">${icon('edit', 14)} Edit</button>
            <button class="btn btn-secondary btn-sm" id="btn-search-show">${icon('search', 14)} Search</button>
            <button class="btn btn-secondary btn-sm" id="btn-toggle-mon">${icon(s.monitored ? 'pause' : 'play', 14)} ${s.monitored ? 'Pause' : 'Monitor'}</button>
            ${webdavOK && (disk.files || []).length > 0 ? `<button class="btn btn-secondary btn-sm" id="btn-preview-rename">${icon('tag', 14)} Rename</button>` : ''}
            <button class="btn btn-danger btn-sm" id="btn-delete-show" aria-label="Remove show">${icon('trash', 14)} <span class="hide-mobile">Remove</span></button>
          </div>
        </div>
      </div>
    </div>

    ${seasons.length > 0 ? `
      <div class="monitor-bar">
        <div class="pill-group" id="mon-preset-pills">
          <span class="muted" style="font-size:12px;font-weight:600;margin-right:2px;flex-shrink:0">Monitor:</span>
          <button class="pill" data-preset="latest" title="Monitor only the latest season & unmonitor older seasons">Latest Season</button>
          <button class="pill" data-preset="future" title="Monitor only unaired future episodes">Future Only</button>
          <button class="pill" data-preset="all" title="Monitor all seasons & episodes">All</button>
          <button class="pill" data-preset="missing" title="Monitor only missing & upcoming episodes">Missing</button>
          <button class="pill" data-preset="none" title="Unmonitor all seasons">None</button>
        </div>
        <label style="display:inline-flex;align-items:center;gap:7px;font-size:12.5px;color:var(--text-soft);cursor:pointer;flex-shrink:0" title="Automatically monitor newly announced future seasons (like Sonarr)">
          <span class="switch"><input type="checkbox" id="chk-mon-new" ${s.monitor_new_seasons !== false ? 'checked' : ''} /><span class="switch-track"></span></span>
          <span>New Seasons</span>
        </label>
      </div>
    ` : ''}

    ${seasons.length === 0
      ? `<div class="card empty">No seasons or episode metadata yet. Run <strong>Sync Meta</strong> to fetch metadata.</div>`
      : seasons.map((sn, idx) => {
        const snMon = sn.monitored !== undefined ? sn.monitored : !sn.ignored;
        return `
        <div class="season-box">
          <div class="season-head ${idx === 0 ? 'open' : ''}" data-toggle-season="${sn.number}">
            <div class="season-title">
              <span class="season-chevron">${icon('chevronRight', 16)}</span>
              <span>Season ${pad2(sn.number)}${sn.name && sn.name !== `Season ${pad2(sn.number)}` ? ` — ${esc(sn.name)}` : ''}</span>
              <span class="tag num ${sn.on_disk >= sn.total && sn.total > 0 ? 'tag-downloaded' : 'tag-paused'}">${sn.on_disk}/${sn.total}</span>
              ${!snMon ? `<span class="tag tag-paused">Unmonitored</span>` : ''}
            </div>
            <div class="season-actions">
              <button class="btn btn-ghost btn-icon btn-sm ${snMon ? 'btn-mon-on' : 'btn-mon-off'}" data-mon-season="${sn.number}" data-monitored="${snMon ? '1' : '0'}" title="${snMon ? 'Monitored in FlexGet & Wanted — click to unmonitor season' : 'Unmonitored — click to monitor season'}" aria-label="Toggle season monitoring">
                ${icon(snMon ? 'bell' : 'bellOff', 15)}
              </button>
              <button class="btn btn-secondary btn-sm" data-search-season="${sn.number}" data-dir="${esc(sn.download_dir)}">
                ${icon('search', 14)} <span class="hide-mobile">Season</span>
              </button>
            </div>
          </div>
          <div class="season-body" data-season-body="${sn.number}" ${idx === 0 ? '' : 'hidden'}>
            <div class="ep-list">
              ${(sn.episodes || []).map((ep) => {
                const epMon = ep.monitored !== undefined ? ep.monitored : !ep.ignored;
                let stHTML = `<span class="tag tag-${esc(ep.status)}">${esc(ep.status)}</span>`;
                if (ep.status === 'downloaded' && ep.file) {
                  stHTML = `<span class="tag tag-downloaded">${ep.file.quality ? esc(ep.file.quality) : 'On Disk'}</span><span class="mono muted">${fmtBytes(ep.file.size)}</span>`;
                } else if (ep.status === 'downloading' && ep.torrent) {
                  stHTML = `<span class="tag tag-downloading">${Math.round(ep.torrent.percent_done * 100)}%</span>`;
                }
                return `
                  <div class="ep-row ${!epMon ? 'ignored' : ''}">
                    <div class="ep-col-mon">
                      <button class="btn btn-ghost btn-icon btn-sm ${epMon ? 'btn-mon-on' : 'btn-mon-off'}" data-mon-ep="${ep.number}" data-season="${sn.number}" data-monitored="${epMon ? '1' : '0'}" title="${epMon ? 'Monitored — click to unmonitor' : 'Unmonitored — click to monitor'}" aria-label="Toggle episode monitoring">
                        ${icon(epMon ? 'bell' : 'bellOff', 14)}
                      </button>
                    </div>
                    <div class="ep-col-num mono ep-num">
                      E${pad2(ep.number)}${ep.absolute_number ? `<div class="ep-num-abs">#${ep.absolute_number}</div>` : ''}
                    </div>
                    <div class="ep-col-main ep-main">
                      <div class="ep-title">${esc(ep.title || `Episode ${ep.number}`)}</div>
                      ${ep.file ? `<div class="ep-file mono" title="${esc(ep.file.filename)}">${esc(ep.file.filename)}</div>` : ''}
                    </div>
                    <div class="ep-col-meta">
                      <span class="ep-date mono">${esc(ep.air_date || 'TBA')}</span>
                      <div class="ep-status">${stHTML}</div>
                    </div>
                    <div class="ep-col-actions ep-actions">
                      ${ep.file && imdb && webdavOK ? `<button class="btn btn-ghost btn-icon btn-sm" data-sub-ep="${ep.number}" data-season="${sn.number}" data-rel="${esc(ep.file.rel_path)}" title="Subtitles" aria-label="Subtitles">${icon('subtitles', 15)}</button>` : ''}
                      <button class="btn btn-ghost btn-icon btn-sm" data-autograb-ep="${ep.number}" data-season="${sn.number}" data-abs="${ep.absolute_number || 0}" data-dir="${esc(ep.download_dir)}" title="Auto-grab top release" aria-label="Auto-grab">${icon('zap', 15)}</button>
                      <button class="btn btn-secondary btn-icon btn-sm" data-search-ep="${ep.number}" data-season="${sn.number}" data-abs="${ep.absolute_number || 0}" data-dir="${esc(ep.download_dir)}" title="Interactive search" aria-label="Search episode">${icon('search', 15)}</button>
                    </div>
                  </div>
                `;
              }).join('')}
            </div>
          </div>
        </div>
      `;
      }).join('')}
  `;

  // Accordion toggles
  root.querySelectorAll('[data-toggle-season]').forEach((head) => {
    head.addEventListener('click', (e) => {
      if (e.target.closest('button')) return;
      const num = head.dataset.toggleSeason;
      const body = root.querySelector(`[data-season-body="${num}"]`);
      const isHidden = body.hidden;
      body.hidden = !isHidden;
      head.classList.toggle('open', isHidden);
    });
  });

  // Sonarr Monitor Presets & New Seasons toggle
  root.querySelectorAll('[data-preset]').forEach((btn) => {
    btn.addEventListener('click', async () => {
      const preset = btn.dataset.preset;
      const orig = btn.textContent;
      btn.disabled = true;
      btn.textContent = 'Saving…';
      try {
        await api(`/api/series/${encodeURIComponent(s.id)}/monitor-preset`, {
          method: 'POST',
          body: { preset },
        });
        toast(`Applied "${orig}" monitoring (FlexGet validated)`, 'ok');
        window.dispatchEvent(new CustomEvent('flintarr:queue-changed'));
        renderDetail(root, seriesId);
      } catch (err) {
        btn.disabled = false;
        btn.textContent = orig;
        toast(err.message, 'err');
      }
    });
  });

  const monNewChk = root.querySelector('#chk-mon-new');
  if (monNewChk) {
    monNewChk.addEventListener('change', async (e) => {
      const checked = e.target.checked;
      e.target.disabled = true;
      try {
        await api(`/api/series/${encodeURIComponent(s.id)}`, {
          method: 'PUT',
          body: { monitor_new_seasons: checked },
        });
        toast(checked ? 'Future new seasons will be auto-monitored' : 'Only manually monitored seasons will be tracked', 'ok');
        renderDetail(root, seriesId);
      } catch (err) {
        e.target.checked = !checked;
        e.target.disabled = false;
        toast(err.message, 'err');
      }
    });
  }

  // Per-season & per-episode Sonarr monitor toggles
  root.querySelectorAll('[data-mon-season]').forEach((btn) => {
    btn.addEventListener('click', async (e) => {
      e.stopPropagation();
      const sn = Number(btn.dataset.monSeason);
      const nextMon = btn.dataset.monitored !== '1';
      btn.disabled = true;
      toast(`Updating Season ${pad2(sn)} in FlexGet…`, 'info');
      try {
        await api(`/api/series/${encodeURIComponent(s.id)}/monitor`, {
          method: 'POST',
          body: { season: sn, episode: 0, monitored: nextMon },
        });
        toast(nextMon ? `Season ${pad2(sn)} monitored` : `Season ${pad2(sn)} unmonitored`, 'ok');
        window.dispatchEvent(new CustomEvent('flintarr:queue-changed'));
        renderDetail(root, seriesId);
      } catch (err) {
        btn.disabled = false;
        toast(err.message, 'err');
      }
    });
  });

  root.querySelectorAll('[data-mon-ep]').forEach((btn) => {
    btn.addEventListener('click', async () => {
      const sn = Number(btn.dataset.season);
      const ep = Number(btn.dataset.monEp);
      const nextMon = btn.dataset.monitored !== '1';
      btn.disabled = true;
      toast(`Updating S${pad2(sn)}E${pad2(ep)} in FlexGet…`, 'info');
      try {
        await api(`/api/series/${encodeURIComponent(s.id)}/monitor`, {
          method: 'POST',
          body: { season: sn, episode: ep, monitored: nextMon },
        });
        toast(nextMon ? `S${pad2(sn)}E${pad2(ep)} monitored` : `S${pad2(sn)}E${pad2(ep)} unmonitored`, 'ok');
        window.dispatchEvent(new CustomEvent('flintarr:queue-changed'));
        renderDetail(root, seriesId);
      } catch (err) {
        btn.disabled = false;
        toast(err.message, 'err');
      }
    });
  });

  // On-demand Subtitle Picker Modal
  root.querySelectorAll('[data-sub-ep]').forEach((btn) => {
    btn.addEventListener('click', async () => {
      const sn = Number(btn.dataset.season);
      const ep = Number(btn.dataset.subEp);
      const rel = btn.dataset.rel;
      const modal = openModal(`
        <div class="modal" style="width:min(620px,100%)">
          <div class="modal-head">
            <h2>${icon('subtitles', 17)} Subtitles · S${pad2(sn)}E${pad2(ep)}</h2>
            <button class="btn btn-ghost btn-icon btn-sm" data-close-modal aria-label="Close">${icon('x', 16)}</button>
          </div>
          <div class="modal-body" id="sub-body">${loadingHTML('Querying OpenSubtitles…')}</div>
          <div class="modal-foot"><button class="btn btn-ghost" data-close-modal>Close</button></div>
        </div>
      `);
      const body = modal.querySelector('#sub-body');
      try {
        const resp = await api(`/api/subtitles?imdb=${encodeURIComponent(imdb)}&season=${sn}&ep=${ep}`);
        const list = resp.subtitles || [];
        if (!list.length) {
          body.innerHTML = `<div class="empty">No subtitles found on OpenSubtitles for ${esc(imdb)} S${pad2(sn)}E${pad2(ep)}.</div>`;
          return;
        }
        body.innerHTML = `
          <div class="detail-kv" style="margin-bottom:10px"><span>Video: <code>${esc(rel)}</code></span></div>
          <div class="item-list">
            ${list.slice(0, 20).map((sb, i) => `
              <div class="item-card" style="flex-direction:row;align-items:center">
                <div class="item-card-info">
                  <div style="display:flex;align-items:center;gap:8px;flex-wrap:wrap">
                    <span class="tag ${sb.lang === 'eng' ? 'tag-downloaded' : 'tag-accent'}">${esc(sb.lang)}</span>
                    <span class="mono">#${esc(sb.id)}</span>
                    <span class="mono muted">${esc(sb.encoding || 'UTF-8')}</span>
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
                body: { url: sb.url, lang: sb.lang, series_id: s.id, video_rel_path: rel },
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
  });

  // Preview Rename Modal
  const renameBtn = root.querySelector('#btn-preview-rename');
  if (renameBtn) {
    renameBtn.addEventListener('click', async () => {
      const modal = openModal(`
        <div class="modal">
          <div class="modal-head">
            <h2>${icon('tag', 17)} Preview Rename</h2>
            <button class="btn btn-ghost btn-icon btn-sm" data-close-modal aria-label="Close">${icon('x', 16)}</button>
          </div>
          <div class="modal-body" id="rn-body">${loadingHTML('Scanning files & checking active seeds…')}</div>
          <div class="modal-foot">
            <button class="btn btn-ghost" data-close-modal>Cancel</button>
            <button class="btn btn-primary" id="rn-exec" disabled>Rename</button>
          </div>
        </div>
      `);
      const body = modal.querySelector('#rn-body');
      const execBtn = modal.querySelector('#rn-exec');
      try {
        const resp = await api(`/api/series/${encodeURIComponent(s.id)}/rename-preview`);
        const items = resp.items || [];
        const ready = items.filter((i) => !i.seeding);
        if (!items.length) {
          body.innerHTML = `<div class="empty">All files on disk already match clean naming.</div>`;
          return;
        }
        execBtn.disabled = ready.length === 0;
        execBtn.textContent = `Rename ${ready.length} File${ready.length === 1 ? '' : 's'}`;
        body.innerHTML = `
          <div class="muted" style="font-size:12.5px;margin-bottom:10px">Target format: <code>Show - S01E01 - Episode Title WEBDL-1080p.mkv</code>. Actively seeding torrents are automatically skipped so seeding is never interrupted.</div>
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
            const res = await api(`/api/series/${encodeURIComponent(s.id)}/rename`, { method: 'POST' });
            toast(`Renamed ${res.renamed} file(s)${res.skipped_seeding ? ` (${res.skipped_seeding} seeding skipped)` : ''}`, res.ok ? 'ok' : 'err');
            closeModal();
            renderDetail(root, seriesId);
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
  }

  // Season & episode search / auto-grab
  root.querySelectorAll('[data-search-season]').forEach((btn) => {
    btn.addEventListener('click', (e) => {
      e.stopPropagation();
      const sn = Number(btn.dataset.searchSeason);
      const q = s.kind === 'anime' ? `${searchStem} 1080p` : `${s.title} S${pad2(sn)}`;
      openSearchModal({
        title: `${s.title} · S${pad2(sn)}`,
        query: q,
        kind: s.kind,
        imdb,
        seriesId: s.id,
        season: sn,
        episode: 0,
        downloadDir: btn.dataset.dir,
      });
    });
  });

  root.querySelectorAll('[data-autograb-ep]').forEach((btn) => {
    btn.addEventListener('click', async () => {
      const sn = Number(btn.dataset.season);
      const ep = Number(btn.dataset.autograbEp);
      const q = s.kind === 'anime'
        ? `${searchStem} ${pad2(ep)} 1080p`
        : `${s.title} S${pad2(sn)}E${pad2(ep)}`;
      btn.disabled = true;
      btn.innerHTML = '…';
      try {
        const resp = await api('/api/auto-grab', {
          method: 'POST',
          body: { query: q, kind: s.kind, imdb_id: imdb, series_id: s.id, season: sn, episode: ep, download_dir: btn.dataset.dir },
        });
        btn.innerHTML = icon('check', 15);
        toast(`Auto-grabbed (${resp.grabbed?.indexer}, +${resp.grabbed?.score}): ${resp.grabbed?.title}`, 'ok');
        window.dispatchEvent(new CustomEvent('flintarr:queue-changed'));
      } catch (err) {
        btn.disabled = false;
        btn.innerHTML = icon('zap', 15);
        toast(`Auto-grab failed: ${err.message}`, 'err');
      }
    });
  });

  root.querySelectorAll('[data-search-ep]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const sn = Number(btn.dataset.season);
      const ep = Number(btn.dataset.searchEp);
      const q = s.kind === 'anime'
        ? `${searchStem} ${pad2(ep)} 1080p`
        : `${s.title} S${pad2(sn)}E${pad2(ep)}`;
      openSearchModal({
        title: `${s.title} S${pad2(sn)}E${pad2(ep)}`,
        query: q,
        kind: s.kind,
        imdb,
        seriesId: s.id,
        season: sn,
        episode: ep,
        downloadDir: btn.dataset.dir,
      });
    });
  });

  const bumpBtn = root.querySelector('#btn-bump-season');
  if (bumpBtn) {
    bumpBtn.addEventListener('click', async () => {
      bumpBtn.disabled = true;
      try {
        await api(`/api/series/${encodeURIComponent(s.id)}`, {
          method: 'PUT',
          body: { active_season: m.new_season_alert.detected_season },
        });
        toast(`Bumped active season to Season ${pad2(m.new_season_alert.detected_season)}`, 'ok');
        renderDetail(root, seriesId);
      } catch (err) {
        bumpBtn.disabled = false;
        toast(err.message, 'err');
      }
    });
  }

  const pauseEndedBtn = root.querySelector('#btn-pause-ended');
  if (pauseEndedBtn) pauseEndedBtn.addEventListener('click', () => toggleMonitored(false));

  async function toggleMonitored(val) {
    try {
      await api(`/api/series/${encodeURIComponent(s.id)}`, { method: 'PUT', body: { monitored: val } });
      toast(val ? 'Monitoring resumed' : 'Monitoring paused', 'ok');
      renderDetail(root, seriesId);
    } catch (err) {
      toast(err.message, 'err');
    }
  }

  root.querySelector('#btn-toggle-mon').addEventListener('click', () => toggleMonitored(!s.monitored));
  root.querySelector('#btn-search-show').addEventListener('click', () => {
    openSearchModal({
      title: s.title,
      query: s.kind === 'anime' ? `${searchStem} 1080p` : s.title,
      kind: s.kind,
      imdb,
      seriesId: s.id,
      season: s.active_season,
      downloadDir: `${window.__flintarrMediaRoot || '/mnt/media'}/${s.kind === 'shows' ? 'Shows' : 'Anime'}/${s.folder}/Season ${pad2(s.active_season)}`,
    });
  });

  root.querySelector('#btn-delete-show').addEventListener('click', async () => {
    if (!confirm(`Remove "${s.title}" from FlexGet watchlist?\n(Existing media files on the NAS will NOT be deleted.)`)) return;
    try {
      await api(`/api/series/${encodeURIComponent(s.id)}`, { method: 'DELETE' });
      toast(`Removed "${s.title}" from watchlist`, 'ok');
      window.location.hash = '#/series';
    } catch (err) {
      toast(err.message, 'err');
    }
  });

  root.querySelector('#btn-edit-show').addEventListener('click', () => {
    const nextCode = nextEp ? `S${pad2(nextEp.season)}E${pad2(nextEp.number)}` : '';
    const modal = openModal(`
      <div class="modal">
        <div class="modal-head">
          <h2>${icon('edit', 17)} Edit · ${esc(s.title)}</h2>
          <button class="btn btn-ghost btn-icon btn-sm" data-close-modal aria-label="Close">${icon('x', 16)}</button>
        </div>
        <div class="modal-body">
          <div class="form-grid">
            <div class="field">
              <label>Folder Name</label>
              <input class="input" id="ed-folder" value="${esc(s.folder)}" />
            </div>
            ${s.kind === 'anime' ? `
              <div class="field">
                <label>Sequence-Numbered Folder Fallback</label>
                <input class="input" id="ed-season" type="number" min="1" value="${s.active_season}" />
              </div>
            ` : ''}
            <div class="field">
              <label>Monitor New Seasons</label>
              <select class="select" id="ed-mon-new">
                <option value="1" ${s.monitor_new_seasons !== false ? 'selected' : ''}>Yes — auto-monitor newly announced seasons</option>
                <option value="0" ${s.monitor_new_seasons === false ? 'selected' : ''}>No — only seasons I monitor manually</option>
              </select>
            </div>
            <div class="field">
              <label>Quality Profile</label>
              <select class="select" id="ed-profile">
                <option value="">Default (${s.kind === 'shows' ? 'TV 1080p' : 'Anime 1080p'})</option>
                ${profiles.map((p) => `<option value="${esc(p.id)}" ${s.profile_id === p.id ? 'selected' : ''}>${esc(p.name)}</option>`).join('')}
              </select>
            </div>
            <div class="field">
              <label>Begin Watermark ${nextCode ? `<a href="#" id="ed-set-next" style="color:var(--accent)">Use ${nextCode}</a>` : ''}</label>
              <input class="input" id="ed-begin" value="${esc(s.begin || '')}" placeholder="e.g. S02E11" />
            </div>
            <div class="field">
              <label>FlexGet Quality Override</label>
              <select class="select" id="ed-quality">
                <option value="" ${!s.quality ? 'selected' : ''}>Task Default</option>
                <option value="1080p" ${s.quality === '1080p' ? 'selected' : ''}>1080p</option>
                <option value="720p-1080p" ${s.quality === '720p-1080p' ? 'selected' : ''}>720p-1080p</option>
                <option value="720p" ${s.quality === '720p' ? 'selected' : ''}>720p</option>
              </select>
            </div>
            <div class="field">
              <label>Preferred Release Group</label>
              <input class="input" id="ed-group" value="${esc(s.from_group || '')}" placeholder="e.g. SubGroup" />
            </div>
            <div class="field">
              <label>Tags (comma separated)</label>
              <input class="input" id="ed-tags" value="${esc((s.tags || []).join(', '))}" placeholder="e.g. favorites, dual-audio" />
            </div>
            <div class="field">
              <label>Must Contain</label>
              <input class="input mono" id="ed-must" value="${esc((s.must_contain || []).join(', '))}" placeholder="e.g. MultiSub" />
            </div>
            <div class="field">
              <label>Must Not Contain</label>
              <input class="input mono" id="ed-mustnot" value="${esc((s.must_not_contain || []).join(', '))}" placeholder="e.g. Dub, Hardsub" />
            </div>
            <div class="field">
              <label>Season Offset <span class="muted" style="font-weight:400">(scene numbering shift)</span></label>
              <input class="input mono" id="ed-season-offset" type="number" value="${s.season_offset || 0}" placeholder="0" />
            </div>
            <div class="field">
              <label>Episode Offset <span class="muted" style="font-weight:400">(e.g. +12 for split cours)</span></label>
              <input class="input mono" id="ed-ep-offset" type="number" value="${s.episode_offset || 0}" placeholder="0" />
            </div>
            <div class="field full">
              <label>Alternate Names / Romaji Aliases (one per line)</label>
              <textarea class="textarea" id="ed-aliases">${esc((s.alternate_names || []).join('\n'))}</textarea>
            </div>
          </div>
        </div>
        <div class="modal-foot">
          <button class="btn btn-ghost" data-close-modal>Cancel</button>
          <button class="btn btn-primary" id="ed-save">${icon('check', 15)} Save & Validate</button>
        </div>
      </div>
    `);

    const setNextLink = modal.querySelector('#ed-set-next');
    if (setNextLink) {
      setNextLink.addEventListener('click', (e) => {
        e.preventDefault();
        modal.querySelector('#ed-begin').value = nextCode;
      });
    }

    modal.querySelector('#ed-save').addEventListener('click', async (e) => {
      const btn = e.currentTarget;
      btn.disabled = true;
      btn.textContent = 'Validating…';
      try {
        const splitList = (v) => v.split(/[\n,]/).map((x) => x.trim()).filter(Boolean);
        const body = {
          folder: modal.querySelector('#ed-folder').value.trim(),
          monitor_new_seasons: modal.querySelector('#ed-mon-new').value === '1',
          profile_id: modal.querySelector('#ed-profile').value,
          begin: modal.querySelector('#ed-begin').value.trim(),
          quality: modal.querySelector('#ed-quality').value,
          from_group: modal.querySelector('#ed-group').value.trim(),
          tags: splitList(modal.querySelector('#ed-tags').value),
          must_contain: splitList(modal.querySelector('#ed-must').value),
          must_not_contain: splitList(modal.querySelector('#ed-mustnot').value),
          season_offset: Number(modal.querySelector('#ed-season-offset').value) || 0,
          episode_offset: Number(modal.querySelector('#ed-ep-offset').value) || 0,
          alternate_names: splitList(modal.querySelector('#ed-aliases').value),
        };
        const snIn = modal.querySelector('#ed-season');
        if (snIn) body.active_season = Number(snIn.value) || 1;
        await api(`/api/series/${encodeURIComponent(s.id)}`, { method: 'PUT', body });
        toast('Saved & validated with FlexGet', 'ok');
        closeModal();
        renderDetail(root, seriesId);
      } catch (err) {
        btn.disabled = false;
        btn.innerHTML = `${icon('check', 15)} Save & Validate`;
        toast(`Save failed: ${err.message}`, 'err');
      }
    });
  });
}
