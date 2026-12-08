// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- contacts: new, edit, delete ---------- */
const ctx_ = { current: null, busy: false };
function setCtBusy(on) { ctx_.busy = on; for (const id of ['save', 'delete', 'cancel']) $('#ct-' + id).disabled = on; }
function ctError(text) { $('#ct-result').replaceChildren(h('div', { class: 'bad', text: '✗ ' + text })); }

function openContact(c) {
  if (state.demo) { setStatus('Demo data: contacts cannot be changed.', true); return; }
  if (!c && !state.accounts.some((a) => a.dav && !a.blocked)) { setStatus('Add an account with a calendar and contacts server first (Settings → Accounts).', true); return; }
  ctx_.current = c; ctx_.busy = false;
  $('#ct-h').textContent = c ? 'Edit contact' : 'New contact';
  $('#ct-name').value = c ? c.name : ''; $('#ct-org').value = c ? c.org : ''; $('#ct-job').value = c ? c.title : '';
  $('#ct-emails').value = c ? c.emails.map((x) => x.value).join('\n') : '';
  $('#ct-phones').value = c ? c.phones.map((x) => x.value).join('\n') : '';
  $('#ct-note').value = c ? c.note : '';
  $('#ct-delete').hidden = !c;
  $('#ct-result').replaceChildren();
  setCtBusy(false);
  $('#dlg-contact').showModal();
  $('#ct-name').focus();
}
const lines = (v) => v.split(/\r?\n/).map((x) => x.trim()).filter(Boolean);

async function saveContact() {
  if (ctx_.busy) return;
  const body = { name: $('#ct-name').value.trim(), org: $('#ct-org').value.trim(), title: $('#ct-job').value.trim(), note: $('#ct-note').value.trim(),
    emails: lines($('#ct-emails').value), phones: lines($('#ct-phones').value) };
  if (!body.name && !body.emails.length) { ctError('Enter a name or an email address.'); return; }
  if (ctx_.current) body.id = ctx_.current.id;
  else {
    const b = state.contacts.book, acct = (b && b.account) || (state.accounts.find((a) => a.dav && !a.blocked) || {}).name;
    body.account = acct; if (b) body.book = b.href;
  }
  setCtBusy(true);
  $('#ct-result').replaceChildren(h('div', { class: 'muted', text: '… Saving to the server' }));
  try {
    await api.post('/api/contacts/save', body);
    setCtBusy(false);
    $('#dlg-contact').close();
    await refreshState();
    await loadContacts();
    if (ctx_.current) selectContact(ctx_.current.id);
    setStatus('Contact saved.');
  } catch (e) { ctError(e.message); setCtBusy(false); }
}

async function deleteContact(c) {
  c = c || ctx_.current;
  if (!c || ctx_.busy) return;
  if (!(await askConfirm(`Delete “${c.name || 'this contact'}”?`, 'It is removed from your address book on the server.', 'Delete'))) return;
  try {
    await api.post(`/api/contacts/${c.id}/delete`);
    if ($('#dlg-contact').open) $('#dlg-contact').close();
    state.contacts.selected = null;
    $('#contact-pane').replaceChildren();
    await refreshState();
    await loadContacts();
    setStatus('Contact deleted.');
  } catch (e) { setStatus(e.message, true); }
}
$('#btn-newcontact').addEventListener('click', () => openContact(null));
$('#ct-save').addEventListener('click', saveContact);
$('#ct-delete').addEventListener('click', () => deleteContact());
$('#ct-cancel').addEventListener('click', () => { if (!ctx_.busy) $('#dlg-contact').close(); });
