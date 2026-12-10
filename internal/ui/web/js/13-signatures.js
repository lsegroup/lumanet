// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- signatures ---------- */
const sigx = { account: null, list: [], def: '' };

function renderSignaturesTab() {
  const box = $('#tab-signatures');
  const accts = state.accounts;
  if (!accts.length) { box.replaceChildren(h('h3', { text: 'Signatures' }), h('p', { class: 'muted', text: 'Add an account first.' })); return; }
  if (!sigx.account || !accts.some((a) => a.name === sigx.account)) sigx.account = accts[0].name;
  const a = accts.find((x) => x.name === sigx.account);
  sigx.list = a.signatures.map((s) => ({ ...s }));
  sigx.def = a.defaultSignature || '';
  const sel = h('select', { id: 'sig-account' }, accts.map((x) => h('option', { value: x.name, text: x.email })));
  sel.value = sigx.account;
  sel.addEventListener('change', () => { sigx.account = sel.value; renderSignaturesTab(); });
  drawSignatures(sel);
}

function drawSignatures(sel) {
  const box = $('#tab-signatures');
  const cards = sigx.list.map((s, i) => h('div', { class: 'sig-card' },
    h('div', { class: 'sig-head' },
      h('input', { class: 'sig-name', value: s.name, placeholder: 'Name, e.g. Formal', maxlength: '60', 'aria-label': 'Signature name',
        on: { input: (e) => { if (sigx.def === s.name) sigx.def = e.target.value; s.name = e.target.value; } } }),
      h('label', { class: 'def' }, h('input', { type: 'radio', name: 'sig-default', checked: sigx.def === s.name && s.name !== '',
        on: { change: () => { sigx.def = s.name; } } }), ' Use for new messages'),
      h('button', { class: 'tool-btn danger', type: 'button', text: 'Remove', on: { click: () => { if (sigx.def === s.name) sigx.def = ''; sigx.list.splice(i, 1); drawSignatures(sel); } } })),
    h('textarea', { rows: '6', 'aria-label': 'Signature text', placeholder: 'Your name\nTitle, company\nPhone  ·  website', on: { input: (e) => { s.text = e.target.value; } } }, s.text)));
  box.replaceChildren(
    h('h3', { text: 'Signatures' }),
    h('p', { class: 'sub', text: 'Added at the end of your messages. You can have several per account and pick one when you write. Plain text or HTML.' }),
    h('div', { class: 'set-row' }, h('span', { text: 'Account' }), sel),
    h('div', { style: { 'margin-top': '14px' } }, cards.length ? cards : h('p', { class: 'muted', text: 'No signatures yet.' })),
    h('div', { class: 'adv-actions' },
      h('button', { class: 'tool-btn', type: 'button', text: 'Add signature', disabled: state.demo || sigx.list.length >= 20, on: { click: () => { sigx.list.push({ name: sigx.list.length ? `Signature ${sigx.list.length + 1}` : 'Default', text: '' }); if (!sigx.def) sigx.def = sigx.list[sigx.list.length - 1].name; drawSignatures(sel); } } }),
      h('button', { class: 'tool-btn primary', type: 'button', text: 'Save', disabled: state.demo, on: { click: saveSignatures } }),
      h('span', { id: 'sig-result', role: 'status' })));
}

async function saveSignatures() {
  const out = $('#sig-result');
  try {
    await api.post('/api/accounts/signatures', { account: sigx.account, signatures: sigx.list, default: sigx.def });
    await refreshState();
    out.replaceChildren(h('span', { class: 'ok', text: '  ✓ Saved' }));
  } catch (e) { out.replaceChildren(h('span', { class: 'bad', text: '  ✗ ' + e.message })); }
}

/* signature in the composer */
function sigsOf(accountName) { return (state.accounts.find((a) => a.name === accountName) || {}).signatures || []; }

// {{Name}} in a signature stands for an image built into lumanet.
const SIG_VARS = { LSE_Group_Corporation: '/brand/lse-logo-256.png' };
const fillSigVars = (t) => t.replace(/\{\{\s*([A-Za-z0-9_]+)\s*\}\}/g, (m, k) => SIG_VARS[k] || m);

// Where a new signature goes: in place of the one already there, else right after the block the cursor is in,
// else at the end.
function placeSignature(el) {
  const body = $('#comp-body');
  const old = body.querySelector('[data-sig]');
  if (old) { old.replaceWith(el); return; }
  let at = null;
  if (savedRange && body.contains(savedRange.endContainer)) {
    at = savedRange.endContainer;
    if (at === body) at = body.childNodes[Math.max(0, savedRange.endOffset - 1)] || null;
    while (at && at.parentNode !== body) at = at.parentNode;
  }
  if (at) at.after(el); else body.append(el);
}

// Put the chosen signature where the cursor is, replacing the one this code added before.
// An HTML signature is shown as written and cannot be edited here; change it under Settings.
function applySignature(name) {
  const body = $('#comp-body');
  const old = body.querySelector('[data-sig]');
  if (old && !name) old.remove();
  const sig = sigsOf($('#comp-from').value).find((s) => s.name === name);
  comp.sigSnap = '';
  comp.sigName = sig ? sig.name : '';
  if (!sig || !sig.text) { refreshSigButton(); return; }
  let el;
  if (sigIsHtml(sig.text)) {
    el = h('div', { 'data-sig': '1', 'data-html': '1', contenteditable: 'false' });
    el.innerHTML = sanitizeSigHtml(fillSigVars(sig.text));
  } else {
    el = h('div', { 'data-sig': '1', text: `-- \n${sig.text}` });
  }
  placeSignature(el);
  if (body.firstChild === el) body.insertBefore(h('div', {}, h('br')), el);
  if (!el.nextSibling) body.append(h('div', {}, h('br')));
  comp.sigSnap = el.innerHTML;
  refreshSigButton();
}

function sigUntouched() {
  const el = $('#comp-body [data-sig]');
  return !comp.sigSnap || (!!el && el.innerHTML === comp.sigSnap);
}

// The signature is never added on its own: it starts as None and the writer picks one.
function fillSignatureChoices() {
  const sel = $('#comp-sig'), list = sigsOf($('#comp-from').value);
  sel.replaceChildren(h('option', { value: '', text: 'None' }), ...list.map((s) => h('option', { value: s.name, text: s.name })));
  sel.value = list.some((s) => s.name === comp.sigName) ? comp.sigName : '';
  refreshSigButton();
}
$('#comp-sig').addEventListener('change', () => { applySignature($('#comp-sig').value); comp.dirty = true; });
$('#comp-from').addEventListener('change', () => {
  const untouched = sigUntouched();
  fillSignatureChoices();
  if (untouched) applySignature($('#comp-sig').value);
});

function refreshSigButton() {
  const on = !!$('#comp-sig').value;
  const b = $('#comp-sigbtn');
  b.setAttribute('aria-pressed', String(on));
  b.textContent = on ? 'Signature ✓ ▾' : 'Signature ▾';
}

// The Signature button: a menu of this account's signatures. The hidden select keeps the choice.
$('#comp-sigbtn').addEventListener('click', (e) => {
  e.stopPropagation();
  const list = sigsOf($('#comp-from').value), cur = $('#comp-sig').value;
  const pick = (name) => () => { $('#comp-sig').value = name; applySignature(name); comp.dirty = true; };
  const r = e.currentTarget.getBoundingClientRect();
  popupMenu([
    { label: 'None', checked: cur === '', run: pick('') },
    ...list.map((s) => ({ label: s.name, checked: cur === s.name, run: pick(s.name) })),
    '-',
    { label: list.length ? 'Manage signatures…' : 'Add a signature…', run: () => openSettings('signatures') },
  ], r.left, r.bottom + 2);
});
