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

function setStatus(text, isError) {
  const el = $('#status-left');
  el.textContent = text;
  el.style.color = isError ? 'var(--lm-danger)' : '';
}

/* ---------- menus ---------- */
const layouts = [
  ['classic', 'Classic: list above message'],
  ['wide', 'Wide: list beside message'],
  ['list', 'List only'],
];

const menusLeft = [
  { label: 'File', items: () => [
    { label: 'Print…', key: 'Ctrl+P', run: () => printCurrent() },
    '-',
    { label: 'Sync all accounts', key: 'F5', run: syncAll },
    { label: 'Rebuild search index', run: reindex },
    '-',
    { label: 'Exit…', run: confirmExit },
  ] },
  { label: 'Edit', items: () => [
    { label: 'Find in mail', key: 'Ctrl+F', run: focusSearch },
    { label: 'Clear search', key: 'Esc', run: clearSearch },
  ] },
  { label: 'View', items: () => [
    { label: 'Mail', key: 'Alt+1', checked: state.view === 'mail', run: () => setView('mail') },
    { label: 'Calendar', key: 'Alt+2', checked: state.view === 'calendar', run: () => setView('calendar') },
    { label: 'Address book', key: 'Alt+3', checked: state.view === 'contacts', run: () => setView('contacts') },
    '-',
    { label: 'Mail layout', submenu: layouts.map(([id, label]) => ({
      label, checked: currentLayout() === id, run: () => setLayout(id),
    })) },
    { label: 'Theme', submenu: state.themes.map((t) => ({
      label: t.name, checked: t.id === state.theme, run: () => setTheme(t.id),
    })) },
  ] },
  { label: 'Message', items: () => {
    const m = state.mail, cur = m.current, n = m.sel.size, one = !!cur && n === 1;
    const sel = selectedItems();
    const allUnread = sel.length > 0 && sel.every((x) => x.unread), allStar = sel.length > 0 && sel.every((x) => x.flagged);
    return [
      { label: 'New message', run: () => openCompose({}) },
      '-',
      { label: 'Reply', disabled: !one, run: () => replyTo('reply') },
      { label: 'Reply all', disabled: !one, run: () => replyTo('all') },
      { label: 'Forward', disabled: !one, run: () => replyTo('forward') },
      '-',
      { label: allUnread ? 'Mark as read' : 'Mark as unread', disabled: !n, run: () => actOn(allUnread ? 'read' : 'unread') },
      { label: allStar ? 'Remove star' : 'Add star', disabled: !n, run: () => actOn(allStar ? 'unstar' : 'star') },
      '-',
      { label: spamLabel(), disabled: !n, run: () => actOn('junk') },
      { label: 'Archive', disabled: !n, run: () => actOn('archive') },
      { label: 'Delete', key: 'Del', disabled: !n, run: () => actOn('trash') },
    ];
  } },
  { label: 'Tools', items: () => [
    { label: 'Settings…', key: 'Ctrl+,', run: () => openSettings('accounts') },
  ] },
];
const menuHelp = { label: 'Help', items: () => [
  { label: 'Help', key: 'F1', run: () => $('#dlg-help').showModal() },
  '-',
  { label: 'About lumanet', run: showAbout },
] };

let openMenu = null; // { btn, panel }

function closeMenu(refocus) {
  if (!openMenu) return;
  openMenu.btn.setAttribute('aria-expanded', 'false');
  openMenu.panel.remove();
  if (refocus) openMenu.btn.focus();
  openMenu = null;
}

function renderPanel(items, extraClass) {
  const panel = h('div', { class: 'menu ' + (extraClass || ''), role: 'menu' });
  for (const it of items) {
    if (it === '-') { panel.append(h('div', { class: 'menu-sep', role: 'separator' })); continue; }
    const btn = h('button', {
      class: 'menu-item', role: it.checked !== undefined ? 'menuitemradio' : 'menuitem', type: 'button',
      disabled: it.disabled, 'aria-checked': it.checked === undefined ? false : String(it.checked),
    },
      h('span', { text: it.checked ? '✓' : '' }),
      h('span', { text: it.label }),
      h('span', { class: 'key', text: it.submenu ? '▸' : (it.key || '') }));
    if (it.submenu) {
      btn.setAttribute('aria-haspopup', 'true');
      const openSub = () => {
        $$('.menu.sub', panel).forEach((s) => s.remove());
        $$('.menu-item.open', panel).forEach((b) => b.classList.remove('open'));
        btn.classList.add('open');
        btn.append(renderPanel(it.submenu, 'sub'));
      };
      btn.addEventListener('mouseenter', openSub);
      btn.addEventListener('click', (e) => { e.stopPropagation(); openSub(); $('.menu-item', btn)?.focus(); });
      btn.dataset.sub = '1';
      btn._openSub = openSub;
    } else {
      btn.addEventListener('mouseenter', () => {
        $$('.menu.sub', panel).forEach((s) => s.remove());
        $$('.menu-item.open', panel).forEach((b) => b.classList.remove('open'));
      });
      btn.addEventListener('click', (e) => {
        e.stopPropagation();
        closeMenu(false);
        it.run && it.run();
      });
    }
    panel.append(btn);
  }
  return panel;
}

function openTop(btn, def, right) {
  closeMenu(false);
  const panel = renderPanel(def.items(), right ? 'right' : '');
  btn.parentElement.append(panel);
  btn.setAttribute('aria-expanded', 'true');
  openMenu = { btn, panel };
}

function topButtons() { return $$('.menu-btn'); }

function buildMenubar(bar, defs, right) {
  for (const def of defs) {
    const wrap = h('div', { class: 'menu-wrap' });
    const btn = h('button', { class: 'menu-btn', role: 'menuitem', type: 'button', 'aria-haspopup': 'true', 'aria-expanded': 'false', text: def.label });
    btn.addEventListener('click', (e) => {
      e.stopPropagation();
      if (openMenu && openMenu.btn === btn) closeMenu(false); else openTop(btn, def, right);
    });
    btn.addEventListener('mouseenter', () => { if (openMenu && openMenu.btn !== btn) openTop(btn, def, right); });
    btn.addEventListener('keydown', (e) => {
      const all = topButtons(), i = all.indexOf(btn);
      if (e.key === 'ArrowRight') { e.preventDefault(); all[(i + 1) % all.length].focus(); }
      else if (e.key === 'ArrowLeft') { e.preventDefault(); all[(i - 1 + all.length) % all.length].focus(); }
      else if (['ArrowDown', 'Enter', ' '].includes(e.key)) {
        e.preventDefault();
        openTop(btn, def, right);
        $('.menu-item:not([disabled])', openMenu.panel)?.focus();
      }
    });
    wrap.append(btn);
    bar.append(wrap);
    btn._def = def; btn._right = right;
  }
}

// Keyboard handling inside open menus.
document.addEventListener('keydown', (e) => {
  if (!openMenu || !openMenu.panel.contains(document.activeElement)) return;
  const cur = document.activeElement;
  const panel = cur.closest('.menu');
  const items = $$(':scope > .menu-item:not([disabled])', panel);
  const i = items.indexOf(cur);
  if (e.key === 'ArrowDown') { e.preventDefault(); items[(i + 1) % items.length]?.focus(); }
  else if (e.key === 'ArrowUp') { e.preventDefault(); items[(i - 1 + items.length) % items.length]?.focus(); }
  else if (e.key === 'Home') { e.preventDefault(); items[0]?.focus(); }
  else if (e.key === 'End') { e.preventDefault(); items[items.length - 1]?.focus(); }
  else if (e.key === 'ArrowRight') {
    e.preventDefault();
    if (cur.dataset.sub) { cur._openSub(); $('.menu.sub .menu-item:not([disabled])', cur)?.focus(); }
    else {
      const all = topButtons(), at = all.indexOf(openMenu.btn), next = all[(at + 1) % all.length];
      openTop(next, next._def, next._right); $('.menu-item:not([disabled])', openMenu.panel)?.focus();
    }
  } else if (e.key === 'ArrowLeft') {
    e.preventDefault();
    if (panel.classList.contains('sub')) { const parent = panel.parentElement; panel.remove(); parent.classList.remove('open'); parent.focus(); }
    else {
      const all = topButtons(), at = all.indexOf(openMenu.btn), prev = all[(at - 1 + all.length) % all.length];
      openTop(prev, prev._def, prev._right); $('.menu-item:not([disabled])', openMenu.panel)?.focus();
    }
  } else if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); closeMenu(true); }
}, true);

document.addEventListener('click', () => closeMenu(false));
window.addEventListener('blur', () => closeMenu(false));

/* ---------- layout, theme, views ---------- */
function currentLayout() { return $('#mail-panes').dataset.layout; }
function setLayout(id) { $('#mail-panes').dataset.layout = id; store.set('layout', id); }

async function setTheme(id) {
  try {
    await api.post('/api/theme', { id });
    state.theme = id;
    $('#theme-css').href = '/theme.css?v=' + Date.now();
  } catch (e) { setStatus(e.message, true); }
}

function setView(v) {
  state.view = v;
  store.set('view', v);
  for (const name of ['mail', 'calendar', 'contacts']) $('#view-' + name).hidden = name !== v;
  $$('.space-btn').forEach((b) => b.setAttribute('aria-pressed', String(b.dataset.view === v)));
  if (v === 'calendar') renderCalendar();
  if (v === 'contacts') loadContacts();
  updateStatusRight();
}

function updateStatusRight() {
  const parts = [];
  if (state.demo) parts.push('DEMO DATA');
  if (state.pending) parts.push(`${state.pending} change${state.pending === 1 ? '' : 's'} waiting to sync`);
  if (state.view === 'mail') parts.push(`${state.mail.items.length}${state.mail.more ? '+' : ''} messages`);
  if (state.view === 'contacts') parts.push(`${state.contacts.items.length} contacts`);
  $('#status-right').textContent = parts.join('   ·   ');
}

/* ---------- state refresh ---------- */
async function refreshState() {
  const s = await api.get('/api/state');
  if (!store.loaded) { store.prefs = { ...(s.prefs || {}) }; store.loaded = true; }
  state.info = s.version; state.themes = s.themes; state.theme = s.theme; state.accounts = s.accounts;
  state.folders = s.folders; state.calendars = s.calendars; state.books = s.books; state.demo = s.demo; state.pending = s.pending || 0; state.dataDir = s.dataDir || '';
  renderFolders();
  renderBooks();
  updateStatusRight();
}

/* ---------- mail: folder tree ---------- */
function buildTree(folders) {
  const root = { children: new Map(), unread: 0 };
  for (const f of folders) {
    let node = root;
    const parts = f.path.replace(/\.mbox$/, '').split('/').map(unescapeName);
    const trail = [root];
    for (const p of parts) {
      if (!node.children.has(p)) node.children.set(p, { name: p, children: new Map(), folder: null, unread: 0, key: '' });
      node = node.children.get(p);
      trail.push(node);
    }
    node.folder = f;
    for (const t of trail) t.unread += f.unread;
  }
  return root;
}

function selectFolder(sel) {
  state.sel = sel;
  state.mail.selected = null;
  state.mail.current = null;
  showPlaceholder();
  renderFolders();
  loadMessages(false);
}

function sameSel(a, b) { return a.kind === b.kind && a.account === b.account && a.folder === b.folder; }

function treeRow({ label, unread, depth, selected, twisty, onClick, onTwisty, cls }) {
  return h('div', {
    class: `tree-row ${cls || ''} ${selected ? 'selected' : ''} ${unread ? 'has-unread' : ''}`,
    style: { 'padding-left': 6 + depth * 14 + 'px' }, role: 'treeitem', on: { click: onClick },
  },
    h('span', { class: 'twisty', text: twisty || '', on: { click: (e) => { if (onTwisty) { e.stopPropagation(); onTwisty(); } } } }),
    h('span', { class: 'name', text: label, title: label }),
    unread ? h('span', { class: 'badge', text: String(unread) }) : null);
}

function renderFolders() {
  const box = $('#folders');
  const total = state.folders.reduce((n, f) => n + f.unread, 0);
  const tree = h('div', { class: 'tree', role: 'tree' });
  tree.append(treeRow({
    label: 'All mail (all accounts)', unread: total, depth: 0, selected: sameSel(state.sel, { kind: 'all' }),
    onClick: () => selectFolder({ kind: 'all' }),
  }));
  for (const acc of state.accounts) {
    const mine = state.folders.filter((f) => f.account === acc.name);
    const node = buildTree(mine);
    const key = 'a:' + acc.name;
    const open = !state.expanded.has('-' + key);
    tree.append(treeRow({
      label: acc.email + (acc.blocked ? '  (login blocked)' : ''), unread: node.unread, depth: 0, cls: 'account',
      selected: sameSel(state.sel, { kind: 'account', account: acc.name }), twisty: mine.length ? (open ? '▾' : '▸') : '',
      onClick: () => selectFolder({ kind: 'account', account: acc.name }),
      onTwisty: () => { open ? state.expanded.add('-' + key) : state.expanded.delete('-' + key); renderFolders(); },
    }));
    if (!open) continue;
    const walk = (n, depth, path) => {
      for (const child of [...n.children.values()].sort((a, b) => sortFolder(a.name, b.name))) {
        const k = key + '/' + path + child.name;
        const kids = child.children.size > 0;
        const collapsed = state.expanded.has('-' + k);
        tree.append(treeRow({
          label: child.name, unread: child.unread, depth, twisty: kids ? (collapsed ? '▸' : '▾') : '',
          selected: !!child.folder && sameSel(state.sel, { kind: 'folder', account: acc.name, folder: child.folder.name }),
          onClick: () => child.folder
            ? selectFolder({ kind: 'folder', account: acc.name, folder: child.folder.name })
            : (collapsed ? state.expanded.delete('-' + k) : state.expanded.add('-' + k), renderFolders()),
          onTwisty: () => { collapsed ? state.expanded.delete('-' + k) : state.expanded.add('-' + k); renderFolders(); },
        }));
        if (kids && !collapsed) walk(child, depth + 1, path + child.name + '/');
      }
    };
    walk(node, 1, '');
  }
  box.replaceChildren(tree);
}

const folderOrder = ['inbox', 'drafts', 'sent', 'archive', 'spam', 'junk', 'trash'];
function sortFolder(a, b) {
  const ia = folderOrder.indexOf(a.toLowerCase()), ib = folderOrder.indexOf(b.toLowerCase());
  if (ia !== -1 || ib !== -1) return (ia === -1 ? 99 : ia) - (ib === -1 ? 99 : ib);
  return a.localeCompare(b, undefined, { sensitivity: 'base' });
}

/* ---------- mail: columns ---------- */
const COLUMNS = {
  star:    { label: 'Starred', icon: '★', w: 30, min: 28, sort: 'star' },
  read:    { label: 'Unread', icon: '●', w: 30, min: 28, sort: 'read' },
  attach:  { label: 'Attachment', icon: '📎', w: 30, min: 28, sort: 'attach' },
  from:    { label: 'From', w: 220, min: 90, sort: 'from' },
  to:      { label: 'To', w: 200, min: 90, sort: 'to' },
  subject: { label: 'Subject', w: null, min: 160, sort: 'subject' },
  date:    { label: 'Date', w: 130, min: 80, sort: 'date' },
  size:    { label: 'Size', w: 80, min: 60, sort: 'size' },
  account: { label: 'Account', w: 120, min: 70, sort: 'account' },
  folder:  { label: 'Folder', w: 140, min: 70, sort: 'folder' },
};
const DEFAULT_COLUMNS = [{ id: 'star' }, { id: 'attach' }, { id: 'from' }, { id: 'subject' }, { id: 'date' }];
const DESC_FIRST = ['date', 'size', 'attach', 'star', 'read'];

function loadColumnPrefs() {
  let cols = null, sort = null;
  try { cols = JSON.parse(store.get('columns', 'null')); } catch { /* use the default */ }
  try { sort = JSON.parse(store.get('sort', 'null')); } catch { /* use the default */ }
  cols = Array.isArray(cols) ? cols.filter((c, i, a) => c && COLUMNS[c.id] && a.findIndex((x) => x && x.id === c.id) === i) : [];
  state.columns = (cols.length ? cols : DEFAULT_COLUMNS).map((c) => ({ id: c.id, w: Number.isFinite(c.w) ? c.w : undefined }));
  const valid = Object.values(COLUMNS).some((d) => sort && d.sort === sort.key);
  state.sort = valid && (sort.dir === 'asc' || sort.dir === 'desc') ? { key: sort.key, dir: sort.dir } : { key: 'date', dir: 'desc' };
}
function saveColumns() { store.set('columns', JSON.stringify(state.columns.map((c) => ({ id: c.id, w: c.w })))); }
function colWidth(c) { return c.w !== undefined ? c.w : COLUMNS[c.id].w; } // null = takes the remaining space

function colTemplate() {
  const cols = state.columns, anyFlex = cols.some((c) => colWidth(c) === null);
  // One column takes the free space; if the user fixed them all, the end of the header (with the ⋮ button) does.
  return cols.map((c) => {
    const w = colWidth(c), min = COLUMNS[c.id].min;
    return w === null ? `minmax(${min}px, 1fr)` : `${w}px`;
  }).join(' ') + (anyFlex ? ' 30px' : ' minmax(30px, 1fr)');
}

let dragCol = null, dropHandled = false, resizing = false;

function renderHeader() {
  const head = $('#list-head');
  $('#list-pane').style.setProperty('--cols', colTemplate());
  const cells = state.columns.map((c) => {
    const def = COLUMNS[c.id], active = state.sort.key === def.sort;
    const cell = h('div', {
      class: 'hcell' + (def.icon ? ' c-icon' : ''), role: 'columnheader', draggable: 'true', 'data-col': c.id,
      'aria-sort': active ? (state.sort.dir === 'asc' ? 'ascending' : 'descending') : 'none',
      title: `${def.label}. Click to sort. Drag to move it, or out of the header to remove it. Drag the edge to resize.`,
    },
    h('span', { class: 'hlabel', text: def.icon || def.label }),
    active ? h('span', { class: 'sortmark', text: state.sort.dir === 'asc' ? '▲' : '▼' }) : null,
    h('span', { class: 'resizer', 'aria-hidden': 'true' }));
    wireHeaderCell(cell, c);
    return cell;
  });
  const picker = h('button', { class: 'hpicker', type: 'button', title: 'Choose columns', 'aria-label': 'Choose columns', text: '⋮',
    on: { click: (e) => { e.stopPropagation(); toggleColumnPicker(); } } });
  head.replaceChildren(...cells, picker, h('div', { id: 'drop-marker', hidden: true }));
}

function wireHeaderCell(cell, col) {
  cell.addEventListener('click', (e) => { if (!e.target.closest('.resizer')) toggleSort(COLUMNS[col.id].sort); });
  cell.addEventListener('dragstart', (e) => {
    if (resizing) { e.preventDefault(); return; }
    dragCol = col.id; dropHandled = false;
    e.dataTransfer.effectAllowed = 'move';
    e.dataTransfer.setData('text/plain', col.id);
    cell.classList.add('dragging');
  });
  cell.addEventListener('dragend', (e) => {
    cell.classList.remove('dragging');
    $('#drop-marker').hidden = true;
    const id = dragCol; dragCol = null;
    if (dropHandled || !id) return;
    // dropped somewhere that is not the header: if that was inside the window, the column is removed
    const r = $('#list-head').getBoundingClientRect();
    const inWindow = e.clientX > 0 || e.clientY > 0;
    const outside = e.clientY < r.top - 6 || e.clientY > r.bottom + 6 || e.clientX < r.left - 6 || e.clientX > r.right + 6;
    if (inWindow && outside) hideColumn(id);
  });
  const rz = $('.resizer', cell);
  rz.addEventListener('mousedown', (e) => { e.preventDefault(); e.stopPropagation(); resizing = true; }); // never start a column drag from the edge
  rz.addEventListener('pointerdown', (e) => {
    e.preventDefault(); e.stopPropagation();
    resizing = true;
    cell.draggable = false;
    rz.setPointerCapture(e.pointerId);
    const startX = e.clientX, startW = cell.getBoundingClientRect().width, min = COLUMNS[col.id].min;
    const move = (ev) => { col.w = Math.round(Math.max(min, Math.min(900, startW + ev.clientX - startX))); $('#list-pane').style.setProperty('--cols', colTemplate()); };
    const up = () => { rz.removeEventListener('pointermove', move); rz.removeEventListener('pointerup', up); cell.draggable = true; resizing = false; saveColumns(); };
    rz.addEventListener('pointermove', move);
    rz.addEventListener('pointerup', up);
  });
}

function insertIndex(x) {
  const cells = $$('#list-head .hcell');
  for (let i = 0; i < cells.length; i++) {
    const r = cells[i].getBoundingClientRect();
    if (x < r.left + r.width / 2) return i;
  }
  return cells.length;
}
function moveColumn(id, idx) {
  const from = state.columns.findIndex((c) => c.id === id);
  if (from < 0) return;
  const [c] = state.columns.splice(from, 1);
  state.columns.splice(idx > from ? idx - 1 : idx, 0, c);
  saveColumns(); renderHeader(); renderList();
}
function hideColumn(id) {
  if (state.columns.length <= 1) { setStatus('At least one column must stay.', true); return; }
  state.columns = state.columns.filter((c) => c.id !== id);
  saveColumns(); renderHeader(); renderList();
  setStatus(`Column “${COLUMNS[id].label}” removed. Use the ⋮ button at the end of the header to add it again.`);
}
function toggleColumn(id) {
  if (state.columns.some((c) => c.id === id)) {
    if (state.columns.length > 1) state.columns = state.columns.filter((c) => c.id !== id);
  } else {
    const at = state.columns.findIndex((c) => c.id === 'date');
    state.columns.splice(at < 0 ? state.columns.length : at, 0, { id, w: undefined });
  }
  saveColumns(); renderHeader(); renderList();
}
function resetColumns() {
  state.columns = DEFAULT_COLUMNS.map((c) => ({ id: c.id, w: undefined }));
  saveColumns(); renderHeader(); renderList();
}
function toggleSort(key) {
  state.sort = state.sort.key === key
    ? { key, dir: state.sort.dir === 'asc' ? 'desc' : 'asc' }
    : { key, dir: DESC_FIRST.includes(key) ? 'desc' : 'asc' };
  store.set('sort', JSON.stringify(state.sort));
  renderHeader();
  loadMessages(false);
}

(function wireHeaderDrop() {
  const head = $('#list-head');
  head.addEventListener('dragover', (e) => {
    if (!dragCol) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = 'move';
    const cells = $$('.hcell', head), i = insertIndex(e.clientX), hr = head.getBoundingClientRect();
    const x = i < cells.length ? cells[i].getBoundingClientRect().left : cells[cells.length - 1].getBoundingClientRect().right;
    const mk = $('#drop-marker');
    mk.style.left = x - hr.left + 'px';
    mk.hidden = false;
  });
  head.addEventListener('dragleave', (e) => { if (!head.contains(e.relatedTarget)) $('#drop-marker').hidden = true; });
  head.addEventListener('drop', (e) => {
    if (!dragCol) return;
    e.preventDefault();
    dropHandled = true;
    $('#drop-marker').hidden = true;
    moveColumn(dragCol, insertIndex(e.clientX));
  });
})();

function toggleColumnPicker() {
  const old = $('#col-picker');
  if (old) { old.remove(); return; }
  const panel = h('div', { class: 'menu col-picker', id: 'col-picker', role: 'menu' });
  const draw = () => panel.replaceChildren(
    ...Object.entries(COLUMNS).map(([id, def]) => {
      const on = state.columns.some((c) => c.id === id);
      return h('button', { class: 'menu-item', role: 'menuitemcheckbox', 'aria-checked': String(on), type: 'button',
        on: { click: (e) => { e.stopPropagation(); toggleColumn(id); draw(); } } },
      h('span', { text: on ? '✓' : '' }), h('span', { text: def.label + (def.icon ? `  ${def.icon}` : '') }), h('span', { class: 'key' }));
    }),
    h('div', { class: 'menu-sep', role: 'separator' }),
    h('button', { class: 'menu-item', type: 'button', on: { click: (e) => { e.stopPropagation(); resetColumns(); draw(); } } },
      h('span'), h('span', { text: 'Reset to default' }), h('span', { class: 'key' })));
  draw();
  $('#list-pane').append(panel);
}
document.addEventListener('click', () => $('#col-picker')?.remove());
document.addEventListener('keydown', (e) => { if (e.key === 'Escape') $('#col-picker')?.remove(); });

/* ---------- mail: list ---------- */
function mailParams(offset) {
  const q = $('#mail-search').value.trim(), sel = state.sel, p = new URLSearchParams();
  if (q) {
    p.set('q', q);
    const scope = $('#mail-scope').value;
    if (scope === 'account' && sel.account) p.set('account', sel.account);
    if (scope === 'folder' && sel.kind === 'folder') { p.set('account', sel.account); p.set('folder', sel.folder); }
  } else {
    if (sel.account) p.set('account', sel.account);
    if (sel.kind === 'folder') p.set('folder', sel.folder);
  }
  p.set('limit', '100');
  p.set('offset', String(offset));
  p.set('sort', state.sort.key);
  p.set('dir', state.sort.dir);
  return p;
}

async function loadMessages(append) {
  const m = state.mail;
  if (append && m.loadingMore) return;
  m.loadingMore = append;
  const gen = ++m.gen;
  try {
    const r = await api.get('/api/messages?' + mailParams(append ? m.items.length : 0));
    if (gen !== m.gen) return;
    m.items = append ? m.items.concat(r.messages) : r.messages;
    m.more = r.more;
    // drop selections that are no longer in the list
    const ids = new Set(m.items.map((x) => x.id));
    for (const id of [...m.sel]) if (!ids.has(id)) m.sel.delete(id);
  } catch (e) {
    if (gen !== m.gen) return;
    m.items = []; m.more = false;
    setStatus(e.message, true);
  }
  m.loadingMore = false;
  renderList();
  updateStatusRight();
  maybeLoadMore();
}

// Endless scrolling: load the next page when the end of the list is near.
function maybeLoadMore() {
  const box = $('#message-list'), m = state.mail;
  if (!m.more || m.loadingMore || box.scrollHeight === 0) return;
  if (box.scrollTop + box.clientHeight >= box.scrollHeight - 400) loadMessages(true);
}
$('#message-list').addEventListener('scroll', maybeLoadMore, { passive: true });
new ResizeObserver(maybeLoadMore).observe($('#message-list'));

function cellText(it, id) {
  switch (id) {
    case 'star': return it.flagged ? '★' : '';
    case 'read': return it.unread ? '●' : '';
    case 'attach': return it.hasAttach ? '📎' : '';
    case 'from': return it.from;
    case 'to': return it.to;
    case 'subject': return it.subject || '(no subject)';
    case 'date': return fmtListDate(it.date);
    case 'size': return fmtSize(it.size);
    case 'account': return it.account;
    case 'folder': return it.folder;
    default: return '';
  }
}

function renderList() {
  const box = $('#message-list'), m = state.mail, keep = box.scrollTop;
  if (m.items.length === 0) {
    const hasMail = state.folders.length > 0;
    box.replaceChildren(h('div', { class: 'empty' },
      hasMail
        ? [h('h3', { text: $('#mail-search').value.trim() ? 'No matching messages' : 'This folder is empty' }),
           h('div', { text: $('#mail-search').value.trim() ? 'Try fewer words, or set the scope to “Everywhere”.' : 'Nothing to show here.' })]
        : state.accounts.length === 0
          ? [h('h3', { text: 'No accounts yet' }), h('div', { text: 'Add your mail account to start. Enter your address and password; lumanet finds the servers itself.' }),
             h('div', { style: { 'margin-top': '14px' } }, h('button', { class: 'tool-btn primary', type: 'button', text: 'Add account…', on: { click: () => { openAccountForm(null); } } }))]
          : [h('h3', { text: 'No mail downloaded yet' }), h('div', { text: state.syncing ? 'Your mail is being downloaded…' : 'Choose File → Sync all accounts (F5).' })]));
    return;
  }
  const searching = $('#mail-search').value.trim() !== '' || state.sel.kind !== 'folder';
  const showWhere = searching && !state.columns.some((c) => c.id === 'account' || c.id === 'folder');
  const frag = document.createDocumentFragment();
  for (const it of m.items) {
    const on = m.sel.has(it.id);
    const row = h('div', {
      class: `row ${it.unread ? 'unread' : ''} ${on ? 'selected' : ''}`, role: 'option',
      'data-id': it.id, 'aria-selected': String(on), on: { click: (e) => onRowClick(e, it.id) },
    }, ...state.columns.map((c) => {
      const text = cellText(it, c.id);
      const cell = h('div', { class: `lc c-${c.id}${COLUMNS[c.id].icon ? ' c-icon' : ''}`, title: c.id === 'from' ? it.fromAddr : (c.id === 'date' ? new Date(it.date).toLocaleString() : text) },
        text, c.id === 'subject' && showWhere ? h('span', { class: 'where', text: `${it.account} · ${it.folder}` }) : null);
      if (c.id === 'star') cell.addEventListener('click', (e) => { e.stopPropagation(); setFlags(it.id, { flagged: !it.flagged }); });
      if (c.id === 'read') cell.addEventListener('click', (e) => { e.stopPropagation(); setFlags(it.id, { seen: it.unread }); });
      return cell;
    }), h('div'));
    frag.append(row);
  }
  if (m.more) frag.append(h('div', { class: 'more', id: 'list-more', text: 'Loading more…' }));
  box.replaceChildren(frag);
  box.scrollTop = keep;
}

/* ---------- mail: selection (one message, or many) ---------- */
function selectedItems() { return state.mail.items.filter((x) => state.mail.sel.has(x.id)); }

function paintSelection(scrollTo) {
  $$('#message-list .row').forEach((r) => {
    const on = state.mail.sel.has(Number(r.dataset.id));
    r.classList.toggle('selected', on);
    r.setAttribute('aria-selected', String(on));
    if (on && scrollTo === Number(r.dataset.id)) r.scrollIntoView({ block: 'nearest' });
  });
}

function showSelection() {
  const m = state.mail;
  if (m.sel.size === 1) { m.selected = [...m.sel][0]; showMessage(m.selected); }
  else if (m.sel.size > 1) { m.selected = null; showMultiPane(); }
  else { m.selected = null; m.current = null; showPlaceholder(); }
  updateStatusRight();
}

function onRowClick(e, id) {
  const m = state.mail, ids = m.items.map((x) => x.id);
  if (e.shiftKey && m.anchor !== null && ids.includes(m.anchor)) {
    const a = ids.indexOf(m.anchor), b = ids.indexOf(id);
    m.sel = new Set(ids.slice(Math.min(a, b), Math.max(a, b) + 1));
  } else if (e.ctrlKey || e.metaKey) {
    if (m.sel.has(id)) m.sel.delete(id); else m.sel.add(id);
    m.anchor = id;
  } else {
    m.sel = new Set([id]);
    m.anchor = id;
  }
  paintSelection();
  showSelection();
}

function selectMessage(id, scroll) {
  const m = state.mail;
  m.sel = new Set([id]); m.anchor = id;
  paintSelection(scroll ? id : undefined);
  showSelection();
}

$('#message-list').addEventListener('keydown', (e) => {
  const m = state.mail, items = m.items;
  if (!items.length) return;
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'a') {
    e.preventDefault(); m.sel = new Set(items.map((x) => x.id)); paintSelection(); showSelection(); return;
  }
  if (e.key === 'Delete' && m.sel.size) { e.preventDefault(); actOn('trash'); return; }
  const cur = m.anchor !== null ? items.findIndex((x) => x.id === m.anchor) : -1;
  let n = null;
  if (e.key === 'ArrowDown') n = Math.min(items.length - 1, cur + 1);
  else if (e.key === 'ArrowUp') n = Math.max(0, cur < 0 ? 0 : cur - 1);
  else if (e.key === 'Home') n = 0;
  else if (e.key === 'End') n = items.length - 1;
  if (n === null) return;
  e.preventDefault();
  if (e.shiftKey && m.anchor !== null) {
    const a = items.findIndex((x) => x.id === m.anchor);
    m.sel = new Set(items.slice(Math.min(a, n), Math.max(a, n) + 1).map((x) => x.id));
    paintSelection(items[n].id); showSelection();
  } else selectMessage(items[n].id, true);
});

/* ---------- mail: reading pane ---------- */
function showPlaceholder() {
  $('#message-pane').replaceChildren(h('div', { class: 'empty placeholder' }, h('div', { text: 'Select a message to read it.' })));
}

async function showMessage(id) {
  const pane = $('#message-pane');
  try {
    const msg = await api.get('/api/messages/' + id);
    if (state.mail.selected !== id) return;
    const meta = h('dl', { class: 'msg-meta' },
      h('dt', { text: 'From' }), h('dd', { text: msg.from }),
      h('dt', { text: 'To' }), h('dd', { text: msg.to }),
      msg.cc ? [h('dt', { text: 'Cc' }), h('dd', { text: msg.cc })] : null,
      h('dt', { text: 'Date' }), h('dd', { text: msg.date ? new Date(msg.date).toLocaleString([], { dateStyle: 'full', timeStyle: 'short' }) : '' }),
      h('dt', { text: 'In' }), h('dd', { text: `${msg.account} · ${msg.folder}` }));
    state.mail.shown = msg;
    const item = state.mail.items.find((x) => x.id === id);
    state.mail.current = { id, account: msg.account, unread: item ? item.unread : false, flagged: item ? item.flagged : false };
    const actions = h('div', { class: 'msg-actions' },
      h('button', { class: 'tool-btn', type: 'button', text: 'Reply', on: { click: () => replyTo('reply') } }),
      h('button', { class: 'tool-btn', type: 'button', text: 'Reply all', on: { click: () => replyTo('all') } }),
      h('button', { class: 'tool-btn', type: 'button', text: 'Forward', on: { click: () => replyTo('forward') } }),
      h('button', { id: 'btn-star', class: 'tool-btn' + (state.mail.current.flagged ? ' on' : ''), type: 'button', title: 'Star', text: state.mail.current.flagged ? '★ Starred' : '☆ Star', on: { click: () => actOn(state.mail.current && state.mail.current.flagged ? 'unstar' : 'star') } }),
      h('button', { class: 'tool-btn', type: 'button', text: 'Mark unread', on: { click: () => actOn('unread') } }),
      h('button', { id: 'btn-spam', class: 'tool-btn', type: 'button', title: 'Move to the Junk folder', text: spamLabel(), on: { click: () => actOn('junk') } }),
      h('button', { class: 'tool-btn', type: 'button', text: 'Print', on: { click: () => printCurrent() } }),
      h('button', { class: 'tool-btn', type: 'button', text: 'Archive', on: { click: () => actOn('archive') } }),
      h('button', { class: 'tool-btn danger', type: 'button', text: 'Delete', on: { click: () => actOn('trash') } }));
    const head = h('div', { class: 'msg-head' }, actions, h('h2', { text: msg.subject || '(no subject)' }), meta,
      msg.attachments.length ? h('div', { class: 'chips' }, msg.attachments.map((a, i) => h('a', { class: 'chip', href: `/api/messages/${id}/attachments/${i}`, download: a.name, title: `Save ${a.name}`, text: `📎 ${a.name} (${fmtSize(a.size)})` }))) : null);
    const body = h('div', { class: 'msg-body' });
    if (msg.frame) {
      const frame = h('iframe', { sandbox: 'allow-popups allow-popups-to-escape-sandbox', referrerpolicy: 'no-referrer', title: 'Message content' });
      frame.srcdoc = msg.frame;
      body.append(frame);
    } else {
      body.append(h('pre', { text: msg.text }));
    }
    pane.replaceChildren(head,
      msg.remoteContent ? h('div', { class: 'notice', text: 'Remote images were blocked to protect your privacy.' }) : null, body);
    if (item && item.unread && store.get('markRead', '1') === '1') setFlags(id, { seen: true });
  } catch (e) {
    pane.replaceChildren(h('div', { class: 'empty' }, h('h3', { text: 'Cannot show this message' }), h('div', { text: e.message })));
  }
}

/* ---------- actions on messages (one or many) ---------- */
let flagSyncTimer = null;
function scheduleFlagSync(account) {
  if (state.demo) return;
  clearTimeout(flagSyncTimer);
  flagSyncTimer = setTimeout(async () => {
    try { await api.post('/api/sync?account=' + encodeURIComponent(account)); pollJob(); } catch { /* a job is already running, it will pick the changes up next time */ }
  }, 10000);
}

function isJunkItem(it) {
  const f = state.folders.find((x) => x.account === it.account && x.name === it.folder);
  return (f && f.special === '\\Junk') || /^(inbox[./])?(junk|spam)$/i.test(it.folder);
}
function spamLabel() {
  const sel = selectedItems();
  return sel.length > 0 && sel.every(isJunkItem) ? 'Not spam' : 'Spam';
}

// A single flag change (the star or dot in the list, mark as read on open).
async function setFlags(id, patch) {
  try {
    const r = await api.post(`/api/messages/${id}/flags`, patch);
    const it = state.mail.items.find((x) => x.id === id);
    if (it) { it.unread = r.unread; it.flagged = r.flagged; }
    if (state.mail.current && state.mail.current.id === id) {
      state.mail.current.unread = r.unread; state.mail.current.flagged = r.flagged;
      const star = $('#btn-star');
      if (star) { star.textContent = r.flagged ? '★ Starred' : '☆ Star'; star.classList.toggle('on', r.flagged); }
    }
    renderList();
    const acct = it ? it.account : state.mail.current?.account;
    if (acct) scheduleFlagSync(acct);
    refreshState();
  } catch (e) { setStatus(e.message, true); }
}

const DONE_TEXT = {
  trash: (n) => `Moved ${n} message${n === 1 ? '' : 's'} to the Trash.`,
  archive: (n) => `Archived ${n} message${n === 1 ? '' : 's'}.`,
  junk: (n) => `Moved ${n} message${n === 1 ? '' : 's'} between the Junk folder and the Inbox.`,
  read: (n) => `Marked ${n} as read.`, unread: (n) => `Marked ${n} as unread.`,
  star: (n) => `Starred ${n}.`, unstar: (n) => `Removed the star from ${n}.`,
};

function removeFromList(ids) {
  const m = state.mail, drop = new Set(ids);
  const first = m.items.findIndex((x) => drop.has(x.id));
  m.items = m.items.filter((x) => !drop.has(x.id));
  m.sel = new Set();
  renderList();
  const next = ids.length === 1 && first >= 0 ? m.items[Math.min(first, m.items.length - 1)] : null;
  if (next) selectMessage(next.id, true);
  else { m.selected = null; m.current = null; m.anchor = null; showPlaceholder(); }
  updateStatusRight();
}

// action: trash, archive, junk (spam, or back to the inbox), read, unread, star, unstar
async function actOn(action, confirmPurge) {
  const ids = [...state.mail.sel];
  if (!ids.length) return;
  const moves = ['trash', 'archive', 'junk'].includes(action);
  try {
    const r = await api.post('/api/messages/bulk', { ids, action, confirmPurge: !!confirmPurge });
    const ok = ids.filter((id) => !r.failed.some((f) => f.id === id));
    if (moves) removeFromList(ok);
    else {
      for (const it of state.mail.items) {
        if (!ok.includes(it.id)) continue;
        if (action === 'read') it.unread = false; else if (action === 'unread') it.unread = true;
        else if (action === 'star') it.flagged = true; else if (action === 'unstar') it.flagged = false;
      }
      if (state.mail.current && ok.includes(state.mail.current.id)) {
        const it = state.mail.items.find((x) => x.id === state.mail.current.id);
        if (it) { state.mail.current.unread = it.unread; state.mail.current.flagged = it.flagged; }
      }
      renderList();
      if (state.mail.sel.size > 1) showMultiPane();
      else if (state.mail.selected !== null) { const star = $('#btn-star'); const it = selectedItems()[0]; if (star && it) { star.textContent = it.flagged ? '★ Starred' : '☆ Star'; star.classList.toggle('on', it.flagged); } }
    }
    (r.accounts || []).forEach(scheduleFlagSync);
    refreshState();
    if (r.failed.length) setStatus(`${r.failed.length} of ${ids.length} could not be changed: ${r.failed[0].error}`, true);
    else setStatus(DONE_TEXT[action](ok.length));
  } catch (e) {
    if (e.data && e.data.needsConfirm) {
      const n = e.data.purge || 1;
      if (await askConfirm('Delete permanently?', `${n === 1 ? 'This message is' : `${n} of these messages are`} already in the Trash. They will be removed from the server and cannot be restored.`, 'Delete permanently')) actOn(action, true);
      return;
    }
    setStatus(e.message, true);
  }
}

function showMultiPane() {
  const n = state.mail.sel.size;
  state.mail.current = null;
  const btn = (text, fn, cls) => h('button', { class: 'tool-btn ' + (cls || ''), type: 'button', text, on: { click: fn } });
  $('#message-pane').replaceChildren(h('div', { class: 'multi' },
    h('h2', { text: `${n} messages selected` }),
    h('div', { class: 'msg-actions' },
      btn('Mark read', () => actOn('read')), btn('Mark unread', () => actOn('unread')), btn('Star', () => actOn('star')),
      btn(spamLabel(), () => actOn('junk')), btn('Archive', () => actOn('archive')), btn('Delete', () => actOn('trash'), 'danger'),
      btn('Clear selection', () => { state.mail.sel = new Set(); paintSelection(); showSelection(); })),
    h('p', { class: 'muted', text: 'Ctrl+click adds or removes one message, Shift+click selects a range, Ctrl+A selects everything that is listed.' })));
}

/* ---------- composer ---------- */

/* ---------- address suggestions in To / Cc / Bcc ---------- */
const suggest = { items: [], active: -1, input: null, gen: 0, timer: null };

function lastToken(v) { const i = v.lastIndexOf(','); return { head: v.slice(0, i + 1), token: v.slice(i + 1).trim() }; }
function formatAddr(s) {
  const name = (s.name || '').trim();
  if (!name) return s.email;
  return (/^[\w .'-]+$/.test(name) ? name : `"${name.replace(/(["\\])/g, '\\$1')}"`) + ` <${s.email}>`;
}

function hideSuggest() { suggest.items = []; suggest.active = -1; $('#suggest').hidden = true; }

function renderSuggest() {
  const box = $('#suggest');
  if (!suggest.items.length || !suggest.input) { hideSuggest(); return; }
  const r = suggest.input.getBoundingClientRect();
  box.style.left = r.left + 'px';
  box.style.top = r.bottom + 2 + 'px';
  box.replaceChildren(...suggest.items.map((s, i) => h('div', {
    class: 'opt' + (i === suggest.active ? ' active' : ''), role: 'option',
    on: { mousedown: (e) => { e.preventDefault(); acceptSuggestion(i); } },
  }, h('span', { text: s.name ? `${s.name}  <${s.email}>` : s.email }), h('span', { class: 'src', text: s.source === 'contact' ? 'contact' : 'mail' }))));
  box.hidden = false;
}

function acceptSuggestion(i) {
  const s = suggest.items[i], input = suggest.input;
  if (!s || !input) return;
  const { head } = lastToken(input.value);
  input.value = (head ? head + ' ' : '') + formatAddr(s) + ', ';
  comp.dirty = true;
  hideSuggest();
  input.focus();
}

async function fetchSuggestions(input) {
  const { token } = lastToken(input.value), gen = ++suggest.gen;
  if (token.length < 2) { hideSuggest(); return; }
  try {
    const r = await api.get('/api/addresses?q=' + encodeURIComponent(token));
    if (gen !== suggest.gen || document.activeElement !== input) return;
    suggest.items = r.suggestions; suggest.active = r.suggestions.length ? 0 : -1; suggest.input = input;
    renderSuggest();
  } catch { hideSuggest(); }
}

for (const id of ['to', 'cc', 'bcc']) {
  const input = $('#comp-' + id);
  input.addEventListener('input', () => { clearTimeout(suggest.timer); suggest.timer = setTimeout(() => fetchSuggestions(input), 150); });
  input.addEventListener('blur', () => setTimeout(hideSuggest, 120));
  input.addEventListener('keydown', (e) => {
    if ($('#suggest').hidden || !suggest.items.length) return;
    if (e.key === 'ArrowDown') { e.preventDefault(); suggest.active = (suggest.active + 1) % suggest.items.length; renderSuggest(); }
    else if (e.key === 'ArrowUp') { e.preventDefault(); suggest.active = (suggest.active - 1 + suggest.items.length) % suggest.items.length; renderSuggest(); }
    else if ((e.key === 'Enter' || e.key === 'Tab') && suggest.active >= 0) { e.preventDefault(); e.stopPropagation(); acceptSuggestion(suggest.active); }
    else if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); hideSuggest(); }
  }, true);
}

const comp = { inReplyTo: '', references: [], dirty: false, sending: false, files: [] };
const MAX_ATTACH = 20 * 1024 * 1024;

function compSet(id, v) { $('#comp-' + id).value = v || ''; }
function compShowCc(on) { $$('#comp-form .opt').forEach((e) => { e.hidden = !on; }); }

function openCompose(pre) {
  const from = $('#comp-from');
  from.replaceChildren(...state.accounts.filter((a) => !a.blocked).map((a) => h('option', { value: a.name, text: a.email })));
  if (!from.options.length) { setStatus('Add a working account first (Tools → Accounts).', true); return; }
  from.value = pre.account || state.sel.account || from.options[0].value;
  if (!from.value) from.value = from.options[0].value;
  compSet('to', pre.to); compSet('cc', pre.cc); compSet('bcc', ''); compSet('subject', pre.subject); compSet('body', pre.body);
  compShowCc(!!pre.cc);
  comp.sigBlock = ''; comp.sigName = '';
  fillSignatureChoices(true);
  applySignature($('#comp-sig').value);
  comp.inReplyTo = pre.inReplyTo || ''; comp.references = pre.references || []; comp.dirty = false; comp.sending = false; comp.files = []; renderFiles();
  $('#comp-title').textContent = pre.subject ? pre.subject : 'New message';
  $('#comp-result').replaceChildren();
  $('#comp-send').disabled = false;
  $('#dlg-compose').showModal();
  if (pre.to) { const b = $('#comp-body'); b.focus(); b.setSelectionRange(0, 0); b.scrollTop = 0; } else $('#comp-to').focus();
}

async function replyTo(mode) {
  const c = state.mail.current;
  if (!c) return;
  try { openCompose(await api.get(`/api/messages/${c.id}/reply?mode=${mode}`)); } catch (e) { setStatus(e.message, true); }
}

function renderFiles() {
  const total = comp.files.reduce((n, f) => n + f.size, 0);
  $('#comp-files-list').replaceChildren(...comp.files.map((f, i) => h('span', { class: 'chip' }, `📎 ${f.name} (${fmtSize(f.size)})`,
    h('button', { class: 'rm', type: 'button', title: 'Remove', 'aria-label': `Remove ${f.name}`, text: '✕', on: { click: () => { comp.files.splice(i, 1); comp.dirty = true; renderFiles(); } } }))));
  if (total > MAX_ATTACH) $('#comp-files-list').append(h('span', { class: 'bad', text: `Too large: ${fmtSize(total)} of 20 MB` }));
}

function toBase64(buf) {
  const bytes = new Uint8Array(buf);
  let bin = '';
  for (let i = 0; i < bytes.length; i += 0x8000) bin += String.fromCharCode.apply(null, bytes.subarray(i, i + 0x8000));
  return btoa(bin);
}

$('#comp-attach').addEventListener('click', () => $('#comp-files').click());
$('#comp-files').addEventListener('change', (e) => {
  for (const f of e.target.files) comp.files.push({ name: f.name, size: f.size, file: f });
  e.target.value = '';
  comp.dirty = true;
  renderFiles();
});

async function sendCompose() {
  if (comp.sending) return;
  if (comp.files.reduce((n, f) => n + f.size, 0) > MAX_ATTACH) {
    $('#comp-result').replaceChildren(h('span', { class: 'bad', text: '✗ The attachments are larger than 20 MB. Remove some.' }));
    return;
  }
  comp.sending = true;
  $('#comp-send').disabled = true;
  $('#comp-result').replaceChildren(h('span', { text: 'Sending…' }));
  try {
    await api.post('/api/send', {
      account: $('#comp-from').value, to: $('#comp-to').value, cc: $('#comp-cc').value, bcc: $('#comp-bcc').value,
      subject: $('#comp-subject').value, body: $('#comp-body').value, inReplyTo: comp.inReplyTo, references: comp.references,
      attachments: await Promise.all(comp.files.map(async (f) => ({ name: f.name, data: toBase64(await f.file.arrayBuffer()) }))),
    });
    comp.dirty = false;
    $('#dlg-compose').close();
    setStatus('Message sent. Its copy is being saved to Sent…');
    pollJob();
  } catch (e) {
    $('#comp-result').replaceChildren(h('span', { class: 'bad', text: '✗ ' + e.message }));
    comp.sending = false;
    $('#comp-send').disabled = false;
    refreshState();
  }
}

async function discardCompose() {
  if (comp.dirty && !(await askConfirm('Discard this message?', 'What you wrote will be lost.', 'Discard'))) return;
  $('#dlg-compose').close();
}

$('#btn-write').addEventListener('click', () => openCompose({}));
$('#comp-more').addEventListener('click', () => { compShowCc(true); $('#comp-cc').focus(); });
$('#comp-send').addEventListener('click', sendCompose);
$('#comp-discard').addEventListener('click', discardCompose);
$('#comp-form').addEventListener('input', () => { comp.dirty = true; });
$('#comp-form').addEventListener('keydown', (e) => {
  if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) { e.preventDefault(); sendCompose(); }
  else if (e.key === 'Enter' && e.target.tagName === 'INPUT') e.preventDefault();
});
$('#dlg-compose').addEventListener('cancel', (e) => {
  if (comp.dirty) { e.preventDefault(); discardCompose(); }
});

/* ---------- search box ---------- */
let searchTimer = null;
$('#mail-search').addEventListener('input', () => {
  clearTimeout(searchTimer);
  searchTimer = setTimeout(() => loadMessages(false), 250);
});
$('#mail-search').addEventListener('keydown', (e) => {
  if (e.key === 'Enter') { clearTimeout(searchTimer); loadMessages(false); $('#message-list').focus(); }
});
$('#mail-scope').addEventListener('change', () => { if ($('#mail-search').value.trim()) loadMessages(false); });

function focusSearch() {
  setView('mail');
  const s = $('#mail-search');
  s.focus();
  s.select();
}
function clearSearch() {
  const s = $('#mail-search');
  if (s.value) { s.value = ''; loadMessages(false); }
}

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

/* ---------- address book ---------- */
function renderBooks() {
  const box = $('#books');
  const rows = [h('div', {
    class: `tree-row ${state.contacts.book === null ? 'selected' : ''}`, on: { click: () => { state.contacts.book = null; renderBooks(); loadContacts(); } },
  }, h('span', { class: 'twisty' }), h('span', { class: 'name', text: 'All contacts' }))];
  for (const b of state.books) {
    const on = state.contacts.book && state.contacts.book.href === b.href && state.contacts.book.account === b.account;
    rows.push(h('div', { class: `tree-row ${on ? 'selected' : ''}`, on: { click: () => { state.contacts.book = b; renderBooks(); loadContacts(); } } },
      h('span', { class: 'twisty' }), h('span', { class: 'name', text: `${b.name} (${b.account})`, title: b.href })));
  }
  box.replaceChildren(h('div', { class: 'tree' }, rows));
}

async function loadContacts() {
  const c = state.contacts, gen = ++c.gen, p = new URLSearchParams();
  const q = $('#contact-search').value.trim();
  if (q) p.set('q', q);
  if (c.book) { p.set('account', c.book.account); p.set('book', c.book.href); }
  try {
    const r = await api.get('/api/contacts?' + p);
    if (gen !== c.gen) return;
    c.items = r.contacts;
  } catch (e) { c.items = []; setStatus(e.message, true); }
  const box = $('#contact-list');
  if (!c.items.length) {
    box.replaceChildren(h('div', { class: 'empty' }, h('h3', { text: q ? 'No matching contacts' : 'No contacts yet' }),
      q ? null : h('div', {}, h('div', { text: 'There are no contacts in your address book yet.' }), h('div', { style: { 'margin-top': '12px' } }, h('button', { class: 'tool-btn primary', type: 'button', text: 'Import contacts…', on: { click: openImport } })))));
  } else {
    box.replaceChildren(...c.items.map((it) => h('div', {
      class: `contact ${c.selected === it.id ? 'selected' : ''}`, role: 'option', 'data-id': it.id, on: { click: () => selectContact(it.id) },
    }, h('div', { class: 'n', text: it.name || it.emails[0] || '(no name)' }),
       h('div', { class: 's', text: [it.org, it.emails[0]].filter(Boolean).join('  ·  ') }))));
  }
  updateStatusRight();
}

async function selectContact(id) {
  state.contacts.selected = id;
  $$('#contact-list .contact').forEach((r) => r.classList.toggle('selected', Number(r.dataset.id) === id));
  const pane = $('#contact-pane');
  try {
    const c = await api.get('/api/contacts/' + id);
    if (state.contacts.selected !== id) return;
    const rows = [];
    const add = (label, items) => items.forEach((it, i) => {
      rows.push(h('dt', { text: i === 0 ? label : '' }), h('dd', { text: it.value + (it.type ? `  (${it.type})` : '') }));
    });
    add('Email', c.emails); add('Phone', c.phones); add('Web', c.urls);
    c.addresses.forEach((a, i) => rows.push(h('dt', { text: i === 0 ? 'Address' : '' }), h('dd', { text: a })));
    if (c.note) rows.push(h('dt', { text: 'Note' }), h('dd', { text: c.note }));
    pane.replaceChildren(h('div', { class: 'card' },
      h('div', { class: 'avatar', text: (c.name || '?').trim().charAt(0).toUpperCase() }),
      h('h2', { text: c.name || '(no name)' }),
      h('div', { class: 'sub', text: [c.title, c.org].filter(Boolean).join(' · ') }),
      h('dl', {}, rows),
      h('div', { class: 'card-actions' },
        h('button', { class: 'tool-btn', type: 'button', text: 'Edit…', on: { click: () => openContact(c) } }),
        h('button', { class: 'tool-btn danger', type: 'button', text: 'Delete…', on: { click: () => deleteContact(c) } }))));
  } catch (e) {
    pane.replaceChildren(h('div', { class: 'empty' }, h('h3', { text: 'Cannot show this contact' }), h('div', { text: e.message })));
  }
}

let contactTimer = null;
$('#contact-search').addEventListener('input', () => { clearTimeout(contactTimer); contactTimer = setTimeout(loadContacts, 200); });
$('#contact-list').addEventListener('keydown', (e) => {
  const items = state.contacts.items;
  if (!items.length || !['ArrowDown', 'ArrowUp'].includes(e.key)) return;
  e.preventDefault();
  const i = items.findIndex((x) => x.id === state.contacts.selected);
  const n = e.key === 'ArrowDown' ? Math.min(items.length - 1, i + 1) : Math.max(0, i - 1);
  selectContact(items[n].id);
  $(`#contact-list [data-id="${items[n].id}"]`)?.scrollIntoView({ block: 'nearest' });
});

/* ---------- jobs: sync / reindex / exit ---------- */
async function startJob(path) {
  try {
    await api.post(path);
  } catch (e) { setStatus(e.message, true); return; }
  pollJob();
}
const syncAll = () => startJob('/api/sync');
const reindex = () => startJob('/api/reindex');

async function pollJob() {
  try {
    const j = await api.get('/api/job');
    const last = j.log[j.log.length - 1] || '';
    $('#btn-sync').disabled = !!j.running;
    state.syncing = !!j.running;
    if (j.running) lastSyncAt = Date.now();
    if (j.running) {
      setStatus(`${j.running === 'sync' ? 'Syncing' : 'Rebuilding index'}… ${last}`);
      // show folders and counts as they arrive instead of only at the end
      state.pollCount = (state.pollCount || 0) + 1;
      if (state.pollCount % 4 === 0) {
        await refreshState();
        const m = state.mail;
        if (!m.sel.size && !$('#mail-search').value.trim() && $('#message-list').scrollTop === 0) loadMessages(false);
      }
      setTimeout(pollJob, 700);
    } else {
      setStatus(last ? `Done. ${j.log.filter((l) => /error|REJECTED|SKIPPED/.test(l)).slice(-1)[0] || ''}` : 'Ready');
      await refreshState();
      loadMessages(false);
      if (state.view === 'calendar') renderCalendar();
      if (state.view === 'contacts') loadContacts();
    }
  } catch (e) { setStatus(e.message, true); }
}
$('#btn-sync').addEventListener('click', syncAll);

function askConfirm(title, text, okLabel) {
  const dlg = $('#dlg-confirm');
  $('#confirm-title').textContent = title;
  $('#confirm-text').textContent = text;
  $('#confirm-ok').textContent = okLabel;
  dlg.returnValue = '';
  return new Promise((resolve) => {
    dlg.addEventListener('close', () => resolve(dlg.returnValue === 'ok'), { once: true });
    dlg.showModal();
  });
}

async function confirmExit() {
  if (!(await askConfirm('Exit lumanet?', 'This stops the local lumanet server. Your data stays where it is.', 'Exit'))) return;
  try { await api.post('/api/quit'); } catch { /* server is already gone */ }
  document.body.replaceChildren(h('div', { class: 'empty', style: { margin: '20vh auto', 'max-width': '420px', 'text-align': 'center' } },
    h('h3', { text: 'lumanet has stopped' }), h('div', { text: 'You can close this tab.' })));
}

/* ---------- dialogs ---------- */
function showAbout() {
  const v = state.info || {};
  $('#about-title').textContent = v.name || 'lumanet';
  $('#about-version').textContent = 'Version ' + (v.version || '');
  $('#about-tagline').textContent = v.tagline || '';
  $('#about-copyright').textContent = v.copyright || '';
  const a = $('#about-url');
  a.textContent = (v.url || '').replace(/^https?:\/\//, '');
  a.href = v.url || '#';
  $('#about-license').textContent = v.license || '';
  $('#dlg-about').showModal();
}

/* ---------- settings ---------- */
function openSettings(tab) {
  renderSettings(tab || state.settingsTab || 'accounts');
  const dlg = $('#dlg-settings');
  if (!dlg.open) dlg.showModal();
}

function renderSettings(tab) {
  state.settingsTab = tab;
  $$('.set-nav button').forEach((b) => b.setAttribute('aria-current', String(b.dataset.tab === tab)));
  $$('.set-panels [data-panel]').forEach((p) => { p.hidden = p.dataset.panel !== tab; });
  ({ accounts: renderAccountsTab, signatures: renderSignaturesTab, appearance: renderAppearanceTab, mail: renderMailTab, about: renderAboutTab })[tab]();
}
$$('.set-nav button').forEach((b) => b.addEventListener('click', () => renderSettings(b.dataset.tab)));

function renderAccountsTab() {
  const body = state.accounts.length
    ? h('table', { class: 'acc-table' },
      h('thead', {}, h('tr', {}, ['Name', 'Address', 'Mail server', 'Calendar & contacts', 'Login', ''].map((t) => h('th', { text: t })))),
      h('tbody', {}, state.accounts.map((a) => h('tr', {},
        h('td', { text: a.name }), h('td', { text: a.email }), h('td', { text: `${a.host}:${a.port}` }), h('td', { text: a.dav ? 'Yes' : 'No' }),
        h('td', { class: a.blocked ? 'bad' : 'ok', text: a.blocked ? 'Blocked: enter the new password' : 'OK' }),
        h('td', {}, state.demo ? null : h('div', { class: 'acc-actions' },
          h('button', { class: 'tool-btn', type: 'button', text: a.blocked ? 'Fix password…' : 'Edit…', on: { click: () => openAccountForm(a) } }),
          h('button', { class: 'tool-btn', type: 'button', text: 'Remove…', on: { click: () => removeAccount(a) } })))))))
    : h('p', { class: 'muted', text: state.demo ? 'This is demo data; accounts cannot be changed here.' : 'No accounts are set up yet.' });
  $('#tab-accounts').replaceChildren(
    h('h3', { text: 'Accounts' }), h('p', { class: 'sub', text: 'Mail, calendar and contacts for each address you use.' }), body,
    h('div', { class: 'adv-actions' }, h('button', { class: 'tool-btn primary', type: 'button', text: 'Add account…', disabled: state.demo, on: { click: () => openAccountForm(null) } })));
}

function renderAppearanceTab() {
  const themeCards = state.themes.map((t) => h('button', {
    class: 'theme-card', type: 'button', 'aria-pressed': String(t.id === state.theme),
    on: { click: async () => { await setTheme(t.id); renderAppearanceTab(); } },
  }, h('div', { class: 'sw' }, ['background', 'surface', 'selection', 'accent', 'text'].map((k) => h('i', { style: { background: (t.colors && t.colors[k]) || 'transparent' } }))),
  h('div', { text: t.name })));
  const layoutBtns = layouts.map(([id, label]) => h('button', {
    class: 'tool-btn', type: 'button', text: label, 'aria-pressed': String(currentLayout() === id),
    on: { click: () => { setLayout(id); renderAppearanceTab(); } },
  }));
  $('#tab-appearance').replaceChildren(
    h('h3', { text: 'Appearance' }), h('p', { class: 'sub', text: 'Colors apply at once. You can add your own themes as small JSON files (see Help).' }),
    h('div', { class: 'group' }, h('h4', { text: 'Color theme' }), h('div', { class: 'themes' }, themeCards)),
    h('div', { class: 'group' }, h('h4', { text: 'Mail layout' }), h('div', { class: 'layout-opts' }, layoutBtns)),
    h('div', { class: 'group' }, h('h4', { text: 'Message list columns' }),
      h('p', { class: 'muted', text: 'Use the ⋮ button at the end of the list header to add or remove columns. Drag a header to move it, drag it out of the header to remove it, drag its edge to resize.' }),
      h('button', { class: 'tool-btn', type: 'button', text: 'Reset columns to default', on: { click: () => { resetColumns(); setStatus('Columns reset.'); } } })));
}

const SYNC_CHOICES = [['0', 'Never (only when I press F5)'], ['5', 'Every 5 minutes'], ['10', 'Every 10 minutes'], ['15', 'Every 15 minutes'], ['30', 'Every 30 minutes'], ['60', 'Every hour']];

function renderMailTab() {
  const select = (id, choices, current, onChange) => {
    const sel = h('select', { id }, choices.map(([v, l]) => h('option', { value: v, text: l })));
    sel.value = current;
    sel.addEventListener('change', () => onChange(sel.value));
    return sel;
  };
  $('#tab-mail').replaceChildren(
    h('h3', { text: 'Mail' }), h('p', { class: 'sub', text: 'These settings are kept on this computer.' }),
    h('div', { class: 'group' },
      h('div', { class: 'set-row' }, h('span', { text: 'Check for new mail' }), select('set-sync', SYNC_CHOICES, store.get('autoSyncMin', '15'), (v) => store.set('autoSyncMin', v))),
      h('div', { class: 'set-row' }, h('span', { text: 'Mark a message as read when I open it' }),
        select('set-markread', [['1', 'Yes'], ['0', 'No']], store.get('markRead', '1'), (v) => store.set('markRead', v)))));
}

function renderAboutTab() {
  const v = state.info || {};
  $('#tab-about').replaceChildren(
    h('h3', { text: 'About and data' }), h('p', { class: 'sub', text: 'Your mail, calendar and contacts are plain files that belong to you.' }),
    h('dl', { class: 'kv' },
      h('dt', { text: 'Version' }), h('dd', { text: v.version || '' }),
      h('dt', { text: 'Copyright' }), h('dd', { text: v.copyright || '' }),
      h('dt', { text: 'License' }), h('dd', { text: v.license || '' }),
      h('dt', { text: 'Website' }), h('dd', {}, h('a', { href: v.url || '#', target: '_blank', rel: 'noopener noreferrer', text: (v.url || '').replace(/^https?:\/\//, '') })),
      h('dt', { text: 'Data folder' }), h('dd', { text: state.dataDir || '' }),
      h('dt', { text: 'Waiting to sync' }), h('dd', { text: state.pending ? `${state.pending} change${state.pending === 1 ? '' : 's'}` : 'nothing' })),
    h('p', { class: 'muted small', text: 'Each account has its own folder there: email (mbox files), addressbook (.vcf) and calendar (.ics). The search index (index.db) can be rebuilt at any time.' }),
    h('div', { class: 'adv-actions' }, h('button', { class: 'tool-btn', type: 'button', text: 'Help', on: { click: () => $('#dlg-help').showModal() } })));
}

/* ---------- add / edit account ---------- */
const accf = {
  editing: null, busy: false,
  val: (id) => $('#accf-' + id).value.trim(),
  num: (id) => parseInt($('#accf-' + id).value, 10) || 0,
  set: (id, v) => { $('#accf-' + id).value = v ?? ''; },
};

function openAccountForm(acct) {
  accf.editing = acct;
  accf.busy = false;
  $('#accf-title').textContent = acct ? (acct.blocked ? `Fix the password for “${acct.name}”` : `Edit “${acct.name}”`) : 'Add your mail account';
  $('#accf-intro').hidden = !!acct;
  accf.set('display', acct?.displayName); accf.set('email', acct?.email); accf.set('pass', '');
  accf.set('name', acct?.name); accf.set('user', acct && acct.username !== acct.email ? acct.username : '');
  accf.set('host', acct?.host); accf.set('port', acct?.port || ''); accf.set('smtphost', acct?.smtpHost);
  accf.set('smtpport', acct?.smtpPort || ''); accf.set('dav', acct?.davUrl);
  $('#accf-name').readOnly = !!acct;
  $('#accf-adv').open = !!acct;
  $('#accf-save').textContent = acct ? 'Save' : 'Add account';
  $('#accf-pass').type = 'password';
  $('#accf-show').textContent = 'Show';
  $('#accf-show').setAttribute('aria-pressed', 'false');
  $('#accf-pass').placeholder = acct ? (acct.blocked ? 'enter the new password' : 'leave empty to keep the saved password') : '';
  $('#accf-note').textContent = acct?.blocked
    ? 'The server rejected this account’s password, so lumanet stopped trying to avoid locking it. Enter the correct password.'
    : 'Your password is kept in your system keyring, never in a file. lumanet only tries a login once; a rejected password is never tried twice.';
  setBusy(false);
  $('#accf-result').replaceChildren();
  $('#dlg-account-form').showModal();
  (acct ? $('#accf-pass') : $('#accf-display')).focus();
}

function accountPayload() {
  return {
    name: accf.val('name'), displayName: accf.val('display'), email: accf.val('email'), username: accf.val('user'), password: $('#accf-pass').value,
    host: accf.val('host'), port: accf.num('port'), smtpHost: accf.val('smtphost'), smtpPort: accf.num('smtpport'),
    davUrl: accf.val('dav'), edit: !!accf.editing,
  };
}

function formResult(ok, text) {
  $('#accf-result').replaceChildren(h('div', { class: ok ? 'ok' : 'bad', text: (ok ? '✓ ' : '✗ ') + text }));
}
function formProgress(text) { $('#accf-result').replaceChildren(h('div', { class: 'muted', text: '… ' + text })); }

function setBusy(on) {
  accf.busy = on;
  for (const id of ['save', 'test', 'cancel', 'show']) $('#accf-' + id).disabled = on;
}

function suggestName(email) {
  let base = email.split('@')[0].toLowerCase().replace(/[^a-z0-9._-]+/g, '-').replace(/^[^a-z0-9]+/, '').slice(0, 36) || 'mail';
  let name = base, n = 2;
  while (state.accounts.some((a) => a.name === name)) name = `${base}-${n++}`;
  return name;
}

async function discoverServers(email) {
  formProgress('Looking up your mail servers…');
  const r = await api.post('/api/accounts/discover', { email });
  if (!r.found) return { error: r.error };
  const x = r.result;
  accf.set('host', x.imapHost); accf.set('port', x.imapPort);
  if (x.smtpVerified) { accf.set('smtphost', x.smtpHost); accf.set('smtpport', x.smtpPort); }
  if (x.davVerified) accf.set('dav', x.davUrl);
  return { result: x };
}

async function testAccount() {
  if (accf.busy) return;
  const p = accountPayload();
  if (!p.host) { formResult(false, 'Enter the mail server first.'); return; }
  if (!p.name) { p.name = suggestName(p.email || 'mail'); accf.set('name', p.name); }
  setBusy(true);
  formProgress('Checking your login (one attempt)…');
  try {
    const r = await api.post('/api/accounts/test', accountPayload());
    const lines = [r.imapOk ? ['ok', 'Mail server: login works.'] : ['bad', 'Mail server: ' + r.imap]];
    if (r.davChecked) lines.push(r.davOk ? ['ok', 'Calendar & contacts: login works.'] : ['bad', 'Calendar & contacts: ' + r.dav]);
    $('#accf-result').replaceChildren(...lines.map(([c, t]) => h('div', { class: c, text: (c === 'ok' ? '✓ ' : '✗ ') + t })));
    if (r.rejected) $('#accf-result').append(h('div', { class: 'bad small', text: 'Do not retry with the same password: repeated failures lock the account.' }));
  } catch (e) { formResult(false, e.message); }
  setBusy(false);
}

async function saveAccount() {
  if (accf.busy) return;
  let p = accountPayload();
  if (accf.editing) {
    setBusy(true);
    try {
      const r = await api.post('/api/accounts', p);
      $('#dlg-account-form').close();
      await refreshState();
      setStatus(`Account “${r.saved}” saved.`);
      if ($('#dlg-settings').open) renderSettings('accounts');
      loadMessages(false);
    } catch (e) { formResult(false, e.message); setBusy(false); }
    return;
  }

  if (!p.email || !p.password) { formResult(false, 'Enter your email address and password.'); return; }
  setBusy(true);
  try {
    if (!p.host) {
      const d = await discoverServers(p.email);
      if (d.error) {
        $('#accf-adv').open = true;
        formResult(false, d.error);
        setBusy(false);
        return;
      }
      p = accountPayload();
    }
    if (!p.name) { p.name = suggestName(p.email); accf.set('name', p.name); p.name = accf.val('name'); }

    formProgress('Checking your login (one attempt)…');
    const t = await api.post('/api/accounts/test', p);
    if (t.rejected || !t.imapOk) {
      $('#accf-adv').open = !t.rejected;
      formResult(false, t.imap || t.dav || 'The login was not accepted.');
      if (t.rejected) $('#accf-result').append(h('div', { class: 'bad small', text: 'Check the password, then try again with the corrected one. The same wrong password is never sent twice.' }));
      setBusy(false);
      return;
    }

    formProgress('Saving…');
    const saved = await api.post('/api/accounts', p);
    $('#dlg-account-form').close();
    if ($('#dlg-settings').open) $('#dlg-settings').close();
    await refreshState();
    const note = t.davChecked && !t.davOk ? ' Calendar and contacts could not be reached yet.' : '';
    setStatus(`Account “${saved.saved}” added. Downloading your mail; the first time can take a while.${note}`);
    try { await api.post('/api/sync?account=' + encodeURIComponent(saved.saved)); pollJob(); } catch (e) { setStatus(e.message, true); }
  } catch (e) {
    formResult(false, e.message);
    setBusy(false);
  }
}

async function removeAccount(a) {
  const ok = await askConfirm(`Remove “${a.name}”?`,
    'The account and its saved password are removed from lumanet. Your downloaded mail, calendar and contacts stay as files on disk, so nothing is lost.', 'Remove');
  if (!ok) return;
  try {
    await api.post(`/api/accounts/${encodeURIComponent(a.name)}/remove`);
    if (state.sel.account === a.name) state.sel = { kind: 'all' };
    await refreshState();
    renderSettings('accounts');
    loadMessages(false);
  } catch (e) { setStatus(e.message, true); }
}

$('#accf-test').addEventListener('click', testAccount);
$('#accf-save').addEventListener('click', saveAccount);
$('#accf-cancel').addEventListener('click', () => { if (!accf.busy) $('#dlg-account-form').close(); });
$('#accf-show').addEventListener('click', () => {
  const pw = $('#accf-pass'), show = pw.type === 'password';
  pw.type = show ? 'text' : 'password';
  $('#accf-show').textContent = show ? 'Hide' : 'Show';
  $('#accf-show').setAttribute('aria-pressed', String(show));
});
$('#acc-form').addEventListener('keydown', (e) => {
  if (e.key === 'Enter' && e.target.tagName === 'INPUT') { e.preventDefault(); saveAccount(); }
});

/* ---------- automatic mail check ---------- */
let lastSyncAt = Date.now();
setInterval(async () => {
  const minutes = Number(store.get('autoSyncMin', '15'));
  if (!minutes || state.demo || state.syncing || !state.accounts.some((a) => !a.blocked)) return;
  if (Date.now() - lastSyncAt < minutes * 60000) return;
  lastSyncAt = Date.now();
  try { await api.post('/api/sync'); pollJob(); } catch { /* busy or offline: try again next time */ }
}, 30000);

/* ---------- splitters ---------- */
function makeSplitter(el, onDrag) {
  el.addEventListener('pointerdown', (e) => {
    if (el.classList.contains('static')) return;
    e.preventDefault();
    el.setPointerCapture(e.pointerId);
    const move = (ev) => onDrag(ev);
    const up = () => { el.removeEventListener('pointermove', move); el.removeEventListener('pointerup', up); };
    el.addEventListener('pointermove', move);
    el.addEventListener('pointerup', up);
  });
}
const clamp = (v, lo, hi) => Math.max(lo, Math.min(hi, v));
makeSplitter($('#split-folders'), (e) => {
  const panes = $('#mail-panes'), w = clamp(e.clientX - panes.getBoundingClientRect().left, 150, 520);
  panes.style.setProperty('--folder-w', w + 'px');
  store.set('folderW', w);
});
makeSplitter($('#split-list'), (e) => {
  const reading = $('#reading'), r = reading.getBoundingClientRect(), panes = $('#mail-panes');
  if (currentLayout() === 'wide') {
    const w = clamp(e.clientX - r.left, 220, r.width - 260);
    panes.style.setProperty('--list-w', w + 'px'); store.set('listW', w);
  } else {
    const hgt = clamp(e.clientY - r.top, 90, r.height - 120);
    panes.style.setProperty('--list-h', hgt + 'px'); store.set('listH', hgt);
  }
});

/* ---------- global shortcuts ---------- */
document.addEventListener('keydown', (e) => {
  if (e.defaultPrevented) return;
  const mod = e.ctrlKey || e.metaKey;
  if (e.key === 'F5') { e.preventDefault(); syncAll(); }
  else if (e.key === 'F1') { e.preventDefault(); $('#dlg-help').showModal(); }
  else if (mod && e.key === ',') { e.preventDefault(); openSettings('accounts'); }
  else if (mod && e.key.toLowerCase() === 'p') { e.preventDefault(); printCurrent(); }
  else if (mod && e.key.toLowerCase() === 'f') { e.preventDefault(); focusSearch(); }
  else if (e.altKey && ['Digit1', 'Digit2', 'Digit3'].includes(e.code)) {
    e.preventDefault(); setView(['mail', 'calendar', 'contacts'][Number(e.code.slice(-1)) - 1]);
  } else if (e.key === 'Escape') {
    if (openMenu) { closeMenu(true); return; }
    if (document.activeElement === $('#mail-search')) clearSearch();
  }
});

/* ---------- init ---------- */
async function init() {
  buildMenubar($('#menubar'), menusLeft, false);
  buildMenubar($('#menubar-right'), [menuHelp], true);
  $$('.space-btn').forEach((b) => b.addEventListener('click', () => setView(b.dataset.view)));

  try {
    await refreshState(); // also loads the saved preferences
    setStatus('Ready');
  } catch (e) {
    setStatus(e.message, true);
  }

  const panes = $('#mail-panes');
  panes.dataset.layout = store.get('layout', 'classic');
  for (const [key, prop] of [['folderW', '--folder-w'], ['listW', '--list-w'], ['listH', '--list-h']]) {
    const v = store.get(key, '');
    if (v) panes.style.setProperty(prop, v + 'px');
  }
  state.cal.mode = store.get('calMode', 'month');
  loadColumnPrefs();
  renderHeader();
  setView(store.get('view', 'mail'));
  showPlaceholder();
  await loadMessages(false);
  // check for mail once when the app opens (unless the user turned automatic checking off)
  if (!state.demo && store.get('autoSyncMin', '15') !== '0' && state.accounts.some((a) => !a.blocked)) {
    try { await api.post('/api/sync'); pollJob(); } catch { /* a job is already running */ }
  }
}

init();

// Tell the program that this window is alive; it quits when no window has said so for a while.
setInterval(() => { fetch('/api/ping', { credentials: 'same-origin' }).catch(() => {}); }, 15000);
fetch('/api/ping', { credentials: 'same-origin' }).catch(() => {});


/* ---------- import contacts ---------- */
async function openImport() {
  $('#imp-result').replaceChildren();
  $('#imp-file').value = '';
  $('#imp-go').disabled = false;
  const box = $('#imp-tb');
  box.textContent = 'Looking…';
  $('#dlg-import').showModal();
  try {
    const r = await api.get('/api/contacts/sources');
    if (!r.sources.length) { box.textContent = 'No Thunderbird address book was found on this computer.'; return; }
    box.replaceChildren(...r.sources.map((s, i) => h('label', { class: 'imp-src' },
      h('input', { type: 'checkbox', 'data-path': s.path, checked: true }), ` ${s.label} (${s.count} contact${s.count === 1 ? '' : 's'})`, h('div', { class: 'muted small', text: s.path }))));
  } catch (e) { box.textContent = e.message; }
}

async function runImport() {
  const paths = $$('#imp-tb input[type=checkbox]:checked').map((c) => c.dataset.path);
  const file = $('#imp-file').files[0];
  if (!paths.length && !file) { $('#imp-result').replaceChildren(h('div', { class: 'bad', text: '✗ Choose a Thunderbird address book or a .vcf file.' })); return; }
  $('#imp-go').disabled = true;
  $('#imp-result').replaceChildren(h('div', { class: 'muted', text: '… Importing, this can take a minute.' }));
  const lines = [];
  try {
    const call = async (body) => (await api.post('/api/contacts/import', body)).result;
    const total = { added: 0, skipped: 0, bad: 0, failed: [] };
    const add = (r) => { total.added += r.added; total.skipped += r.skipped; total.bad += r.bad; total.failed.push(...(r.failed || [])); };
    if (paths.length) add(await call({ source: 'thunderbird', paths }));
    if (file) add(await call({ source: 'file', vcf: await file.text() }));
    lines.push(h('div', { class: 'ok', text: `✓ Added ${total.added} contact${total.added === 1 ? '' : 's'}. ${total.skipped} already existed${total.bad ? `, ${total.bad} could not be used` : ''}.` }));
    if (total.failed.length) lines.push(h('div', { class: 'bad', text: `✗ ${total.failed.length} were refused by the server: ${total.failed[0]}` }));
    await refreshState();
    loadContacts();
  } catch (e) { lines.push(h('div', { class: 'bad', text: '✗ ' + e.message })); }
  $('#imp-result').replaceChildren(...lines);
  $('#imp-go').disabled = false;
}
$('#btn-import').addEventListener('click', openImport);
$('#imp-go').addEventListener('click', runImport);


/* ---------- printing ---------- */
// The page prints only #print-area (see @media print in app.css); the application itself never appears on paper.
function printArea() {
  let a = $('#print-area');
  if (!a) { a = h('div', { id: 'print-area' }); document.body.append(a); }
  return a;
}

function printHeader(title, sub) {
  return h('div', { class: 'pr-top' }, h('div', { class: 'pr-app', text: `lumanet  ·  ${new Date().toLocaleString()}` }), title ? h('h1', { text: title }) : null, sub ? h('div', { class: 'pr-sub', text: sub }) : null);
}

function runPrint(area) {
  const done = () => { area.replaceChildren(); window.removeEventListener('afterprint', done); };
  window.addEventListener('afterprint', done);
  window.print();
}

async function printCurrent() {
  const area = printArea();
  area.replaceChildren();
  if (state.view === 'mail') return printMail(area);
  if (state.view === 'calendar') return printCalendar(area);
  return printContact(area);
}

async function printMail(area) {
  const msg = state.mail.sel.size === 1 ? state.mail.shown : null;
  if (!msg) { // nothing open: print the list that is on the screen
    const items = state.mail.items;
    if (!items.length) { setStatus('There is nothing to print.', true); return; }
    area.append(printHeader('Message list', `${items.length} message${items.length === 1 ? '' : 's'}`),
      h('table', { class: 'pr-table' }, h('thead', {}, h('tr', {}, state.columns.filter((c) => !COLUMNS[c.id].icon || c.id === 'attach').map((c) => h('th', { text: COLUMNS[c.id].icon ? '📎' : COLUMNS[c.id].label })))),
        h('tbody', {}, items.map((it) => h('tr', {}, state.columns.filter((c) => !COLUMNS[c.id].icon || c.id === 'attach').map((c) => h('td', { text: cellText(it, c.id) })))))));
    runPrint(area);
    return;
  }
  const meta = [['From', msg.from], ['To', msg.to], msg.cc ? ['Cc', msg.cc] : null, ['Date', msg.date ? new Date(msg.date).toLocaleString([], { dateStyle: 'full', timeStyle: 'short' }) : ''],
    msg.attachments.length ? ['Attachments', msg.attachments.map((a) => a.name).join(', ')] : null].filter(Boolean);
  area.append(printHeader(msg.subject || '(no subject)'),
    h('dl', { class: 'pr-meta' }, meta.flatMap(([k, v]) => [h('dt', { text: k }), h('dd', { text: v })])));
  if (msg.frame) {
    // Message HTML is shown in a script-less sandbox; it is sized to its content so that it prints in full.
    const fr = h('iframe', { class: 'pr-frame', sandbox: 'allow-same-origin', referrerpolicy: 'no-referrer', title: 'Message content' });
    area.append(fr);
    // The print area is hidden on screen, which makes every height 0. Measure it off-screen at a width
    // narrower than any paper, so the frame is never shorter than the content when it prints wider.
    area.classList.add('measuring');
    await new Promise((res) => { fr.addEventListener('load', res, { once: true }); fr.srcdoc = msg.frame; });
    const d = fr.contentDocument;
    if (d) { d.documentElement.style.background = '#fff'; fr.style.height = Math.max(d.documentElement.scrollHeight, d.body ? d.body.scrollHeight : 0) + 24 + 'px'; }
    area.classList.remove('measuring');
  } else {
    area.append(h('pre', { class: 'pr-text', text: msg.text }));
  }
  runPrint(area);
}

function printCalendar(area) {
  const body = $('#cal-body');
  if (!body.firstChild) { setStatus('There is nothing to print.', true); return; }
  area.append(printHeader($('#cal-title').textContent, 'Calendar'));
  const copy = body.firstChild.cloneNode(true);
  copy.classList.add('pr-cal');
  area.append(copy);
  runPrint(area);
}

function printContact(area) {
  const card = $('#contact-pane .card');
  if (!card) {
    const items = state.contacts.items;
    if (!items.length) { setStatus('There is nothing to print.', true); return; }
    area.append(printHeader('Address book', `${items.length} contact${items.length === 1 ? '' : 's'}`),
      h('table', { class: 'pr-table' }, h('thead', {}, h('tr', {}, ['Name', 'Company', 'Email', 'Phone'].map((t) => h('th', { text: t })))),
        h('tbody', {}, items.map((c) => h('tr', {}, h('td', { text: c.name }), h('td', { text: c.org }), h('td', { text: c.emails.join(', ') }), h('td', { text: c.phones.join(', ') }))))));
  } else {
    area.append(printHeader('', 'Contact'), card.cloneNode(true));
  }
  runPrint(area);
}


/* ---------- events: new, edit, delete ---------- */
const evx = { current: null, busy: false };
const pad2 = (n) => String(n).padStart(2, '0');
const hm = (d) => `${pad2(d.getHours())}:${pad2(d.getMinutes())}`;

function writableCalendars() { return state.calendars.filter((c) => !(state.accounts.find((a) => a.name === c.account) || {}).blocked); }

function openEvent(ev, day) {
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
    const base = day || startOfDay(new Date()), now = new Date();
    s = new Date(base.getFullYear(), base.getMonth(), base.getDate(), day ? 9 : Math.min(23, now.getHours() + 1), 0);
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
    const s = new Date(`${$('#ev-sd').value}T${$('#ev-st').value}`), e = new Date(`${$('#ev-ed').value}T${$('#ev-et').value}`);
    if (isNaN(s) || isNaN(e)) { evError('Choose the date and time.'); return; }
    if (e <= s) { evError('The event must end after it starts.'); return; }
    body.start = s.toISOString(); body.end = e.toISOString();
  }
  if (evx.current) {
    body.href = evx.current.href;
    body.occurrenceStart = allDay ? ymd(evx.current.s) : evx.current.s.toISOString();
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

/* ---------- contacts: new, edit, delete ---------- */
const ctx_ = { current: null, busy: false };
function setCtBusy(on) { ctx_.busy = on; for (const id of ['save', 'delete', 'cancel']) $('#ct-' + id).disabled = on; }
function ctError(text) { $('#ct-result').replaceChildren(h('div', { class: 'bad', text: '✗ ' + text })); }

function openContact(c) {
  if (state.demo) { setStatus('Demo data: contacts cannot be changed.', true); return; }
  if (!c && !state.accounts.some((a) => a.dav && !a.blocked)) { setStatus('Add an account with a calendar and contacts server first (Settings → Accounts).', true); return; }
  ctx_.current = c; ctx_.busy = false;
  $('#ct-h').textContent = c ? 'Edit contact' : 'New contact';
  $('#ct-name').value = c ? c.name : ''; $('#ct-org').value = c ? c.org : ''; $('#ct-job').value = c ? c.title : '';
  $('#ct-emails').value = c ? c.emails.map((x) => x.value).join('\n') : '';
  $('#ct-phones').value = c ? c.phones.map((x) => x.value).join('\n') : '';
  $('#ct-note').value = c ? c.note : '';
  $('#ct-delete').hidden = !c;
  $('#ct-result').replaceChildren();
  setCtBusy(false);
  $('#dlg-contact').showModal();
  $('#ct-name').focus();
}
const lines = (v) => v.split(/\r?\n/).map((x) => x.trim()).filter(Boolean);

async function saveContact() {
  if (ctx_.busy) return;
  const body = { name: $('#ct-name').value.trim(), org: $('#ct-org').value.trim(), title: $('#ct-job').value.trim(), note: $('#ct-note').value.trim(),
    emails: lines($('#ct-emails').value), phones: lines($('#ct-phones').value) };
  if (!body.name && !body.emails.length) { ctError('Enter a name or an email address.'); return; }
  if (ctx_.current) body.id = ctx_.current.id;
  else {
    const b = state.contacts.book, acct = (b && b.account) || (state.accounts.find((a) => a.dav && !a.blocked) || {}).name;
    body.account = acct; if (b) body.book = b.href;
  }
  setCtBusy(true);
  $('#ct-result').replaceChildren(h('div', { class: 'muted', text: '… Saving to the server' }));
  try {
    await api.post('/api/contacts/save', body);
    setCtBusy(false);
    $('#dlg-contact').close();
    await refreshState();
    await loadContacts();
    if (ctx_.current) selectContact(ctx_.current.id);
    setStatus('Contact saved.');
  } catch (e) { ctError(e.message); setCtBusy(false); }
}

async function deleteContact(c) {
  c = c || ctx_.current;
  if (!c || ctx_.busy) return;
  if (!(await askConfirm(`Delete “${c.name || 'this contact'}”?`, 'It is removed from your address book on the server.', 'Delete'))) return;
  try {
    await api.post(`/api/contacts/${c.id}/delete`);
    if ($('#dlg-contact').open) $('#dlg-contact').close();
    state.contacts.selected = null;
    $('#contact-pane').replaceChildren();
    await refreshState();
    await loadContacts();
    setStatus('Contact deleted.');
  } catch (e) { setStatus(e.message, true); }
}
$('#btn-newcontact').addEventListener('click', () => openContact(null));
$('#ct-save').addEventListener('click', saveContact);
$('#ct-delete').addEventListener('click', () => deleteContact());
$('#ct-cancel').addEventListener('click', () => { if (!ctx_.busy) $('#dlg-contact').close(); });


/* ---------- signatures ---------- */
const sigx = { account: null, list: [], def: '' };

function renderSignaturesTab() {
  const box = $('#tab-signatures');
  const accts = state.accounts;
  if (!accts.length) { box.replaceChildren(h('h3', { text: 'Signatures' }), h('p', { class: 'muted', text: 'Add an account first.' })); return; }
  if (!sigx.account || !accts.some((a) => a.name === sigx.account)) sigx.account = accts[0].name;
  const a = accts.find((x) => x.name === sigx.account);
  sigx.list = a.signatures.map((s) => ({ ...s }));
  sigx.def = a.defaultSignature || '';
  const sel = h('select', { id: 'sig-account' }, accts.map((x) => h('option', { value: x.name, text: x.email })));
  sel.value = sigx.account;
  sel.addEventListener('change', () => { sigx.account = sel.value; renderSignaturesTab(); });
  drawSignatures(sel);
}

function drawSignatures(sel) {
  const box = $('#tab-signatures');
  const cards = sigx.list.map((s, i) => h('div', { class: 'sig-card' },
    h('div', { class: 'sig-head' },
      h('input', { class: 'sig-name', value: s.name, placeholder: 'Name, e.g. Formal', maxlength: '60', 'aria-label': 'Signature name',
        on: { input: (e) => { if (sigx.def === s.name) sigx.def = e.target.value; s.name = e.target.value; } } }),
      h('label', { class: 'def' }, h('input', { type: 'radio', name: 'sig-default', checked: sigx.def === s.name && s.name !== '',
        on: { change: () => { sigx.def = s.name; } } }), ' Use for new messages'),
      h('button', { class: 'tool-btn danger', type: 'button', text: 'Remove', on: { click: () => { if (sigx.def === s.name) sigx.def = ''; sigx.list.splice(i, 1); drawSignatures(sel); } } })),
    h('textarea', { rows: '6', 'aria-label': 'Signature text', placeholder: 'Your name\nTitle, company\nPhone  ·  website', on: { input: (e) => { s.text = e.target.value; } } }, s.text)));
  box.replaceChildren(
    h('h3', { text: 'Signatures' }),
    h('p', { class: 'sub', text: 'Added at the end of your messages. You can have several per account and pick one when you write. Plain text.' }),
    h('div', { class: 'set-row' }, h('span', { text: 'Account' }), sel),
    h('div', { style: { 'margin-top': '14px' } }, cards.length ? cards : h('p', { class: 'muted', text: 'No signatures yet.' })),
    h('div', { class: 'adv-actions' },
      h('button', { class: 'tool-btn', type: 'button', text: 'Add signature', disabled: state.demo || sigx.list.length >= 20, on: { click: () => { sigx.list.push({ name: sigx.list.length ? `Signature ${sigx.list.length + 1}` : 'Default', text: '' }); if (!sigx.def) sigx.def = sigx.list[sigx.list.length - 1].name; drawSignatures(sel); } } }),
      h('button', { class: 'tool-btn primary', type: 'button', text: 'Save', disabled: state.demo, on: { click: saveSignatures } }),
      h('span', { id: 'sig-result', role: 'status' })));
}

async function saveSignatures() {
  const out = $('#sig-result');
  try {
    await api.post('/api/accounts/signatures', { account: sigx.account, signatures: sigx.list, default: sigx.def });
    await refreshState();
    out.replaceChildren(h('span', { class: 'ok', text: '  ✓ Saved' }));
  } catch (e) { out.replaceChildren(h('span', { class: 'bad', text: '  ✗ ' + e.message })); }
}

/* signature in the composer */
function sigsOf(accountName) { return (state.accounts.find((a) => a.name === accountName) || {}).signatures || []; }
function sigBlock(text) { return text ? `\n-- \n${text}\n` : ''; }

// Put the chosen signature at the end of the message, replacing the one this code added before.
function applySignature(name) {
  const body = $('#comp-body');
  let v = body.value;
  if (comp.sigBlock && v.endsWith(comp.sigBlock)) v = v.slice(0, v.length - comp.sigBlock.length);
  const sig = sigsOf($('#comp-from').value).find((s) => s.name === name);
  comp.sigBlock = sig && sig.text ? sigBlock(sig.text) : '';
  body.value = comp.sigBlock ? v.replace(/\s+$/, '') + '\n' + comp.sigBlock : v;
  comp.sigName = sig ? sig.name : '';
}

function fillSignatureChoices(selectDefault) {
  const sel = $('#comp-sig'), list = sigsOf($('#comp-from').value);
  sel.replaceChildren(h('option', { value: '', text: 'None' }), ...list.map((s) => h('option', { value: s.name, text: s.name })));
  const acct = state.accounts.find((a) => a.name === $('#comp-from').value) || {};
  sel.value = selectDefault && list.some((s) => s.name === acct.defaultSignature) ? acct.defaultSignature : '';
  $('#comp-sig').closest('.form-grid').querySelector('label[for=comp-sig]').hidden = list.length === 0;
  sel.hidden = list.length === 0;
}
$('#comp-sig').addEventListener('change', () => { applySignature($('#comp-sig').value); comp.dirty = true; });
$('#comp-from').addEventListener('change', () => {
  const untouched = !comp.sigBlock || $('#comp-body').value.endsWith(comp.sigBlock);
  fillSignatureChoices(untouched);
  if (untouched) applySignature($('#comp-sig').value);
});
