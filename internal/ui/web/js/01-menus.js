// SPDX-License-Identifier: Apache-2.0
'use strict';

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
      { label: 'Move to…', disabled: !n, run: () => transferSelected('move') },
      { label: 'Copy to…', disabled: !n, run: () => transferSelected('copy') },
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
    else if (openMenu.btn.classList.contains('menu-btn')) {
      const all = topButtons(), at = all.indexOf(openMenu.btn), next = all[(at + 1) % all.length];
      openTop(next, next._def, next._right); $('.menu-item:not([disabled])', openMenu.panel)?.focus();
    }
  } else if (e.key === 'ArrowLeft') {
    e.preventDefault();
    if (panel.classList.contains('sub')) { const parent = panel.parentElement; panel.remove(); parent.classList.remove('open'); parent.focus(); }
    else if (openMenu.btn.classList.contains('menu-btn')) {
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
