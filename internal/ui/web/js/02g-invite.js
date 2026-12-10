// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- calendar invitations in a message: answer them, add them to a calendar ---------- */
const PARTSTAT_TEXT = { 'NEEDS-ACTION': 'has not answered', ACCEPTED: 'accepted', DECLINED: 'declined', TENTATIVE: 'is not sure' };
const inviteAnswers = new Map(); // message id + invitation -> what the user did, shown on the card

function inviteDate(s, allDay) {
  if (allDay) { const [y, m, d] = s.split('-').map(Number); return new Date(y, m - 1, d); }
  return new Date(s);
}

function inviteWhen(inv) {
  const day = { weekday: 'long', year: 'numeric', month: 'long', day: 'numeric' }, time = { hour: 'numeric', minute: '2-digit' };
  const s = inviteDate(inv.start, inv.allDay), e = inviteDate(inv.end, inv.allDay);
  if (inv.allDay) {
    const last = new Date(e.getFullYear(), e.getMonth(), e.getDate() - 1);
    return last > s ? `${s.toLocaleDateString([], day)} to ${last.toLocaleDateString([], day)}` : `${s.toLocaleDateString([], day)} (all day)`;
  }
  const sameDay = s.toDateString() === e.toDateString();
  return sameDay
    ? `${s.toLocaleDateString([], day)}, ${s.toLocaleTimeString([], time)} to ${e.toLocaleTimeString([], time)}`
    : `${s.toLocaleString([], { ...day, ...time })} to ${e.toLocaleString([], { ...day, ...time })}`;
}

const personText = (p) => (p.name ? `${p.name} <${p.email}>` : p.email);

// Which calendar to save in. With one calendar there is nothing to ask; with several a menu opens at the button.
function chooseCalendar(anchor) {
  return new Promise((resolve) => {
    const cals = writableCalendars();
    if (!cals.length) { setStatus('There is no calendar to save to yet. Add an account with a calendar server under Settings.', true); resolve(null); return; }
    if (cals.length === 1) { resolve(cals[0]); return; }
    const owner = (c) => { const a = state.accounts.find((x) => x.name === c.account); return a ? a.email : c.account; };
    const r = anchor.getBoundingClientRect ? anchor.getBoundingClientRect() : { left: anchor.x, bottom: anchor.y };
    popupMenu([
      { label: 'Save in which calendar?', disabled: true }, '-',
      ...cals.map((c) => ({ label: `${c.name}  (${owner(c)})`, run: () => resolve(c) })),
    ], r.left, r.bottom + 2);
  });
}

async function inviteRespond(msg, idx, response, anchor) {
  const key = `${msg.id}:${idx}`;
  let target = {};
  if (['accepted', 'tentative', 'add'].includes(response)) {
    const c = await chooseCalendar(anchor);
    if (!c) return;
    target = { account: c.account, calendar: c.href };
  }
  $$(`[data-invite="${idx}"] button`).forEach((b) => { b.disabled = true; });
  try {
    const r = await api.post(`/api/messages/${msg.id}/invite`, { index: idx, response, ...target });
    const text = {
      accepted: 'You accepted.', tentative: 'You answered tentatively.', declined: 'You declined.', add: 'Added to your calendar.', remove: 'Removed from your calendar.',
    }[response] + (r.replied ? ' The organizer was told.' : '') + (r.warning ? ' ' + r.warning : '');
    inviteAnswers.set(key, { text, bad: !!r.warning });
    setStatus(text, !!r.warning);
  } catch (e) {
    inviteAnswers.set(key, { text: e.message, bad: true });
    setStatus(e.message, true);
  }
  if (state.mail.selected === msg.id || READER_ID) showMessage(msg.id);
}

function inviteCard(msg, idx) {
  const inv = msg.invites[idx];
  const mine = inv.me, organizerIsMe = !!inv.organizer.email && !!inv.me && inv.organizer.email === inv.me.email;
  const kind = inv.cancelled ? 'cancelled' : inv.method === 'REPLY' ? 'reply' : (inv.method === 'REQUEST' && inv.organizer.email && !organizerIsMe) ? 'invite' : organizerIsMe ? 'own' : 'file';
  const title = { cancelled: '🚫 Cancelled event', reply: '📅 Answer to an invitation', invite: '📅 Invitation', own: '📅 Your event', file: '📅 Calendar event' }[kind];
  const rows = [h('div', { class: 'inv-title' }, h('span', { class: 'inv-kind', text: title }), h('strong', { text: ' ' + (inv.summary || '(no title)') }))];
  const row = (label, value) => { if (value) rows.push(h('div', { class: 'inv-row' }, h('span', { class: 'inv-label', text: label }), h('span', { text: value }))); };
  row('When', inviteWhen(inv) + (inv.recurrence ? ' · repeats' : ''));
  row('Where', inv.location);
  if (inv.organizer.email) row('Organizer', personText(inv.organizer));
  if (inv.attendees.length) {
    const shown = inv.attendees.slice(0, 5).map((a) => `${a.name || a.email}${a.status && a.status !== 'NEEDS-ACTION' ? ` (${PARTSTAT_TEXT[a.status] || a.status.toLowerCase()})` : ''}`);
    row(kind === 'reply' ? 'Answer' : 'Attendees', shown.join(', ') + (inv.attendees.length > 5 ? ` and ${inv.attendees.length - 5} more` : ''));
  }
  if (inv.description) row('Notes', inv.description.length > 300 ? inv.description.slice(0, 300) + '…' : inv.description);
  if (inv.existing) rows.push(h('div', { class: 'inv-state ok', text: `✓ In your calendar “${inv.existing.calendar}”` }));
  const answered = inviteAnswers.get(`${msg.id}:${idx}`);
  if (answered) rows.push(h('div', { class: 'inv-state ' + (answered.bad ? 'bad' : 'ok'), role: 'status', text: answered.text }));

  const btn = (id, text, response, cls) => h('button', { id: `${id}-${idx}`, class: 'tool-btn ' + (cls || ''), type: 'button', text, on: { click: (e) => { e.stopPropagation(); inviteRespond(msg, idx, response, e.currentTarget); } } });
  const buttons = [];
  if (kind === 'invite') {
    buttons.push(btn('btn-inv-accept', '✓ Accept', 'accepted', 'primary'), btn('btn-inv-tentative', '? Tentative', 'tentative'), btn('btn-inv-decline', '✗ Decline', 'declined'));
    if (!mine) rows.push(h('div', { class: 'inv-hint', text: 'You are not on the list of attendees; your answer adds you.' }));
  } else if (kind === 'cancelled') {
    if (inv.existing) buttons.push(btn('btn-inv-remove', 'Remove from my calendar', 'remove', 'primary'));
    else rows.push(h('div', { class: 'inv-hint', text: 'It is not in any of your calendars.' }));
  } else if (kind === 'file' || kind === 'own') {
    buttons.push(btn('btn-inv-add', inv.existing ? 'Update in calendar…' : 'Add to calendar…', 'add', 'primary'));
  }
  if (buttons.length) rows.push(h('div', { class: 'inv-actions' }, buttons));
  return h('div', { class: 'invite-card', 'data-invite': String(idx), role: 'group', 'aria-label': 'Calendar event' }, rows);
}

function inviteCards(msg) {
  return (msg.invites || []).map((_, i) => inviteCard(msg, i));
}
