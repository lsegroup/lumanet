// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- events: new, edit, delete ---------- */
const evx = { current: null, busy: false };
const pad2 = (n) => String(n).padStart(2, '0');
const hm = (d) => `${pad2(d.getHours())}:${pad2(d.getMinutes())}`;

function writableCalendars() { return state.calendars.filter((c) => !(state.accounts.find((a) => a.name === c.account) || {}).blocked); }

// day: the day (a wall-clock date); minutes: where in that day a new event starts (from a click in the hour grid).
function openEvent(ev, day, minutes) {
  if (state.demo) { setStatus('Demo data: events cannot be changed.', true); return; }
  const cals = writableCalendars();
  if (!cals.length) { setStatus('There is no calendar to save to yet. Add an account with a calendar server under Settings.', true); return; }
  evx.current = ev; evx.busy = false;
  $('#ev-title-h').textContent = ev ? 'Edit event' : 'New event';
  $('#ev-cal').replaceChildren(...cals.map((c) => h('option', { value: c.account + '\n' + c.href, text: cals.length > 1 ? `${c.name} (${c.account})` : c.name })));
  let allDay = false, s, e;
  if (ev) {
    $('#ev-cal').value = ev.account + '\n' + ev.calendarHref; $('#ev-cal').disabled = true;
    allDay = ev.allDay; s = ev.s; e = allDay ? addDays(ev.e, -1) : ev.e;
    $('#ev-title').value = ev.summary; $('#ev-loc').value = ev.location || '';
  } else {
    $('#ev-cal').disabled = false;
    const base = day || startOfDay(calNow()), now = calNow();
    s = minutes !== undefined ? new Date(base.getFullYear(), base.getMonth(), base.getDate(), Math.floor(minutes / 60), minutes % 60)
      : new Date(base.getFullYear(), base.getMonth(), base.getDate(), day ? 9 : Math.min(23, now.getHours() + 1), 0);
    e = new Date(s.getTime() + 3600000);
    $('#ev-title').value = ''; $('#ev-loc').value = '';
  }
  $('#ev-allday').checked = allDay;
  $('#ev-sd').value = ymd(s); $('#ev-ed').value = ymd(e);
  $('#ev-st').value = allDay ? '09:00' : hm(s); $('#ev-et').value = allDay ? '10:00' : hm(e);
  evTimeVisibility();
  $('#ev-delete').hidden = !ev;
  $('#ev-note').textContent = ev && ev.recurring ? 'This event repeats. Changing or deleting it changes the whole series.' : '';
  $('#ev-result').replaceChildren();
  setEvBusy(false);
  $('#dlg-event').showModal();
  $('#ev-title').focus();
}
function evTimeVisibility() { const on = $('#ev-allday').checked; $('#ev-st').hidden = on; $('#ev-et').hidden = on; }
function setEvBusy(on) { evx.busy = on; for (const id of ['save', 'delete', 'cancel']) $('#ev-' + id).disabled = on; }
function evError(text) { $('#ev-result').replaceChildren(h('div', { class: 'bad', text: '✗ ' + text })); }

async function saveEvent() {
  if (evx.busy) return;
  const allDay = $('#ev-allday').checked, title = $('#ev-title').value.trim();
  if (!title) { evError('Enter a title.'); return; }
  const [account, href] = $('#ev-cal').value.split('\n');
  const body = { account, title, location: $('#ev-loc').value.trim(), allDay };
  if (allDay) {
    if (!$('#ev-sd').value || !$('#ev-ed').value) { evError('Choose the dates.'); return; }
    if ($('#ev-ed').value < $('#ev-sd').value) { evError('The event cannot end before it starts.'); return; }
    const last = new Date($('#ev-ed').value + 'T00:00');
    body.start = $('#ev-sd').value; body.end = ymd(addDays(last, 1));
  } else {
    const s = calUnwall(new Date(`${$('#ev-sd').value}T${$('#ev-st').value}`)), e = calUnwall(new Date(`${$('#ev-ed').value}T${$('#ev-et').value}`));
    if (isNaN(s) || isNaN(e)) { evError('Choose the date and time.'); return; }
    if (e <= s) { evError('The event must end after it starts.'); return; }
    body.start = s.toISOString(); body.end = e.toISOString();
  }
  if (evx.current) {
    body.href = evx.current.href;
    body.occurrenceStart = allDay ? ymd(evx.current.s) : calUnwall(evx.current.s).toISOString();
  } else body.calendar = href;
  setEvBusy(true);
  $('#ev-result').replaceChildren(h('div', { class: 'muted', text: '… Saving to the server' }));
  try {
    await api.post('/api/calendar/events', body);
    setEvBusy(false);
    $('#dlg-event').close();
    await refreshState();
    renderCalendar();
    setStatus('Event saved.');
  } catch (e) { evError(e.message); setEvBusy(false); }
}

async function deleteEvent() {
  const ev = evx.current;
  if (!ev || evx.busy) return;
  const rep = ev.recurring ? ' This repeating event will be deleted completely, with every occurrence.' : '';
  if (!(await askConfirm(`Delete “${ev.summary}”?`, 'It is removed from your calendar on the server.' + rep, 'Delete'))) return;
  setEvBusy(true);
  try {
    await api.post('/api/calendar/events/delete', { account: ev.account, href: ev.href });
    setEvBusy(false);
    $('#dlg-event').close();
    await refreshState();
    renderCalendar();
    setStatus('Event deleted.');
  } catch (e) { evError(e.message); setEvBusy(false); }
}
$('#cal-new').addEventListener('click', () => openEvent(null));
$('#ev-allday').addEventListener('change', evTimeVisibility);
$('#ev-save').addEventListener('click', saveEvent);
$('#ev-delete').addEventListener('click', deleteEvent);
$('#ev-cancel').addEventListener('click', () => { if (!evx.busy) $('#dlg-event').close(); });
$('#ev-form').addEventListener('keydown', (e) => { if (e.key === 'Enter' && e.target.tagName === 'INPUT') { e.preventDefault(); saveEvent(); } });
