// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- reader window (/?reader=ID) and the channel between windows ---------- */
const lumaChannel = new BroadcastChannel('lumanet');
const announce = (msg) => { if (READER_ID) lumaChannel.postMessage(msg); };

// The reader window has no status bar: messages go to a bar at the top of the message.
function readerNote(text, isError) {
  const pane = $('#reader-pane');
  $('.reader-note', pane)?.remove();
  pane.prepend(h('div', { class: 'notice reader-note', role: 'status', style: isError ? { 'border-left-color': 'var(--lm-danger)' } : {}, text }));
}

async function initReaderWindow() {
  document.body.classList.add('reader-window');
  try { await refreshState(); } catch (e) { readerNote(e.message, true); }
  const m = state.mail;
  m.items = [{ id: READER_ID, account: '', folder: '', unread: false, flagged: false }];
  m.sel = new Set([READER_ID]); m.selected = READER_ID; m.anchor = READER_ID;
  $('#reader-pane').replaceChildren(h('div', { class: 'empty' }, h('div', { text: 'Loading…' })));
  $('#dlg-reader').showModal();
  await showMessage(READER_ID);
}

// Reply and Forward are written in the main window, so the reader can stay on the other screen.
async function askMainToReply(mode) {
  const c = state.mail.current;
  if (!c) return;
  lumaChannel.postMessage({ type: 'reply', id: c.id, mode });
  api.post('/api/window/focus', {}).catch(() => {});
  readerNote('The reply is opening in the main window.');
}

// ---- what the main window does when a reader window changes something ----
function applyRemoteMove(ids) {
  const m = state.mail, drop = new Set(ids);
  m.items = m.items.filter((x) => !drop.has(x.id));
  for (const id of drop) m.sel.delete(id);
  if (m.selected !== null && drop.has(m.selected)) { m.selected = null; m.current = null; m.anchor = null; showPlaceholder(); }
  renderList();
  updateStatusRight();
  refreshState();
}

function applyRemoteFlags(d) {
  const it = state.mail.items.find((x) => x.id === d.id);
  if (it) { it.unread = d.unread; it.flagged = d.flagged; renderList(); }
  const cur = state.mail.current;
  if (cur && cur.id === d.id) {
    cur.unread = d.unread; cur.flagged = d.flagged;
    const star = $('#btn-star');
    if (star) { star.textContent = d.flagged ? '★ Starred' : '☆ Star'; star.classList.toggle('on', d.flagged); }
  }
}

async function onChannel(d) {
  switch (d && d.type) {
    case 'changed':
      if (d.action === 'purge') { refreshState(); loadMessages(false); }
      else if (['trash', 'archive', 'junk', 'move'].includes(d.action)) applyRemoteMove(d.ids);
      else { refreshState(); for (const id of d.ids) { const it = state.mail.items.find((x) => x.id === id); if (it) applyRemoteFlags({ id, unread: d.action === 'unread' ? true : d.action === 'read' ? false : it.unread, flagged: d.action === 'star' ? true : d.action === 'unstar' ? false : it.flagged }); } }
      break;
    case 'flags': applyRemoteFlags(d); break;
    case 'prefs': { const s = await api.get('/api/state'); store.prefs = { ...(s.prefs || {}) }; break; }
    case 'reply':
      if ($('#dlg-compose').open) { lumaChannel.postMessage({ type: 'reply-result', error: 'Finish or discard the message in the main window first, then press Reply again.' }); break; }
      try { openCompose(await api.get(`/api/messages/${d.id}/reply?mode=${d.mode}`)); lumaChannel.postMessage({ type: 'reply-result' }); } catch (e) { lumaChannel.postMessage({ type: 'reply-result', error: e.message }); }
      break;
    case 'reply-result': if (d.error) readerNote(d.error, true); break; // only the window that asked has a reader note to show
    default: break;
  }
}
lumaChannel.onmessage = (e) => { const d = e.data || {}; if (READER_ID ? d.type === 'reply-result' : d.type !== 'reply-result') onChannel(d); };
