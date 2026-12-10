// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- calendar: profile time zone, office hours, visible hours ---------- */
const zoneFormats = new Map();

function zoneParts(d, zone) {
  if (!zoneFormats.has(zone)) {
    zoneFormats.set(zone, new Intl.DateTimeFormat('en-US', { timeZone: zone, hourCycle: 'h23', year: 'numeric', month: 'numeric', day: 'numeric', hour: 'numeric', minute: 'numeric', second: 'numeric' }));
  }
  const p = {};
  for (const x of zoneFormats.get(zone).formatToParts(d)) if (x.type !== 'literal') p[x.type] = Number(x.value);
  return p;
}

// The time zone of the user's profile; empty means the computer's own.
const calZone = () => store.get('timezone', '') || '';

// An instant, as a Date whose local fields show the wall clock of the profile time zone. All calendar views work on
// these, so they need no knowledge of time zones.
function calWall(d) {
  const z = calZone();
  if (!z) return d;
  try {
    const p = zoneParts(d, z);
    return new Date(p.year, p.month - 1, p.day, p.hour, p.minute, p.second);
  } catch { return d; }
}

// The other way: the wall clock fields of w (read as local fields) in the profile time zone, as the real instant.
function calUnwall(w) {
  const z = calZone();
  if (!z) return w;
  try {
    const want = Date.UTC(w.getFullYear(), w.getMonth(), w.getDate(), w.getHours(), w.getMinutes(), w.getSeconds());
    let t = want;
    for (let i = 0; i < 3; i++) {
      const p = zoneParts(new Date(t), z);
      t += want - Date.UTC(p.year, p.month - 1, p.day, p.hour, p.minute, p.second);
    }
    return new Date(t);
  } catch { return w; }
}

const calNow = () => calWall(new Date());

const toMinutes = (hhmm, fallback) => {
  const m = /^(\d{1,2}):(\d{2})$/.exec(hhmm || '');
  return m && Number(m[1]) < 24 && Number(m[2]) < 60 ? Number(m[1]) * 60 + Number(m[2]) : fallback;
};

// Office hours from the profile: minutes since midnight and the working days (0 = Sunday).
function officeHours() {
  let start = toMinutes(store.get('officeStart', '09:00'), 540), end = toMinutes(store.get('officeEnd', '17:00'), 1020);
  if (end <= start) { start = 540; end = 1020; }
  const days = new Set(store.get('officeDays', '1,2,3,4,5').split(',').filter((x) => x !== '').map(Number));
  return { start, end, days };
}

const HOURS_MODES = [['24', '24 hours'], ['12', '12 hours (7:00 – 19:00)'], ['office', 'Business hours']];

// The window of the day the Week and Day views show, in minutes.
function visibleRange() {
  const mode = store.get('calHours', 'office');
  if (mode === '24') return [0, 1440];
  if (mode === '12') return [420, 1140];
  const o = officeHours();
  return [Math.floor(o.start / 60) * 60, Math.min(1440, Math.ceil(o.end / 60) * 60)];
}

const clockText = (minutes) => { const d = new Date(2000, 0, 1, Math.floor(minutes / 60) % 24, minutes % 60); return fmtTime(d); };
