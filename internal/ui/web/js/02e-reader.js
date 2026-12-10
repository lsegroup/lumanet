// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- full-window reader: double click or Enter on a message ---------- */
const readerOpen = () => $('#dlg-reader').open;

// The message opens in a window of its own, so it can be moved to another screen. Opening the same message again
// brings that window back (the window name is the message). If the system refuses a new window, a full-window
// reader inside this window is used.
function openReader(id) {
  if (!state.mail.items.some((x) => x.id === id) || readerOpen() || READER_ID) return;
  let w = null;
  try { w = window.open(`/?reader=${id}`, `lumanet-reader-${id}`, 'popup=yes,width=1100,height=860'); } catch { /* blocked */ }
  if (w) { try { w.focus(); } catch { /* the window manager decides */ } return; }
  openReaderInline(id);
}

function openReaderInline(id) {
  const m = state.mail;
  $('#message-pane').replaceChildren();
  $('#reader-pane').replaceChildren(h('div', { class: 'empty' }, h('div', { text: 'Loading…' })));
  $('#dlg-reader').showModal();
  if (m.sel.size === 1 && m.sel.has(id) && m.selected === id) showMessage(id); else selectMessage(id);
}

function closeReader() {
  const d = $('#dlg-reader');
  if (d.open) d.close();
}

// Back in the list: show the selected message in the reading pane again.
$('#dlg-reader').addEventListener('close', () => {
  if (READER_ID) { window.close(); return; }
  $('#reader-pane').replaceChildren();
  if (state.mail.selected !== null) showMessage(state.mail.selected); else showPlaceholder();
});

$('#message-list').addEventListener('dblclick', (e) => {
  const row = e.target.closest('.row');
  if (!row || e.ctrlKey || e.metaKey || e.shiftKey) return;
  openReader(Number(row.dataset.id));
});

$('#message-list').addEventListener('keydown', (e) => {
  if (e.key !== 'Enter' || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey || state.mail.sel.size !== 1) return;
  e.preventDefault();
  openReader([...state.mail.sel][0]);
});
