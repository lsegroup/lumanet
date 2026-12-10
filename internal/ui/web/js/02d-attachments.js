// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- attachments of a received message: open or save ---------- */
async function attachmentOpen(id, i, att) {
  try { await api.post(`/api/messages/${id}/attachments/${i}/open`, {}); setStatus(`Opening ${att.name}…`); } catch (e) { setStatus(e.message, true); }
}

async function attachmentSave(id, i, att) {
  try {
    const r = await api.post(`/api/messages/${id}/attachments/${i}/save`, {});
    setStatus(`Saved ${r.name} in ${r.folder}`);
  } catch (e) { setStatus(e.message, true); }
}

async function attachmentSaveAll(id, list) {
  let n = 0, folder = '';
  for (let i = 0; i < list.length; i++) {
    try { const r = await api.post(`/api/messages/${id}/attachments/${i}/save`, {}); n++; folder = r.folder; } catch (e) { setStatus(e.message, true); return; }
  }
  setStatus(`Saved ${n} file${n === 1 ? '' : 's'} in ${folder}`);
}

function attachmentMenu(id, i, list, x, y) {
  const att = list[i];
  const msg = state.mail.shown;
  // A calendar file is handled by lumanet itself: it goes into one of its calendars, it is not handed to another program.
  const isEvent = att.invite !== undefined && msg && msg.id === id;
  popupMenu([
    isEvent ? { label: 'Add to calendar…', run: () => inviteRespond(msg, att.invite, 'add', { x, y }) }
      : { label: `Open ${att.name}`, run: () => attachmentOpen(id, i, att) },
    { label: 'Save to Downloads', run: () => attachmentSave(id, i, att) },
    ...(list.length > 1 ? ['-', { label: `Save all ${list.length} attachments to Downloads`, run: () => attachmentSaveAll(id, list) }] : []),
  ], x, y);
}

function attachmentChips(id, list) {
  if (!list || !list.length) return null;
  return h('div', { class: 'chips' }, list.map((a, i) => h('button', {
    class: 'chip attach', type: 'button', title: `${a.name}: click to open or save`, text: `📎 ${a.name} (${fmtSize(a.size)})`,
    on: {
      click: (e) => { e.stopPropagation(); const r = e.currentTarget.getBoundingClientRect(); attachmentMenu(id, i, list, r.left, r.bottom + 2); },
      contextmenu: (e) => { e.preventDefault(); e.stopPropagation(); attachmentMenu(id, i, list, e.clientX, e.clientY); },
    },
  })));
}
