import { api, esc, loadingHTML, toast } from '../api.js';
import { icon } from '../icons.js';

let histTab = 'tasks'; // 'grabs' | 'tasks' | 'releases' | 'failed'

export async function renderHistory(root) {
  root.innerHTML = loadingHTML('Loading FlexGet run history…');
  let data;
  try {
    data = await api('/api/history');
  } catch (err) {
    root.innerHTML = `<div class="card empty">Failed to load history: ${esc(err.message)}</div>`;
    return;
  }

  const tasks = data.tasks || [];
  const history = data.history || [];
  const releases = data.releases || [];
  const failed = data.failed || [];

  function drawBody() {
    const body = root.querySelector('#hist-body');
    if (histTab === 'grabs') {
      if (!history.length) {
        body.innerHTML = `<div class="card empty">No episodes auto-grabbed yet since FlexGet started.</div>`;
        return;
      }
      body.innerHTML = `
        <div class="item-list">
          ${history.map((h) => `
            <div class="item-card">
              <div class="item-card-info">
                <div class="item-card-title" style="font-size:13.5px">${esc(h.title)}</div>
                <div class="item-card-meta num">
                  <span class="tag tag-accent">${esc(h.feed)}</span>
                  <span class="mono">${esc((h.time || '').slice(0, 19))}</span>
                </div>
                ${h.details ? `<div class="muted" style="font-size:12px;margin-top:2px">${esc(h.details)}</div>` : ''}
              </div>
            </div>
          `).join('')}
        </div>
      `;
      return;
    }

    if (histTab === 'tasks') {
      if (!tasks.length) {
        body.innerHTML = `<div class="card empty">No scheduled FlexGet runs recorded yet.</div>`;
        return;
      }
      body.innerHTML = `
        <div class="item-list">
          ${tasks.slice(0, 25).map((t) => `
            <div class="item-card">
              <div class="item-card-info">
                <div style="display:flex;align-items:center;gap:8px;flex-wrap:wrap">
                  <span class="tag tag-accent">${esc(t.task)}</span>
                  ${t.succeeded ? `<span class="tag tag-downloaded">OK</span>` : `<span class="tag tag-missing">Failed</span>`}
                  <span class="mono muted">${esc((t.start || '').slice(0, 19))} UTC</span>
                </div>
                <div class="item-card-meta num" style="margin-top:4px">
                  <span>Produced: <strong style="color:var(--text)">${t.produced}</strong></span>
                  <span>Accepted: <strong style="color:var(--green)">${t.accepted}</strong></span>
                  <span>Rejected: <strong>${t.rejected}</strong></span>
                  ${t.failed > 0 ? `<span>Failed: <strong style="color:var(--red)">${t.failed}</strong></span>` : ''}
                </div>
              </div>
            </div>
          `).join('')}
        </div>
      `;
      return;
    }

    if (histTab === 'releases') {
      if (!releases.length) {
        body.innerHTML = `<div class="card empty">No tracked episode releases recorded yet.</div>`;
        return;
      }
      body.innerHTML = `
        <div class="item-list">
          ${releases.slice(0, 35).map((r) => `
            <div class="item-card">
              <div class="item-card-info">
                <div class="item-card-title" style="font-size:13.5px">${esc(r.series)} <span class="mono muted">${esc(r.identifier)}</span></div>
                <div class="ep-file mono">${esc(r.title)}</div>
                <div class="item-card-meta" style="margin-top:3px">
                  <span class="tag tag-accent">${esc(r.quality || '—')}</span>
                  ${r.downloaded ? `<span class="tag tag-downloaded">Downloaded</span>` : `<span class="tag tag-paused">Seen</span>`}
                </div>
              </div>
            </div>
          `).join('')}
        </div>
      `;
      return;
    }

    if (!failed.length) {
      body.innerHTML = `<div class="card empty">Zero failed entries.</div>`;
      return;
    }
    body.innerHTML = `
      <div class="item-list">
        ${failed.map((f) => `
          <div class="item-card">
            <div class="item-card-info">
              <div class="item-card-title" style="font-size:13.5px">${esc(f.title)}</div>
              <div style="color:var(--red);font-size:12px">${esc(f.reason)}</div>
              <div class="mono muted" style="font-size:11px">${esc((f.tof || '').slice(0, 19))}</div>
            </div>
          </div>
        `).join('')}
      </div>
    `;
  }

  root.innerHTML = `
    <div class="toolbar">
      <div class="pill-group" id="hist-tabs">
        <button class="pill ${histTab === 'tasks' ? 'active' : ''}" data-ht="tasks">Runs (${tasks.length})</button>
        <button class="pill ${histTab === 'grabs' ? 'active' : ''}" data-ht="grabs">Grabs (${history.length})</button>
        <button class="pill ${histTab === 'releases' ? 'active' : ''}" data-ht="releases">Releases (${releases.length})</button>
        <button class="pill ${histTab === 'failed' ? 'active' : ''}" data-ht="failed">Failed (${failed.length})</button>
      </div>
      <div class="toolbar-row">
        <button class="btn btn-secondary btn-sm" id="hist-logs-fg">${icon('terminal', 13)} FlexGet</button>
        <button class="btn btn-secondary btn-sm" id="hist-logs-flintarr">${icon('terminal', 13)} Flintarr</button>
        <button class="btn btn-primary btn-sm" id="hist-poll-btn">${icon('zap', 13)} Poll Now</button>
      </div>
    </div>
    <div id="hist-poll-out"></div>
    <div id="hist-body"></div>
  `;

  root.querySelectorAll('[data-ht]').forEach((b) => {
    b.addEventListener('click', () => {
      histTab = b.dataset.ht;
      root.querySelectorAll('[data-ht]').forEach((x) => x.classList.toggle('active', x === b));
      drawBody();
    });
  });

  async function showLogs(unit) {
    const out = root.querySelector('#hist-poll-out');
    out.innerHTML = `<div class="card">${loadingHTML(`Loading ${unit} logs…`)}</div>`;
    try {
      const resp = await api(`/api/logs?unit=${encodeURIComponent(unit)}&lines=120`);
      if (resp && resp.available === false) {
        out.innerHTML = `
          <div class="card" style="display:flex;align-items:center;justify-content:space-between;gap:10px;color:var(--muted);font-size:13px;padding:12px 14px">
            <span style="display:flex;align-items:center;gap:8px;min-width:0">${icon('terminal', 14)} ${esc(resp.message || 'Logs are not available on this host.')}</span>
            <button class="btn btn-ghost btn-icon btn-sm" id="close-log-box" aria-label="Close logs">${icon('x', 14)}</button>
          </div>
        `;
        out.querySelector('#close-log-box').addEventListener('click', () => { out.innerHTML = ''; });
        return;
      }
      out.innerHTML = `
        <div class="card">
          <div class="card-head" style="margin-bottom:8px">
            <strong style="font-size:13.5px;display:flex;align-items:center;gap:6px">${icon('terminal', 14)} ${esc(unit)}</strong>
            <button class="btn btn-ghost btn-icon btn-sm" id="close-log-box" aria-label="Close logs">${icon('x', 14)}</button>
          </div>
          <pre class="log-pre mono">${esc(resp.logs || 'No log lines.')}</pre>
        </div>
      `;
      out.querySelector('#close-log-box').addEventListener('click', () => { out.innerHTML = ''; });
    } catch (err) {
      out.innerHTML = `<div class="card empty" style="padding:14px">Could not read logs: ${esc(err.message)}</div>`;
    }
  }

  root.querySelector('#hist-logs-fg').addEventListener('click', () => showLogs('flexget.service'));
  root.querySelector('#hist-logs-flintarr').addEventListener('click', () => showLogs('flintarr.service'));

  root.querySelector('#hist-poll-btn').addEventListener('click', async (e) => {
    const btn = e.currentTarget;
    btn.disabled = true;
    btn.textContent = 'Polling…';
    try {
      const resp = await api('/api/actions/poll', { method: 'POST' });
      toast(`FlexGet poll finished (${resp.result?.duration || 'done'})`, 'ok');
      root.querySelector('#hist-poll-out').innerHTML = `
        <div class="card">
          <div class="card-head" style="margin-bottom:8px">
            <strong>Poll Output</strong>
            <button class="btn btn-ghost btn-icon btn-sm" id="close-poll-box">${icon('x', 14)}</button>
          </div>
          <pre class="log-pre mono">${esc(resp.result?.output || 'Done.')}</pre>
        </div>
      `;
      root.querySelector('#close-poll-box').addEventListener('click', () => { root.querySelector('#hist-poll-out').innerHTML = ''; });
    } catch (err) {
      toast(`Poll failed: ${err.message}`, 'err');
    } finally {
      btn.disabled = false;
      btn.innerHTML = `${icon('zap', 13)} Poll Now`;
    }
  });

  drawBody();
}
