import { api, apiUrl, esc, pad2, loadingHTML, fmtDateISO, fmtLocalTime, fmtRelative, toast, getUIPrefs } from '../api.js';
import { icon } from '../icons.js';
import { openSearchModal } from './search_modal.js';

let mode = 'week'; // 'week' | 'month'
let anchor = new Date();
let includeUnmonitored = false;

function startOfWeek(d) {
  const c = new Date(d.getFullYear(), d.getMonth(), d.getDate());
  const day = getUIPrefs().calendar_week_start === 'sunday'
    ? c.getDay()
    : (c.getDay() + 6) % 7;
  c.setDate(c.getDate() - day);
  return c;
}

export async function renderCalendar(root) {
  root.innerHTML = loadingHTML('Loading release calendar…');

  let rangeStart, rangeEnd, days = [];
  if (mode === 'week') {
    rangeStart = startOfWeek(anchor);
    rangeEnd = new Date(rangeStart);
    rangeEnd.setDate(rangeStart.getDate() + 6);
    for (let i = 0; i < 7; i++) {
      const d = new Date(rangeStart);
      d.setDate(rangeStart.getDate() + i);
      days.push(d);
    }
  } else {
    const first = new Date(anchor.getFullYear(), anchor.getMonth(), 1);
    const last = new Date(anchor.getFullYear(), anchor.getMonth() + 1, 0);
    rangeStart = startOfWeek(first);
    const endGrid = startOfWeek(last);
    endGrid.setDate(endGrid.getDate() + 6);
    rangeEnd = endGrid;
    for (let d = new Date(rangeStart); d <= endGrid; d.setDate(d.getDate() + 1)) {
      days.push(new Date(d));
    }
  }

  let data;
  try {
    const qs = new URLSearchParams({
      from: fmtDateISO(rangeStart),
      to: fmtDateISO(rangeEnd),
      include_unmonitored: includeUnmonitored ? '1' : '0',
    });
    data = await api(`/api/calendar?${qs.toString()}`);
  } catch (err) {
    root.innerHTML = `<div class="card empty">Failed to load calendar: ${esc(err.message)}</div>`;
    return;
  }

  const events = data.events || [];
  const byDate = {};
  for (const ev of events) {
    const localDay = fmtDateISO(new Date(ev.air_time));
    (byDate[localDay] ||= []).push(ev);
  }
  const todayISO = fmtDateISO(new Date());
  const heading = mode === 'week'
    ? `${rangeStart.toLocaleDateString([], { month: 'short', day: 'numeric' })} – ${rangeEnd.toLocaleDateString([], { month: 'short', day: 'numeric' })}`
    : anchor.toLocaleDateString([], { month: 'long', year: 'numeric' });

  const icsURL = `${window.location.origin}${apiUrl('/calendar.ics')}`;

  root.innerHTML = `
    <div class="toolbar">
      <div class="toolbar-row">
        <button class="btn btn-secondary btn-icon btn-sm" id="cal-prev" aria-label="Previous">${icon('chevronLeft', 16)}</button>
        <button class="btn btn-secondary btn-sm" id="cal-today">Today</button>
        <button class="btn btn-secondary btn-icon btn-sm" id="cal-next" aria-label="Next">${icon('chevronRight', 16)}</button>
        <strong style="margin-left:4px;font-size:15px">${esc(heading)}</strong>
        ${data.refreshing ? `<span class="tag tag-accent">Syncing…</span>` : ''}
      </div>
      <div class="toolbar-row">
        <div class="pill-group">
          <button class="pill ${mode === 'week' ? 'active' : ''}" data-cal-mode="week">Week</button>
          <button class="pill ${mode === 'month' ? 'active' : ''}" data-cal-mode="month">Month</button>
        </div>
        <label style="display:inline-flex;align-items:center;gap:6px;font-size:12.5px;color:var(--muted);cursor:pointer">
          <span class="switch"><input type="checkbox" id="cal-unmon" ${includeUnmonitored ? 'checked' : ''} /><span class="switch-track"></span></span>
          <span>Paused</span>
        </label>
        <button class="btn btn-ghost btn-sm" id="cal-ics" title="${esc(icsURL)}">${icon('link', 14)} <span class="hide-mobile">.ics Feed</span><span class="show-mobile-only">.ics</span></button>
      </div>
    </div>

    <div class="toolbar" style="margin-bottom:12px">
      <div class="pill-group">
        <span class="tag tag-downloaded">On Disk</span>
        <span class="tag tag-downloading">Downloading</span>
        <span class="tag tag-unaired">Upcoming</span>
        <span class="tag tag-missing">Missing</span>
      </div>
      <div class="muted num" style="font-size:12px">${events.length} release${events.length === 1 ? '' : 's'}</div>
    </div>

    ${events.length === 0 ? `<div class="card empty" style="margin-bottom:12px">No releases airing in this ${mode}.</div>` : ''}

    <div class="cal-grid">
      ${(getUIPrefs().calendar_week_start === 'sunday'
        ? ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat']
        : ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun']).map((d) => `<div class="cal-head">${d}</div>`).join('')}
      ${days.map((d) => {
        const iso = fmtDateISO(d);
        const evs = byDate[iso] || [];
        const isToday = iso === todayISO;
        const other = mode === 'month' && d.getMonth() !== anchor.getMonth();
        return `
          <div class="cal-day ${isToday ? 'today' : ''} ${other ? 'other-month' : ''} ${evs.length === 0 ? 'empty-day' : ''}">
            <div class="cal-date">
              <span>${d.toLocaleDateString([], { weekday: 'short', month: 'short', day: 'numeric' })}</span>
              ${isToday ? `<span class="tag tag-accent">Today</span>` : ''}
            </div>
            ${evs.length === 0 ? `<div class="cal-empty-day">Nothing airing today</div>` : ''}
            ${evs.map((ev, i) => {
              const isMovie = ev.kind === 'movie';
              const evTitle = isMovie
                ? `${ev.series_title}${ev.year ? ` (${ev.year})` : ''}${ev.title ? ` — ${ev.title}` : ''}`
                : `${ev.series_title} S${pad2(ev.season)}E${pad2(ev.number)} — ${ev.title || ''}`;
              return `
              <div class="cal-event st-${esc(ev.status)}" data-day="${iso}" data-idx="${i}" title="${esc(evTitle)}">
                ${ev.poster_url
                  ? `<img class="cal-ev-poster" src="${esc(ev.poster_url)}" alt="" loading="lazy" />`
                  : `<div class="cal-ev-poster" style="display:none"></div>`}
                <div class="cal-ev-body">
                  <div class="cal-ev-title">${esc(ev.series_title)}${isMovie && ev.year ? ` <span class="muted" style="font-weight:400">(${esc(ev.year)})</span>` : ''}</div>
                  ${ev.title && !isMovie ? `<div class="cal-ev-ep">${esc(ev.title)}</div>` : ''}
                  <div class="cal-ev-meta num">
                    ${isMovie
                      ? `<span class="tag tag-accent">Movie</span>`
                      : `<span class="mono">S${pad2(ev.season)}E${pad2(ev.number)}</span>`}
                    <span>${ev.status === 'downloading' ? `${Math.round(ev.percent_done * 100)}%` : fmtLocalTime(ev.air_time)}</span>
                  </div>
                  ${ev.status === 'unaired' ? `<div class="cal-ev-countdown">${fmtRelative(ev.air_time)}</div>` : ''}
                </div>
              </div>
            `;
            }).join('')}
          </div>
        `;
      }).join('')}
    </div>
  `;

  root.querySelector('#cal-prev').addEventListener('click', () => {
    anchor = new Date(anchor);
    if (mode === 'week') anchor.setDate(anchor.getDate() - 7);
    else anchor.setMonth(anchor.getMonth() - 1);
    renderCalendar(root);
  });
  root.querySelector('#cal-next').addEventListener('click', () => {
    anchor = new Date(anchor);
    if (mode === 'week') anchor.setDate(anchor.getDate() + 7);
    else anchor.setMonth(anchor.getMonth() + 1);
    renderCalendar(root);
  });
  root.querySelector('#cal-today').addEventListener('click', () => {
    anchor = new Date();
    renderCalendar(root);
  });
  root.querySelectorAll('[data-cal-mode]').forEach((b) => {
    b.addEventListener('click', () => {
      mode = b.dataset.calMode;
      renderCalendar(root);
    });
  });
  root.querySelector('#cal-unmon').addEventListener('change', (e) => {
    includeUnmonitored = e.target.checked;
    renderCalendar(root);
  });
  root.querySelector('#cal-ics').addEventListener('click', async () => {
    try {
      await navigator.clipboard.writeText(icsURL);
      toast(`Copied .ics feed URL`, 'ok');
    } catch {
      window.open(apiUrl('/calendar.ics'), '_blank');
    }
  });
  root.querySelectorAll('.cal-event').forEach((el) => {
    el.addEventListener('click', () => {
      const ev = (byDate[el.dataset.day] || [])[Number(el.dataset.idx)];
      if (!ev) return;
      if (ev.kind === 'movie') {
        window.location.hash = `#/movies/${encodeURIComponent(ev.series_id)}`;
        return;
      }
      if (ev.status === 'missing') {
        const q = ev.kind === 'anime'
          ? `${ev.series_title} ${pad2(ev.number)}`
          : `${ev.series_title} S${pad2(ev.season)}E${pad2(ev.number)}`;
        openSearchModal({
          title: `${ev.series_title} S${pad2(ev.season)}E${pad2(ev.number)}`,
          query: q,
          kind: ev.kind,
          imdb: ev.imdb_id || '',
          seriesId: ev.series_id,
          season: ev.season,
          episode: ev.number,
          downloadDir: ev.download_dir,
        });
      } else {
        window.location.hash = `#/series/${encodeURIComponent(ev.series_id)}`;
      }
    });
  });
}
