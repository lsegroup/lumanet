// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- calendar ---------- */
function firstDayOfWeek() {
  try {
    const loc = new Intl.Locale(navigator.language);
    const wi = loc.getWeekInfo ? loc.getWeekInfo() : loc.weekInfo;
    if (wi && wi.firstDay) return wi.firstDay % 7; // 1=Mon..7=Sun -> 0=Sun
  } catch { /* fall through */ }
  return 0;
}

async function fetchEvents(from, to) {
  const r = await api.get(`/api/calendar?from=${ymd(from)}&to=${ymd(to)}`);
  return r.events.map((e) => ({ ...e, s: new Date(e.start), e: new Date(e.end) }));
}

function eventTitle(ev) {
  const when = ev.allDay ? 'All day' : `${fmtTime(ev.s)} – ${fmtTime(ev.e)}`;
  return `${ev.summary}\n${when}${ev.location ? '\n' + ev.location : ''}\n${ev.calendar}`;
}

function evChip(ev, day) {
  const style = ev.color ? { '--ev': ev.color } : {};
  return h('button', { class: 'ev', type: 'button', title: eventTitle(ev), style, on: { click: (e) => { e.stopPropagation(); openEvent(ev); } } },
    ev.allDay ? null : h('span', { class: 't', text: fmtTime(ev.s) }), ev.summary);
}

async function renderCalendar() {
  const c = state.cal, gen = ++c.gen, body = $('#cal-body');
  $$('#view-calendar [data-mode]').forEach((b) => b.setAttribute('aria-pressed', String(b.dataset.mode === c.mode)));
  try {
    if (c.mode === 'month') {
      const first = new Date(c.cursor.getFullYear(), c.cursor.getMonth(), 1);
      const lead = (first.getDay() - firstDayOfWeek() + 7) % 7;
      const gridStart = addDays(first, -lead), gridEnd = addDays(gridStart, 42);
      $('#cal-title').textContent = first.toLocaleDateString([], { month: 'long', year: 'numeric' });
      const events = await fetchEvents(gridStart, gridEnd);
      if (gen !== c.gen) return;
      const byDay = new Map();
      for (const ev of events) {
        for (let d = startOfDay(ev.s); d < ev.e || (d.getTime() === startOfDay(ev.s).getTime()); d = addDays(d, 1)) {
          if (ev.allDay ? d >= ev.e : false) break;
          if (!ev.allDay && d.getTime() > startOfDay(new Date(ev.e - 1)).getTime() && ev.e > ev.s) break;
          const k = ymd(d);
          if (!byDay.has(k)) byDay.set(k, []);
          byDay.get(k).push(ev);
        }
      }
      const grid = h('div', { class: 'month has-head' });
      for (let i = 0; i < 7; i++) grid.append(h('div', { class: 'dow', text: addDays(gridStart, i).toLocaleDateString([], { weekday: 'short' }) }));
      const today = ymd(new Date());
      for (let i = 0; i < 42; i++) {
        const d = addDays(gridStart, i), k = ymd(d), evs = byDay.get(k) || [];
        const cell = h('div', { class: `cell ${d.getMonth() !== first.getMonth() ? 'other' : ''} ${k === today ? 'today' : ''}`, title: 'Double-click to add an event', on: { dblclick: () => openEvent(null, d) } },
          h('span', { class: 'num', text: String(d.getDate()) }));
        evs.slice(0, 4).forEach((ev) => cell.append(evChip(ev, d)));
        if (evs.length > 4) cell.append(h('button', { class: 'more-ev', type: 'button', text: `+${evs.length - 4} more`,
          on: { click: () => { c.mode = 'agenda'; c.cursor = d; store.set('calMode', 'agenda'); renderCalendar(); } } }));
        grid.append(cell);
      }
      body.replaceChildren(grid);
    } else {
      const from = startOfDay(c.cursor), to = addDays(from, 30);
      $('#cal-title').textContent = `${from.toLocaleDateString([], { month: 'short', day: 'numeric' })} – ${addDays(to, -1).toLocaleDateString([], { month: 'short', day: 'numeric', year: 'numeric' })}`;
      const events = await fetchEvents(from, to);
      if (gen !== c.gen) return;
      const wrap = h('div', { class: 'agenda' });
      if (!events.length) wrap.append(h('div', { class: 'empty', text: 'No events in this period.' }));
      let day = '';
      for (const ev of events) {
        const k = ymd(ev.s);
        if (k !== day) {
          day = k;
          wrap.append(h('h3', { class: k === ymd(new Date()) ? 'today' : '', text: ev.s.toLocaleDateString([], { weekday: 'long', month: 'long', day: 'numeric' }) }));
        }
        wrap.append(h('div', { class: 'ev', style: ev.color ? { '--ev': ev.color } : {}, title: eventTitle(ev), on: { click: () => openEvent(ev) } },
          h('span', { class: 't', text: ev.allDay ? 'All day' : `${fmtTime(ev.s)} – ${fmtTime(ev.e)}` }),
          h('span', { text: ev.summary + (ev.location ? '  ·  ' + ev.location : '') }),
          h('span', { class: 'muted', text: ev.calendar })));
      }
      body.replaceChildren(wrap);
    }
  } catch (e) {
    body.replaceChildren(h('div', { class: 'empty' }, h('h3', { text: 'Cannot load the calendar' }), h('div', { text: e.message })));
  }
}

function calStep(dir) {
  const c = state.cal;
  c.cursor = c.mode === 'month'
    ? new Date(c.cursor.getFullYear(), c.cursor.getMonth() + dir, 1)
    : addDays(c.cursor, dir * 30);
  renderCalendar();
}
$('#cal-prev').addEventListener('click', () => calStep(-1));
$('#cal-next').addEventListener('click', () => calStep(1));
$('#cal-today').addEventListener('click', () => { state.cal.cursor = startOfDay(new Date()); renderCalendar(); });
$$('#view-calendar [data-mode]').forEach((b) => b.addEventListener('click', () => {
  state.cal.mode = b.dataset.mode; store.set('calMode', b.dataset.mode); renderCalendar();
}));
