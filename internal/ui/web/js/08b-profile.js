// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- settings: profile (time zone and office hours) ---------- */
const WEEKDAYS = [[1, 'Mon'], [2, 'Tue'], [3, 'Wed'], [4, 'Thu'], [5, 'Fri'], [6, 'Sat'], [0, 'Sun']];

function timeZoneNames() {
  try { if (Intl.supportedValuesOf) return Intl.supportedValuesOf('timeZone'); } catch { /* old engine */ }
  return ['UTC', 'America/New_York', 'America/Chicago', 'America/Denver', 'America/Los_Angeles', 'Europe/London', 'Europe/Berlin', 'Europe/Bucharest', 'Asia/Dubai', 'Asia/Kolkata', 'Asia/Tokyo', 'Australia/Sydney'];
}

function renderProfileTab() {
  const system = Intl.DateTimeFormat().resolvedOptions().timeZone;
  const current = calZone();
  const names = timeZoneNames();
  if (current && !names.includes(current)) names.unshift(current);
  const nowText = h('span', { class: 'muted', id: 'prof-now' });
  const showNow = () => { nowText.textContent = `It is ${calNow().toLocaleString([], { weekday: 'long', hour: 'numeric', minute: '2-digit' })} there.`; };

  const zone = h('select', { id: 'prof-zone', 'aria-label': 'Time zone' },
    h('option', { value: '', text: `This computer (${system})` }), names.map((n) => h('option', { value: n, text: n.replace(/_/g, ' ') })));
  zone.value = current;
  zone.addEventListener('change', () => { store.set('timezone', zone.value); showNow(); });

  const office = officeHours();
  const time = (id, key, minutes, label) => {
    const input = h('input', { id, type: 'time', step: '1800', 'aria-label': label });
    input.value = `${String(Math.floor(minutes / 60)).padStart(2, '0')}:${String(minutes % 60).padStart(2, '0')}`;
    input.addEventListener('change', () => {
      if (!/^\d{2}:\d{2}$/.test(input.value)) return;
      store.set(key, input.value);
      const o = officeHours();
      note.textContent = o.end <= toMinutes(store.get('officeEnd', '17:00'), 0) && toMinutes(store.get('officeStart', '09:00'), 0) >= toMinutes(store.get('officeEnd', '17:00'), 1) ? 'The office day must end after it starts.' : '';
    });
    return input;
  };
  const note = h('span', { class: 'bad small', role: 'status' });
  const days = h('div', { class: 'wd-row', role: 'group', 'aria-label': 'Working days' }, WEEKDAYS.map(([n, label]) => {
    const box = h('input', { type: 'checkbox', id: `prof-day-${n}`, checked: office.days.has(n) });
    box.addEventListener('change', () => store.set('officeDays', WEEKDAYS.filter(([d]) => $(`#prof-day-${d}`).checked).map(([d]) => d).join(',')));
    return h('label', { class: 'wd' }, box, ' ' + label);
  }));

  $('#tab-profile').replaceChildren(
    h('h3', { text: 'Profile' }), h('p', { class: 'sub', text: 'The time zone the calendar shows, and your office hours. Kept on this computer.' }),
    h('div', { class: 'group' }, h('h4', { text: 'Time zone' }),
      h('div', { class: 'set-row' }, h('span', { text: 'Show calendar times in' }), zone), h('div', { class: 'set-row' }, nowText)),
    h('div', { class: 'group' }, h('h4', { text: 'Office hours' }),
      h('div', { class: 'set-row' }, h('span', { text: 'Working day starts' }), time('prof-start', 'officeStart', office.start, 'Office hours start')),
      h('div', { class: 'set-row' }, h('span', { text: 'Working day ends' }), time('prof-end', 'officeEnd', office.end, 'Office hours end')),
      h('div', { class: 'set-row' }, h('span', { text: 'Working days' }), days), note,
      h('p', { class: 'muted small', text: 'The calendar’s Day and Week views can show only these hours (choose Business hours), and shade the rest.' })));
  showNow();
}

// The calendar may be showing behind Settings: redraw it with the new zone or hours.
$('#dlg-settings').addEventListener('close', () => { if (state.view === 'calendar') renderCalendar(); });
