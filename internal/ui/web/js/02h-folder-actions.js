// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- folders: pick one (Move to / Copy to), right-click menu, Empty Trash ---------- */
// Resolves with the name of the chosen folder, or null.
function pickFolder(account, title, exclude) {
  const dlg = $('#dlg-folderpick');
  const folders = state.folders.filter((f) => f.account === account && f.name !== exclude)
    .sort((a, b) => (a.name.toUpperCase() === 'INBOX' ? -1 : b.name.toUpperCase() === 'INBOX' ? 1 : a.name.localeCompare(b.name, undefined, { sensitivity: 'base', numeric: true })));
  const acct = state.accounts.find((a) => a.name === account);
  $('#fp-title').textContent = title;
  $('#fp-account').textContent = acct ? acct.email : account;
  const input = $('#fp-filter'), list = $('#fp-list');
  input.value = '';
  let shown = folders;
  const draw = () => {
    const q = input.value.trim().toLowerCase();
    shown = folders.filter((f) => f.name.toLowerCase().includes(q));
    list.replaceChildren(...(shown.length ? shown.map((f, i) => h('button', { class: 'fp-item' + (i === 0 ? ' active' : ''), type: 'button', role: 'option', value: f.name, 'data-folder': f.name,
      on: { click: () => dlg.close('ok:' + f.name) } }, h('span', { text: f.name }), f.unread ? h('span', { class: 'badge', text: String(f.unread) }) : null))
      : [h('div', { class: 'muted', style: { padding: '8px' }, text: 'No folder matches.' })]));
  };
  draw();
  input.oninput = draw;
  input.onkeydown = (e) => {
    const items = $$('.fp-item', list), cur = items.findIndex((b) => b.classList.contains('active'));
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      const n = Math.max(0, Math.min(items.length - 1, cur + (e.key === 'ArrowDown' ? 1 : -1)));
      items.forEach((b, i) => b.classList.toggle('active', i === n));
      items[n]?.scrollIntoView({ block: 'nearest' });
    } else if (e.key === 'Enter') { e.preventDefault(); const a = items[Math.max(0, cur)]; if (a) dlg.close('ok:' + a.dataset.folder); }
  };
  return new Promise((resolve) => {
    dlg.addEventListener('close', () => resolve(dlg.returnValue.startsWith('ok:') ? dlg.returnValue.slice(3) : null), { once: true });
    dlg.returnValue = '';
    dlg.showModal();
    input.focus();
  });
}
$('#fp-cancel').addEventListener('click', () => $('#dlg-folderpick').close('cancel'));

// Move or copy the selected messages into another folder of their account.
async function transferSelected(kind) {
  const sel = selectedItems();
  if (!sel.length) return;
  const accounts = new Set(sel.map((x) => x.account));
  if (accounts.size !== 1) { setStatus('Select messages of one account to move or copy them.', true); return; }
  const folders = new Set(sel.map((x) => x.folder));
  const n = sel.length, what = n === 1 ? 'message' : `${n} messages`;
  const dest = await pickFolder([...accounts][0], `${kind === 'move' ? 'Move' : 'Copy'} ${what} to…`, folders.size === 1 ? [...folders][0] : '');
  if (dest) actOn(kind, false, dest);
}

const folderRole = (f) => (f.role === 'trash' ? 'Trash' : f.role === 'junk' ? 'Junk' : '');

// The selected folder, when it is the Trash or the Junk folder of an account (those can be emptied).
function emptiableFolder() {
  const s = state.sel;
  if (s.kind !== 'folder') return null;
  const f = state.folders.find((x) => x.account === s.account && x.name === s.folder);
  return f && folderRole(f) ? f : null;
}

function updateEmptyButton() {
  const f = emptiableFolder(), b = $('#btn-empty');
  b.hidden = !f;
  if (f) b.textContent = `Empty ${folderRole(f)}…`;
}

async function emptyFolder(f) {
  const role = folderRole(f), acct = state.accounts.find((a) => a.name === f.account);
  if (!f.total) { setStatus(`The ${role} folder is already empty.`); return; }
  const ok = await askConfirm(`Empty the ${role} folder?`,
    `All ${f.total} message${f.total === 1 ? '' : 's'} in the ${role} folder of ${acct ? acct.email : f.account} are deleted permanently: here at once and on the server at the next sync. This cannot be undone.`,
    `Empty ${role}`);
  if (!ok) return;
  try {
    const r = await api.post('/api/folders/empty', { account: f.account, folder: f.name, confirm: true });
    announce({ type: 'changed', action: 'purge', ids: [] });
    (r.accounts || []).forEach(scheduleFlagSync);
    await refreshState();
    const s = state.sel;
    if (s.kind === 'all' || s.kind === 'account' || (s.kind === 'folder' && s.account === f.account && s.folder === f.name)) await loadMessages(false);
    setStatus(`${role} emptied: ${r.purged} message${r.purged === 1 ? '' : 's'} will be removed from the server at the next sync.`);
  } catch (e) { setStatus(e.message, true); }
}

function folderMenu(f, e) {
  e.preventDefault();
  e.stopPropagation();
  const role = folderRole(f);
  if (!role) return;
  popupMenu([
    { label: `Empty ${role}…`, run: () => emptyFolder(f) },
    '-',
    { label: 'Sync now', key: 'F5', run: syncAll },
  ], e.clientX, e.clientY);
}

$('#btn-empty').addEventListener('click', () => { const f = emptiableFolder(); if (f) emptyFolder(f); });
