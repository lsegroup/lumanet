// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- composer ---------- */

/* ---------- address suggestions in To / Cc / Bcc ---------- */
const suggest = { items: [], active: -1, input: null, gen: 0, timer: null };

function lastToken(v) { const i = v.lastIndexOf(','); return { head: v.slice(0, i + 1), token: v.slice(i + 1).trim() }; }
function formatAddr(s) {
  const name = (s.name || '').trim();
  if (!name) return s.email;
  return (/^[\w .'-]+$/.test(name) ? name : `"${name.replace(/(["\\])/g, '\\$1')}"`) + ` <${s.email}>`;
}

function hideSuggest() { suggest.items = []; suggest.active = -1; $('#suggest').hidden = true; }

function renderSuggest() {
  const box = $('#suggest');
  if (!suggest.items.length || !suggest.input) { hideSuggest(); return; }
  const r = suggest.input.getBoundingClientRect();
  box.style.left = r.left + 'px';
  box.style.top = r.bottom + 2 + 'px';
  box.replaceChildren(...suggest.items.map((s, i) => h('div', {
    class: 'opt' + (i === suggest.active ? ' active' : ''), role: 'option',
    on: { mousedown: (e) => { e.preventDefault(); acceptSuggestion(i); } },
  }, h('span', { text: s.name ? `${s.name}  <${s.email}>` : s.email }), h('span', { class: 'src', text: s.source === 'contact' ? 'contact' : 'mail' }))));
  box.hidden = false;
}

function acceptSuggestion(i) {
  const s = suggest.items[i], input = suggest.input;
  if (!s || !input) return;
  const { head } = lastToken(input.value);
  input.value = (head ? head + ' ' : '') + formatAddr(s) + ', ';
  comp.dirty = true;
  hideSuggest();
  input.focus();
}

async function fetchSuggestions(input) {
  const { token } = lastToken(input.value), gen = ++suggest.gen;
  if (token.length < 2) { hideSuggest(); return; }
  try {
    const r = await api.get('/api/addresses?q=' + encodeURIComponent(token));
    if (gen !== suggest.gen || document.activeElement !== input) return;
    suggest.items = r.suggestions; suggest.active = r.suggestions.length ? 0 : -1; suggest.input = input;
    renderSuggest();
  } catch { hideSuggest(); }
}

for (const id of ['to', 'cc', 'bcc']) {
  const input = $('#comp-' + id);
  input.addEventListener('input', () => { clearTimeout(suggest.timer); suggest.timer = setTimeout(() => fetchSuggestions(input), 150); });
  input.addEventListener('blur', () => setTimeout(hideSuggest, 120));
  input.addEventListener('keydown', (e) => {
    if ($('#suggest').hidden || !suggest.items.length) return;
    if (e.key === 'ArrowDown') { e.preventDefault(); suggest.active = (suggest.active + 1) % suggest.items.length; renderSuggest(); }
    else if (e.key === 'ArrowUp') { e.preventDefault(); suggest.active = (suggest.active - 1 + suggest.items.length) % suggest.items.length; renderSuggest(); }
    else if ((e.key === 'Enter' || e.key === 'Tab') && suggest.active >= 0) { e.preventDefault(); e.stopPropagation(); acceptSuggestion(suggest.active); }
    else if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); hideSuggest(); }
  }, true);
}

const comp = { inReplyTo: '', references: [], dirty: false, sending: false, files: [] };
const MAX_ATTACH = 20 * 1024 * 1024;

function compSet(id, v) { $('#comp-' + id).value = v || ''; }
function compShowCc(on) {
  $$('#comp-form .opt').forEach((e) => { e.hidden = !on; });
  $('#comp-more').setAttribute('aria-pressed', String(on));
}

function openCompose(pre) {
  const from = $('#comp-from');
  from.replaceChildren(...state.accounts.filter((a) => !a.blocked).map((a) => h('option', { value: a.name, text: a.email })));
  if (!from.options.length) { setStatus('Add a working account first (Tools → Accounts).', true); return; }
  from.value = pre.account || state.sel.account || from.options[0].value;
  if (!from.value) from.value = from.options[0].value;
  compSet('to', pre.to); compSet('cc', pre.cc); compSet('bcc', ''); compSet('subject', pre.subject);
  if (pre.attribution && (pre.quoteHtml || pre.quoteText)) setEditorNodes(buildQuoteNodes(pre)); else setEditorText(pre.body);
  compShowCc(!!pre.cc);
  comp.sigSnap = ''; comp.sigName = '';
  fillSignatureChoices();
  applySignature('');
  comp.inReplyTo = pre.inReplyTo || ''; comp.references = pre.references || []; comp.dirty = false; comp.sending = false; comp.files = []; renderFiles();
  $('#comp-title').textContent = pre.subject ? pre.subject : 'New message';
  $('#comp-result').replaceChildren();
  $('#comp-send').disabled = false;
  $('#comp-draft').disabled = false;
  $('#dlg-compose').showModal();
  if (pre.to) focusEditorStart(); else $('#comp-to').focus();
}

async function replyTo(mode) {
  if (READER_ID) { askMainToReply(mode); return; }
  const c = state.mail.current;
  if (!c) return;
  try { openCompose(await api.get(`/api/messages/${c.id}/reply?mode=${mode}`)); } catch (e) { setStatus(e.message, true); }
}

function renderFiles() {
  const total = comp.files.reduce((n, f) => n + f.size, 0);
  $('#comp-files-list').replaceChildren(...comp.files.map((f, i) => h('span', { class: 'chip' }, `📎 ${f.name} (${fmtSize(f.size)})`,
    h('button', { class: 'rm', type: 'button', title: 'Remove', 'aria-label': `Remove ${f.name}`, text: '✕', on: { click: () => { comp.files.splice(i, 1); comp.dirty = true; renderFiles(); } } }))));
  if (total > MAX_ATTACH) $('#comp-files-list').append(h('span', { class: 'bad', text: `Too large: ${fmtSize(total)} of 20 MB` }));
}

function toBase64(buf) {
  const bytes = new Uint8Array(buf);
  let bin = '';
  for (let i = 0; i < bytes.length; i += 0x8000) bin += String.fromCharCode.apply(null, bytes.subarray(i, i + 0x8000));
  return btoa(bin);
}

$('#comp-attach').addEventListener('click', () => $('#comp-files').click());
$('#comp-files').addEventListener('change', (e) => {
  for (const f of e.target.files) comp.files.push({ name: f.name, size: f.size, file: f });
  e.target.value = '';
  comp.dirty = true;
  renderFiles();
});

async function composePayload() {
  const { html, inline } = extractInlineImages(editorHtml($('#comp-body')));
  return {
    inline,
    account: $('#comp-from').value, to: $('#comp-to').value, cc: $('#comp-cc').value, bcc: $('#comp-bcc').value,
    subject: $('#comp-subject').value, body: editorText($('#comp-body')), html: hasFormatting(html) ? html : '', inReplyTo: comp.inReplyTo, references: comp.references,
    attachments: await Promise.all(comp.files.map(async (f) => ({ name: f.name, data: toBase64(await f.file.arrayBuffer()) }))),
  };
}

async function saveDraft() {
  if (comp.sending) return;
  if (comp.files.reduce((n, f) => n + f.size, 0) > MAX_ATTACH) {
    $('#comp-result').replaceChildren(h('span', { class: 'bad', text: '✗ The attachments are larger than 20 MB. Remove some.' }));
    return;
  }
  $('#comp-draft').disabled = true;
  $('#comp-result').replaceChildren(h('span', { text: 'Saving draft…' }));
  try {
    await api.post('/api/draft', await composePayload());
    comp.dirty = false;
    $('#comp-result').replaceChildren(h('span', { class: 'ok', text: '✓ Draft saved. It is being stored in your Drafts folder.' }));
    setStatus('Draft saved. It is being stored in the Drafts folder…');
    pollJob();
  } catch (e) {
    $('#comp-result').replaceChildren(h('span', { class: 'bad', text: '✗ ' + e.message }));
  }
  $('#comp-draft').disabled = false;
}

async function sendCompose() {
  if (comp.sending) return;
  if (comp.files.reduce((n, f) => n + f.size, 0) > MAX_ATTACH) {
    $('#comp-result').replaceChildren(h('span', { class: 'bad', text: '✗ The attachments are larger than 20 MB. Remove some.' }));
    return;
  }
  comp.sending = true;
  $('#comp-send').disabled = true;
  $('#comp-result').replaceChildren(h('span', { text: 'Sending…' }));
  try {
    await api.post('/api/send', await composePayload());
    comp.dirty = false;
    $('#dlg-compose').close();
    setStatus('Message sent. Its copy is being saved to Sent…');
    pollJob();
  } catch (e) {
    $('#comp-result').replaceChildren(h('span', { class: 'bad', text: '✗ ' + e.message }));
    comp.sending = false;
    $('#comp-send').disabled = false;
    refreshState();
  }
}

async function discardCompose() {
  if (comp.dirty && !(await askConfirm('Discard this message?', 'What you wrote will be lost.', 'Discard'))) return;
  $('#dlg-compose').close();
}

$('#btn-write').addEventListener('click', () => openCompose({}));
// Cc / Bcc switches on and off. Addresses in a hidden field would still be sent, so it refuses to hide them.
$('#comp-more').addEventListener('click', () => {
  if ($('#comp-cc').hidden) { compShowCc(true); $('#comp-cc').focus(); return; }
  if ($('#comp-cc').value.trim() || $('#comp-bcc').value.trim()) {
    $('#comp-result').replaceChildren(h('span', { class: 'bad', text: '✗ Remove the Cc and Bcc addresses first to hide those fields.' }));
    return;
  }
  compShowCc(false);
});
$('#comp-send').addEventListener('click', sendCompose);
$('#comp-draft').addEventListener('click', saveDraft);
$('#comp-discard').addEventListener('click', discardCompose);
$('#comp-form').addEventListener('input', () => { comp.dirty = true; });
$('#comp-form').addEventListener('keydown', (e) => {
  if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) { e.preventDefault(); sendCompose(); }
  else if (e.key === 'Enter' && e.target.tagName === 'INPUT') e.preventDefault();
});
// The file chooser's own cancel event bubbles up here; only Escape on the window itself means "discard".
$('#dlg-compose').addEventListener('cancel', (e) => {
  if (e.target !== $('#dlg-compose')) return;
  if (comp.dirty) { e.preventDefault(); discardCompose(); }
});
