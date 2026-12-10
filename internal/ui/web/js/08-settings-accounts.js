// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- settings ---------- */
function openSettings(tab) {
  renderSettings(tab || state.settingsTab || 'accounts');
  const dlg = $('#dlg-settings');
  if (!dlg.open) dlg.showModal();
}

function renderSettings(tab) {
  state.settingsTab = tab;
  $$('.set-nav button').forEach((b) => b.setAttribute('aria-current', String(b.dataset.tab === tab)));
  $$('.set-panels [data-panel]').forEach((p) => { p.hidden = p.dataset.panel !== tab; });
  ({ accounts: renderAccountsTab, signatures: renderSignaturesTab, appearance: renderAppearanceTab, mail: renderMailTab, trusted: renderTrustedTab, profile: renderProfileTab, about: renderAboutTab })[tab]();
}
$$('.set-nav button').forEach((b) => b.addEventListener('click', () => renderSettings(b.dataset.tab)));

function renderAccountsTab() {
  const body = state.accounts.length
    ? h('table', { class: 'acc-table' },
      h('thead', {}, h('tr', {}, ['Name', 'Address', 'Mail server', 'Calendar & contacts', 'Login', ''].map((t) => h('th', { text: t })))),
      h('tbody', {}, state.accounts.map((a) => h('tr', {},
        h('td', { text: a.name }), h('td', { text: a.email }), h('td', { text: `${a.host}:${a.port}` }), h('td', { text: a.dav ? 'Yes' : 'No' }),
        h('td', { class: a.blocked ? 'bad' : 'ok', text: a.blocked ? 'Blocked: enter the new password' : 'OK' }),
        h('td', {}, state.demo ? null : h('div', { class: 'acc-actions' },
          h('button', { class: 'tool-btn', type: 'button', text: a.blocked ? 'Fix password…' : 'Edit…', on: { click: () => openAccountForm(a) } }),
          h('button', { class: 'tool-btn', type: 'button', text: 'Remove…', on: { click: () => removeAccount(a) } })))))))
    : h('p', { class: 'muted', text: state.demo ? 'This is demo data; accounts cannot be changed here.' : 'No accounts are set up yet.' });
  $('#tab-accounts').replaceChildren(
    h('h3', { text: 'Accounts' }), h('p', { class: 'sub', text: 'Mail, calendar and contacts for each address you use.' }), body,
    h('div', { class: 'adv-actions' }, h('button', { class: 'tool-btn primary', type: 'button', text: 'Add account…', disabled: state.demo, on: { click: () => openAccountForm(null) } })));
}

function renderAppearanceTab() {
  const themeCards = state.themes.map((t) => h('button', {
    class: 'theme-card', type: 'button', 'aria-pressed': String(t.id === state.theme),
    on: { click: async () => { await setTheme(t.id); renderAppearanceTab(); } },
  }, h('div', { class: 'sw' }, ['background', 'surface', 'selection', 'accent', 'text'].map((k) => h('i', { style: { background: (t.colors && t.colors[k]) || 'transparent' } }))),
  h('div', { text: t.name })));
  const layoutBtns = layouts.map(([id, label]) => h('button', {
    class: 'tool-btn', type: 'button', text: label, 'aria-pressed': String(currentLayout() === id),
    on: { click: () => { setLayout(id); renderAppearanceTab(); } },
  }));
  $('#tab-appearance').replaceChildren(
    h('h3', { text: 'Appearance' }), h('p', { class: 'sub', text: 'Colors apply at once. You can add your own themes as small JSON files (see Help).' }),
    h('div', { class: 'group' }, h('h4', { text: 'Color theme' }), h('div', { class: 'themes' }, themeCards)),
    h('div', { class: 'group' }, h('h4', { text: 'Mail layout' }), h('div', { class: 'layout-opts' }, layoutBtns)),
    h('div', { class: 'group' }, h('h4', { text: 'Message list columns' }),
      h('p', { class: 'muted', text: 'Use the ⋮ button at the end of the list header to add or remove columns. Drag a header to move it, drag it out of the header to remove it, drag its edge to resize.' }),
      h('button', { class: 'tool-btn', type: 'button', text: 'Reset columns to default', on: { click: () => { resetColumns(); setStatus('Columns reset.'); } } })));
}

const SYNC_CHOICES = [['0', 'Never (only when I press F5)'], ['5', 'Every 5 minutes'], ['10', 'Every 10 minutes'], ['15', 'Every 15 minutes'], ['30', 'Every 30 minutes'], ['60', 'Every hour']];

function renderMailTab() {
  const select = (id, choices, current, onChange) => {
    const sel = h('select', { id }, choices.map(([v, l]) => h('option', { value: v, text: l })));
    sel.value = current;
    sel.addEventListener('change', () => onChange(sel.value));
    return sel;
  };
  $('#tab-mail').replaceChildren(
    h('h3', { text: 'Mail' }), h('p', { class: 'sub', text: 'These settings are kept on this computer.' }),
    h('div', { class: 'group' },
      h('div', { class: 'set-row' }, h('span', { text: 'Check for new mail' }), select('set-sync', SYNC_CHOICES, store.get('autoSyncMin', '15'), (v) => store.set('autoSyncMin', v))),
      h('div', { class: 'set-row' }, h('span', { text: 'Mark a message as read when I open it' }),
        select('set-markread', [['1', 'Yes'], ['0', 'No']], store.get('markRead', '1'), (v) => store.set('markRead', v)))));
}

function renderAboutTab() {
  const v = state.info || {};
  $('#tab-about').replaceChildren(
    h('h3', { text: 'About and data' }), h('p', { class: 'sub', text: 'Your mail, calendar and contacts are plain files that belong to you.' }),
    h('dl', { class: 'kv' },
      h('dt', { text: 'Version' }), h('dd', { text: v.version || '' }),
      h('dt', { text: 'Copyright' }), h('dd', { text: v.copyright || '' }),
      h('dt', { text: 'License' }), h('dd', { text: v.license || '' }),
      h('dt', { text: 'Website' }), h('dd', {}, h('a', { href: v.url || '#', target: '_blank', rel: 'noopener noreferrer', text: (v.url || '').replace(/^https?:\/\//, '') })),
      h('dt', { text: 'Data folder' }), h('dd', { text: state.dataDir || '' }),
      h('dt', { text: 'Waiting to sync' }), h('dd', { text: state.pending ? `${state.pending} change${state.pending === 1 ? '' : 's'}` : 'nothing' })),
    h('p', { class: 'muted small', text: 'Each account has its own folder there: email (mbox files), addressbook (.vcf) and calendar (.ics). The search index (index.db) can be rebuilt at any time.' }),
    h('div', { class: 'adv-actions' }, h('button', { class: 'tool-btn', type: 'button', text: 'Help', on: { click: () => $('#dlg-help').showModal() } })));
}

/* ---------- add / edit account ---------- */
const accf = {
  editing: null, busy: false,
  val: (id) => $('#accf-' + id).value.trim(),
  num: (id) => parseInt($('#accf-' + id).value, 10) || 0,
  set: (id, v) => { $('#accf-' + id).value = v ?? ''; },
};

function openAccountForm(acct) {
  accf.editing = acct;
  accf.busy = false;
  $('#accf-title').textContent = acct ? (acct.blocked ? `Fix the password for “${acct.name}”` : `Edit “${acct.name}”`) : 'Add your mail account';
  $('#accf-intro').hidden = !!acct;
  accf.set('display', acct?.displayName); accf.set('email', acct?.email); accf.set('pass', '');
  accf.set('name', acct?.name); accf.set('user', acct && acct.username !== acct.email ? acct.username : '');
  accf.set('host', acct?.host); accf.set('port', acct?.port || ''); accf.set('smtphost', acct?.smtpHost);
  accf.set('smtpport', acct?.smtpPort || ''); accf.set('dav', acct?.davUrl);
  $('#accf-name').readOnly = !!acct;
  $('#accf-adv').open = !!acct;
  $('#accf-save').textContent = acct ? 'Save' : 'Add account';
  $('#accf-pass').type = 'password';
  $('#accf-show').textContent = 'Show';
  $('#accf-show').setAttribute('aria-pressed', 'false');
  $('#accf-pass').placeholder = acct ? (acct.blocked ? 'enter the new password' : 'leave empty to keep the saved password') : '';
  $('#accf-note').textContent = acct?.blocked
    ? 'The server rejected this account’s password, so lumanet stopped trying to avoid locking it. Enter the correct password.'
    : 'Your password is kept in your system keyring, never in a file. lumanet only tries a login once; a rejected password is never tried twice.';
  setBusy(false);
  $('#accf-result').replaceChildren();
  $('#dlg-account-form').showModal();
  (acct ? $('#accf-pass') : $('#accf-display')).focus();
}

function accountPayload() {
  return {
    name: accf.val('name'), displayName: accf.val('display'), email: accf.val('email'), username: accf.val('user'), password: $('#accf-pass').value,
    host: accf.val('host'), port: accf.num('port'), smtpHost: accf.val('smtphost'), smtpPort: accf.num('smtpport'),
    davUrl: accf.val('dav'), edit: !!accf.editing,
  };
}

function formResult(ok, text) {
  $('#accf-result').replaceChildren(h('div', { class: ok ? 'ok' : 'bad', text: (ok ? '✓ ' : '✗ ') + text }));
}
function formProgress(text) { $('#accf-result').replaceChildren(h('div', { class: 'muted', text: '… ' + text })); }

function setBusy(on) {
  accf.busy = on;
  for (const id of ['save', 'test', 'cancel', 'show']) $('#accf-' + id).disabled = on;
}

function suggestName(email) {
  let base = email.split('@')[0].toLowerCase().replace(/[^a-z0-9._-]+/g, '-').replace(/^[^a-z0-9]+/, '').slice(0, 36) || 'mail';
  let name = base, n = 2;
  while (state.accounts.some((a) => a.name === name)) name = `${base}-${n++}`;
  return name;
}

async function discoverServers(email) {
  formProgress('Looking up your mail servers…');
  const r = await api.post('/api/accounts/discover', { email });
  if (!r.found) return { error: r.error };
  const x = r.result;
  accf.set('host', x.imapHost); accf.set('port', x.imapPort);
  if (x.smtpVerified) { accf.set('smtphost', x.smtpHost); accf.set('smtpport', x.smtpPort); }
  if (x.davVerified) accf.set('dav', x.davUrl);
  return { result: x };
}

async function testAccount() {
  if (accf.busy) return;
  const p = accountPayload();
  if (!p.host) { formResult(false, 'Enter the mail server first.'); return; }
  if (!p.name) { p.name = suggestName(p.email || 'mail'); accf.set('name', p.name); }
  setBusy(true);
  formProgress('Checking your login (one attempt)…');
  try {
    const r = await api.post('/api/accounts/test', accountPayload());
    const lines = [r.imapOk ? ['ok', 'Mail server: login works.'] : ['bad', 'Mail server: ' + r.imap]];
    if (r.davChecked) lines.push(r.davOk ? ['ok', 'Calendar & contacts: login works.'] : ['bad', 'Calendar & contacts: ' + r.dav]);
    $('#accf-result').replaceChildren(...lines.map(([c, t]) => h('div', { class: c, text: (c === 'ok' ? '✓ ' : '✗ ') + t })));
    if (r.rejected) $('#accf-result').append(h('div', { class: 'bad small', text: 'Do not retry with the same password: repeated failures lock the account.' }));
  } catch (e) { formResult(false, e.message); }
  setBusy(false);
}

async function saveAccount() {
  if (accf.busy) return;
  let p = accountPayload();
  if (accf.editing) {
    setBusy(true);
    try {
      const r = await api.post('/api/accounts', p);
      $('#dlg-account-form').close();
      await refreshState();
      setStatus(`Account “${r.saved}” saved.`);
      if ($('#dlg-settings').open) renderSettings('accounts');
      loadMessages(false);
    } catch (e) { formResult(false, e.message); setBusy(false); }
    return;
  }

  if (!p.email || !p.password) { formResult(false, 'Enter your email address and password.'); return; }
  setBusy(true);
  try {
    if (!p.host) {
      const d = await discoverServers(p.email);
      if (d.error) {
        $('#accf-adv').open = true;
        formResult(false, d.error);
        setBusy(false);
        return;
      }
      p = accountPayload();
    }
    if (!p.name) { p.name = suggestName(p.email); accf.set('name', p.name); p.name = accf.val('name'); }

    formProgress('Checking your login (one attempt)…');
    const t = await api.post('/api/accounts/test', p);
    if (t.rejected || !t.imapOk) {
      $('#accf-adv').open = !t.rejected;
      formResult(false, t.imap || t.dav || 'The login was not accepted.');
      if (t.rejected) $('#accf-result').append(h('div', { class: 'bad small', text: 'Check the password, then try again with the corrected one. The same wrong password is never sent twice.' }));
      setBusy(false);
      return;
    }

    formProgress('Saving…');
    const saved = await api.post('/api/accounts', p);
    $('#dlg-account-form').close();
    if ($('#dlg-settings').open) $('#dlg-settings').close();
    await refreshState();
    const note = t.davChecked && !t.davOk ? ' Calendar and contacts could not be reached yet.' : '';
    setStatus(`Account “${saved.saved}” added. Downloading your mail; the first time can take a while.${note}`);
    try { await api.post('/api/sync?account=' + encodeURIComponent(saved.saved)); pollJob(); } catch (e) { setStatus(e.message, true); }
  } catch (e) {
    formResult(false, e.message);
    setBusy(false);
  }
}

async function removeAccount(a) {
  const ok = await askConfirm(`Remove “${a.name}”?`,
    'The account and its saved password are removed from lumanet. Your downloaded mail, calendar and contacts stay as files on disk, so nothing is lost.', 'Remove');
  if (!ok) return;
  try {
    await api.post(`/api/accounts/${encodeURIComponent(a.name)}/remove`);
    if (state.sel.account === a.name) state.sel = { kind: 'all' };
    await refreshState();
    renderSettings('accounts');
    loadMessages(false);
  } catch (e) { setStatus(e.message, true); }
}

$('#accf-test').addEventListener('click', testAccount);
$('#accf-save').addEventListener('click', saveAccount);
$('#accf-cancel').addEventListener('click', () => { if (!accf.busy) $('#dlg-account-form').close(); });
$('#accf-show').addEventListener('click', () => {
  const pw = $('#accf-pass'), show = pw.type === 'password';
  pw.type = show ? 'text' : 'password';
  $('#accf-show').textContent = show ? 'Hide' : 'Show';
  $('#accf-show').setAttribute('aria-pressed', String(show));
});
$('#acc-form').addEventListener('keydown', (e) => {
  if (e.key === 'Enter' && e.target.tagName === 'INPUT') { e.preventDefault(); saveAccount(); }
});
