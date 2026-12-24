import { api, esc, loadingHTML, fmtBytes, openModal, closeModal, toast } from '../api.js';
import { icon } from '../icons.js';
import { openSearchModal } from './search_modal.js';

const TYPE_LABELS = {
  book: { label: 'Books', singular: 'Book' },
  comic: { label: 'Comics', singular: 'Comic' },
  music: { label: 'Music', singular: 'Music' },
};

const viewState = new Map();

function stateFor(mediaType) {
  if (!viewState.has(mediaType)) {
    viewState.set(mediaType, { filter: 'all', searchText: '' });
  }
  return viewState.get(mediaType);
}

function labelsFor(mediaType, spec) {
  const fallback = TYPE_LABELS[mediaType] || {
    label: mediaType.charAt(0).toUpperCase() + mediaType.slice(1) + 's',
    singular: mediaType.charAt(0).toUpperCase() + mediaType.slice(1),
  };
  return {
    label: spec?.label || fallback.label,
    singular: spec?.singular || fallback.singular,
  };
}

function isOnDisk(item) {
  return Boolean(item.on_disk || item.status === 'on_disk');
}

function normalizePath(p) {
  return String(p || '').replace(/\/+$/, '');
}

export async function renderLibraryType(root, mediaType) {
  const typePath = encodeURIComponent(mediaType);
  const st = stateFor(mediaType);
  root.innerHTML = loadingHTML(`Loading ${mediaType} library…`);

  let data;
  let settings = {};
  try {
    const [libData, cfg] = await Promise.all([
      api(`/api/library/${typePath}`),
      api('/api/settings').catch(() => ({})),
    ]);
    data = libData;
    settings = cfg || {};
  } catch (err) {
    root.innerHTML = `<div class="card empty">Failed to load ${esc(mediaType)} library: ${esc(err.message)}</div>`;
    return;
  }

  const spec = data?.type && typeof data.type === 'object' ? data.type : null;
  const { label, singular } = labelsFor(mediaType, spec);
  const all = Array.isArray(data?.items) ? data.items : [];
  const untracked = Array.isArray(data?.untracked_disk) ? data.untracked_disk : [];

  const configuredRoots = (Array.isArray(settings.root_folders) ? settings.root_folders : [])
    .filter((rf) => rf && rf.path && (!rf.media_type || rf.media_type === mediaType));

  const mediaRoot = normalizePath(settings.media_root || window.__flintarrMediaRoot || '');
  const subDir = spec?.sub_dir ? String(spec.sub_dir).replace(/^\/+|\/+$/g, '') : '';
  const defaultRoot = mediaRoot && subDir ? normalizePath(`${mediaRoot}/${subDir}`) : '';

  const countOnDisk = () => all.filter(isOnDisk).length;
  const countMonitored = () => all.filter((it) => it.monitored).length;
  const countMissing = () => all.filter((it) => !isOnDisk(it)).length;

  function counts() {
    return {
      all: Number.isFinite(data?.total) ? data.total : all.length,
      monitored: Number.isFinite(data?.monitored) ? data.monitored : countMonitored(),
      onDisk: Number.isFinite(data?.on_disk) ? data.on_disk : countOnDisk(),
      missing: Number.isFinite(data?.missing) ? data.missing : countMissing(),
    };
  }

  function rootPathFor(item) {
    return String(item.root_path || '').trim();
  }

  function draw() {
    const listEl = root.querySelector('#lib-list');
    const c = counts();
    root.querySelector('#lib-count-all').textContent = String(c.all);
    root.querySelector('#lib-count-ondisk').textContent = String(c.onDisk);
    root.querySelector('#lib-count-missing').textContent = String(c.missing);

    let list = all.filter((item) => {
      const onDisk = isOnDisk(item);
      if (st.filter === 'monitored' && !item.monitored) return false;
      if (st.filter === 'on_disk' && !onDisk) return false;
      if (st.filter === 'missing' && onDisk) return false;
      if (st.searchText) {
        const hay = `${item.title || ''} ${item.year || ''} ${item.folder || ''} ${(item.tags || []).join(' ')}`.toLowerCase();
        if (!hay.includes(st.searchText.toLowerCase())) return false;
      }
      return true;
    });

    list.sort((a, b) => {
      const ta = String(a.title || '');
      const tb = String(b.title || '');
      const cmp = ta.localeCompare(tb);
      if (cmp !== 0) return cmp;
      return (a.year || 0) - (b.year || 0);
    });

    if (!list.length) {
      const msg = all.length
        ? `No ${esc(label.toLowerCase())} match this filter.`
        : `No ${esc(label.toLowerCase())} yet. Use <strong>+ Add ${esc(singular)}</strong> to get started.`;
      listEl.innerHTML = `<div class="card empty">${msg}</div>`;
      return;
    }

    listEl.innerHTML = `<div class="item-list">${list.map((item) => {
      const onDisk = isOnDisk(item);
      const tagLabel = onDisk ? 'On Disk' : 'Missing';
      const tagClass = onDisk ? 'tag-downloaded' : 'tag-missing';
      const fileCount = Array.isArray(item.files) ? item.files.length : 0;
      const rootPath = rootPathFor(item);
      const showRoot = rootPath && normalizePath(rootPath) !== defaultRoot;
      const thumb = item.poster_url
        ? `<img src="${esc(item.poster_url)}" alt="" loading="lazy" style="width:42px;height:60px;object-fit:cover;border-radius:6px;flex-shrink:0;background:var(--surface-3)" />`
        : '';
      return `
        <div class="item-card ${item.monitored ? '' : 'paused'}" data-item-id="${esc(item.id)}">
          <div class="item-card-main">
            ${thumb}
            <div class="item-card-info">
              <div class="item-card-title">
                ${esc(item.title)}
                ${item.year ? `<span class="muted" style="font-weight:400">(${esc(item.year)})</span>` : ''}
                ${item.rating ? `<span class="tag tag-accent num" style="margin-left:6px">${Number(item.rating).toFixed(1)}</span>` : ''}
              </div>
              <div class="item-card-meta">
                <span class="tag ${tagClass}">${esc(tagLabel)}</span>
                ${!item.monitored ? `<span class="tag tag-paused">Paused</span>` : ''}
                <span class="num">${fileCount} file${fileCount === 1 ? '' : 's'}</span>
                <span class="num">${fmtBytes(item.total_bytes)}</span>
                ${showRoot ? `<span class="tag tag-accent" title="${esc(rootPath)}">${icon('hardDrive', 11)} ${esc(rootPath)}</span>` : ''}
              </div>
            </div>
          </div>
          <div class="item-card-actions">
            <button class="btn btn-secondary btn-sm" data-action="search" title="Interactive Search">${icon('search', 13)} <span class="hide-mobile">Search</span></button>
            <button class="btn btn-secondary btn-sm" data-action="toggle" title="${item.monitored ? 'Pause monitoring' : 'Resume monitoring'}">${item.monitored ? icon('bellOff', 13) : icon('bell', 13)} <span class="hide-mobile">${item.monitored ? 'Pause' : 'Monitor'}</span></button>
            <button class="btn btn-danger btn-sm" data-action="remove" title="Remove from library">${icon('trash', 13)} <span class="hide-mobile">Remove</span></button>
          </div>
        </div>
      `;
    }).join('')}</div>`;

    listEl.querySelectorAll('[data-item-id]').forEach((card) => {
      const id = card.dataset.itemId;
      const item = all.find((it) => it.id === id);
      if (!item) return;

      card.querySelector('[data-action="search"]').addEventListener('click', () => {
        openSearchModal({
          title: `${singular}: ${item.title}`,
          query: item.year ? `${item.title} ${item.year}` : item.title,
          kind: mediaType,
          movieTitle: item.title,
          downloadDir: item.download_dir || '',
        });
      });

      card.querySelector('[data-action="toggle"]').addEventListener('click', async (e) => {
        const btn = e.currentTarget;
        btn.disabled = true;
        try {
          await api(`/api/library/${typePath}/${encodeURIComponent(item.id)}`, {
            method: 'PUT',
            body: { monitored: !item.monitored },
          });
          toast(`${item.title}: ${item.monitored ? 'Paused' : 'Monitoring resumed'}`, 'ok');
          await renderLibraryType(root, mediaType);
        } catch (err) {
          btn.disabled = false;
          toast(`Update failed: ${err.message}`, 'err');
        }
      });

      card.querySelector('[data-action="remove"]').addEventListener('click', async (e) => {
        const ok = window.confirm(`Remove "${item.title}" from ${label}?\n\nFiles on disk are NOT deleted.`);
        if (!ok) return;
        const btn = e.currentTarget;
        btn.disabled = true;
        try {
          await api(`/api/library/${typePath}/${encodeURIComponent(item.id)}`, { method: 'DELETE' });
          toast(`Removed "${item.title}" from ${label}`, 'ok');
          await renderLibraryType(root, mediaType);
        } catch (err) {
          btn.disabled = false;
          toast(`Remove failed: ${err.message}`, 'err');
        }
      });
    });
  }

  function openAddModal() {
    const discoverHints = {
      book: 'Search OpenLibrary (title, author, or ISBN)…',
      comic: 'Search AniList Manga & Comics…',
      music: 'Search MusicBrainz (album or artist)…',
    };
    let selectedMeta = null;

    const yearField = `<div class="field">
        <label for="lib-f-year">Year <span class="muted">(optional)</span></label>
        <input class="input" id="lib-f-year" type="number" min="1" max="9999" placeholder="e.g. 2024" />
      </div>`;
    const rootField = configuredRoots.length ? `<div class="field full">
        <label for="lib-f-root">Root Path <span class="muted">(optional)</span></label>
        <select class="select" id="lib-f-root">
          <option value="">Default location</option>
          ${configuredRoots.map((rf) => `<option value="${esc(rf.path)}">${esc(rf.label ? `${rf.label} — ${rf.path}` : rf.path)}</option>`).join('')}
        </select>
      </div>` : '';
    const monitoredField = `<div class="field full">
        <label style="justify-content:flex-start;cursor:pointer">
          <span class="switch"><input type="checkbox" id="lib-f-monitored" checked /><span class="switch-track"></span></span>
          <span>Monitored</span>
        </label>
      </div>`;

    const modal = openModal(`
      <div class="modal" style="width:min(580px,100%)">
        <div class="modal-head">
          <h2>${icon('plus', 17)} Add ${esc(singular)}</h2>
          <button class="btn btn-ghost btn-icon btn-sm" data-close-modal aria-label="Close">${icon('x', 16)}</button>
        </div>
        <div class="modal-body">
          <div style="display:flex;gap:8px;margin-bottom:10px">
            <input class="input" id="lib-f-lookup" placeholder="${esc(discoverHints[mediaType] || `Search ${label}…`)}" autocomplete="off" style="flex:1" />
            <button class="btn btn-secondary btn-sm" id="lib-f-lookup-btn" type="button">${icon('search', 14)} Lookup</button>
          </div>
          <div id="lib-f-results" style="display:flex;flex-direction:column;gap:6px;margin-bottom:12px;max-height:220px;overflow-y:auto"></div>
          <div class="form-grid">
            <div class="field full">
              <label for="lib-f-title">Title</label>
              <input class="input" id="lib-f-title" placeholder="${esc(singular)} title…" autocomplete="off" />
            </div>
            ${yearField}
            ${rootField}
            ${monitoredField}
          </div>
        </div>
        <div class="modal-foot">
          <button class="btn btn-ghost" data-close-modal>Cancel</button>
          <button class="btn btn-primary" id="lib-f-submit">${icon('check', 15)} Add ${esc(singular)}</button>
        </div>
      </div>
    `);

    const lookupInput = modal.querySelector('#lib-f-lookup');
    const lookupBtn = modal.querySelector('#lib-f-lookup-btn');
    const resultsEl = modal.querySelector('#lib-f-results');
    const titleInput = modal.querySelector('#lib-f-title');
    const yearInput = modal.querySelector('#lib-f-year');
    const submitBtn = modal.querySelector('#lib-f-submit');
    lookupInput.focus();

    async function runLookup() {
      const q = lookupInput.value.trim();
      if (!q) {
        resultsEl.innerHTML = '';
        return;
      }
      lookupBtn.disabled = true;
      resultsEl.innerHTML = `<div class="muted" style="font-size:12.5px;padding:6px 2px">Searching…</div>`;
      try {
        const resp = await api(`/api/discover?kind=${typePath}&q=${encodeURIComponent(q)}`);
        const hits = Array.isArray(resp?.results) ? resp.results : [];
        if (!hits.length) {
          resultsEl.innerHTML = `<div class="muted" style="font-size:12.5px;padding:6px 2px">No catalog matches found. You can still type a title below.</div>`;
          return;
        }
        resultsEl.innerHTML = hits.map((h, idx) => `
          <button type="button" class="item-card" data-hit="${idx}" style="background:var(--surface-2);flex-direction:row;align-items:center;text-align:left;cursor:pointer;padding:8px 10px;border:1px solid var(--border)">
            ${h.poster_url ? `<img src="${esc(h.poster_url)}" alt="" loading="lazy" style="width:36px;height:52px;object-fit:cover;border-radius:4px;flex-shrink:0" />` : ''}
            <div class="item-card-info" style="min-width:0;flex:1">
              <div style="font-weight:600;font-size:13px">${esc(h.title)} ${h.year ? `<span class="muted">(${esc(h.year)})</span>` : ''}</div>
              <div class="muted" style="font-size:11.5px;display:flex;gap:6px;flex-wrap:wrap;align-items:center">
                ${h.subtitle ? `<span>${esc(h.subtitle)}</span>` : ''}
                ${h.rating ? `<span class="tag tag-accent">${Number(h.rating).toFixed(1)}</span>` : ''}
                ${h.in_library ? `<span class="tag tag-downloaded">In Library</span>` : ''}
              </div>
            </div>
          </button>
        `).join('');
        resultsEl.querySelectorAll('[data-hit]').forEach((el) => {
          el.addEventListener('click', () => {
            const h = hits[Number(el.dataset.hit)];
            if (!h) return;
            selectedMeta = h;
            titleInput.value = h.title || '';
            if (yearInput) yearInput.value = h.year ? String(h.year) : '';
            resultsEl.innerHTML = `<div class="tag tag-accent" style="align-self:flex-start">Selected: ${esc(h.title)}${h.year ? ` (${esc(h.year)})` : ''}</div>`;
          });
        });
      } catch (err) {
        resultsEl.innerHTML = `<div class="muted" style="font-size:12.5px;padding:6px 2px">Lookup error: ${esc(err.message)}</div>`;
      } finally {
        lookupBtn.disabled = false;
      }
    }

    lookupBtn.addEventListener('click', runLookup);
    lookupInput.addEventListener('keydown', (e) => {
      if (e.key === 'Enter') {
        e.preventDefault();
        runLookup();
      }
    });

    async function submit() {
      const title = titleInput.value.trim();
      if (!title) {
        toast(`Enter a ${singular.toLowerCase()} title`, 'err');
        titleInput.focus();
        return;
      }
      const year = Number(yearInput?.value) || 0;
      const rootEl = modal.querySelector('#lib-f-root');
      const rootPath = rootEl ? rootEl.value.trim() : '';
      const monitored = Boolean(modal.querySelector('#lib-f-monitored')?.checked);
      const body = { title, year, monitored };
      if (rootPath) body.root_path = rootPath;
      if (selectedMeta) {
        if (selectedMeta.poster_url) body.poster_url = selectedMeta.poster_url;
        if (selectedMeta.overview) body.overview = selectedMeta.overview;
        if (selectedMeta.rating) body.rating = selectedMeta.rating;
        if (selectedMeta.external_ids) body.external_ids = selectedMeta.external_ids;
      }

      submitBtn.disabled = true;
      try {
        await api(`/api/library/${typePath}`, { method: 'POST', body });
        toast(`Added "${title}" to ${label}`, 'ok');
        closeModal();
        await renderLibraryType(root, mediaType);
      } catch (err) {
        submitBtn.disabled = false;
        toast(`Add failed: ${err.message}`, 'err');
      }
    }

    submitBtn.addEventListener('click', submit);
    titleInput.addEventListener('keydown', (e) => {
      if (e.key === 'Enter') submit();
    });
  }

  const c = counts();
  root.innerHTML = `
    <div class="card" style="padding:14px 16px;margin-bottom:12px">
      <div style="display:flex;align-items:center;justify-content:space-between;gap:10px;flex-wrap:wrap;margin-bottom:10px">
        <div>
          <div style="font-size:17px;font-weight:700;display:flex;align-items:center;gap:8px">${esc(label)}</div>
          <div class="item-card-meta" style="margin-top:3px">
            <span>Total <strong class="num" id="lib-count-all">${c.all}</strong></span>
            <span>· On Disk <strong class="num" id="lib-count-ondisk">${c.onDisk}</strong></span>
            <span>· Missing <strong class="num" id="lib-count-missing">${c.missing}</strong></span>
          </div>
        </div>
        <button class="btn btn-primary btn-sm" id="lib-add-btn">${icon('plus', 13)} Add ${esc(singular)}</button>
      </div>
      <div class="toolbar-row">
        <div class="pill-group" id="lib-pills">
          <button class="pill ${st.filter === 'all' ? 'active' : ''}" data-f="all">All</button>
          <button class="pill ${st.filter === 'monitored' ? 'active' : ''}" data-f="monitored">Monitored</button>
          <button class="pill ${st.filter === 'on_disk' ? 'active' : ''}" data-f="on_disk">On Disk</button>
          <button class="pill ${st.filter === 'missing' ? 'active' : ''}" data-f="missing">Missing</button>
        </div>
        <input class="input" id="lib-filter-q" value="${esc(st.searchText)}" placeholder="Filter ${esc(label.toLowerCase())}…" style="flex:1;min-width:160px" />
      </div>
    </div>

    ${untracked.length > 0 ? `
      <div class="alert-banner" id="lib-import-banner">
        <div class="alert-banner-msg">
          <span style="color:var(--amber);margin-top:2px">${icon('hardDrive', 16)}</span>
          <div>Found <strong>${untracked.length}</strong> untracked ${esc(singular.toLowerCase())} folder${untracked.length === 1 ? '' : 's'} on disk.</div>
        </div>
        <button class="btn btn-primary btn-sm" id="lib-import-btn">${icon('download', 14)} Import ${untracked.length} from Disk</button>
      </div>
    ` : ''}

    <div id="lib-list"></div>
  `;

  root.querySelector('#lib-add-btn').addEventListener('click', openAddModal);

  const importBtn = root.querySelector('#lib-import-btn');
  if (importBtn) {
    importBtn.addEventListener('click', async () => {
      importBtn.disabled = true;
      importBtn.textContent = 'Importing…';
      try {
        const resp = await api(`/api/library/${typePath}/import`, { method: 'POST' });
        const n = Number(resp?.imported ?? (resp?.items || []).length);
        toast(`Imported ${n} ${singular.toLowerCase()}${n === 1 ? '' : 's'} from disk`, 'ok');
        await renderLibraryType(root, mediaType);
      } catch (err) {
        importBtn.disabled = false;
        importBtn.innerHTML = `${icon('download', 14)} Import ${untracked.length} from Disk`;
        toast(`Import failed: ${err.message}`, 'err');
      }
    });
  }

  root.querySelectorAll('#lib-pills [data-f]').forEach((btn) => {
    btn.addEventListener('click', () => {
      st.filter = btn.dataset.f;
      root.querySelectorAll('#lib-pills [data-f]').forEach((b) => b.classList.toggle('active', b === btn));
      draw();
    });
  });

  root.querySelector('#lib-filter-q').addEventListener('input', (e) => {
    st.searchText = e.target.value;
    draw();
  });

  draw();
}
