// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- composer editor: tables ---------- */
const CELL_STYLE = 'border:1px solid #999999;padding:4px 8px;min-width:60px;';
const HEAD_STYLE = 'background-color:#f0f0f0;font-weight:bold;';

async function insertTable() {
  saveRange();
  const v = await askFields('Insert table', 'Insert', [
    { id: 'rows', label: 'Rows', type: 'number', value: 3, min: 1, max: 30 },
    { id: 'cols', label: 'Columns', type: 'number', value: 3, min: 1, max: 12 },
    { id: 'header', label: 'Header row', type: 'checkbox', value: true },
    { id: 'border', label: 'Borders', type: 'checkbox', value: true },
  ]);
  if (!v) return;
  const rows = Math.min(30, Math.max(1, parseInt(v.rows, 10) || 3)), cols = Math.min(12, Math.max(1, parseInt(v.cols, 10) || 3));
  const cell = (tag, head) => `<${tag} style="${v.border ? CELL_STYLE : 'padding:4px 8px;min-width:60px;'}${head ? HEAD_STYLE : ''}">&nbsp;</${tag}>`;
  let html = '<table style="border-collapse:collapse;"><tbody>';
  for (let r = 0; r < rows; r++) {
    const head = v.header && r === 0;
    html += '<tr>' + Array.from({ length: cols }, () => cell(head ? 'th' : 'td', head)).join('') + '</tr>';
  }
  html += '</tbody></table><div><br></div>';
  restoreRange();
  $('#comp-body').focus();
  document.execCommand('insertHTML', false, html);
  comp.dirty = true;
}

function currentCell() {
  const sel = getSelection(), ed = $('#comp-body');
  const n = sel.anchorNode && (sel.anchorNode.nodeType === Node.ELEMENT_NODE ? sel.anchorNode : sel.anchorNode.parentElement);
  const cell = n && n.closest('td,th');
  return cell && ed.contains(cell) && !cell.closest('[data-html]') ? cell : null;
}

function newCellLike(cell) {
  const c = document.createElement(cell.tagName.toLowerCase());
  c.setAttribute('style', cell.getAttribute('style') || '');
  c.innerHTML = '&nbsp;';
  return c;
}

const tableOps = {
  addRow(cell) { const tr = cell.parentElement, n = document.createElement('tr'); n.setAttribute('style', tr.getAttribute('style') || ''); [...tr.children].forEach((c) => n.append(newCellLike(c))); tr.after(n); },
  addCol(cell) { const at = [...cell.parentElement.children].indexOf(cell); cell.closest('table').querySelectorAll('tr').forEach((tr) => { const c = tr.children[at]; if (c) c.after(newCellLike(c)); }); },
  delRow(cell) { const tr = cell.parentElement, table = cell.closest('table'); if (table.querySelectorAll('tr').length <= 1) table.remove(); else tr.remove(); },
  delCol(cell) { const at = [...cell.parentElement.children].indexOf(cell), table = cell.closest('table'); table.querySelectorAll('tr').forEach((tr) => tr.children[at]?.remove()); if (!table.querySelector('td,th')) table.remove(); },
  delTable(cell) { cell.closest('table').remove(); },
};

function tableMenu(anchor) {
  saveRange();
  const cell = currentCell();
  const op = (name) => () => { restoreRange(); const c = currentCell(); if (c) { tableOps[name](c); comp.dirty = true; } };
  const r = anchor.getBoundingClientRect();
  popupMenu([
    { label: 'Insert table…', run: insertTable }, '-',
    { label: 'Add row below', disabled: !cell, run: op('addRow') }, { label: 'Add column right', disabled: !cell, run: op('addCol') },
    { label: 'Delete row', disabled: !cell, run: op('delRow') }, { label: 'Delete column', disabled: !cell, run: op('delCol') },
    { label: 'Delete table', disabled: !cell, run: op('delTable') },
  ], r.left, r.bottom + 2);
}
