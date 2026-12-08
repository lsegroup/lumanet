// SPDX-License-Identifier: Apache-2.0
'use strict';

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
