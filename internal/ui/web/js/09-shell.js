// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- automatic mail check ---------- */
let lastSyncAt = Date.now();
setInterval(async () => {
  if (READER_ID) return;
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
