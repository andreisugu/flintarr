import { api, esc, loadingHTML, fmtBytes, fmtSpeed, fmtETA, toast } from '../api.js';
import { icon } from '../icons.js';

let pollTimer = null;

export function stopQueuePolling() {
  if (pollTimer) {
    clearInterval(pollTimer);
    pollTimer = null;
  }
}

export async function renderQueue(root) {
  stopQueuePolling();
  root.innerHTML = loadingHTML('Connecting to Transmission…');

  async function refresh() {
    let data;
    try {
      data = await api('/api/queue');
    } catch (err) {
      root.innerHTML = `<div class="card empty">Transmission unavailable: ${esc(err.message)}</div>`;
      return;
    }
    const list = data.torrents || [];
    const speed = data.speed || {};
    const turtleOn = !!speed.alt_speed_enabled;
    const txUI = data.transmission_web_url || window.__flintarrTransmissionWebURL || '';

    root.innerHTML = `
      <div class="toolbar">
        <div class="muted num" style="font-size:13px">${list.length} torrent${list.length === 1 ? '' : 's'} · auto-refresh 5s</div>
        <div class="toolbar-row">
          <button class="btn ${turtleOn ? 'btn-primary' : 'btn-secondary'} btn-sm" id="q-turtle" title="Throttle Transmission (${speed.alt_speed_down_kb || 2000} KB/s ↓ · ${speed.alt_speed_up_kb || 500} KB/s ↑)">
            ${icon('gauge', 14)} Turtle: ${turtleOn ? 'ON' : 'OFF'}
          </button>
          <button class="btn btn-secondary btn-icon btn-sm" id="q-refresh" title="Refresh" aria-label="Refresh">${icon('refresh', 14)}</button>
          ${txUI ? `<a class="btn btn-ghost btn-sm" href="${esc(txUI)}" target="_blank" rel="noopener">${icon('external', 13)} <span class="hide-mobile">Transmission</span></a>` : ''}
        </div>
      </div>

      ${list.length === 0
        ? `<div class="card empty">Queue is empty. Grab an episode from Calendar/Series or wait for the next scheduled FlexGet poll.</div>`
        : `<div class="item-list">
            ${list.map((t) => {
              const pct = Math.round((t.percent_done || 0) * 100);
              const stClass = t.status_label === 'downloading' ? 'tag-downloading'
                : (pct >= 100 ? 'tag-downloaded' : 'tag-paused');
              return `
                <div class="item-card" style="flex-direction:column;align-items:stretch;gap:10px">
                  <div style="display:flex;justify-content:space-between;align-items:flex-start;gap:10px">
                    <div class="item-card-info">
                      <div class="item-card-title" style="font-size:13.5px">${esc(t.name)}</div>
                      <div class="ep-file mono" title="${esc(t.download_dir)}">${esc(t.download_dir)}</div>
                      ${t.error_string ? `<div style="color:var(--red);font-size:12px;margin-top:2px">${esc(t.error_string)}</div>` : ''}
                    </div>
                    <span class="tag ${stClass}">${esc(t.status_label)}</span>
                  </div>

                  <div>
                    <div class="progress ${pct >= 100 ? 'done' : ''}" style="height:7px"><div style="width:${pct}%"></div></div>
                    <div class="item-card-meta num" style="margin-top:6px;justify-content:space-between">
                      <span class="mono" style="color:var(--text-soft)">${pct}% · ${fmtBytes(t.total_size)}</span>
                      <span class="mono">↓ ${fmtSpeed(t.rate_download)} · ↑ ${fmtSpeed(t.rate_upload)} · ETA ${fmtETA(t.eta)} · R ${(t.upload_ratio || 0).toFixed(2)}</span>
                    </div>
                  </div>

                  <div class="item-card-actions" style="justify-content:flex-end;border-top:1px solid var(--border);padding-top:9px">
                    ${t.status === 0
                      ? `<button class="btn btn-secondary btn-sm" data-qa="start" data-id="${t.id}">${icon('play', 13)} Resume</button>`
                      : `<button class="btn btn-secondary btn-sm" data-qa="stop" data-id="${t.id}">${icon('pause', 13)} Pause</button>`}
                    <button class="btn btn-ghost btn-sm" data-qa="remove" data-id="${t.id}" title="Remove from Transmission, keep media files">${icon('check', 13)} Clean</button>
                    <button class="btn btn-secondary btn-sm" data-blk-retry="${t.id}" title="Delete, blocklist hash, and grab next best">${icon('ban', 13)} Retry</button>
                    <button class="btn btn-danger btn-icon btn-sm" data-qa="delete" data-id="${t.id}" title="Delete torrent AND files" aria-label="Delete">${icon('trash', 14)}</button>
                  </div>
                </div>
              `;
            }).join('')}
          </div>`}
    `;

    root.querySelector('#q-turtle').addEventListener('click', async (e) => {
      const btn = e.currentTarget;
      btn.disabled = true;
      try {
        await api('/api/queue/alt-speed', { method: 'POST', body: { enabled: !turtleOn } });
        toast(`Transmission Turtle Mode ${!turtleOn ? 'ON (throttled)' : 'OFF (full speed)'}`, 'ok');
        refresh();
      } catch (err) {
        btn.disabled = false;
        toast(err.message, 'err');
      }
    });
    root.querySelector('#q-refresh').addEventListener('click', refresh);
    root.querySelectorAll('[data-blk-retry]').forEach((btn) => {
      btn.addEventListener('click', async () => {
        if (!confirm('Delete this torrent, blocklist its hash, and auto-search for the next-best release?')) return;
        btn.disabled = true;
        btn.textContent = 'Retrying…';
        try {
          const resp = await api(`/api/queue/${btn.dataset.blkRetry}/blocklist-retry`, { method: 'POST' });
          if (resp.replacement) {
            toast(`Blocklisted & grabbed replacement: ${resp.replacement.title}`, 'ok');
          } else {
            toast(resp.message || 'Blocklisted & removed', 'info');
          }
          refresh();
          window.dispatchEvent(new CustomEvent('flintarr:queue-changed'));
        } catch (err) {
          btn.disabled = false;
          btn.innerHTML = `${icon('ban', 13)} Retry`;
          toast(err.message, 'err');
        }
      });
    });

    root.querySelectorAll('[data-qa]').forEach((btn) => {
      btn.addEventListener('click', async () => {
        const action = btn.dataset.qa;
        const id = btn.dataset.id;
        if (action === 'delete' && !confirm('Delete this torrent AND its downloaded files from the NAS?')) return;
        btn.disabled = true;
        try {
          await api(`/api/queue/${id}/${action}`, { method: 'POST' });
          toast(`Torrent ${action} OK`, 'ok');
          refresh();
          window.dispatchEvent(new CustomEvent('flintarr:queue-changed'));
        } catch (err) {
          btn.disabled = false;
          toast(err.message, 'err');
        }
      });
    });
  }

  await refresh();
  pollTimer = setInterval(refresh, 5000);
}
