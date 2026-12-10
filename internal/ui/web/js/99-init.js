// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- init ---------- */
async function init() {
  if (READER_ID) { await initReaderWindow(); return; }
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
  state.cal.mode = ['day', 'week', 'month', 'agenda'].includes(store.get('calMode', 'month')) ? store.get('calMode', 'month') : 'month';
  state.cal.cursor = startOfDay(calNow());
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
