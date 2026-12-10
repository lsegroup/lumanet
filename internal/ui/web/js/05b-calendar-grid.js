// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- calendar: Day and Week views (hour grid) ---------- */
const HOUR_PX = 48;

// Events that overlap in time sit side by side: each gets a lane inside its cluster of overlapping events.
function layoutLanes(items) {
  items.sort((a, b) => a.s - b.s || b.e - a.e);
  const out = [];
  let cluster = [], clusterEnd = 0;
  const flush = () => { const lanes = cluster.reduce((n, x) => Math.max(n, x.lane + 1), 1); cluster.forEach((x) => { x.lanes = lanes; }); out.push(...cluster); cluster = []; };
  for (const it of items) {
    if (cluster.length && it.s >= clusterEnd) flush();
    const taken = cluster.filter((x) => x.e > it.s).map((x) => x.lane);
    let lane = 0;
    while (taken.includes(lane)) lane++;
    it.lane = lane;
    cluster.push(it);
    clusterEnd = Math.max(clusterEnd, it.e);
  }
  flush();
  return out;
}

function gridDays(c) {
  if (c.mode === 'day') return [startOfDay(c.cursor)];
  const first = startOfDay(c.cursor);
  const lead = (first.getDay() - firstDayOfWeek() + 7) % 7;
  const start = addDays(first, -lead);
  return Array.from({ length: 7 }, (_, i) => addDays(start, i));
}

function gridTitle(days) {
  const o = { month: 'short', day: 'numeric' };
  if (days.length === 1) return days[0].toLocaleDateString([], { weekday: 'long', month: 'long', day: 'numeric', year: 'numeric' });
  return `${days[0].toLocaleDateString([], o)} – ${days[6].toLocaleDateString([], { ...o, year: 'numeric' })}`;
}

function timeGrid(days, events) {
  const [r0, r1] = visibleRange(), office = officeHours();
  const total = r1 - r0, heightPx = total / 60 * HOUR_PX, todayKey = ymd(calNow());
  const cols = `56px repeat(${days.length}, minmax(0, 1fr))`;

  const head = h('div', { class: 'tg-head', style: { 'grid-template-columns': cols } }, h('div', { class: 'tg-corner' }));
  const alldayRow = h('div', { class: 'tg-allday', style: { 'grid-template-columns': cols } }, h('div', { class: 'tg-corner small', text: 'all day' }));
  const body = h('div', { class: 'tg-body', style: { 'grid-template-columns': cols, height: heightPx + 'px' } });
  const gutter = h('div', { class: 'tg-gutter' });
  for (let m = Math.ceil(r0 / 60) * 60; m < r1; m += 60) gutter.append(h('div', { class: 'tg-hour', style: { top: (m - r0) / 60 * HOUR_PX + 'px' }, text: clockText(m) }));
  body.append(gutter);

  for (const d of days) {
    const k = ymd(d), isToday = k === todayKey, working = office.days.has(d.getDay());
    const dayStart = d.getTime(), dayEnd = addDays(d, 1).getTime();
    head.append(h('button', { class: 'tg-daylabel' + (isToday ? ' today' : ''), type: 'button', title: days.length > 1 ? 'Open this day' : '',
      on: { click: () => { if (days.length > 1) { state.cal.mode = 'day'; state.cal.cursor = d; store.set('calMode', 'day'); renderCalendar(); } } } },
      h('span', { class: 'dow', text: d.toLocaleDateString([], { weekday: 'short' }) }), h('span', { class: 'num', text: String(d.getDate()) })));

    const allday = h('div', { class: 'tg-adcell' });
    const timed = [];
    let outside = 0;
    for (const ev of events) {
      if (ev.allDay) { if (startOfDay(ev.s).getTime() <= dayStart && ev.e.getTime() > dayStart) allday.append(evChip(ev, d)); continue; }
      const s = Math.max(ev.s.getTime(), dayStart), e = Math.min(Math.max(ev.e.getTime(), ev.s.getTime() + 15 * 60000), dayEnd);
      if (e <= dayStart || s >= dayEnd) continue;
      const sm = (s - dayStart) / 60000, em = (e - dayStart) / 60000;
      if (em <= r0 || sm >= r1) { outside++; continue; }
      timed.push({ ev, s: Math.max(sm, r0), e: Math.min(em, r1) });
    }
    alldayRow.append(allday);

    const col = h('div', { class: 'tg-col' + (isToday ? ' today' : ''), 'data-day': k, title: 'Double-click to add an event',
      on: { dblclick: (e) => { const y = e.clientY - col.getBoundingClientRect().top; openEvent(null, d, Math.round((r0 + y / HOUR_PX * 60) / 30) * 30); } } });
    if (!working) col.append(h('div', { class: 'tg-off', style: { top: '0', height: heightPx + 'px' } }));
    else {
      if (office.start > r0) col.append(h('div', { class: 'tg-off', style: { top: '0', height: Math.min(office.start - r0, total) / 60 * HOUR_PX + 'px' } }));
      if (office.end < r1) col.append(h('div', { class: 'tg-off', style: { top: Math.max(office.end - r0, 0) / 60 * HOUR_PX + 'px', height: (r1 - Math.max(office.end, r0)) / 60 * HOUR_PX + 'px' } }));
    }
    for (const it of layoutLanes(timed)) {
      const ev = it.ev, width = 100 / it.lanes;
      col.append(h('button', {
        class: 'tg-ev', type: 'button', title: eventTitle(ev),
        style: { top: (it.s - r0) / 60 * HOUR_PX + 'px', height: Math.max(18, (it.e - it.s) / 60 * HOUR_PX - 2) + 'px', left: it.lane * width + '%', width: `calc(${width}% - 3px)`, ...(ev.color ? { '--ev': ev.color } : {}) },
        on: { click: (e) => { e.stopPropagation(); openEvent(ev); }, dblclick: (e) => e.stopPropagation() },
      }, h('span', { class: 't', text: fmtTime(ev.s) }), h('span', { text: ev.summary }), ev.location && it.e - it.s >= 45 ? h('span', { class: 'loc', text: ev.location }) : null));
    }
    if (isToday) {
      const now = calNow(), nm = now.getHours() * 60 + now.getMinutes();
      if (nm >= r0 && nm <= r1) col.append(h('div', { class: 'tg-now', style: { top: (nm - r0) / 60 * HOUR_PX + 'px' } }));
    }
    if (outside) head.lastChild.append(h('span', { class: 'tg-outside', title: `${outside} event${outside === 1 ? '' : 's'} outside the hours shown. Choose 24 hours to see them.`, text: `+${outside}` }));
    body.append(col);
  }
  const scroll = h('div', { class: 'tg-scroll' }, h('div', { class: 'tg-sticky' }, head, alldayRow), body);
  // Show the working day first when everything is shown, or the current time of day.
  requestAnimationFrame(() => {
    const focus = days.some((d) => ymd(d) === todayKey) ? Math.max(r0, calNow().getHours() * 60 - 60) : Math.max(r0, office.start - 30);
    scroll.scrollTop = Math.max(0, (focus - r0) / 60 * HOUR_PX);
  });
  return scroll;
}
