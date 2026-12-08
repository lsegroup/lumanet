// SPDX-License-Identifier: Apache-2.0
'use strict';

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
