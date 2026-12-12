// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- message menus (right click on a message, More button) and Redirect ---------- */

// A menu that opens at a screen position instead of under a menu-bar button.
function popupMenu(items, x, y) {
  closeMenu(false);
  const panel = renderPanel(items, 'popup');
  // A full-screen modal dialog (composer, reader) paints over everything outside it, so menus go inside the dialog that is open.
  const dialogs = $$('dialog[open]');
  (dialogs[dialogs.length - 1] || document.body).append(panel);
  const r = panel.getBoundingClientRect();
  panel.style.left = Math.max(4, Math.min(x, innerWidth - r.width - 4)) + 'px';
  panel.style.top = Math.max(4, Math.min(y, innerHeight - r.height - 4)) + 'px';
  openMenu = { btn: h('span'), panel };
  $('.menu-item:not([disabled])', panel)?.focus();
}

function messageMenuItems() {
  const sel = selectedItems(), msg = state.mail.shown;
  const one = sel.length === 1 && !!msg && msg.id === sel[0].id;
  const items = [];
  if (one) items.push(
    { label: 'Reply', run: () => replyTo('reply') }, { label: 'Reply all', run: () => replyTo('all') },
    { label: 'Forward', run: () => replyTo('forward') }, { label: 'Redirect…', run: openRedirect }, '-');
  const allUnread = sel.every((x) => x.unread), allFlagged = sel.every((x) => x.flagged);
  items.push(
    { label: allUnread ? 'Mark as read' : 'Mark as unread', run: () => actOn(allUnread ? 'read' : 'unread') },
    { label: allFlagged ? 'Remove star' : 'Star', run: () => actOn(allFlagged ? 'unstar' : 'star') },
    { label: spamLabel(), run: () => actOn('junk') },
    { label: 'Archive', run: () => actOn('archive') },
    '-',
    { label: 'Move to…', run: () => transferSelected('move') },
    { label: 'Copy to…', run: () => transferSelected('copy') },
    '-',
    { label: 'Delete', key: 'Del', run: () => actOn('trash') });
  if (one) {
    items.push('-', { label: 'Print…', key: 'Ctrl+P', run: () => printCurrent() });
    if (msg.remote && msg.remote.length) {
      const loaded = msg.images !== 'blocked';
      items.push('-', { label: loaded ? 'Hide remote images' : 'Show remote images', run: () => showMessage(msg.id, loaded ? 'none' : 'all') },
        { label: 'Trusted sources', submenu: trustMenuItems(msg) });
    }
  }
  return items;
}

async function onRowContext(e, id) {
  e.preventDefault();
  e.stopPropagation();
  const m = state.mail;
  const x = e.clientX, y = e.clientY;
  if (!m.sel.has(id)) {
    m.sel = new Set([id]); m.anchor = id; m.selected = id;
    paintSelection(); updateStatusRight();
    await showMessage(id);
  }
  popupMenu(messageMenuItems(), x, y);
}

function openRedirect() {
  const c = state.mail.current, msg = state.mail.shown;
  if (!c || !msg) return;
  $('#redir-sub').textContent = `“${msg.subject || '(no subject)'}” from ${msg.from} is sent on unchanged, marked as redirected by you.`;
  $('#redir-to').value = '';
  $('#redir-result').replaceChildren();
  $('#redir-send').disabled = false;
  $('#dlg-redirect').showModal();
  $('#redir-to').focus();
}

async function sendRedirect() {
  const c = state.mail.current, to = $('#redir-to').value.trim();
  if (!c) return;
  if (!to) { $('#redir-result').replaceChildren(h('span', { class: 'bad', text: '✗ Enter at least one address.' })); return; }
  $('#redir-send').disabled = true;
  $('#redir-result').replaceChildren(h('span', { text: 'Sending…' }));
  try {
    await api.post(`/api/messages/${c.id}/redirect`, { to });
    $('#dlg-redirect').close();
    setStatus('Message redirected.');
  } catch (e) {
    $('#redir-result').replaceChildren(h('span', { class: 'bad', text: '✗ ' + e.message }));
    $('#redir-send').disabled = false;
  }
}

$('#redir-send').addEventListener('click', sendRedirect);
$('#redir-cancel').addEventListener('click', () => $('#dlg-redirect').close());
$('#redir-to').addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); sendRedirect(); } });
