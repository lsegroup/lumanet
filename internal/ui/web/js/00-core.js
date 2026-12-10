// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- helpers ---------- */
const $ = (sel, root = document) => root.querySelector(sel);
const $$ = (sel, root = document) => [...root.querySelectorAll(sel)];

// h() builds DOM nodes. Text always goes through textContent, never innerHTML.
function h(tag, attrs = {}, ...kids) {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v === undefined || v === null || v === false) continue;
    if (k === 'class') node.className = v;
    else if (k === 'text') node.textContent = v;
    else if (k === 'on') for (const [ev, fn] of Object.entries(v)) node.addEventListener(ev, fn);
    else if (k === 'style') for (const [p, val] of Object.entries(v)) node.style.setProperty(p, val);
    else node.setAttribute(k, v === true ? '' : v);
  }
  for (const kid of kids.flat()) if (kid != null) node.append(kid);
  return node;
}

const api = {
  async get(path) {
    const r = await fetch(path, { credentials: 'same-origin' });
    if (!r.ok) throw new Error(((await r.json().catch(() => ({}))).error) || r.statusText);
    return r.json();
  },
  async post(path, body) {
    const r = await fetch(path, {
      method: 'POST', credentials: 'same-origin',
      headers: { 'X-Requested-With': 'lumanet', 'Content-Type': 'application/json' },
      body: JSON.stringify(body || {}),
    });
    if (!r.ok) {
      const body = await r.json().catch(() => ({}));
      const err = new Error(body.error || r.statusText);
      err.data = body;
      throw err;
    }
    return r.status === 204 ? null : r.json();
  },
};

// Preferences live on the server (config.json), not in the browser: the address of the
// local server changes on every start, so the browser would forget them.
const store = {
  prefs: {}, loaded: false, timers: {},
  get(k, d) { const v = this.prefs[k]; return v === undefined ? d : v; },
  set(k, v) {
    v = String(v);
    this.prefs[k] = v;
    clearTimeout(this.timers[k]);
    this.timers[k] = setTimeout(() => api.post('/api/prefs', { key: k, value: v }).catch(() => {}), 300);
  },
};

function unescapeName(s) {
  try { return decodeURIComponent(s); } catch { return s; }
}
function fmtSize(n) {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${Math.round(n / 1024)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}
const pad = (n) => String(n).padStart(2, '0');
const ymd = (d) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
const startOfDay = (d) => new Date(d.getFullYear(), d.getMonth(), d.getDate());
const addDays = (d, n) => new Date(d.getFullYear(), d.getMonth(), d.getDate() + n);
const fmtTime = (d) => d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });

function fmtListDate(iso) {
  const d = new Date(iso), now = new Date();
  if (startOfDay(d).getTime() === startOfDay(now).getTime()) return fmtTime(d);
  if (d.getFullYear() === now.getFullYear()) return d.toLocaleDateString([], { month: 'short', day: 'numeric' });
  return d.toLocaleDateString();
}

/* ---------- state ---------- */
const state = {
  info: null, themes: [], theme: '', accounts: [], folders: [], calendars: [], books: [], demo: false,
  view: 'mail',
  sel: { kind: 'all' },
  expanded: new Set(),
  mail: { items: [], more: false, selected: null, sel: new Set(), anchor: null, current: null, gen: 0 },
  columns: [], sort: { key: 'date', dir: 'desc' },
  cal: { mode: 'month', cursor: startOfDay(new Date()), gen: 0 },
  contacts: { items: [], selected: null, book: null, gen: 0 },
  job: null,
};

// A reader window shows one message; its address is /?reader=<message id>.
const READER_ID = Number(new URLSearchParams(location.search).get('reader')) || 0;

function setStatus(text, isError) {
  if (READER_ID) { readerNote(text, isError); return; }
  const el = $('#status-left');
  el.textContent = text;
  el.style.color = isError ? 'var(--lm-danger)' : '';
}
