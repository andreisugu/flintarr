import { api, apiUrl, esc, pad2, loadingHTML, toast, applyTheme, getStoredTheme } from '../api.js';
import { icon } from '../icons.js';

let secTab = 'general'; // 'general' | 'media' | 'downloads' | 'indexers' | 'profiles' | 'connections'

function splitCSV(str) {
  return String(str || '').split(',').map((s) => s.trim()).filter(Boolean);
}

function formatOverridesText(map) {
  return Object.entries(map || {}).map(([k, v]) => `${k}:${v}`).join(', ');
}

function parseOverridesText(str) {
  const out = {};
  for (const part of splitCSV(str)) {
    const idx = part.lastIndexOf(':');
    if (idx <= 0) continue;
    const k = part.slice(0, idx).trim();
    const v = Number(part.slice(idx + 1).trim());
    if (k && Number.isFinite(v)) out[k] = Math.trunc(v);
  }
  return out;
}

export async function renderSettings(root) {
  root.innerHTML = loadingHTML('Loading Settings…');
  let cfg;
  try {
    cfg = await api('/api/settings');
  } catch (err) {
    root.innerHTML = `<div class="card empty">Failed to load settings: ${esc(err.message)}</div>`;
    return;
  }

  let formats = (cfg.scoring?.formats || []).map((f) => ({ ...f }));
  let profiles = (cfg.profiles || []).map((p) => ({
    ...p,
    must_contain_text: (p.must_contain || []).join(', '),
    must_not_contain_text: (p.must_not_contain || []).join(', '),
    overrides_text: formatOverridesText(p.score_overrides),
  }));
  let customIndexers = (cfg.custom_indexers || []).map((ci) => ({
    ...ci,
    api_key: '',
    categories_text: (ci.categories || []).join(', '),
  }));
  let mediaServers = (cfg.media_servers || []).map((ms) => ({
    ...ms,
    api_key: '',
    sections_text: (ms.section_ids || []).join(', '),
  }));
  let rootFolders = (cfg.root_folders || []).map((rf) => ({ ...rf }));
  let importLists = (cfg.import_lists || []).map((il) => ({ ...il }));
  let searchPrefs = {
    episode_min_mb: cfg.search_prefs?.episode_min_mb ?? 100,
    episode_compact_mb: cfg.search_prefs?.episode_compact_mb ?? 1024,
    episode_large_mb: cfg.search_prefs?.episode_large_mb ?? 1536,
    episode_bloated_mb: cfg.search_prefs?.episode_bloated_mb ?? 2560,
    movie_max_gb: cfg.search_prefs?.movie_max_gb ?? 0,
    must_contain_text: (cfg.search_prefs?.must_contain || []).join(', '),
    must_not_contain_text: (cfg.search_prefs?.must_not_contain || []).join(', '),
  };
  let namingCfg = {
    use_season_folders: cfg.naming?.use_season_folders !== false,
    season_folder_format: cfg.naming?.season_folder_format || 'Season {Season:00}',
    episode_format: cfg.naming?.episode_format || '{Series Title} - S{Season:00}E{Episode:00} - {Episode Title} {Quality Title}',
    include_episode_title: cfg.naming?.include_episode_title !== false,
    include_quality_title: cfg.naming?.include_quality_title !== false,
    movie_folder_format: cfg.naming?.movie_folder_format || '{Movie Title} ({Year})',
    movie_file_format: cfg.naming?.movie_file_format || '{Movie Title} ({Year}) {Quality Title}',
  };
  let namingPreview = cfg.naming_preview || { episode_path: '', movie_folder: '', movie_file: '' };
  let uiPrefs = {
    default_route: cfg.ui_prefs?.default_route || 'calendar',
    calendar_week_start: cfg.ui_prefs?.calendar_week_start || 'monday',
    time_format: cfg.ui_prefs?.time_format || '24h',
    enabled_libraries: Array.isArray(cfg.ui_prefs?.enabled_libraries)
      ? [...cfg.ui_prefs.enabled_libraries]
      : ['movies', 'book', 'comic', 'music'],
  };
  let dlCfg = {
    enabled: Boolean(cfg.downloader_config?.enabled),
    backend: cfg.downloader_config?.backend || 'transmission',
    host: cfg.downloader_config?.host || '127.0.0.1',
    port: cfg.downloader_config?.port || 9091,
    url: cfg.downloader_config?.url || '',
    user: cfg.downloader_config?.user || '',
    pass: '',
    pass_configured: Boolean(cfg.downloader_config?.pass_configured),
    api_key: '',
    api_key_configured: Boolean(cfg.downloader_config?.api_key_configured),
    web_ui_url: cfg.downloader_config?.web_ui_url || '',
  };
  let stCfg = {
    enabled: Boolean(cfg.storage_config?.enabled),
    mode: cfg.storage_config?.mode || 'auto',
    use_hardlinks: cfg.storage_config?.use_hardlinks !== false,
    webdav_url: cfg.storage_config?.webdav_url || '',
    webdav_user: cfg.storage_config?.webdav_user || '',
    webdav_pass: '',
    webdav_pass_configured: Boolean(cfg.storage_config?.webdav_pass_configured),
    webdav_prefix: cfg.storage_config?.webdav_prefix || '/media/',
    download_path_map: cfg.storage_config?.download_path_map || '',
  };
  let genCfg = {
    subtitle_langs: cfg.general_config?.subtitle_langs || '',
    rescan_webhook_url: cfg.general_config?.rescan_webhook_url || '',
    wanted_cooldown_hours: cfg.general_config?.wanted_cooldown_hours || 12,
    effective_rescan_webhook_url: cfg.general_config?.effective_rescan_webhook_url || '',
  };

  const presets = Array.isArray(cfg.presets) ? cfg.presets : [];
  let breaker = cfg.breaker || {};
  const catalog = cfg.indexer_catalog || [];
  const indexers = { ...(cfg.indexers || {}) };

  function renderBreakerBadge(id) {
    const st = breaker[id];
    if (!st || !st.open) return '';
    return `<span class="tag tag-missing" title="${esc(st.last_error || 'Circuit open')}">BACKOFF (${st.consecutive_failures}x)</span>`;
  }

  function renderSection() {
    const body = root.querySelector('#cfg-body');

    if (secTab === 'general') {
      const theme = getStoredTheme();
      const origin = window.location.origin + (window.__flintarrBasePath || '').replace(/\/+$/, '');
      const apiKey = cfg.api_key || '';
      const libSet = new Set(uiPrefs.enabled_libraries);
      const compatApps = [
        { label: 'Sonarr (v3/v4)', url: `${origin}/sonarr`, desc: 'TV Shows, Anime, Episodes, Queue & Calendar' },
        { label: 'Radarr (v3/v5)', url: `${origin}/radarr`, desc: 'Movies, Upgrades, Queue & Calendar' },
        { label: 'Prowlarr (v1 + Torznab)', url: `${origin}/prowlarr`, desc: 'Configured Indexers, Stats, Search & Torznab XML' },
        { label: 'Bazarr (v1)', url: `${origin}/bazarr`, desc: 'Subtitles, Missing Counts & Keyless Downloads' },
        { label: 'Seerr / Jellyseerr (v1)', url: `${origin}/seerr`, desc: 'Discover, Search & One-Tap Requests' },
      ];
      body.innerHTML = `
        <div class="card">
          <div class="card-head">
            <div>
              <h3 class="card-title">${icon('sparkles', 16)} Appearance &amp; Interface</h3>
              <div class="card-sub">Theme, default page, calendar layout, and visible sidebar libraries</div>
            </div>
            <button class="btn btn-primary btn-sm" id="ui-prefs-save">${icon('check', 13)} Save UI</button>
          </div>
          <div style="margin-bottom:14px">
            <div class="muted" style="font-size:12px;margin-bottom:6px">Theme</div>
            <div class="pill-group" id="theme-pills">
              <button class="pill ${theme === 'dark' ? 'active' : ''}" data-theme-choice="dark">Dark</button>
              <button class="pill ${theme === 'light' ? 'active' : ''}" data-theme-choice="light">Light</button>
              <button class="pill ${theme === 'system' ? 'active' : ''}" data-theme-choice="system">System</button>
            </div>
          </div>
          <div class="form-grid">
            <div class="field">
              <label>Default Landing Page</label>
              <select class="select" id="ui-default-route">
                <option value="calendar" ${uiPrefs.default_route === 'calendar' ? 'selected' : ''}>Calendar</option>
                <option value="series" ${uiPrefs.default_route === 'series' ? 'selected' : ''}>Series</option>
                <option value="movies" ${uiPrefs.default_route === 'movies' ? 'selected' : ''}>Movies</option>
                <option value="discover" ${uiPrefs.default_route === 'discover' ? 'selected' : ''}>Discover</option>
                <option value="wanted" ${uiPrefs.default_route === 'wanted' ? 'selected' : ''}>Wanted</option>
                <option value="queue" ${uiPrefs.default_route === 'queue' ? 'selected' : ''}>Queue</option>
              </select>
            </div>
            <div class="field">
              <label>Calendar Week Starts On</label>
              <select class="select" id="ui-week-start">
                <option value="monday" ${uiPrefs.calendar_week_start !== 'sunday' ? 'selected' : ''}>Monday</option>
                <option value="sunday" ${uiPrefs.calendar_week_start === 'sunday' ? 'selected' : ''}>Sunday</option>
              </select>
            </div>
            <div class="field">
              <label>Time Format</label>
              <select class="select" id="ui-time-fmt">
                <option value="24h" ${uiPrefs.time_format !== '12h' ? 'selected' : ''}>24-hour (18:30)</option>
                <option value="12h" ${uiPrefs.time_format === '12h' ? 'selected' : ''}>12-hour (6:30 PM)</option>
              </select>
            </div>
            <div class="field full">
              <label>Visible Optional Libraries in Sidebar</label>
              <div style="display:flex;gap:14px;flex-wrap:wrap;margin-top:4px">
                ${[['movies', 'Movies'], ['book', 'Books'], ['comic', 'Comics'], ['music', 'Music']].map(([k, lbl]) => `
                  <label style="display:inline-flex;align-items:center;gap:6px;cursor:pointer;font-size:13px">
                    <input type="checkbox" data-ui-lib="${k}" ${libSet.has(k) ? 'checked' : ''} />
                    <span>${lbl}</span>
                  </label>
                `).join('')}
              </div>
            </div>
          </div>
        </div>

        <div class="card">
          <div class="card-head">
            <div>
              <h3 class="card-title">${icon('subtitles', 16)} Subtitles &amp; Timings</h3>
              <div class="card-sub">Live runtime overrides applied immediately without restart</div>
            </div>
            <button class="btn btn-primary btn-sm" id="gen-save-btn">${icon('check', 13)} Save</button>
          </div>
          <div class="form-grid">
            <div class="field">
              <label>Preferred Subtitle Languages <span class="muted">(comma-separated ISO tags)</span></label>
              <input class="input mono" id="gen-sub-langs" value="${esc(genCfg.subtitle_langs)}" placeholder="eng,spa (blank uses CLI default)" />
            </div>
            <div class="field">
              <label>Wanted-Movie Retry Cooldown (hours)</label>
              <input class="input mono" id="gen-cooldown" type="number" min="1" max="168" value="${esc(genCfg.wanted_cooldown_hours || 12)}" />
            </div>
          </div>
        </div>

        <div class="card">
          <div class="card-head">
            <div>
              <h3 class="card-title">${icon('link', 16)} Companion Apps (*arr API)</h3>
              <div class="card-sub">Connect Atrium, LunaSea, nzb360, Overseerr, or Homepage using URL + API Key</div>
            </div>
          </div>
          <div class="item-list">
            <div class="item-card" style="background:var(--surface-2);flex-direction:row;align-items:center;gap:10px;flex-wrap:wrap">
              <div class="item-card-info" style="min-width:180px">
                <div style="font-weight:600;font-size:13.5px">API Key</div>
                <div class="mono muted" id="compat-apikey-val" style="font-size:12px;word-break:break-all">${esc(apiKey)}</div>
              </div>
              <div class="row" style="gap:6px">
                <button class="btn btn-secondary btn-sm" id="compat-copy-key">${icon('check', 13)} Copy Key</button>
                ${cfg.api_key_overridden
                  ? `<span class="tag tag-paused">Set via env/flag</span>`
                  : `<button class="btn btn-ghost btn-sm" id="compat-regen-key">${icon('refresh', 13)} Regenerate</button>`}
              </div>
            </div>
            ${compatApps.map((a) => `
              <div class="item-card" style="background:var(--surface-2);flex-direction:row;align-items:center;gap:10px;flex-wrap:wrap">
                <div class="item-card-info" style="min-width:180px">
                  <div style="font-weight:600;font-size:13.5px">${esc(a.label)}</div>
                  <div class="mono" style="font-size:12px;color:var(--accent);word-break:break-all">${esc(a.url)}</div>
                  <div class="muted" style="font-size:11.5px">${esc(a.desc)}</div>
                </div>
                <button class="btn btn-secondary btn-sm" data-copy-url="${esc(a.url)}">Copy URL</button>
              </div>
            `).join('')}
          </div>
        </div>

        <div class="card">
          <div class="card-head">
            <h3 class="card-title">${icon('download', 16)} Backup &amp; Session</h3>
          </div>
          <div class="item-list">
            <div class="item-card" style="background:var(--surface-2);flex-direction:row;align-items:center">
              <div class="item-card-info">
                <div style="font-weight:600;font-size:13.5px">Export Flintarr Backup</div>
                <div class="muted" style="font-size:12px">Watchlist, profiles, naming, custom formats &amp; blocklist (all secrets redacted)</div>
              </div>
              <a class="btn btn-secondary btn-sm" href="${esc(apiUrl('/api/backup'))}" download>${icon('download', 13)} JSON</a>
            </div>
            <div class="item-card" style="background:var(--surface-2);flex-direction:row;align-items:center">
              <div class="item-card-info">
                <div style="font-weight:600;font-size:13.5px">Import Flintarr Backup</div>
                <div class="muted" style="font-size:12px">Restore watchlist, settings, profiles &amp; formats from a JSON backup</div>
              </div>
              <button class="btn btn-secondary btn-sm" id="backup-import-btn">${icon('arrowUp', 13)} Import JSON</button>
              <input type="file" id="backup-import-file" accept="application/json,.json" hidden />
            </div>
            ${window.__flintarrAuthMode === 'token' ? `
            <div class="item-card" style="background:var(--surface-2);flex-direction:row;align-items:center">
              <div class="item-card-info">
                <div style="font-weight:600;font-size:13.5px">Signed in (token auth)</div>
                <div class="muted" style="font-size:12px">Sign out to clear the stored token on this device</div>
              </div>
              <button class="btn btn-ghost btn-sm" id="auth-signout">Sign out</button>
            </div>` : ''}
          </div>
        </div>
      `;

      body.querySelectorAll('[data-theme-choice]').forEach((b) => {
        b.addEventListener('click', () => {
          const t = b.dataset.themeChoice;
          try { localStorage.setItem('flintarr_theme', t); } catch { /* ignore */ }
          applyTheme(t);
          body.querySelectorAll('[data-theme-choice]').forEach((x) => x.classList.toggle('active', x === b));
          toast(`Theme set to ${t}`, 'ok');
        });
      });

      body.querySelector('#ui-prefs-save').addEventListener('click', async (e) => {
        const btn = e.currentTarget;
        btn.disabled = true;
        try {
          const enabledLibs = [];
          body.querySelectorAll('[data-ui-lib]').forEach((el) => {
            if (el.checked) enabledLibs.push(el.dataset.uiLib);
          });
          const next = {
            default_route: body.querySelector('#ui-default-route').value,
            calendar_week_start: body.querySelector('#ui-week-start').value,
            time_format: body.querySelector('#ui-time-fmt').value,
            enabled_libraries: enabledLibs,
          };
          const resp = await api('/api/settings', { method: 'PUT', body: { ui_prefs: next } });
          uiPrefs = resp.ui_prefs || next;
          cfg.ui_prefs = uiPrefs;
          window.dispatchEvent(new CustomEvent('flintarr:prefs-changed', { detail: uiPrefs }));
          toast('UI preferences saved', 'ok');
        } catch (err) {
          toast(`Save failed: ${err.message}`, 'err');
        } finally {
          btn.disabled = false;
        }
      });

      body.querySelector('#gen-save-btn').addEventListener('click', async (e) => {
        const btn = e.currentTarget;
        btn.disabled = true;
        try {
          const next = {
            subtitle_langs: body.querySelector('#gen-sub-langs').value.trim(),
            rescan_webhook_url: genCfg.rescan_webhook_url,
            wanted_cooldown_hours: Number(body.querySelector('#gen-cooldown').value) || 12,
          };
          const resp = await api('/api/settings', { method: 'PUT', body: { general_config: next } });
          genCfg = { ...genCfg, ...(resp.general_config || next) };
          toast('Subtitle & timing settings applied live', 'ok');
        } catch (err) {
          toast(`Save failed: ${err.message}`, 'err');
        } finally {
          btn.disabled = false;
        }
      });

      const copyText = async (txt, label) => {
        try {
          await navigator.clipboard.writeText(txt);
          toast(`${label} copied`, 'ok');
        } catch {
          toast('Copy failed — select manually', 'err');
        }
      };
      body.querySelector('#compat-copy-key')?.addEventListener('click', () => copyText(cfg.api_key || '', 'API Key'));
      body.querySelectorAll('[data-copy-url]').forEach((btn) => btn.addEventListener('click', () => copyText(btn.dataset.copyUrl, 'URL')));
      const regenBtn = body.querySelector('#compat-regen-key');
      if (regenBtn) {
        regenBtn.addEventListener('click', async () => {
          if (!confirm('Regenerate API key? Companion apps will need the new key.')) return;
          regenBtn.disabled = true;
          try {
            const resp = await api('/api/settings/api-key/regenerate', { method: 'POST' });
            cfg.api_key = resp.api_key;
            const el = body.querySelector('#compat-apikey-val');
            if (el) el.textContent = resp.api_key;
            toast('API key regenerated', 'ok');
          } catch (err) {
            toast(err.message, 'err');
          } finally {
            regenBtn.disabled = false;
          }
        });
      }

      const importBtn = body.querySelector('#backup-import-btn');
      const importFile = body.querySelector('#backup-import-file');
      importBtn.addEventListener('click', () => importFile.click());
      importFile.addEventListener('change', async () => {
        const file = importFile.files && importFile.files[0];
        importFile.value = '';
        if (!file) return;
        let parsed;
        try {
          parsed = JSON.parse(await file.text());
        } catch {
          toast('Invalid JSON file', 'err');
          return;
        }
        if (!confirm(`Restore backup "${file.name}"? This overwrites current settings.`)) return;
        importBtn.disabled = true;
        try {
          const resp = await api('/api/backup/restore', { method: 'POST', body: parsed });
          toast(resp.message || 'Backup restored', 'ok');
          renderSettings(root);
        } catch (err) {
          importBtn.disabled = false;
          toast(`Restore failed: ${err.message}`, 'err');
        }
      });

      body.querySelector('#auth-signout')?.addEventListener('click', async (e) => {
        e.currentTarget.disabled = true;
        try {
          await api('/api/auth/logout', { method: 'POST' });
          window.location.reload();
        } catch (err) {
          e.currentTarget.disabled = false;
          toast(err.message, 'err');
        }
      });
      return;
    }

    if (secTab === 'media') {
      body.innerHTML = `
        <div class="card">
          <div class="card-head">
            <div>
              <h3 class="card-title">${icon('edit', 16)} File &amp; Folder Naming</h3>
              <div class="card-sub">Tokens: <code>{Series Title}</code> <code>{Season:00}</code> <code>{Episode:00}</code> <code>{Episode Title}</code> <code>{Quality Title}</code> <code>{Movie Title}</code> <code>{Year}</code></div>
            </div>
            <button class="btn btn-primary btn-sm" id="nm-save-btn">${icon('check', 13)} Save Naming</button>
          </div>
          <div style="display:flex;gap:16px;flex-wrap:wrap;margin-bottom:12px">
            <label style="display:inline-flex;align-items:center;gap:8px;cursor:pointer;font-size:13px">
              <span class="switch"><input type="checkbox" id="nm-season-dirs" ${namingCfg.use_season_folders ? 'checked' : ''} /><span class="switch-track"></span></span>
              <span>Use Season Folders</span>
            </label>
            <label style="display:inline-flex;align-items:center;gap:8px;cursor:pointer;font-size:13px">
              <span class="switch"><input type="checkbox" id="nm-ep-title" ${namingCfg.include_episode_title ? 'checked' : ''} /><span class="switch-track"></span></span>
              <span>Include Episode Title</span>
            </label>
            <label style="display:inline-flex;align-items:center;gap:8px;cursor:pointer;font-size:13px">
              <span class="switch"><input type="checkbox" id="nm-qual-title" ${namingCfg.include_quality_title ? 'checked' : ''} /><span class="switch-track"></span></span>
              <span>Include Quality Title</span>
            </label>
          </div>
          <div class="form-grid">
            <div class="field">
              <label>Season Folder Format</label>
              <input class="input mono" id="nm-season-fmt" value="${esc(namingCfg.season_folder_format)}" />
            </div>
            <div class="field">
              <label>Movie Folder Format</label>
              <input class="input mono" id="nm-mov-dir" value="${esc(namingCfg.movie_folder_format)}" />
            </div>
            <div class="field full">
              <label>Episode Filename Format</label>
              <input class="input mono" id="nm-ep-fmt" value="${esc(namingCfg.episode_format)}" />
            </div>
            <div class="field full">
              <label>Movie Filename Format</label>
              <input class="input mono" id="nm-mov-file" value="${esc(namingCfg.movie_file_format)}" />
            </div>
          </div>
          <div class="item-card" style="background:var(--surface-2);margin-top:12px;gap:4px">
            <div style="font-size:11.5px;font-weight:600;color:var(--muted)">LIVE PREVIEW</div>
            <div class="mono" style="font-size:12px">Episode: <span id="nm-prev-ep" style="color:var(--accent)">${esc(namingPreview.episode_path)}</span></div>
            <div class="mono" style="font-size:12px">Movie: <span id="nm-prev-mov" style="color:var(--accent)">${esc(namingPreview.movie_folder)}/${esc(namingPreview.movie_file)}</span></div>
          </div>
        </div>

        <div class="card">
          <div class="card-head">
            <div>
              <h3 class="card-title">${icon('hardDrive', 16)} Storage &amp; Hardlinks</h3>
              <div class="card-sub">
                Active: <span class="tag tag-accent">${esc(cfg.storage_backend || 'none')}</span>
                ${cfg.storage_hardlinks ? `<span class="tag tag-downloaded">Hardlinks ON</span>` : ''}
                · Live hot-reload, no restart needed
              </div>
            </div>
            <div class="toolbar-row">
              <span id="st-test-out" class="mono muted"></span>
              <button class="btn btn-secondary btn-sm" id="st-test-btn">${icon('zap', 13)} Test</button>
              <button class="btn btn-primary btn-sm" id="st-save-btn">${icon('check', 13)} Save</button>
            </div>
          </div>
          <div style="margin-bottom:12px">
            <label style="display:inline-flex;align-items:center;gap:8px;cursor:pointer;font-size:13px;font-weight:600">
              <span class="switch"><input type="checkbox" id="st-enabled" ${stCfg.enabled ? 'checked' : ''} /><span class="switch-track"></span></span>
              <span>Override CLI / secrets.yml storage settings in UI</span>
            </label>
          </div>
          <div class="form-grid" id="st-fields">
            <div class="field">
              <label>Storage Mode</label>
              <select class="select" id="st-mode">
                <option value="auto" ${stCfg.mode === 'auto' ? 'selected' : ''}>Auto (WebDAV if URL set, else LocalFS)</option>
                <option value="local" ${stCfg.mode === 'local' ? 'selected' : ''}>LocalFS (Direct Disk + Hardlinks)</option>
                <option value="webdav" ${stCfg.mode === 'webdav' ? 'selected' : ''}>WebDAV (Remote NAS / Router)</option>
              </select>
            </div>
            <div class="field" style="justify-content:flex-end">
              <label style="display:inline-flex;align-items:center;gap:8px;cursor:pointer">
                <span class="switch"><input type="checkbox" id="st-hardlinks" ${stCfg.use_hardlinks ? 'checked' : ''} /><span class="switch-track"></span></span>
                <span>Use Hardlinks on LocalFS (copy fallback on EXDEV)</span>
              </label>
            </div>
            <div class="field full">
              <label>Docker Download Path Map <span class="muted">(optional: remote=local, comma-separated)</span></label>
              <input class="input mono" id="st-pathmap" value="${esc(stCfg.download_path_map)}" placeholder="/downloads=/data/downloads" />
            </div>
            <div class="field" data-webdav-field ${stCfg.mode === 'local' ? 'hidden' : ''}>
              <label>WebDAV URL</label>
              <input class="input mono" id="st-dav-url" value="${esc(stCfg.webdav_url)}" placeholder="https://nas.example/dav" />
            </div>
            <div class="field" data-webdav-field ${stCfg.mode === 'local' ? 'hidden' : ''}>
              <label>WebDAV Prefix</label>
              <input class="input mono" id="st-dav-prefix" value="${esc(stCfg.webdav_prefix)}" placeholder="/media/" />
            </div>
            <div class="field" data-webdav-field ${stCfg.mode === 'local' ? 'hidden' : ''}>
              <label>WebDAV Username</label>
              <input class="input" id="st-dav-user" value="${esc(stCfg.webdav_user)}" />
            </div>
            <div class="field" data-webdav-field ${stCfg.mode === 'local' ? 'hidden' : ''}>
              <label>WebDAV Password ${stCfg.webdav_pass_configured ? `<span class="tag tag-downloaded">Saved</span>` : ''}</label>
              <input class="input mono" type="password" id="st-dav-pass" value="${esc(stCfg.webdav_pass)}" placeholder="${stCfg.webdav_pass_configured ? '•••••••• (leave blank to keep)' : 'Password'}" />
            </div>
          </div>
        </div>

        <div class="card">
          <div class="card-head">
            <div>
              <h3 class="card-title">${icon('layers', 16)} Additional Root Folders (${rootFolders.length})</h3>
              <div class="card-sub">Secondary media directories alongside ${esc(cfg.media_root || '/mnt/media')} · exposed to libraries &amp; *arr APIs</div>
            </div>
            <div class="toolbar-row">
              <button class="btn btn-secondary btn-sm" id="rf-add-btn">${icon('plus', 13)} Add Root</button>
              <button class="btn btn-primary btn-sm" id="rf-save-btn">${icon('check', 13)} Save</button>
            </div>
          </div>
          <div id="rf-list" class="item-list"></div>
        </div>
      `;

      const readNaming = () => ({
        use_season_folders: body.querySelector('#nm-season-dirs').checked,
        include_episode_title: body.querySelector('#nm-ep-title').checked,
        include_quality_title: body.querySelector('#nm-qual-title').checked,
        season_folder_format: body.querySelector('#nm-season-fmt').value,
        episode_format: body.querySelector('#nm-ep-fmt').value,
        movie_folder_format: body.querySelector('#nm-mov-dir').value,
        movie_file_format: body.querySelector('#nm-mov-file').value,
      });

      let prevTimer = null;
      const schedulePreview = () => {
        clearTimeout(prevTimer);
        prevTimer = setTimeout(async () => {
          try {
            const p = await api('/api/naming/preview', { method: 'POST', body: readNaming() });
            namingPreview = p;
            const epEl = body.querySelector('#nm-prev-ep');
            const movEl = body.querySelector('#nm-prev-mov');
            if (epEl) epEl.textContent = p.episode_path || '';
            if (movEl) movEl.textContent = `${p.movie_folder || ''}/${p.movie_file || ''}`;
          } catch { /* ignore */ }
        }, 180);
      };

      ['#nm-season-dirs', '#nm-ep-title', '#nm-qual-title', '#nm-season-fmt', '#nm-ep-fmt', '#nm-mov-dir', '#nm-mov-file'].forEach((sel) => {
        const el = body.querySelector(sel);
        if (el) el.addEventListener(el.type === 'checkbox' ? 'change' : 'input', schedulePreview);
      });

      body.querySelector('#nm-save-btn').addEventListener('click', async (e) => {
        const btn = e.currentTarget;
        btn.disabled = true;
        try {
          const next = readNaming();
          const resp = await api('/api/settings', { method: 'PUT', body: { naming: next } });
          namingCfg = resp.naming || next;
          if (resp.naming_preview) namingPreview = resp.naming_preview;
          toast('Naming templates saved', 'ok');
          renderSection();
        } catch (err) {
          toast(`Save failed: ${err.message}`, 'err');
        } finally {
          btn.disabled = false;
        }
      });

      const modeSel = body.querySelector('#st-mode');
      modeSel.addEventListener('change', () => {
        const hideDav = modeSel.value === 'local';
        body.querySelectorAll('[data-webdav-field]').forEach((el) => { el.hidden = hideDav; });
      });

      const readStorageReq = () => {
        const out = {
          enabled: body.querySelector('#st-enabled').checked,
          mode: body.querySelector('#st-mode').value,
          use_hardlinks: body.querySelector('#st-hardlinks').checked,
          webdav_url: body.querySelector('#st-dav-url').value.trim(),
          webdav_user: body.querySelector('#st-dav-user').value.trim(),
          webdav_prefix: body.querySelector('#st-dav-prefix').value.trim(),
          download_path_map: body.querySelector('#st-pathmap').value.trim(),
        };
        const pass = body.querySelector('#st-dav-pass').value;
        if (pass) out.webdav_pass = pass;
        return out;
      };

      body.querySelector('#st-test-btn').addEventListener('click', async (e) => {
        const btn = e.currentTarget;
        const outEl = body.querySelector('#st-test-out');
        btn.disabled = true;
        outEl.textContent = 'testing…';
        try {
          const r = await api('/api/storage/test', { method: 'POST', body: readStorageReq() });
          if (r.ok) {
            outEl.innerHTML = `<span style="color:var(--green)">OK (${esc(r.backend)} · ${r.latency_ms}ms)</span>`;
            toast(`Storage OK (${r.backend})`, 'ok');
          } else {
            outEl.innerHTML = `<span style="color:var(--red)">ERR</span>`;
            toast(r.error || 'Storage test failed', 'err');
          }
        } catch (err) {
          outEl.innerHTML = `<span style="color:var(--red)">ERR</span>`;
          toast(err.message, 'err');
        } finally {
          btn.disabled = false;
        }
      });

      body.querySelector('#st-save-btn').addEventListener('click', async (e) => {
        const btn = e.currentTarget;
        btn.disabled = true;
        try {
          const resp = await api('/api/settings', { method: 'PUT', body: { storage_config: readStorageReq() } });
          cfg.storage_backend = resp.storage_backend;
          cfg.storage_hardlinks = resp.storage_hardlinks;
          stCfg = { ...stCfg, ...(resp.storage_config || {}), webdav_pass: '' };
          toast(`Storage saved (${resp.storage_backend})`, 'ok');
          renderSection();
        } catch (err) {
          toast(`Save failed: ${err.message}`, 'err');
        } finally {
          btn.disabled = false;
        }
      });

      function drawRootFolders() {
        const list = body.querySelector('#rf-list');
        if (!rootFolders.length) {
          list.innerHTML = `<div class="muted" style="font-size:13px;padding:6px 2px">No extra root folders configured yet. Click <strong>Add Root</strong> to add a secondary drive or NAS share.</div>`;
          return;
        }
        const mtOpts = [
          ['', 'All Media Types'],
          ['movie', 'Movies'],
          ['anime', 'Anime'],
          ['shows', 'TV Shows'],
          ['book', 'Books'],
          ['comic', 'Comics'],
          ['music', 'Music'],
        ];
        list.innerHTML = rootFolders.map((rf, i) => `
          <div class="item-card" style="background:var(--surface-2);gap:10px">
            <div style="display:flex;align-items:center;gap:8px;flex-wrap:wrap">
              <input class="input mono" data-rf-path="${i}" value="${esc(rf.path || '')}" placeholder="/mnt/nas-secondary" style="flex:2;min-width:180px" />
              <input class="input" data-rf-label="${i}" value="${esc(rf.label || '')}" placeholder="Label (e.g. 4K Drive)" style="flex:1;min-width:130px" />
              <select class="select" data-rf-type="${i}" style="width:150px">
                ${mtOpts.map(([v, l]) => `<option value="${v}" ${(rf.media_type || '') === v ? 'selected' : ''}>${l}</option>`).join('')}
              </select>
              <button class="btn btn-ghost btn-icon btn-sm" data-rf-del="${i}" aria-label="Remove root folder">${icon('x', 14)}</button>
            </div>
          </div>
        `).join('');
        list.querySelectorAll('[data-rf-path]').forEach((el) => el.addEventListener('input', () => { rootFolders[Number(el.dataset.rfPath)].path = el.value; }));
        list.querySelectorAll('[data-rf-label]').forEach((el) => el.addEventListener('input', () => { rootFolders[Number(el.dataset.rfLabel)].label = el.value; }));
        list.querySelectorAll('[data-rf-type]').forEach((el) => el.addEventListener('change', () => { rootFolders[Number(el.dataset.rfType)].media_type = el.value; }));
        list.querySelectorAll('[data-rf-del]').forEach((btn) => btn.addEventListener('click', () => {
          rootFolders.splice(Number(btn.dataset.rfDel), 1);
          drawRootFolders();
        }));
      }
      drawRootFolders();
      body.querySelector('#rf-add-btn').addEventListener('click', () => {
        rootFolders.push({ id: '', path: '', label: '', media_type: '' });
        drawRootFolders();
      });
      body.querySelector('#rf-save-btn').addEventListener('click', async (e) => {
        const btn = e.currentTarget;
        btn.disabled = true;
        try {
          const payload = rootFolders.filter((rf) => (rf.path || '').trim()).map((rf) => ({
            id: rf.id || '',
            path: (rf.path || '').trim(),
            label: (rf.label || '').trim(),
            media_type: rf.media_type || '',
          }));
          const resp = await api('/api/settings', { method: 'PUT', body: { root_folders: payload } });
          rootFolders = (resp.root_folders || []).map((rf) => ({ ...rf }));
          toast(`Saved ${rootFolders.length} root folder(s)`, 'ok');
          renderSection();
        } catch (err) {
          toast(`Save failed: ${err.message}`, 'err');
        } finally {
          btn.disabled = false;
        }
      });
      return;
    }

    if (secTab === 'downloads') {
      const renderBackendFields = () => {
        const bk = dlCfg.backend || 'transmission';
        if (bk === 'transmission') {
          return `
            <div class="field">
              <label>Transmission Host</label>
              <input class="input mono" id="dl-host" value="${esc(dlCfg.host)}" placeholder="127.0.0.1" />
            </div>
            <div class="field">
              <label>RPC Port</label>
              <input class="input mono" id="dl-port" type="number" value="${esc(dlCfg.port || 9091)}" />
            </div>
            <div class="field">
              <label>Username</label>
              <input class="input" id="dl-user" value="${esc(dlCfg.user)}" />
            </div>
            <div class="field">
              <label>Password ${dlCfg.pass_configured ? `<span class="tag tag-downloaded">Saved</span>` : ''}</label>
              <input class="input mono" type="password" id="dl-pass" value="${esc(dlCfg.pass)}" placeholder="${dlCfg.pass_configured ? '•••••••• (leave blank to keep)' : 'RPC Password'}" />
            </div>
          `;
        }
        if (bk === 'sabnzbd') {
          return `
            <div class="field">
              <label>SABnzbd Base URL</label>
              <input class="input mono" id="dl-url" value="${esc(dlCfg.url)}" placeholder="http://127.0.0.1:8080" />
            </div>
            <div class="field">
              <label>API Key ${dlCfg.api_key_configured ? `<span class="tag tag-downloaded">Saved</span>` : ''}</label>
              <input class="input mono" type="password" id="dl-apikey" value="${esc(dlCfg.api_key)}" placeholder="${dlCfg.api_key_configured ? '•••••••• (leave blank to keep)' : 'SABnzbd API Key'}" />
            </div>
          `;
        }
        return `
          <div class="field full">
            <label>${bk === 'qbittorrent' ? 'qBittorrent' : 'NZBGet'} Base URL</label>
            <input class="input mono" id="dl-url" value="${esc(dlCfg.url)}" placeholder="${bk === 'qbittorrent' ? 'http://127.0.0.1:8080' : 'http://127.0.0.1:6789'}" />
          </div>
          <div class="field">
            <label>Username</label>
            <input class="input" id="dl-user" value="${esc(dlCfg.user)}" placeholder="${bk === 'qbittorrent' ? 'admin' : 'nzbget'}" />
          </div>
          <div class="field">
            <label>Password ${dlCfg.pass_configured ? `<span class="tag tag-downloaded">Saved</span>` : ''}</label>
            <input class="input mono" type="password" id="dl-pass" value="${esc(dlCfg.pass)}" placeholder="${dlCfg.pass_configured ? '•••••••• (leave blank to keep)' : 'Password'}" />
          </div>
        `;
      };

      body.innerHTML = `
        <div class="card">
          <div class="card-head">
            <div>
              <h3 class="card-title">${icon('download', 16)} Active Download Client</h3>
              <div class="card-sub">Active: <span class="tag tag-accent">${esc(cfg.downloader || 'none')}</span> · Hot-swapped live without restart</div>
            </div>
            <div class="toolbar-row">
              <span id="dl-test-out" class="mono muted"></span>
              <button class="btn btn-secondary btn-sm" id="dl-test-btn">${icon('zap', 13)} Test</button>
              <button class="btn btn-primary btn-sm" id="dl-save-btn">${icon('check', 13)} Save</button>
            </div>
          </div>
          <div style="margin-bottom:12px">
            <label style="display:inline-flex;align-items:center;gap:8px;cursor:pointer;font-size:13px;font-weight:600">
              <span class="switch"><input type="checkbox" id="dl-enabled" ${dlCfg.enabled ? 'checked' : ''} /><span class="switch-track"></span></span>
              <span>Override CLI / secrets.yml download client in UI</span>
            </label>
          </div>
          <div class="form-grid">
            <div class="field">
              <label>Client Type</label>
              <select class="select" id="dl-backend">
                <option value="transmission" ${dlCfg.backend === 'transmission' ? 'selected' : ''}>Transmission (JSON-RPC)</option>
                <option value="qbittorrent" ${dlCfg.backend === 'qbittorrent' ? 'selected' : ''}>qBittorrent (WebUI v2, 4.x / 5.x)</option>
                <option value="sabnzbd" ${dlCfg.backend === 'sabnzbd' ? 'selected' : ''}>SABnzbd (Usenet)</option>
                <option value="nzbget" ${dlCfg.backend === 'nzbget' ? 'selected' : ''}>NZBGet (Usenet JSON-RPC)</option>
              </select>
            </div>
            <div class="field">
              <label>Web UI Shortcut URL <span class="muted">(optional)</span></label>
              <input class="input mono" id="dl-webui" value="${esc(dlCfg.web_ui_url)}" placeholder="http://127.0.0.1:9091/transmission/web/" />
            </div>
          </div>
          <div class="form-grid" id="dl-dyn-fields" style="margin-top:10px">${renderBackendFields()}</div>
        </div>

        <div class="card">
          <div class="card-head">
            <h3 class="card-title">${icon('settings', 16)} Post-Download Automation</h3>
          </div>
          <div class="item-list">
            <div class="item-card" style="background:var(--surface-2);flex-direction:row;align-items:center">
              <div class="item-card-info">
                <div style="font-weight:600;font-size:13.5px">Auto-clean finished &amp; stopped torrents</div>
                <div class="muted" style="font-size:12px">Runs every 15m after seeding stops; never deletes media files</div>
              </div>
              <label class="switch">
                <input type="checkbox" id="opt-autoclean" ${cfg.auto_clean_completed ? 'checked' : ''} />
                <span class="switch-track"></span>
              </label>
            </div>
            <div class="item-card" style="background:var(--surface-2);flex-direction:row;align-items:center">
              <div class="item-card-info">
                <div style="font-weight:600;font-size:13.5px">Auto-organize &amp; flatten completed downloads</div>
                <div class="muted" style="font-size:12px">Applies your Naming templates, flattens multi-file movie folders &amp; cleans junk release notes once seeding stops</div>
              </div>
              <label class="switch">
                <input type="checkbox" id="opt-autoorganize" ${cfg.auto_organize_completed ? 'checked' : ''} ${cfg.webdav_enabled ? '' : 'disabled'} />
                <span class="switch-track"></span>
              </label>
            </div>
          </div>
        </div>
      `;

      const syncDlInputs = () => {
        dlCfg.enabled = body.querySelector('#dl-enabled').checked;
        dlCfg.backend = body.querySelector('#dl-backend').value;
        dlCfg.web_ui_url = body.querySelector('#dl-webui').value.trim();
        const hostEl = body.querySelector('#dl-host');
        const portEl = body.querySelector('#dl-port');
        const urlEl = body.querySelector('#dl-url');
        const userEl = body.querySelector('#dl-user');
        const passEl = body.querySelector('#dl-pass');
        const keyEl = body.querySelector('#dl-apikey');
        if (hostEl) dlCfg.host = hostEl.value.trim();
        if (portEl) dlCfg.port = Number(portEl.value) || 9091;
        if (urlEl) dlCfg.url = urlEl.value.trim();
        if (userEl) dlCfg.user = userEl.value.trim();
        if (passEl) dlCfg.pass = passEl.value;
        if (keyEl) dlCfg.api_key = keyEl.value;
      };

      const buildDlPayload = () => {
        syncDlInputs();
        const out = {
          enabled: dlCfg.enabled,
          backend: dlCfg.backend,
          host: dlCfg.host,
          port: dlCfg.port,
          url: dlCfg.url,
          user: dlCfg.user,
          web_ui_url: dlCfg.web_ui_url,
        };
        if (dlCfg.pass) out.pass = dlCfg.pass;
        if (dlCfg.api_key) out.api_key = dlCfg.api_key;
        return out;
      };

      body.querySelector('#dl-backend').addEventListener('change', () => {
        syncDlInputs();
        body.querySelector('#dl-dyn-fields').innerHTML = renderBackendFields();
      });

      body.querySelector('#dl-test-btn').addEventListener('click', async (e) => {
        const btn = e.currentTarget;
        const outEl = body.querySelector('#dl-test-out');
        btn.disabled = true;
        outEl.textContent = 'testing…';
        try {
          const r = await api('/api/downloader/test', { method: 'POST', body: buildDlPayload() });
          if (r.ok) {
            outEl.innerHTML = `<span style="color:var(--green)">OK ${esc(r.version || r.backend)} (${r.latency_ms}ms)</span>`;
            toast(`Connected to ${r.version || r.backend}`, 'ok');
          } else {
            outEl.innerHTML = `<span style="color:var(--red)">ERR</span>`;
            toast(r.error || 'Connection failed', 'err');
          }
        } catch (err) {
          outEl.innerHTML = `<span style="color:var(--red)">ERR</span>`;
          toast(err.message, 'err');
        } finally {
          btn.disabled = false;
        }
      });

      body.querySelector('#dl-save-btn').addEventListener('click', async (e) => {
        const btn = e.currentTarget;
        btn.disabled = true;
        try {
          const resp = await api('/api/settings', { method: 'PUT', body: { downloader_config: buildDlPayload() } });
          cfg.downloader = resp.downloader;
          dlCfg = { ...dlCfg, ...(resp.downloader_config || {}), pass: '', api_key: '' };
          toast(`Download client saved (${resp.downloader || 'none'})`, 'ok');
          window.dispatchEvent(new CustomEvent('flintarr:queue-changed'));
          renderSection();
        } catch (err) {
          toast(`Save failed: ${err.message}`, 'err');
        } finally {
          btn.disabled = false;
        }
      });

      body.querySelector('#opt-autoclean').addEventListener('change', async (e) => {
        try {
          await api('/api/settings', { method: 'PUT', body: { auto_clean_completed: e.target.checked } });
          cfg.auto_clean_completed = e.target.checked;
          toast(`Auto-clean ${e.target.checked ? 'enabled' : 'disabled'}`, 'ok');
        } catch (err) {
          toast(err.message, 'err');
        }
      });

      body.querySelector('#opt-autoorganize')?.addEventListener('change', async (e) => {
        try {
          await api('/api/settings', { method: 'PUT', body: { auto_organize_completed: e.target.checked } });
          cfg.auto_organize_completed = e.target.checked;
          toast(`Auto-organize ${e.target.checked ? 'enabled' : 'disabled'}`, 'ok');
        } catch (err) {
          toast(err.message, 'err');
        }
      });
      return;
    }

    if (secTab === 'indexers') {
      const hasOpenBreaker = Object.values(breaker).some((b) => b && b.open);
      body.innerHTML = `
        <div class="card">
          <div class="card-head">
            <div>
              <h3 class="card-title">${icon('search', 16)} Active Indexers (${catalog.length})</h3>
              <div class="card-sub">Indexers loaded from --indexers YAML and UI settings · used by Interactive Search &amp; Auto-Grab</div>
            </div>
            <div class="toolbar-row">
              ${hasOpenBreaker ? `<button class="btn btn-ghost btn-sm" id="idx-reset-breaker-btn">${icon('refresh', 13)} Reset Backoff</button>` : ''}
              <button class="btn btn-secondary btn-sm" id="idx-test-btn">${icon('zap', 13)} Test All</button>
              <button class="btn btn-primary btn-sm" id="idx-save-btn">${icon('check', 13)} Save</button>
            </div>
          </div>
          <div class="item-list">
            ${catalog.length ? catalog.map((m) => `
              <div class="item-card" style="background:var(--surface-2);flex-direction:row;align-items:center">
                <div class="item-card-main">
                  <label class="switch">
                    <input type="checkbox" data-idx-chk="${esc(m.id)}" ${indexers[m.id] !== false ? 'checked' : ''} />
                    <span class="switch-track"></span>
                  </label>
                  <div class="item-card-info">
                    <div style="font-weight:600;font-size:13.5px;display:flex;align-items:center;gap:6px;flex-wrap:wrap">
                      <span>${esc(m.name)}</span>
                      ${m.type ? `<span class="tag tag-accent">${esc(m.type)}</span>` : ''}
                      ${renderBreakerBadge(m.id)}
                    </div>
                    <div class="item-card-meta">${(m.categories || []).map((c) => `<span class="tag tag-paused">${esc(c)}</span>`).join('')}</div>
                  </div>
                </div>
                <div id="idx-st-${esc(m.id)}" class="mono muted" style="flex-shrink:0">—</div>
              </div>
            `).join('') : `<div class="muted" style="font-size:13px;padding:6px 2px">No indexers configured yet. Add a Torznab, Newznab, or RSS indexer below, or paste YAML.</div>`}
          </div>
        </div>

        <div class="card">
          <div class="card-head">
            <div>
              <h3 class="card-title">${icon('link', 16)} Custom Indexers (${customIndexers.length})</h3>
              <div class="card-sub">Bring your own Torznab, Newznab, or RSS endpoints · API keys stored at 0600 and redacted in backups</div>
            </div>
            <div class="toolbar-row">
              <button class="btn btn-secondary btn-sm" id="tz-add-btn">${icon('plus', 13)} Add Indexer</button>
              <button class="btn btn-primary btn-sm" id="tz-save-btn">${icon('check', 13)} Save</button>
            </div>
          </div>
          <div id="tz-list" class="item-list"></div>
        </div>

        <div class="card">
          <div class="card-head">
            <div>
              <h3 class="card-title">${icon('arrowUp', 16)} Import Indexers YAML</h3>
              <div class="card-sub">Paste an <code>indexers.yml</code> snippet to bulk-import Torznab, Newznab, or RSS indexers into UI state</div>
            </div>
            <button class="btn btn-secondary btn-sm" id="idx-yaml-import-btn">${icon('check', 13)} Import YAML</button>
          </div>
          <textarea class="textarea mono" id="idx-yaml-input" rows="5" placeholder="indexers:&#10;  - name: My Indexer&#10;    type: torznab&#10;    url: https://indexer.example/api&#10;    api_key: SECRET"></textarea>
        </div>
      `;

      function drawTorznabList() {
        const list = body.querySelector('#tz-list');
        if (!customIndexers.length) {
          list.innerHTML = `<div class="muted" style="font-size:13px;padding:6px 2px">No custom indexers configured yet. Click <strong>Add Indexer</strong> to connect a Torznab, Newznab, or RSS feed.</div>`;
          return;
        }
        list.innerHTML = customIndexers.map((ci, i) => `
          <div class="item-card" style="background:var(--surface-2);gap:10px">
            <div style="display:flex;align-items:center;gap:10px;flex-wrap:wrap">
              <label class="switch">
                <input type="checkbox" data-tz-en="${i}" ${ci.enabled !== false ? 'checked' : ''} />
                <span class="switch-track"></span>
              </label>
              <input class="input" data-tz-name="${i}" value="${esc(ci.name || '')}" placeholder="Indexer Name" style="flex:1;min-width:150px" />
              <select class="select" data-tz-type="${i}" style="width:120px">
                <option value="torznab" ${(ci.type || 'torznab') === 'torznab' ? 'selected' : ''}>Torznab</option>
                <option value="newznab" ${ci.type === 'newznab' ? 'selected' : ''}>Newznab</option>
                <option value="rss" ${ci.type === 'rss' ? 'selected' : ''}>RSS</option>
              </select>
              ${renderBreakerBadge(ci.id)}
              <span id="tz-st-${i}" class="mono muted"></span>
              <button class="btn btn-secondary btn-sm" data-tz-test="${i}">${icon('zap', 13)} Caps</button>
              <button class="btn btn-ghost btn-icon btn-sm" data-tz-del="${i}" aria-label="Remove indexer">${icon('x', 14)}</button>
            </div>
            <div class="form-grid">
              <div class="field">
                <label>Endpoint URL</label>
                <input class="input mono" data-tz-url="${i}" value="${esc(ci.url || '')}" placeholder="https://indexer.example/api" />
              </div>
              <div class="field">
                <label>API Key ${ci.api_key_configured ? `<span class="tag tag-downloaded">Saved</span>` : ''}</label>
                <input class="input mono" type="password" data-tz-key="${i}" value="${esc(ci.api_key || '')}" placeholder="${ci.api_key_configured ? '•••••••• (leave blank to keep)' : 'Optional API key'}" />
              </div>
              <div class="field">
                <label>Categories <span class="muted">(movie, shows, anime, or numeric IDs like 2000,5070)</span></label>
                <input class="input mono" data-tz-cat="${i}" value="${esc(ci.categories_text || '')}" placeholder="movie, 2000, 5070" />
              </div>
            </div>
          </div>
        `).join('');

        list.querySelectorAll('[data-tz-en]').forEach((el) => el.addEventListener('change', (e) => { customIndexers[Number(el.dataset.tzEn)].enabled = e.target.checked; }));
        list.querySelectorAll('[data-tz-name]').forEach((el) => el.addEventListener('input', (e) => { customIndexers[Number(el.dataset.tzName)].name = e.target.value; }));
        list.querySelectorAll('[data-tz-type]').forEach((el) => el.addEventListener('change', (e) => { customIndexers[Number(el.dataset.tzType)].type = e.target.value; }));
        list.querySelectorAll('[data-tz-url]').forEach((el) => el.addEventListener('input', (e) => { customIndexers[Number(el.dataset.tzUrl)].url = e.target.value; }));
        list.querySelectorAll('[data-tz-key]').forEach((el) => el.addEventListener('input', (e) => { customIndexers[Number(el.dataset.tzKey)].api_key = e.target.value; }));
        list.querySelectorAll('[data-tz-cat]').forEach((el) => el.addEventListener('input', (e) => { customIndexers[Number(el.dataset.tzCat)].categories_text = e.target.value; }));
        list.querySelectorAll('[data-tz-del]').forEach((el) => el.addEventListener('click', () => {
          customIndexers.splice(Number(el.dataset.tzDel), 1);
          drawTorznabList();
        }));
        list.querySelectorAll('[data-tz-test]').forEach((el) => el.addEventListener('click', async () => {
          const i = Number(el.dataset.tzTest);
          const ci = customIndexers[i];
          const stEl = list.querySelector(`#tz-st-${i}`);
          el.disabled = true;
          stEl.textContent = 'Testing…';
          try {
            const r = await api('/api/indexers/torznab/test', {
              method: 'POST',
              body: { id: ci.id || '', name: ci.name || '', url: (ci.url || '').trim(), api_key: ci.api_key || '' },
            });
            if (r.ok) {
              const catCount = (r.caps?.categories || []).length;
              stEl.innerHTML = `<span class="tag tag-downloaded">${r.latency_ms}ms · ${catCount} cats</span>`;
              toast(`Caps OK (${catCount} categories)`, 'ok');
            } else {
              stEl.innerHTML = `<span class="tag tag-missing" title="${esc(r.error || '')}">FAIL</span>`;
              toast(r.error || 'Caps test failed', 'err');
            }
          } catch (err) {
            stEl.innerHTML = `<span class="tag tag-missing">ERR</span>`;
            toast(err.message, 'err');
          } finally {
            el.disabled = false;
          }
        }));
      }
      drawTorznabList();

      body.querySelector('#idx-reset-breaker-btn')?.addEventListener('click', async () => {
        try {
          const r = await api('/api/indexers/breaker/reset', { method: 'POST', body: { id: '' } });
          breaker = r.breaker || {};
          toast('Circuit breaker backoff cleared', 'ok');
          renderSection();
        } catch (err) {
          toast(err.message, 'err');
        }
      });

      body.querySelector('#tz-add-btn').addEventListener('click', () => {
        customIndexers.push({ id: '', name: '', type: 'torznab', url: '', api_key: '', api_key_configured: false, categories: [], categories_text: '', enabled: true });
        drawTorznabList();
      });

      body.querySelector('#tz-save-btn').addEventListener('click', async () => {
        const payload = customIndexers.filter((ci) => (ci.url || '').trim()).map((ci) => {
          const out = {
            id: ci.id || '',
            name: (ci.name || '').trim(),
            type: ci.type || 'torznab',
            url: (ci.url || '').trim(),
            categories: splitCSV(ci.categories_text),
            enabled: ci.enabled !== false,
          };
          if (ci.api_key && ci.api_key.trim()) out.api_key = ci.api_key.trim();
          return out;
        });
        try {
          await api('/api/settings', { method: 'PUT', body: { custom_indexers: payload } });
          toast('Custom indexers saved', 'ok');
          renderSettings(root);
        } catch (err) {
          toast(err.message, 'err');
        }
      });

      body.querySelector('#idx-yaml-import-btn').addEventListener('click', async (e) => {
        const yaml = body.querySelector('#idx-yaml-input').value.trim();
        if (!yaml) {
          toast('Paste YAML content first', 'err');
          return;
        }
        const btn = e.currentTarget;
        btn.disabled = true;
        try {
          const resp = await api('/api/indexers/import-yaml', { method: 'POST', body: { yaml } });
          toast(`Imported ${resp.imported} indexer(s)`, 'ok');
          renderSettings(root);
        } catch (err) {
          btn.disabled = false;
          toast(`Import failed: ${err.message}`, 'err');
        }
      });

      body.querySelector('#idx-test-btn').addEventListener('click', async (e) => {
        const btn = e.currentTarget;
        btn.disabled = true;
        btn.textContent = 'Testing…';
        try {
          const resp = await api('/api/indexers/test');
          if (resp.breaker) breaker = resp.breaker;
          for (const it of (resp.indexers || [])) {
            const cell = body.querySelector(`#idx-st-${it.id}`);
            if (!cell) continue;
            cell.innerHTML = it.ok
              ? `<span class="tag tag-downloaded">${it.latency_ms}ms</span>`
              : `<span class="tag tag-missing" title="${esc(it.error || '')}">FAIL</span>`;
          }
          toast('Indexer health check complete', 'ok');
        } catch (err) {
          toast(err.message, 'err');
        } finally {
          btn.disabled = false;
          btn.innerHTML = `${icon('zap', 13)} Test All`;
        }
      });

      body.querySelector('#idx-save-btn').addEventListener('click', async () => {
        const next = {};
        body.querySelectorAll('[data-idx-chk]').forEach((el) => {
          next[el.dataset.idxChk] = el.checked;
          indexers[el.dataset.idxChk] = el.checked;
        });
        try {
          await api('/api/settings', { method: 'PUT', body: { indexers: next } });
          toast('Indexer toggles saved', 'ok');
        } catch (err) {
          toast(err.message, 'err');
        }
      });
      return;
    }

    if (secTab === 'profiles') {
      body.innerHTML = `
        ${presets.length ? `
        <div class="card">
          <div class="card-head">
            <div>
              <h3 class="card-title">${icon('sparkles', 16)} One-Click Quality Presets</h3>
              <div class="card-sub">TRaSH-inspired profile &amp; custom format bundles · idempotent apply</div>
            </div>
          </div>
          <div class="item-list">
            ${presets.map((pr) => `
              <div class="item-card" style="background:var(--surface-2);flex-direction:row;align-items:center;gap:10px;flex-wrap:wrap">
                <div class="item-card-info" style="flex:1;min-width:200px">
                  <div style="display:flex;align-items:center;gap:8px;flex-wrap:wrap">
                    <strong style="font-size:13.5px">${esc(pr.name)}</strong>
                    <span class="tag tag-accent">${esc(pr.category || 'general')}</span>
                    <span class="tag tag-paused">${esc(pr.profile?.target_quality || '1080p')}</span>
                  </div>
                  <div class="muted" style="font-size:12px;margin-top:3px">${esc(pr.description || '')}</div>
                </div>
                <button class="btn btn-secondary btn-sm" data-apply-preset="${esc(pr.id)}">${icon('check', 13)} Apply</button>
              </div>
            `).join('')}
          </div>
        </div>` : ''}

        <div class="card">
          <div class="card-head">
            <div>
              <h3 class="card-title">${icon('layers', 16)} Quality Profiles (${profiles.length})</h3>
              <div class="card-sub">Create, clone, edit, or delete profiles · assign per-show or per-movie</div>
            </div>
            <div class="toolbar-row">
              <button class="btn btn-secondary btn-sm" id="prof-add-btn">${icon('plus', 13)} New Profile</button>
              <button class="btn btn-primary btn-sm" id="prof-save-btn">${icon('check', 13)} Save Profiles</button>
            </div>
          </div>
          <div id="prof-list" class="item-list"></div>
        </div>

        <div class="card">
          <div class="card-head">
            <div>
              <h3 class="card-title">${icon('gauge', 16)} Search Size Tuning &amp; Global Rules</h3>
              <div class="card-sub">Tune compact episode size scoring, max movie size, and global Must / Must-Not Contain keywords</div>
            </div>
            <button class="btn btn-primary btn-sm" id="sp-save-btn">${icon('check', 13)} Save Rules</button>
          </div>
          <div class="form-grid">
            <div class="field">
              <label>Episode Min Size (MB)</label>
              <input class="input mono" id="sp-ep-min" type="number" min="0" value="${esc(searchPrefs.episode_min_mb)}" />
            </div>
            <div class="field">
              <label>Episode Compact Target (MB)</label>
              <input class="input mono" id="sp-ep-compact" type="number" min="0" value="${esc(searchPrefs.episode_compact_mb)}" />
            </div>
            <div class="field">
              <label>Episode Large Penalty Above (MB)</label>
              <input class="input mono" id="sp-ep-large" type="number" min="0" value="${esc(searchPrefs.episode_large_mb)}" />
            </div>
            <div class="field">
              <label>Episode Bloated Penalty Above (MB)</label>
              <input class="input mono" id="sp-ep-bloated" type="number" min="0" value="${esc(searchPrefs.episode_bloated_mb)}" />
            </div>
            <div class="field">
              <label>Max Movie Size (GB, 0 = unlimited)</label>
              <input class="input mono" id="sp-mov-max" type="number" min="0" value="${esc(searchPrefs.movie_max_gb)}" />
            </div>
            <div class="field">
              <label>Global Must Contain <span class="muted">(comma-separated)</span></label>
              <input class="input" id="sp-must" value="${esc(searchPrefs.must_contain_text)}" placeholder="optional keywords" />
            </div>
            <div class="field full">
              <label>Global Must Not Contain <span class="muted">(comma-separated)</span></label>
              <input class="input" id="sp-mustnot" value="${esc(searchPrefs.must_not_contain_text)}" placeholder="e.g. CAM, Telesync, Hardcoded" />
            </div>
          </div>
        </div>

        <div class="card">
          <div class="card-head">
            <div>
              <h3 class="card-title">${icon('sliders', 16)} Custom Formats</h3>
              <div class="card-sub">Drives Interactive Search ranking and Auto-Grab selection</div>
            </div>
            <div class="toolbar-row">
              <button class="btn btn-secondary btn-sm" id="cf-add-btn">${icon('plus', 13)} Rule</button>
              <button class="btn btn-primary btn-sm" id="cf-save-btn">${icon('check', 13)} Save</button>
            </div>
          </div>
          <div class="form-grid" style="margin-bottom:14px">
            <div class="field">
              <label>Min Seeders</label>
              <input class="input mono" id="cf-min-seeds" type="number" min="0" value="${cfg.scoring?.min_seeders ?? 1}" />
            </div>
            <div class="field">
              <label>Min Auto-Grab Score</label>
              <input class="input mono" id="cf-min-score" type="number" value="${cfg.scoring?.min_score ?? 0}" />
            </div>
          </div>
          <div id="cf-list"></div>
        </div>

        <div class="card">
          <div class="card-head">
            <div>
              <h3 class="card-title">${icon('terminal', 16)} Release Title Sandbox</h3>
              <div class="card-sub">Test how Flintarr parses and scores any release name</div>
            </div>
          </div>
          <div style="display:flex;flex-direction:column;gap:8px">
            <input class="input mono" id="sb-title" placeholder="Paste any release title, e.g. Show.Name.S01E05.1080p.WEB-DL.x265.mkv" />
            <div style="display:flex;gap:10px;align-items:center;flex-wrap:wrap">
              <label style="display:flex;align-items:center;gap:6px;font-size:12.5px;color:var(--muted)">
                <input type="checkbox" id="sb-trusted" checked /> Trusted Uploader
              </label>
              <input class="input mono" id="sb-seeds" type="number" value="25" style="width:90px" title="Seeders" />
              <button class="btn btn-secondary btn-sm" id="sb-run">${icon('zap', 13)} Evaluate</button>
            </div>
            <div id="sb-out"></div>
          </div>
        </div>
      `;

      function drawProfiles() {
        const list = body.querySelector('#prof-list');
        list.innerHTML = profiles.map((p, i) => `
          <div class="item-card" style="background:var(--surface-2);gap:10px">
            <div style="display:flex;align-items:center;gap:8px;flex-wrap:wrap">
              <input class="input" data-p-name="${i}" value="${esc(p.name || '')}" placeholder="Profile Name" style="flex:1;min-width:150px;font-weight:600" />
              <span class="mono muted" style="font-size:11.5px">${esc(p.id || '(auto)')}</span>
              <button class="btn btn-secondary btn-sm" data-p-clone="${i}">Clone</button>
              <button class="btn btn-ghost btn-icon btn-sm" data-p-del="${i}" ${profiles.length <= 1 ? 'disabled' : ''} aria-label="Delete profile">${icon('trash', 14)}</button>
            </div>
            <div class="form-grid">
              <div class="field">
                <label>Target Quality</label>
                <select class="select" data-p-tq="${i}">
                  ${['2160p', '1080p', '720p', '480p'].map((q) => `<option value="${q}" ${(p.target_quality || '1080p') === q ? 'selected' : ''}>${q}</option>`).join('')}
                </select>
              </div>
              <div class="field">
                <label>Upgrade Cutoff</label>
                <select class="select" data-p-cut="${i}">
                  <option value="" ${!p.upgrade_cutoff ? 'selected' : ''}>Same as Target</option>
                  ${['2160p', '1080p', '720p'].map((q) => `<option value="${q}" ${p.upgrade_cutoff === q ? 'selected' : ''}>${q}</option>`).join('')}
                </select>
              </div>
              <div class="field">
                <label>Min Seeders</label>
                <input class="input mono" type="number" min="0" data-p-seeds="${i}" value="${esc(p.min_seeders ?? 1)}" />
              </div>
              <div class="field">
                <label>Min Score</label>
                <input class="input mono" type="number" data-p-score="${i}" value="${esc(p.min_score ?? 0)}" />
              </div>
              <div class="field">
                <label>Must Contain <span class="muted">(CSV)</span></label>
                <input class="input" data-p-mc="${i}" value="${esc(p.must_contain_text || '')}" placeholder="e.g. Dual-Audio" />
              </div>
              <div class="field">
                <label>Must Not Contain <span class="muted">(CSV)</span></label>
                <input class="input" data-p-mnc="${i}" value="${esc(p.must_not_contain_text || '')}" placeholder="e.g. REMUX, CAM" />
              </div>
              <div class="field full">
                <label>Format Score Overrides <span class="muted">(format_id:score, e.g. cf-hevc:80, cf-1080p:100)</span></label>
                <input class="input mono" data-p-ov="${i}" value="${esc(p.overrides_text || '')}" placeholder="cf-hevc:70, cf-webdl:50" />
              </div>
            </div>
          </div>
        `).join('');

        list.querySelectorAll('[data-p-name]').forEach((el) => el.addEventListener('input', () => { profiles[Number(el.dataset.pName)].name = el.value; }));
        list.querySelectorAll('[data-p-tq]').forEach((el) => el.addEventListener('change', () => { profiles[Number(el.dataset.pTq)].target_quality = el.value; }));
        list.querySelectorAll('[data-p-cut]').forEach((el) => el.addEventListener('change', () => { profiles[Number(el.dataset.pCut)].upgrade_cutoff = el.value; }));
        list.querySelectorAll('[data-p-seeds]').forEach((el) => el.addEventListener('input', () => { profiles[Number(el.dataset.pSeeds)].min_seeders = Number(el.value) || 0; }));
        list.querySelectorAll('[data-p-score]').forEach((el) => el.addEventListener('input', () => { profiles[Number(el.dataset.pScore)].min_score = Number(el.value) || 0; }));
        list.querySelectorAll('[data-p-mc]').forEach((el) => el.addEventListener('input', () => { profiles[Number(el.dataset.pMc)].must_contain_text = el.value; }));
        list.querySelectorAll('[data-p-mnc]').forEach((el) => el.addEventListener('input', () => { profiles[Number(el.dataset.pMnc)].must_not_contain_text = el.value; }));
        list.querySelectorAll('[data-p-ov]').forEach((el) => el.addEventListener('input', () => { profiles[Number(el.dataset.pOv)].overrides_text = el.value; }));
        list.querySelectorAll('[data-p-clone]').forEach((btn) => btn.addEventListener('click', () => {
          const src = profiles[Number(btn.dataset.pClone)];
          profiles.push({ ...src, id: '', name: `${src.name} (Copy)` });
          drawProfiles();
        }));
        list.querySelectorAll('[data-p-del]').forEach((btn) => btn.addEventListener('click', () => {
          if (profiles.length <= 1) return;
          profiles.splice(Number(btn.dataset.pDel), 1);
          drawProfiles();
        }));
      }
      drawProfiles();

      body.querySelector('#prof-add-btn').addEventListener('click', () => {
        profiles.push({
          id: '',
          name: 'New Profile',
          target_quality: '1080p',
          upgrade_cutoff: '',
          min_seeders: 1,
          min_score: 0,
          must_contain_text: '',
          must_not_contain_text: '',
          overrides_text: '',
        });
        drawProfiles();
      });

      body.querySelector('#prof-save-btn').addEventListener('click', async (e) => {
        const btn = e.currentTarget;
        btn.disabled = true;
        try {
          const payload = profiles.map((p) => ({
            id: p.id || '',
            name: (p.name || '').trim() || 'Profile',
            target_quality: p.target_quality || '1080p',
            upgrade_cutoff: p.upgrade_cutoff || '',
            min_seeders: Number(p.min_seeders) || 0,
            min_score: Number(p.min_score) || 0,
            must_contain: splitCSV(p.must_contain_text),
            must_not_contain: splitCSV(p.must_not_contain_text),
            score_overrides: parseOverridesText(p.overrides_text),
          }));
          const resp = await api('/api/settings', { method: 'PUT', body: { profiles: payload } });
          cfg.profiles = resp.profiles || payload;
          profiles = cfg.profiles.map((p) => ({
            ...p,
            must_contain_text: (p.must_contain || []).join(', '),
            must_not_contain_text: (p.must_not_contain || []).join(', '),
            overrides_text: formatOverridesText(p.score_overrides),
          }));
          toast(`Saved ${profiles.length} quality profile(s)`, 'ok');
          renderSection();
        } catch (err) {
          toast(`Save failed: ${err.message}`, 'err');
        } finally {
          btn.disabled = false;
        }
      });

      body.querySelector('#sp-save-btn').addEventListener('click', async (e) => {
        const btn = e.currentTarget;
        btn.disabled = true;
        try {
          const next = {
            episode_min_mb: Number(body.querySelector('#sp-ep-min').value) || 0,
            episode_compact_mb: Number(body.querySelector('#sp-ep-compact').value) || 0,
            episode_large_mb: Number(body.querySelector('#sp-ep-large').value) || 0,
            episode_bloated_mb: Number(body.querySelector('#sp-ep-bloated').value) || 0,
            movie_max_gb: Number(body.querySelector('#sp-mov-max').value) || 0,
            must_contain: splitCSV(body.querySelector('#sp-must').value),
            must_not_contain: splitCSV(body.querySelector('#sp-mustnot').value),
          };
          const resp = await api('/api/settings', { method: 'PUT', body: { search_prefs: next } });
          const saved = resp.search_prefs || next;
          searchPrefs = {
            ...saved,
            must_contain_text: (saved.must_contain || []).join(', '),
            must_not_contain_text: (saved.must_not_contain || []).join(', '),
          };
          toast('Search size & global rules saved', 'ok');
        } catch (err) {
          toast(`Save failed: ${err.message}`, 'err');
        } finally {
          btn.disabled = false;
        }
      });

      body.querySelectorAll('[data-apply-preset]').forEach((btn) => {
        btn.addEventListener('click', async () => {
          const pid = btn.dataset.applyPreset;
          btn.disabled = true;
          try {
            const resp = await api(`/api/scoring/presets/${encodeURIComponent(pid)}/apply`, { method: 'POST' });
            cfg.profiles = resp.profiles || cfg.profiles;
            cfg.scoring = resp.scoring || cfg.scoring;
            formats = (cfg.scoring?.formats || []).map((f) => ({ ...f }));
            profiles = (cfg.profiles || []).map((p) => ({
              ...p,
              must_contain_text: (p.must_contain || []).join(', '),
              must_not_contain_text: (p.must_not_contain || []).join(', '),
              overrides_text: formatOverridesText(p.score_overrides),
            }));
            toast(`Applied preset "${resp.profile?.name || pid}"`, 'ok');
            renderSection();
          } catch (err) {
            btn.disabled = false;
            toast(`Preset failed: ${err.message}`, 'err');
          }
        });
      });

      function drawCF() {
        const list = body.querySelector('#cf-list');
        list.innerHTML = formats.map((f, idx) => `
          <div class="cf-row">
            <input type="checkbox" data-cf-en="${idx}" ${f.enabled ? 'checked' : ''} title="Enabled" />
            <input class="input" data-cf-name="${idx}" value="${esc(f.name)}" placeholder="Rule name" />
            <input class="input mono cf-pat-col" data-cf-pat="${idx}" value="${esc(f.pattern)}" placeholder="Regex pattern or TRUSTED" />
            <input class="input mono" type="number" data-cf-score="${idx}" value="${f.score}" title="Score" />
            <button class="btn btn-ghost btn-icon btn-sm" data-cf-del="${idx}" aria-label="Delete rule">${icon('x', 14)}</button>
          </div>
        `).join('');
        list.querySelectorAll('[data-cf-en]').forEach((el) => el.addEventListener('change', (e) => { formats[Number(el.dataset.cfEn)].enabled = e.target.checked; }));
        list.querySelectorAll('[data-cf-name]').forEach((el) => el.addEventListener('input', (e) => { formats[Number(el.dataset.cfName)].name = e.target.value; }));
        list.querySelectorAll('[data-cf-pat]').forEach((el) => el.addEventListener('input', (e) => { formats[Number(el.dataset.cfPat)].pattern = e.target.value; }));
        list.querySelectorAll('[data-cf-score]').forEach((el) => el.addEventListener('input', (e) => { formats[Number(el.dataset.cfScore)].score = Number(e.target.value) || 0; }));
        list.querySelectorAll('[data-cf-del]').forEach((el) => el.addEventListener('click', () => {
          formats.splice(Number(el.dataset.cfDel), 1);
          drawCF();
        }));
      }
      drawCF();

      body.querySelector('#cf-add-btn').addEventListener('click', () => {
        formats.push({ id: `cf-${Date.now()}`, name: 'New Rule', pattern: '(?i)\\bpattern\\b', score: 10, enabled: true });
        drawCF();
      });

      body.querySelector('#cf-save-btn').addEventListener('click', async () => {
        try {
          const min_seeders = Number(body.querySelector('#cf-min-seeds').value) || 0;
          const min_score = Number(body.querySelector('#cf-min-score').value) || 0;
          await api('/api/settings', { method: 'PUT', body: { scoring: { min_seeders, min_score, formats } } });
          cfg.scoring = { min_seeders, min_score, formats };
          toast('Custom Formats saved', 'ok');
        } catch (err) {
          toast(`Save failed: ${err.message}`, 'err');
        }
      });

      body.querySelector('#sb-run').addEventListener('click', async () => {
        const title = body.querySelector('#sb-title').value.trim();
        if (!title) return;
        try {
          const r = await api('/api/sandbox', {
            method: 'POST',
            body: {
              title,
              trusted: body.querySelector('#sb-trusted').checked,
              seeders: Number(body.querySelector('#sb-seeds').value) || 20,
            },
          });
          body.querySelector('#sb-out').innerHTML = `
            <div class="detail-kv" style="margin:0">
              <span>Parsed: <code>${r.parsed_ok ? `S${pad2(r.season)}E${pad2(r.episode)}` : 'Unparsed'}</code></span>
              <span>Quality: <code>${esc(r.quality || 'none')}</code></span>
              <span>Score: <strong style="color:${r.score >= 0 ? 'var(--green)' : 'var(--red)'}">${r.score >= 0 ? '+' : ''}${r.score}</strong></span>
              ${r.rejected ? `<span class="tag tag-missing">Rejected: ${esc(r.reject_reason)}</span>` : `<span class="tag tag-downloaded">Eligible</span>`}
              ${r.flexget_reject ? `<span class="tag tag-missing">${esc(r.flexget_reject)}</span>` : `<span class="tag tag-downloaded">FlexGet OK</span>`}
            </div>
            <div style="margin-top:8px;display:flex;gap:5px;flex-wrap:wrap">
              ${(r.matched_formats || []).map((m) => `<span class="tag tag-accent">${esc(m)}</span>`).join('')}
            </div>
          `;
        } catch (err) {
          toast(err.message, 'err');
        }
      });
      return;
    }

    // Connections & Lists tab
    body.innerHTML = `
      <div class="card">
        <div class="card-head">
          <div>
            <h3 class="card-title">${icon('server', 16)} Media Servers (${mediaServers.length})</h3>
            <div class="card-sub">Notify Jellyfin, Emby, or Plex automatically when media is organized or imported</div>
          </div>
          <div class="toolbar-row">
            <button class="btn btn-secondary btn-sm" id="ms-add-btn">${icon('plus', 13)} Add Server</button>
            <button class="btn btn-primary btn-sm" id="ms-save-btn">${icon('check', 13)} Save</button>
          </div>
        </div>
        <div id="ms-list" class="item-list"></div>
      </div>

      <div class="card">
        <div class="card-head">
          <div>
            <h3 class="card-title">${icon('bell', 16)} Push Notifications &amp; Rescan Webhook</h3>
            <div class="card-sub">ntfy, Discord, Webhook (JSON), or Apprise API (stored at 0600, redacted in backups)</div>
          </div>
          <div class="toolbar-row">
            <button class="btn btn-secondary btn-sm" id="ntf-test">${icon('zap', 13)} Test</button>
            <button class="btn btn-primary btn-sm" id="ntf-save">${icon('check', 13)} Save</button>
          </div>
        </div>
        <div class="form-grid">
          <div class="field">
            <label>Provider</label>
            <select class="select" id="ntf-type">
              <option value="" ${!cfg.notify?.type ? 'selected' : ''}>Disabled</option>
              <option value="ntfy" ${cfg.notify?.type === 'ntfy' ? 'selected' : ''}>ntfy</option>
              <option value="discord" ${cfg.notify?.type === 'discord' ? 'selected' : ''}>Discord Webhook</option>
              <option value="webhook" ${cfg.notify?.type === 'webhook' ? 'selected' : ''}>Webhook (JSON)</option>
              <option value="apprise" ${cfg.notify?.type === 'apprise' ? 'selected' : ''}>Apprise API</option>
            </select>
          </div>
          <div class="field">
            <label>Webhook / Topic URL ${cfg.notify?.configured ? `<span class="tag tag-downloaded">Configured</span>` : ''}</label>
            <input class="input mono" id="ntf-url" placeholder="${cfg.notify?.configured ? 'Leave blank to keep existing URL' : 'https://ntfy.sh/topic or webhook URL'}" />
          </div>
          <div class="field">
            <label>HMAC Secret (optional) ${cfg.notify?.secret_configured ? `<span class="tag tag-downloaded">Configured</span>` : ''}</label>
            <input class="input mono" id="ntf-secret" type="password" placeholder="${cfg.notify?.secret_configured ? 'Leave blank to keep existing secret' : 'X-Flintarr-Signature-256 key'}" />
          </div>
          <div class="field">
            <label>Generic Rescan Webhook URL <span class="muted">(optional POST on organize)</span></label>
            <input class="input mono" id="gen-rescan-url" value="${esc(genCfg.rescan_webhook_url)}" placeholder="${esc(genCfg.effective_rescan_webhook_url || 'http://127.0.0.1:8096/internal/rescan')}" />
          </div>
        </div>
        <div style="display:flex;gap:18px;margin-top:12px;flex-wrap:wrap">
          <label style="display:flex;align-items:center;gap:8px;font-size:13px;cursor:pointer">
            <span class="switch"><input type="checkbox" id="ntf-grab" ${cfg.notify?.on_grab !== false ? 'checked' : ''} /><span class="switch-track"></span></span>
            <span>On Grab</span>
          </label>
          <label style="display:flex;align-items:center;gap:8px;font-size:13px;cursor:pointer">
            <span class="switch"><input type="checkbox" id="ntf-done" ${cfg.notify?.on_complete !== false ? 'checked' : ''} /><span class="switch-track"></span></span>
            <span>On Complete</span>
          </label>
        </div>
      </div>

      <div class="card">
        <div class="card-head">
          <div>
            <h3 class="card-title">${icon('download', 16)} Watchlist Import Lists (${importLists.length})</h3>
            <div class="card-sub">Auto-import from public AniList profiles or RSS/Atom watchlists (Letterboxd, Trakt, IMDb)</div>
          </div>
          <div class="toolbar-row">
            <button class="btn btn-secondary btn-sm" id="il-sync-btn">${icon('refresh', 13)} Sync All</button>
            <button class="btn btn-secondary btn-sm" id="il-add-btn">${icon('plus', 13)} Add List</button>
            <button class="btn btn-primary btn-sm" id="il-save-btn">${icon('check', 13)} Save</button>
          </div>
        </div>
        <div id="il-list" class="item-list"></div>
      </div>

      <div class="card">
        <div class="card-head">
          <div>
            <h3 class="card-title">${icon('refresh', 16)} FlexGet Scheduled RSS Feeds</h3>
            <div class="card-sub">Polled every 20m by flexget.timer · validated via flexget-ctl</div>
          </div>
          <button class="btn btn-primary btn-sm" id="feeds-save">${icon('check', 13)} Save &amp; Validate</button>
        </div>
        <div class="form-grid">
          <div class="field">
            <label>Anime RSS Feeds (one per line)</label>
            <textarea class="textarea mono" id="feeds-anime">${esc((cfg.anime_feeds || []).join('\n'))}</textarea>
          </div>
          <div class="field">
            <label>TV Shows RSS Feeds (one per line)</label>
            <textarea class="textarea mono" id="feeds-shows">${esc((cfg.show_feeds || []).join('\n'))}</textarea>
          </div>
        </div>
      </div>
    `;

    function drawMediaServers() {
      const list = body.querySelector('#ms-list');
      if (!mediaServers.length) {
        list.innerHTML = `<div class="muted" style="font-size:13px;padding:6px 2px">No media servers configured yet. Click <strong>Add Server</strong> to trigger real-time Jellyfin, Emby, or Plex refreshes.</div>`;
        return;
      }
      list.innerHTML = mediaServers.map((ms, i) => `
        <div class="item-card" style="background:var(--surface-2);gap:10px">
          <div style="display:flex;align-items:center;gap:10px;flex-wrap:wrap">
            <label class="switch">
              <input type="checkbox" data-ms-en="${i}" ${ms.enabled !== false ? 'checked' : ''} />
              <span class="switch-track"></span>
            </label>
            <input class="input" data-ms-name="${i}" value="${esc(ms.name || '')}" placeholder="Server Name (e.g. Jellyfin)" style="flex:1;min-width:150px" />
            <select class="select" data-ms-type="${i}" style="width:130px">
              <option value="jellyfin" ${ms.type === 'jellyfin' ? 'selected' : ''}>Jellyfin</option>
              <option value="emby" ${ms.type === 'emby' ? 'selected' : ''}>Emby</option>
              <option value="plex" ${ms.type === 'plex' ? 'selected' : ''}>Plex</option>
            </select>
            <span id="ms-st-${i}" class="mono muted"></span>
            <button class="btn btn-secondary btn-sm" data-ms-test="${i}">${icon('zap', 13)} Test</button>
            <button class="btn btn-ghost btn-icon btn-sm" data-ms-del="${i}" aria-label="Remove media server">${icon('x', 14)}</button>
          </div>
          <div class="form-grid">
            <div class="field">
              <label>Base URL</label>
              <input class="input mono" data-ms-url="${i}" value="${esc(ms.url || '')}" placeholder="http://192.168.1.10:8096" />
            </div>
            <div class="field">
              <label>API Key / Token ${ms.api_key_configured ? `<span class="tag tag-downloaded">Saved</span>` : ''}</label>
              <input class="input mono" type="password" data-ms-key="${i}" value="${esc(ms.api_key || '')}" placeholder="${ms.api_key_configured ? '•••••••• (leave blank to keep)' : 'API Key or X-Plex-Token'}" />
            </div>
            <div class="field">
              <label>Plex Section IDs <span class="muted">(optional, comma-separated)</span></label>
              <input class="input mono" data-ms-sec="${i}" value="${esc(ms.sections_text || '')}" placeholder="1, 2 (blank = all)" />
            </div>
          </div>
        </div>
      `).join('');

      list.querySelectorAll('[data-ms-en]').forEach((el) => el.addEventListener('change', () => { mediaServers[Number(el.dataset.msEn)].enabled = el.checked; }));
      list.querySelectorAll('[data-ms-name]').forEach((el) => el.addEventListener('input', () => { mediaServers[Number(el.dataset.msName)].name = el.value; }));
      list.querySelectorAll('[data-ms-type]').forEach((el) => el.addEventListener('change', () => { mediaServers[Number(el.dataset.msType)].type = el.value; }));
      list.querySelectorAll('[data-ms-url]').forEach((el) => el.addEventListener('input', () => { mediaServers[Number(el.dataset.msUrl)].url = el.value; }));
      list.querySelectorAll('[data-ms-key]').forEach((el) => el.addEventListener('input', () => { mediaServers[Number(el.dataset.msKey)].api_key = el.value; }));
      list.querySelectorAll('[data-ms-sec]').forEach((el) => el.addEventListener('input', () => { mediaServers[Number(el.dataset.msSec)].sections_text = el.value; }));
      list.querySelectorAll('[data-ms-del]').forEach((btn) => btn.addEventListener('click', () => {
        mediaServers.splice(Number(btn.dataset.msDel), 1);
        drawMediaServers();
      }));
      list.querySelectorAll('[data-ms-test]').forEach((btn) => btn.addEventListener('click', async () => {
        const idx = Number(btn.dataset.msTest);
        const ms = mediaServers[idx];
        const stEl = body.querySelector(`#ms-st-${idx}`);
        btn.disabled = true;
        if (stEl) stEl.textContent = 'testing…';
        try {
          const resp = await api('/api/media-servers/test', {
            method: 'POST',
            body: {
              id: ms.id || '',
              name: ms.name || '',
              type: ms.type || 'jellyfin',
              url: ms.url || '',
              api_key: ms.api_key || '',
              section_ids: splitCSV(ms.sections_text),
            },
          });
          if (resp.ok) {
            if (stEl) stEl.innerHTML = `<span style="color:var(--green)">OK ${resp.latency_ms}ms</span>`;
            toast(`${ms.name || ms.type}: connected (${resp.latency_ms}ms)`, 'ok');
          } else {
            if (stEl) stEl.innerHTML = `<span style="color:var(--red)">ERR</span>`;
            toast(`${ms.name || ms.type}: ${resp.error || 'connection failed'}`, 'err');
          }
        } catch (err) {
          if (stEl) stEl.innerHTML = `<span style="color:var(--red)">ERR</span>`;
          toast(err.message, 'err');
        } finally {
          btn.disabled = false;
        }
      }));
    }
    drawMediaServers();

    body.querySelector('#ms-add-btn').addEventListener('click', () => {
      mediaServers.push({ id: '', name: '', type: 'jellyfin', url: '', api_key: '', api_key_configured: false, sections_text: '', enabled: true });
      drawMediaServers();
    });

    body.querySelector('#ms-save-btn').addEventListener('click', async (e) => {
      const btn = e.currentTarget;
      btn.disabled = true;
      try {
        const payload = mediaServers.filter((ms) => (ms.url || '').trim()).map((ms) => {
          const out = {
            id: ms.id || '',
            name: (ms.name || '').trim(),
            type: ms.type || 'jellyfin',
            url: (ms.url || '').trim(),
            section_ids: splitCSV(ms.sections_text),
            enabled: ms.enabled !== false,
          };
          if ((ms.api_key || '').trim()) out.api_key = ms.api_key.trim();
          return out;
        });
        const resp = await api('/api/settings', { method: 'PUT', body: { media_servers: payload } });
        mediaServers = (resp.media_servers || []).map((ms) => ({ ...ms, api_key: '', sections_text: (ms.section_ids || []).join(', ') }));
        toast(`Saved ${mediaServers.length} media server(s)`, 'ok');
        renderSection();
      } catch (err) {
        toast(`Save failed: ${err.message}`, 'err');
      } finally {
        btn.disabled = false;
      }
    });

    body.querySelector('#ntf-save').addEventListener('click', async () => {
      try {
        const secret = body.querySelector('#ntf-secret').value;
        const notify = {
          type: body.querySelector('#ntf-type').value,
          url: body.querySelector('#ntf-url').value.trim(),
          on_grab: body.querySelector('#ntf-grab').checked,
          on_complete: body.querySelector('#ntf-done').checked,
        };
        if (secret) notify.secret = secret;
        const general_config = {
          subtitle_langs: genCfg.subtitle_langs,
          wanted_cooldown_hours: genCfg.wanted_cooldown_hours,
          rescan_webhook_url: body.querySelector('#gen-rescan-url').value.trim(),
        };
        await api('/api/settings', { method: 'PUT', body: { notify, general_config } });
        toast('Notification & webhook settings saved', 'ok');
        renderSettings(root);
      } catch (err) {
        toast(err.message, 'err');
      }
    });

    body.querySelector('#ntf-test').addEventListener('click', async (e) => {
      const btn = e.currentTarget;
      btn.disabled = true;
      try {
        await api('/api/actions/test-notify', { method: 'POST' });
        toast('Test alert sent', 'ok');
      } catch (err) {
        toast(`Test failed: ${err.message}`, 'err');
      } finally {
        btn.disabled = false;
      }
    });

    function drawImportLists() {
      const list = body.querySelector('#il-list');
      if (!importLists.length) {
        list.innerHTML = `<div class="muted" style="font-size:13px;padding:6px 2px">No import lists configured yet. Click <strong>Add List</strong> to auto-sync an AniList profile or Movie/TV RSS watchlist.</div>`;
        return;
      }
      list.innerHTML = importLists.map((il, i) => `
        <div class="item-card" style="background:var(--surface-2);gap:10px">
          <div style="display:flex;align-items:center;gap:10px;flex-wrap:wrap">
            <label class="switch">
              <input type="checkbox" data-il-en="${i}" ${il.enabled !== false ? 'checked' : ''} />
              <span class="switch-track"></span>
            </label>
            <input class="input" data-il-name="${i}" value="${esc(il.name || '')}" placeholder="List Name" style="flex:1;min-width:140px" />
            <select class="select" data-il-type="${i}" style="width:145px">
              <option value="anilist" ${il.type === 'anilist' ? 'selected' : ''}>AniList User</option>
              <option value="rss_movies" ${il.type === 'rss_movies' ? 'selected' : ''}>RSS Movies</option>
              <option value="rss_shows" ${il.type === 'rss_shows' ? 'selected' : ''}>RSS Shows</option>
            </select>
            <button class="btn btn-ghost btn-icon btn-sm" data-il-del="${i}" aria-label="Remove import list">${icon('x', 14)}</button>
          </div>
          <div class="form-grid">
            ${il.type === 'anilist' ? `
              <div class="field">
                <label>AniList Username</label>
                <input class="input" data-il-user="${i}" value="${esc(il.username || '')}" placeholder="public username" />
              </div>
              <div class="field">
                <label>AniList Status</label>
                <select class="select" data-il-status="${i}">
                  <option value="" ${!il.status ? 'selected' : ''}>Planning + Watching</option>
                  <option value="PLANNING" ${il.status === 'PLANNING' ? 'selected' : ''}>Planning Only</option>
                  <option value="CURRENT" ${il.status === 'CURRENT' ? 'selected' : ''}>Watching Only</option>
                </select>
              </div>
            ` : `
              <div class="field full">
                <label>RSS / Atom Feed URL</label>
                <input class="input mono" data-il-url="${i}" value="${esc(il.url || '')}" placeholder="https://letterboxd.com/user/watchlist/rss/" />
              </div>
            `}
            <div class="field">
              <label>Quality</label>
              <select class="select" data-il-qual="${i}">
                <option value="1080p" ${(il.quality || '1080p') === '1080p' ? 'selected' : ''}>1080p</option>
                <option value="2160p" ${il.quality === '2160p' ? 'selected' : ''}>2160p / 4K</option>
                <option value="720p" ${il.quality === '720p' ? 'selected' : ''}>720p</option>
              </select>
            </div>
            <div class="field" style="justify-content:flex-end">
              <label style="display:flex;align-items:center;gap:8px;cursor:pointer">
                <input type="checkbox" data-il-mon="${i}" ${il.auto_monitor !== false ? 'checked' : ''} />
                <span>Monitor imported items</span>
              </label>
            </div>
          </div>
        </div>
      `).join('');
      list.querySelectorAll('[data-il-en]').forEach((el) => el.addEventListener('change', () => { importLists[Number(el.dataset.ilEn)].enabled = el.checked; }));
      list.querySelectorAll('[data-il-name]').forEach((el) => el.addEventListener('input', () => { importLists[Number(el.dataset.ilName)].name = el.value; }));
      list.querySelectorAll('[data-il-type]').forEach((el) => el.addEventListener('change', () => {
        importLists[Number(el.dataset.ilType)].type = el.value;
        drawImportLists();
      }));
      list.querySelectorAll('[data-il-user]').forEach((el) => el.addEventListener('input', () => { importLists[Number(el.dataset.ilUser)].username = el.value; }));
      list.querySelectorAll('[data-il-status]').forEach((el) => el.addEventListener('change', () => { importLists[Number(el.dataset.ilStatus)].status = el.value; }));
      list.querySelectorAll('[data-il-url]').forEach((el) => el.addEventListener('input', () => { importLists[Number(el.dataset.ilUrl)].url = el.value; }));
      list.querySelectorAll('[data-il-qual]').forEach((el) => el.addEventListener('change', () => { importLists[Number(el.dataset.ilQual)].quality = el.value; }));
      list.querySelectorAll('[data-il-mon]').forEach((el) => el.addEventListener('change', () => { importLists[Number(el.dataset.ilMon)].auto_monitor = el.checked; }));
      list.querySelectorAll('[data-il-del]').forEach((btn) => btn.addEventListener('click', () => {
        importLists.splice(Number(btn.dataset.ilDel), 1);
        drawImportLists();
      }));
    }
    drawImportLists();

    body.querySelector('#il-add-btn').addEventListener('click', () => {
      importLists.push({ id: '', name: '', type: 'anilist', username: '', status: 'PLANNING', url: '', quality: '1080p', auto_monitor: true, enabled: true });
      drawImportLists();
    });
    body.querySelector('#il-save-btn').addEventListener('click', async (e) => {
      const btn = e.currentTarget;
      btn.disabled = true;
      try {
        const resp = await api('/api/settings', { method: 'PUT', body: { import_lists: importLists } });
        importLists = (resp.import_lists || []).map((il) => ({ ...il }));
        toast(`Saved ${importLists.length} import list(s)`, 'ok');
        renderSection();
      } catch (err) {
        toast(`Save failed: ${err.message}`, 'err');
      } finally {
        btn.disabled = false;
      }
    });
    body.querySelector('#il-sync-btn').addEventListener('click', async (e) => {
      const btn = e.currentTarget;
      btn.disabled = true;
      btn.textContent = 'Syncing…';
      try {
        const resp = await api('/api/lists/sync', { method: 'POST', body: {} });
        if (resp.import_lists) importLists = resp.import_lists.map((il) => ({ ...il }));
        const msg = `Synced lists: +${resp.added} added, ${resp.skipped} skipped`;
        toast((resp.errors || []).length ? `${msg} (${resp.errors.length} error)` : msg, (resp.errors || []).length ? 'err' : 'ok');
      } catch (err) {
        toast(`Sync failed: ${err.message}`, 'err');
      } finally {
        btn.disabled = false;
        btn.innerHTML = `${icon('refresh', 13)} Sync All`;
      }
    });

    body.querySelector('#feeds-save').addEventListener('click', async (e) => {
      const btn = e.currentTarget;
      btn.disabled = true;
      btn.textContent = 'Validating…';
      try {
        const af = body.querySelector('#feeds-anime').value.split('\n').map((s) => s.trim()).filter(Boolean);
        const sf = body.querySelector('#feeds-shows').value.split('\n').map((s) => s.trim()).filter(Boolean);
        await api('/api/feeds', { method: 'PUT', body: { anime_feeds: af, show_feeds: sf } });
        cfg.anime_feeds = af;
        cfg.show_feeds = sf;
        toast('RSS feeds saved & validated', 'ok');
      } catch (err) {
        toast(`Feed save failed: ${err.message}`, 'err');
      } finally {
        btn.disabled = false;
        btn.innerHTML = `${icon('check', 13)} Save & Validate`;
      }
    });
  }

  root.innerHTML = `
    <div class="toolbar">
      <div class="pill-group" id="cfg-tabs">
        <button class="pill ${secTab === 'general' ? 'active' : ''}" data-st="general">${icon('settings', 13)} General &amp; UI</button>
        <button class="pill ${secTab === 'media' ? 'active' : ''}" data-st="media">${icon('hardDrive', 13)} Media</button>
        <button class="pill ${secTab === 'downloads' ? 'active' : ''}" data-st="downloads">${icon('download', 13)} Downloads</button>
        <button class="pill ${secTab === 'indexers' ? 'active' : ''}" data-st="indexers">${icon('search', 13)} Indexers</button>
        <button class="pill ${secTab === 'profiles' ? 'active' : ''}" data-st="profiles">${icon('sliders', 13)} Profiles</button>
        <button class="pill ${secTab === 'connections' ? 'active' : ''}" data-st="connections">${icon('bell', 13)} Connections</button>
      </div>
    </div>
    <div id="cfg-body"></div>
  `;

  root.querySelectorAll('[data-st]').forEach((b) => {
    b.addEventListener('click', () => {
      secTab = b.dataset.st;
      root.querySelectorAll('[data-st]').forEach((x) => x.classList.toggle('active', x === b));
      renderSection();
    });
  });

  renderSection();
}
