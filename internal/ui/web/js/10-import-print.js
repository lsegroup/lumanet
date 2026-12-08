// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- import contacts ---------- */
async function openImport() {
  $('#imp-result').replaceChildren();
  $('#imp-file').value = '';
  $('#imp-go').disabled = false;
  const box = $('#imp-tb');
  box.textContent = 'Looking…';
  $('#dlg-import').showModal();
  try {
    const r = await api.get('/api/contacts/sources');
    if (!r.sources.length) { box.textContent = 'No Thunderbird address book was found on this computer.'; return; }
    box.replaceChildren(...r.sources.map((s, i) => h('label', { class: 'imp-src' },
      h('input', { type: 'checkbox', 'data-path': s.path, checked: true }), ` ${s.label} (${s.count} contact${s.count === 1 ? '' : 's'})`, h('div', { class: 'muted small', text: s.path }))));
  } catch (e) { box.textContent = e.message; }
}

async function runImport() {
  const paths = $$('#imp-tb input[type=checkbox]:checked').map((c) => c.dataset.path);
  const file = $('#imp-file').files[0];
  if (!paths.length && !file) { $('#imp-result').replaceChildren(h('div', { class: 'bad', text: '✗ Choose a Thunderbird address book or a .vcf file.' })); return; }
  $('#imp-go').disabled = true;
  $('#imp-result').replaceChildren(h('div', { class: 'muted', text: '… Importing, this can take a minute.' }));
  const lines = [];
  try {
    const call = async (body) => (await api.post('/api/contacts/import', body)).result;
    const total = { added: 0, skipped: 0, bad: 0, failed: [] };
    const add = (r) => { total.added += r.added; total.skipped += r.skipped; total.bad += r.bad; total.failed.push(...(r.failed || [])); };
    if (paths.length) add(await call({ source: 'thunderbird', paths }));
    if (file) add(await call({ source: 'file', vcf: await file.text() }));
    lines.push(h('div', { class: 'ok', text: `✓ Added ${total.added} contact${total.added === 1 ? '' : 's'}. ${total.skipped} already existed${total.bad ? `, ${total.bad} could not be used` : ''}.` }));
    if (total.failed.length) lines.push(h('div', { class: 'bad', text: `✗ ${total.failed.length} were refused by the server: ${total.failed[0]}` }));
    await refreshState();
    loadContacts();
  } catch (e) { lines.push(h('div', { class: 'bad', text: '✗ ' + e.message })); }
  $('#imp-result').replaceChildren(...lines);
  $('#imp-go').disabled = false;
}
$('#btn-import').addEventListener('click', openImport);
$('#imp-go').addEventListener('click', runImport);


/* ---------- printing ---------- */
// The page prints only #print-area (see @media print in app.css); the application itself never appears on paper.
function printArea() {
  let a = $('#print-area');
  if (!a) { a = h('div', { id: 'print-area' }); document.body.append(a); }
  return a;
}

function printHeader(title, sub) {
  return h('div', { class: 'pr-top' }, h('div', { class: 'pr-app', text: `lumanet  ·  ${new Date().toLocaleString()}` }), title ? h('h1', { text: title }) : null, sub ? h('div', { class: 'pr-sub', text: sub }) : null);
}

function runPrint(area) {
  const done = () => { area.replaceChildren(); window.removeEventListener('afterprint', done); };
  window.addEventListener('afterprint', done);
  window.print();
}

async function printCurrent() {
  const area = printArea();
  area.replaceChildren();
  if (state.view === 'mail') return printMail(area);
  if (state.view === 'calendar') return printCalendar(area);
  return printContact(area);
}

async function printMail(area) {
  const msg = state.mail.sel.size === 1 ? state.mail.shown : null;
  if (!msg) { // nothing open: print the list that is on the screen
    const items = state.mail.items;
    if (!items.length) { setStatus('There is nothing to print.', true); return; }
    area.append(printHeader('Message list', `${items.length} message${items.length === 1 ? '' : 's'}`),
      h('table', { class: 'pr-table' }, h('thead', {}, h('tr', {}, state.columns.filter((c) => !COLUMNS[c.id].icon || c.id === 'attach').map((c) => h('th', { text: COLUMNS[c.id].icon ? '📎' : COLUMNS[c.id].label })))),
        h('tbody', {}, items.map((it) => h('tr', {}, state.columns.filter((c) => !COLUMNS[c.id].icon || c.id === 'attach').map((c) => h('td', { text: cellText(it, c.id) })))))));
    runPrint(area);
    return;
  }
  const meta = [['From', msg.from], ['To', msg.to], msg.cc ? ['Cc', msg.cc] : null, ['Date', msg.date ? new Date(msg.date).toLocaleString([], { dateStyle: 'full', timeStyle: 'short' }) : ''],
    msg.attachments.length ? ['Attachments', msg.attachments.map((a) => a.name).join(', ')] : null].filter(Boolean);
  area.append(printHeader(msg.subject || '(no subject)'),
    h('dl', { class: 'pr-meta' }, meta.flatMap(([k, v]) => [h('dt', { text: k }), h('dd', { text: v })])));
  if (msg.frame) {
    // Message HTML is shown in a script-less sandbox; it is sized to its content so that it prints in full.
    const fr = h('iframe', { class: 'pr-frame', sandbox: 'allow-same-origin', referrerpolicy: 'no-referrer', title: 'Message content' });
    area.append(fr);
    // The print area is hidden on screen, which makes every height 0. Measure it off-screen at a width
    // narrower than any paper, so the frame is never shorter than the content when it prints wider.
    area.classList.add('measuring');
    await new Promise((res) => { fr.addEventListener('load', res, { once: true }); fr.srcdoc = msg.frame; });
    const d = fr.contentDocument;
    if (d) { d.documentElement.style.background = '#fff'; fr.style.height = Math.max(d.documentElement.scrollHeight, d.body ? d.body.scrollHeight : 0) + 24 + 'px'; }
    area.classList.remove('measuring');
  } else {
    area.append(h('pre', { class: 'pr-text', text: msg.text }));
  }
  runPrint(area);
}

function printCalendar(area) {
  const body = $('#cal-body');
  if (!body.firstChild) { setStatus('There is nothing to print.', true); return; }
  area.append(printHeader($('#cal-title').textContent, 'Calendar'));
  const copy = body.firstChild.cloneNode(true);
  copy.classList.add('pr-cal');
  area.append(copy);
  runPrint(area);
}

function printContact(area) {
  const card = $('#contact-pane .card');
  if (!card) {
    const items = state.contacts.items;
    if (!items.length) { setStatus('There is nothing to print.', true); return; }
    area.append(printHeader('Address book', `${items.length} contact${items.length === 1 ? '' : 's'}`),
      h('table', { class: 'pr-table' }, h('thead', {}, h('tr', {}, ['Name', 'Company', 'Email', 'Phone'].map((t) => h('th', { text: t })))),
        h('tbody', {}, items.map((c) => h('tr', {}, h('td', { text: c.name }), h('td', { text: c.org }), h('td', { text: c.emails.join(', ') }), h('td', { text: c.phones.join(', ') }))))));
  } else {
    area.append(printHeader('', 'Contact'), card.cloneNode(true));
  }
  runPrint(area);
}
