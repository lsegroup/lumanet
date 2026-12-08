// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- composer editor: small input dialog (link, table) ---------- */
// Resolves with { id: value } when confirmed, or null. Used instead of prompt(), which the native window may not show.
function askFields(title, okLabel, fields) {
  const dlg = $('#dlg-fmt');
  $('#fmt-title').textContent = title;
  $('#fmt-ok').textContent = okLabel;
  const inputs = {};
  $('#fmt-fields').replaceChildren(...fields.flatMap((f) => {
    const input = h('input', { id: 'fmt-' + f.id, type: f.type || 'text', placeholder: f.placeholder, min: f.min, max: f.max, class: f.type === 'checkbox' ? 'chk' : null, autocomplete: 'off', spellcheck: 'false' });
    if (f.type === 'checkbox') input.checked = !!f.value; else input.value = f.value ?? '';
    inputs[f.id] = input;
    return [h('label', { for: 'fmt-' + f.id, text: f.label }), input];
  }));
  return new Promise((resolve) => {
    dlg.addEventListener('close', () => {
      if (dlg.returnValue !== 'ok') { resolve(null); return; }
      resolve(Object.fromEntries(fields.map((f) => [f.id, f.type === 'checkbox' ? inputs[f.id].checked : inputs[f.id].value])));
    }, { once: true });
    dlg.returnValue = 'cancel';
    dlg.showModal();
    const first = Object.values(inputs)[0];
    first.focus();
    if (first.select) first.select();
  });
}
$('#fmt-cancel').addEventListener('click', () => $('#dlg-fmt').close('cancel'));
