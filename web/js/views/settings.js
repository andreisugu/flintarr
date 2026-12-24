import { api, apiUrl, esc, pad2, loadingHTML, toast, applyTheme, getStoredTheme } from '../api.js';
import { icon } from '../icons.js';

let secTab = 'indexers'; // 'indexers' | 'scoring' | 'feeds' | 'system'

export async function renderSettings(root) {
  root.innerHTML = loadingHTML('Loading Settings & Indexers…');
  let cfg;
  try {
    cfg = await api('/api/settings');
  } catch (err) {
    root.innerHTML = `<div class="card empty">Failed to load settings: ${esc(err.message)}</div>`;
    return;
  }

  let formats = (cfg.scoring?.formats || []).map((f) => ({ ...f }));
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
            `).join('') : `<div class="muted" style="font-size:13px;padding:6px 2px">No indexers configured yet. Add a Torznab or RSS indexer below, or pass <code>--indexers /path/to/indexers.yml</code>.</div>`}
          </div>
        </div>

        <div class="card">
          <div class="card-head">
            <div>
              <h3 class="card-title">${icon('link', 16)} Custom Indexers (${customIndexers.length})</h3>
              <div class="card-sub">Bring your own Torznab or RSS endpoints · API keys are stored at 0600 and redacted in backups</div>
            </div>
            <div class="toolbar-row">
              <button class="btn btn-secondary btn-sm" id="tz-add-btn">${icon('plus', 13)} Add Indexer</button>
              <button class="btn btn-primary btn-sm" id="tz-save-btn">${icon('check', 13)} Save</button>
            </div>
          </div>
          <div id="tz-list" class="item-list"></div>
        </div>
      `;

      function drawTorznabList() {
        const list = body.querySelector('#tz-list');
        if (!customIndexers.length) {
          list.innerHTML = `<div class="muted" style="font-size:13px;padding:6px 2px">No custom Torznab indexers configured yet. Click <strong>Add Torznab</strong> to connect a private tracker or Jackett/Prowlarr feed.</div>`;
          return;
        }
        list.innerHTML = customIndexers.map((ci, i) => `
          <div class="item-card" style="background:var(--surface-2);gap:10px">
            <div style="display:flex;align-items:center;gap:10px;flex-wrap:wrap">
              <label class="switch">
                <input type="checkbox" data-tz-en="${i}" ${ci.enabled !== false ? 'checked' : ''} />
                <span class="switch-track"></span>
              </label>
              <input class="input" data-tz-name="${i}" value="${esc(ci.name || '')}" placeholder="Indexer Name (e.g. PrivateHD)" style="flex:1;min-width:150px" />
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
                <label>Torznab API URL</label>
                <input class="input mono" data-tz-url="${i}" value="${esc(ci.url || '')}" placeholder="https://tracker.example/api" />
              </div>
              <div class="field">
                <label>API Key ${ci.api_key_configured ? `<span class="tag tag-downloaded">Saved</span>` : ''}</label>
                <input class="input mono" type="password" data-tz-key="${i}" value="${esc(ci.api_key || '')}" placeholder="${ci.api_key_configured ? '•••••••• (leave blank to keep)' : 'Optional API key'}" />
              </div>
              <div class="field">
                <label>Categories (optional: movie, shows, anime, or numeric IDs like 2000,5070)</label>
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
              toast(`Torznab caps OK (${catCount} categories)`, 'ok');
            } else {
              stEl.innerHTML = `<span class="tag tag-missing" title="${esc(r.error || '')}">FAIL</span>`;
              toast(r.error || 'Torznab test failed', 'err');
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
        const payload = customIndexers
          .filter((ci) => (ci.url || '').trim())
          .map((ci) => {
            const out = {
              id: ci.id || '',
              name: (ci.name || '').trim(),
              type: ci.type || 'torznab',
              url: (ci.url || '').trim(),
              categories: (ci.categories_text || '').split(',').map((s) => s.trim()).filter(Boolean),
              enabled: ci.enabled !== false,
            };
            if (ci.api_key && ci.api_key.trim()) out.api_key = ci.api_key.trim();
            return out;
          });
        try {
          await api('/api/settings', { method: 'PUT', body: { custom_indexers: payload } });
          cfg = await api('/api/settings');
          customIndexers = (cfg.custom_indexers || []).map((ci) => ({
            ...ci,
            api_key: '',
            categories_text: (ci.categories || []).join(', '),
          }));
          breaker = cfg.breaker || {};
          toast('Custom Torznab indexers saved', 'ok');
          renderSection();
        } catch (err) {
          toast(err.message, 'err');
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

    if (secTab === 'scoring') {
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
              <h3 class="card-title">${icon('layers', 16)} Quality Profiles (${(cfg.profiles || []).length})</h3>
              <div class="card-sub">Assign per-show in Edit Settings to customize target quality & score weights</div>
            </div>
          </div>
          <div class="item-list">
            ${(cfg.profiles || []).map((p) => {
              const ovs = Object.entries(p.score_overrides || {});
              return `
                <div class="item-card" style="background:var(--surface-2)">
                  <div class="item-card-info">
                    <div style="display:flex;align-items:center;gap:8px;flex-wrap:wrap">
                      <strong style="font-size:13.5px">${esc(p.name)}</strong>
                      <span class="tag tag-accent">${esc(p.target_quality || '1080p')}</span>
                      <span class="mono muted">min ${p.min_seeders} seeds</span>
                    </div>
                    <div class="item-card-meta" style="margin-top:4px">
                      <span class="mono">${esc(p.id)}</span>
                      ${ovs.map(([k, v]) => `<span class="tag ${v >= 0 ? 'tag-downloaded' : 'tag-missing'} mono">${esc(k)} ${v >= 0 ? `+${v}` : v}</span>`).join('')}
                    </div>
                  </div>
                </div>
              `;
            }).join('')}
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
            <input class="input" id="sb-title" placeholder="[SubGroup] Sample Show S02 - 11 [1080p WEB-DL HEVC][MultiSub].mkv" />
            <div style="display:flex;gap:10px;align-items:center;flex-wrap:wrap">
              <label style="display:inline-flex;align-items:center;gap:6px;font-size:12.5px;cursor:pointer">
                <span class="switch"><input type="checkbox" id="sb-trusted" checked /><span class="switch-track"></span></span>
                <span>Trusted</span>
              </label>
              <label style="display:inline-flex;align-items:center;gap:6px;font-size:12.5px;color:var(--muted)">
                Seeds <input class="input mono" id="sb-seeds" type="number" style="width:78px;min-height:32px;padding:4px 8px" value="50" />
              </label>
              <button class="btn btn-primary btn-sm" id="sb-run" style="margin-left:auto">${icon('play', 13)} Test</button>
            </div>
          </div>
          <div id="sb-out" style="margin-top:12px"></div>
        </div>
      `;

      function drawCF() {
        const list = body.querySelector('#cf-list');
        list.innerHTML = formats.map((f, idx) => `
          <div class="cf-row">
            <label class="switch">
              <input type="checkbox" data-cf-en="${idx}" ${f.enabled ? 'checked' : ''} />
              <span class="switch-track"></span>
            </label>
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

      body.querySelectorAll('[data-apply-preset]').forEach((btn) => {
        btn.addEventListener('click', async () => {
          const pid = btn.dataset.applyPreset;
          btn.disabled = true;
          try {
            const resp = await api(`/api/scoring/presets/${encodeURIComponent(pid)}/apply`, { method: 'POST' });
            cfg.profiles = resp.profiles || cfg.profiles;
            cfg.scoring = resp.scoring || cfg.scoring;
            formats = (cfg.scoring?.formats || []).map((f) => ({ ...f }));
            toast(`Applied preset "${resp.profile?.name || pid}"`, 'ok');
            renderSection();
          } catch (err) {
            btn.disabled = false;
            toast(`Preset failed: ${err.message}`, 'err');
          }
        });
      });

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

    if (secTab === 'feeds') {
      body.innerHTML = `
        <div class="card">
          <div class="card-head">
            <div>
              <h3 class="card-title">${icon('bell', 16)} Push Notifications</h3>
              <div class="card-sub">ntfy, Discord, Webhook (JSON) or Apprise API (stored privately with 0600 permissions)</div>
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
              <input class="input" id="ntf-url" type="password" placeholder="${cfg.notify?.configured ? '•••••••• (leave blank to keep)' : 'https://ntfy.sh/... · Discord / Webhook / Apprise URL'}" />
            </div>
            <div class="field">
              <label>Webhook Secret (HMAC-SHA256) ${cfg.notify?.secret_configured ? `<span class="tag tag-downloaded">Configured</span>` : ''}</label>
              <input class="input" id="ntf-secret" type="password" placeholder="${cfg.notify?.secret_configured ? '•••••••• (leave blank to keep)' : 'Optional — ntfy / Discord / Webhook / Apprise'}" />
            </div>
          </div>
          <div style="display:flex;gap:18px;margin-top:12px;flex-wrap:wrap">
            <label style="display:inline-flex;align-items:center;gap:8px;cursor:pointer;font-size:13px">
              <span class="switch"><input type="checkbox" id="ntf-grab" ${cfg.notify?.on_grab !== false ? 'checked' : ''} /><span class="switch-track"></span></span>
              <span>On Grab</span>
            </label>
            <label style="display:inline-flex;align-items:center;gap:8px;cursor:pointer;font-size:13px">
              <span class="switch"><input type="checkbox" id="ntf-done" ${cfg.notify?.on_complete !== false ? 'checked' : ''} /><span class="switch-track"></span></span>
              <span>On Complete</span>
            </label>
          </div>
        </div>

        <div class="card">
          <div class="card-head">
            <div>
              <h3 class="card-title">${icon('refresh', 16)} FlexGet Scheduled RSS Feeds</h3>
              <div class="card-sub">Polled every 20m by flexget.timer · validated via flexget-ctl</div>
            </div>
            <button class="btn btn-primary btn-sm" id="feeds-save">${icon('check', 13)} Save & Validate</button>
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
      `;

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
          await api('/api/settings', { method: 'PUT', body: { notify } });
          toast('Notification settings saved', 'ok');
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

      function drawImportLists() {
        const list = body.querySelector('#il-list');
        if (!list) return;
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

      body.querySelector('#il-add-btn')?.addEventListener('click', () => {
        importLists.push({ id: '', name: '', type: 'anilist', username: '', status: 'PLANNING', url: '', quality: '1080p', auto_monitor: true, enabled: true });
        drawImportLists();
      });

      body.querySelector('#il-save-btn')?.addEventListener('click', async (e) => {
        const btn = e.currentTarget;
        btn.disabled = true;
        try {
          const resp = await api('/api/settings', { method: 'PUT', body: { import_lists: importLists } });
          importLists = (resp.import_lists || []).map((il) => ({ ...il }));
          cfg.import_lists = resp.import_lists || [];
          toast(`Saved ${importLists.length} import list(s)`, 'ok');
          renderSection();
        } catch (err) {
          toast(`Save failed: ${err.message}`, 'err');
        } finally {
          btn.disabled = false;
        }
      });

      body.querySelector('#il-sync-btn')?.addEventListener('click', async (e) => {
        const btn = e.currentTarget;
        btn.disabled = true;
        btn.textContent = 'Syncing…';
        try {
          const resp = await api('/api/lists/sync', { method: 'POST', body: {} });
          if (resp.import_lists) {
            importLists = resp.import_lists.map((il) => ({ ...il }));
            cfg.import_lists = resp.import_lists;
          }
          const msg = `Synced lists: +${resp.added} added, ${resp.skipped} skipped`;
          toast((resp.errors || []).length ? `${msg} (${resp.errors.length} error)` : msg, (resp.errors || []).length ? 'err' : 'ok');
        } catch (err) {
          toast(`Sync failed: ${err.message}`, 'err');
        } finally {
          btn.disabled = false;
          btn.innerHTML = `${icon('refresh', 13)} Sync All`;
        }
      });
      return;
    }

    // System tab
    const theme = getStoredTheme();
    const origin = window.location.origin + (window.__flintarrBasePath || '').replace(/\/+$/, '');
    const apiKey = cfg.api_key || '';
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
            <h3 class="card-title">${icon('sparkles', 16)} Appearance</h3>
            <div class="card-sub">Interface theme · System follows your OS preference</div>
          </div>
        </div>
        <div class="pill-group" id="theme-pills">
          <button class="pill ${theme === 'dark' ? 'active' : ''}" data-theme-choice="dark">Dark</button>
          <button class="pill ${theme === 'light' ? 'active' : ''}" data-theme-choice="light">Light</button>
          <button class="pill ${theme === 'system' ? 'active' : ''}" data-theme-choice="system">System</button>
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
                ? `<span class="tag tag-muted">Set via env/flag</span>`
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
            <h3 class="card-title">${icon('hardDrive', 16)} Additional Root Folders (${rootFolders.length})</h3>
            <div class="card-sub">Secondary media directories alongside ${esc(cfg.media_root || '/mnt/media')} · exposed to Movies, Books, Comics, Music &amp; *arr APIs</div>
          </div>
          <div class="toolbar-row">
            <button class="btn btn-secondary btn-sm" id="rf-add-btn">${icon('plus', 13)} Add Root</button>
            <button class="btn btn-primary btn-sm" id="rf-save-btn">${icon('check', 13)} Save</button>
          </div>
        </div>
        <div id="rf-list" class="item-list"></div>
      </div>

      <div class="card">
        <div class="card-head">
          <h3 class="card-title">${icon('settings', 16)} Automation & Backup</h3>
        </div>
        <div class="item-list">
          <div class="item-card" style="background:var(--surface-2);flex-direction:row;align-items:center">
            <div class="item-card-info">
              <div style="font-weight:600;font-size:13.5px">Auto-clean finished & stopped torrents</div>
              <div class="muted" style="font-size:12px">Runs every 15m after seeding stops; never deletes media files</div>
            </div>
            <label class="switch">
              <input type="checkbox" id="opt-autoclean" ${cfg.auto_clean_completed ? 'checked' : ''} />
              <span class="switch-track"></span>
            </label>
          </div>
          <div class="item-card" style="background:var(--surface-2);flex-direction:row;align-items:center">
            <div class="item-card-info">
              <div style="font-weight:600;font-size:13.5px">Auto-organize & flatten completed downloads</div>
              <div class="muted" style="font-size:12px">Renames files to clean Sonarr/Radarr naming, flattens multi-file movie folders & cleans junk .txt release notes once seeding stops (requires WebDAV)</div>
            </div>
            <label class="switch">
              <input type="checkbox" id="opt-autoorganize" ${cfg.auto_organize_completed ? 'checked' : ''} ${cfg.webdav_enabled ? '' : 'disabled'} />
              <span class="switch-track"></span>
            </label>
          </div>
          <div class="item-card" style="background:var(--surface-2);flex-direction:row;align-items:center">
            <div class="item-card-info">
              <div style="font-weight:600;font-size:13.5px">Export Flintarr Backup</div>
              <div class="muted" style="font-size:12px">Watchlist, profiles, custom formats & blocklist (secrets redacted)</div>
            </div>
            <a class="btn btn-secondary btn-sm" href="${esc(apiUrl('/api/backup'))}" download>${icon('download', 13)} JSON</a>
          </div>
          <div class="item-card" style="background:var(--surface-2);flex-direction:row;align-items:center">
            <div class="item-card-info">
              <div style="font-weight:600;font-size:13.5px">Import Flintarr Backup</div>
              <div class="muted" style="font-size:12px">Restore watchlist, profiles & formats from a JSON backup file</div>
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
        try { localStorage.setItem('flintarr_theme', t); } catch { /* storage unavailable */ }
        applyTheme(t);
        body.querySelectorAll('[data-theme-choice]').forEach((x) => x.classList.toggle('active', x === b));
        toast(`Theme set to ${t}`, 'ok');
      });
    });

    const copyText = async (txt, label) => {
      try {
        await navigator.clipboard.writeText(txt);
        toast(`${label} copied`, 'ok');
      } catch {
        toast(`Copy failed — select manually`, 'err');
      }
    };
    const copyKeyBtn = body.querySelector('#compat-copy-key');
    if (copyKeyBtn) {
      copyKeyBtn.addEventListener('click', () => copyText(cfg.api_key || '', 'API Key'));
    }
    body.querySelectorAll('[data-copy-url]').forEach((btn) => {
      btn.addEventListener('click', () => copyText(btn.dataset.copyUrl, 'URL'));
    });
    const regenBtn = body.querySelector('#compat-regen-key');
    if (regenBtn) {
      regenBtn.addEventListener('click', async () => {
        if (!confirm('Regenerate API key? Companion apps (Atrium, Overseerr, etc.) will need the new key.')) return;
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

    body.querySelector('#opt-autoclean').addEventListener('change', async (e) => {
      try {
        await api('/api/settings', { method: 'PUT', body: { auto_clean_completed: e.target.checked } });
        cfg.auto_clean_completed = e.target.checked;
        toast(`Auto-clean ${e.target.checked ? 'enabled' : 'disabled'}`, 'ok');
      } catch (err) {
        toast(err.message, 'err');
      }
    });

    const orgEl = body.querySelector('#opt-autoorganize');
    if (orgEl) {
      orgEl.addEventListener('change', async (e) => {
        try {
          await api('/api/settings', { method: 'PUT', body: { auto_organize_completed: e.target.checked } });
          cfg.auto_organize_completed = e.target.checked;
          toast(`Auto-organize ${e.target.checked ? 'enabled' : 'disabled'}`, 'ok');
        } catch (err) {
          toast(err.message, 'err');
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

    const signoutBtn = body.querySelector('#auth-signout');
    if (signoutBtn) {
      signoutBtn.addEventListener('click', async () => {
        signoutBtn.disabled = true;
        try {
          await api('/api/auth/logout', { method: 'POST' });
          window.location.reload();
        } catch (err) {
          signoutBtn.disabled = false;
          toast(err.message, 'err');
        }
      });
    }

    function drawMediaServers() {
      const list = body.querySelector('#ms-list');
      if (!list) return;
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

      list.querySelectorAll('[data-ms-en]').forEach((el) => el.addEventListener('change', () => {
        mediaServers[Number(el.dataset.msEn)].enabled = el.checked;
      }));
      list.querySelectorAll('[data-ms-name]').forEach((el) => el.addEventListener('input', () => {
        mediaServers[Number(el.dataset.msName)].name = el.value;
      }));
      list.querySelectorAll('[data-ms-type]').forEach((el) => el.addEventListener('change', () => {
        mediaServers[Number(el.dataset.msType)].type = el.value;
      }));
      list.querySelectorAll('[data-ms-url]').forEach((el) => el.addEventListener('input', () => {
        mediaServers[Number(el.dataset.msUrl)].url = el.value;
      }));
      list.querySelectorAll('[data-ms-key]').forEach((el) => el.addEventListener('input', () => {
        mediaServers[Number(el.dataset.msKey)].api_key = el.value;
      }));
      list.querySelectorAll('[data-ms-sec]').forEach((el) => el.addEventListener('input', () => {
        mediaServers[Number(el.dataset.msSec)].sections_text = el.value;
      }));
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
              section_ids: (ms.sections_text || '').split(',').map((s) => s.trim()).filter(Boolean),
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

    body.querySelector('#ms-add-btn')?.addEventListener('click', () => {
      mediaServers.push({
        id: '',
        name: '',
        type: 'jellyfin',
        url: '',
        api_key: '',
        api_key_configured: false,
        sections_text: '',
        enabled: true,
      });
      drawMediaServers();
    });

    body.querySelector('#ms-save-btn')?.addEventListener('click', async (e) => {
      const btn = e.currentTarget;
      btn.disabled = true;
      try {
        const payload = mediaServers
          .filter((ms) => (ms.url || '').trim())
          .map((ms) => {
            const out = {
              id: ms.id || '',
              name: (ms.name || '').trim(),
              type: ms.type || 'jellyfin',
              url: (ms.url || '').trim(),
              section_ids: (ms.sections_text || '').split(',').map((s) => s.trim()).filter(Boolean),
              enabled: ms.enabled !== false,
            };
            if ((ms.api_key || '').trim()) out.api_key = ms.api_key.trim();
            return out;
          });
        const resp = await api('/api/settings', { method: 'PUT', body: { media_servers: payload } });
        mediaServers = (resp.media_servers || []).map((ms) => ({
          ...ms,
          api_key: '',
          sections_text: (ms.section_ids || []).join(', '),
        }));
        cfg.media_servers = resp.media_servers || [];
        toast(`Saved ${mediaServers.length} media server(s)`, 'ok');
        renderSection();
      } catch (err) {
        toast(`Save failed: ${err.message}`, 'err');
      } finally {
        btn.disabled = false;
      }
    });

    function drawRootFolders() {
      const list = body.querySelector('#rf-list');
      if (!list) return;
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

      list.querySelectorAll('[data-rf-path]').forEach((el) => el.addEventListener('input', () => {
        rootFolders[Number(el.dataset.rfPath)].path = el.value;
      }));
      list.querySelectorAll('[data-rf-label]').forEach((el) => el.addEventListener('input', () => {
        rootFolders[Number(el.dataset.rfLabel)].label = el.value;
      }));
      list.querySelectorAll('[data-rf-type]').forEach((el) => el.addEventListener('change', () => {
        rootFolders[Number(el.dataset.rfType)].media_type = el.value;
      }));
      list.querySelectorAll('[data-rf-del]').forEach((btn) => btn.addEventListener('click', () => {
        rootFolders.splice(Number(btn.dataset.rfDel), 1);
        drawRootFolders();
      }));
    }

    drawRootFolders();

    body.querySelector('#rf-add-btn')?.addEventListener('click', () => {
      rootFolders.push({ id: '', path: '', label: '', media_type: '' });
      drawRootFolders();
    });

    body.querySelector('#rf-save-btn')?.addEventListener('click', async (e) => {
      const btn = e.currentTarget;
      btn.disabled = true;
      try {
        const payload = rootFolders
          .filter((rf) => (rf.path || '').trim())
          .map((rf) => ({
            id: rf.id || '',
            path: (rf.path || '').trim(),
            label: (rf.label || '').trim(),
            media_type: rf.media_type || '',
          }));
        const resp = await api('/api/settings', { method: 'PUT', body: { root_folders: payload } });
        rootFolders = (resp.root_folders || []).map((rf) => ({ ...rf }));
        cfg.root_folders = resp.root_folders || [];
        toast(`Saved ${rootFolders.length} root folder(s)`, 'ok');
        renderSection();
      } catch (err) {
        toast(`Save failed: ${err.message}`, 'err');
      } finally {
        btn.disabled = false;
      }
    });
  }

  root.innerHTML = `
    <div class="toolbar">
      <div class="pill-group" id="cfg-tabs">
        <button class="pill ${secTab === 'indexers' ? 'active' : ''}" data-st="indexers">${icon('search', 13)} Indexers</button>
        <button class="pill ${secTab === 'scoring' ? 'active' : ''}" data-st="scoring">${icon('sliders', 13)} Scoring & Profiles</button>
        <button class="pill ${secTab === 'feeds' ? 'active' : ''}" data-st="feeds">${icon('bell', 13)} Feeds & Alerts</button>
        <button class="pill ${secTab === 'system' ? 'active' : ''}" data-st="system">${icon('settings', 13)} System</button>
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
