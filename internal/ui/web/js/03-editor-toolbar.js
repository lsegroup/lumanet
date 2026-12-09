// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- composer editor: formatting toolbar ---------- */
const FONTS = [['', 'Font'], ['Arial, Helvetica, sans-serif', 'Arial'], ['Verdana, Geneva, sans-serif', 'Verdana'], ['Tahoma, sans-serif', 'Tahoma'],
  ['Georgia, serif', 'Georgia'], ['"Times New Roman", Times, serif', 'Times New Roman'], ['"Courier New", monospace', 'Courier New']];
const SIZES = [['', 'Size'], ['1', 'Tiny'], ['2', 'Small'], ['3', 'Normal'], ['4', 'Medium'], ['5', 'Large'], ['6', 'Huge']];
const PALETTE = ['#000000', '#434343', '#666666', '#999999', '#b7b7b7', '#cccccc', '#efefef', '#ffffff',
  '#e60000', '#ff9900', '#ffff00', '#008a00', '#0066cc', '#9933ff', '#ff00ff', '#00b8d4',
  '#ff6666', '#ffc266', '#ffff66', '#66b966', '#66a3e0', '#c285ff', '#ff66ff', '#66d9e8',
  '#8b0000', '#a64d00', '#8a8a00', '#004d00', '#003d7a', '#4d0099', '#800080', '#00606e'];
const CSS_COMMANDS = new Set(['foreColor', 'hiliteColor', 'fontName', 'fontSize', 'justifyLeft', 'justifyCenter', 'justifyRight', 'justifyFull']);
const STATE_COMMANDS = ['bold', 'italic', 'underline', 'strikeThrough', 'insertUnorderedList', 'insertOrderedList', 'justifyLeft', 'justifyCenter', 'justifyRight'];

function runFormat(cmd, value) {
  restoreRange();
  $('#comp-body').focus();
  document.execCommand('styleWithCSS', false, CSS_COMMANDS.has(cmd));
  if (cmd === 'hiliteColor' && !document.execCommand('hiliteColor', false, value)) document.execCommand('backColor', false, value);
  else if (cmd !== 'hiliteColor') document.execCommand(cmd, false, value);
  comp.dirty = true;
  saveRange();
  refreshFormatButtons();
}

function alignIcon(kind) {
  const ns = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(ns, 'svg');
  svg.setAttribute('viewBox', '0 0 16 12'); svg.setAttribute('width', '16'); svg.setAttribute('height', '12'); svg.setAttribute('aria-hidden', 'true');
  [[0, 16], [3, 10], [6, 16], [9, 10]].forEach(([y, w]) => {
    const x = kind === 'left' ? 0 : kind === 'right' ? 16 - w : (16 - w) / 2;
    const r = document.createElementNS(ns, 'rect');
    r.setAttribute('x', x); r.setAttribute('y', y); r.setAttribute('width', w); r.setAttribute('height', 1.6); r.setAttribute('fill', 'currentColor');
    svg.append(r);
  });
  return svg;
}

let colorPop = null;
function closeColorPop() { if (colorPop) { colorPop.remove(); colorPop = null; } }

function openColorPop(btn, cmd) {
  const reopen = !(colorPop && colorPop.dataset.cmd === cmd);
  closeColorPop();
  if (!reopen) return;
  saveRange();
  const pick = (c) => { closeColorPop(); runFormat(cmd, c); };
  const custom = h('input', { class: 'color-hex', placeholder: '#rrggbb', maxlength: '7', 'aria-label': 'Color as #rrggbb', autocomplete: 'off', spellcheck: 'false' });
  const apply = () => { if (/^#[0-9a-f]{6}$/i.test(custom.value.trim())) pick(custom.value.trim()); else custom.classList.add('bad'); };
  custom.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); apply(); } else if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); closeColorPop(); } });
  colorPop = h('div', { class: 'color-pop', role: 'dialog', 'aria-label': cmd === 'foreColor' ? 'Text color' : 'Highlight color', 'data-cmd': cmd },
    h('div', { class: 'swatches' }, PALETTE.map((c) => h('button', { class: 'swatch', type: 'button', title: c, 'aria-label': c, style: { background: c }, on: { mousedown: (e) => e.preventDefault(), click: () => pick(c) } }))),
    cmd === 'hiliteColor' ? h('button', { class: 'tool-btn', type: 'button', text: 'No highlight', on: { mousedown: (e) => e.preventDefault(), click: () => pick('transparent') } }) : null,
    h('div', { class: 'color-custom' }, custom, h('button', { class: 'tool-btn', type: 'button', text: 'Apply', on: { click: apply } })));
  $('#dlg-compose').append(colorPop);
  const r = btn.getBoundingClientRect(), w = colorPop.getBoundingClientRect().width;
  colorPop.style.left = Math.max(4, Math.min(r.left, innerWidth - w - 4)) + 'px';
  colorPop.style.top = r.bottom + 2 + 'px';
}
document.addEventListener('mousedown', (e) => { if (colorPop && !colorPop.contains(e.target) && !e.target.closest('[data-color]')) closeColorPop(); });
window.addEventListener('blur', closeColorPop);

async function formatLink() {
  saveRange();
  const hasText = !!savedRange && !savedRange.collapsed;
  const v = await askFields('Insert link', 'Insert', [
    { id: 'url', label: 'Address', value: 'https://', placeholder: 'https://… or mailto:…' },
    ...(hasText ? [] : [{ id: 'text', label: 'Text', value: '', placeholder: 'shown text (optional)' }]),
  ]);
  if (!v) return;
  let url = v.url.trim();
  if (!url || url === 'https://') return;
  if (!/^[a-z][a-z0-9+.-]*:/i.test(url)) url = 'https://' + url;
  if (!safeHref(url)) { setStatus('Only http, https and mailto links are allowed.', true); return; }
  restoreRange();
  $('#comp-body').focus();
  if (hasText) document.execCommand('createLink', false, url);
  else document.execCommand('insertHTML', false, `<a href="${escHtml(url)}">${escHtml((v.text || '').trim() || url)}</a>`);
  comp.dirty = true;
}

const iconBtn = (cmd, title, glyph, extra) => h('button', { class: 'tool-btn fmt-btn', type: 'button', 'data-cmd': cmd, title, 'aria-label': title, ...extra }, glyph);

function buildToolbar() {
  const bar = $('#comp-fmt');
  const select = (cmd, options, title) => {
    const sel = h('select', { class: 'fmt-select', 'data-cmd': cmd, title, 'aria-label': title }, options.map(([v, l]) => h('option', { value: v, text: l })));
    sel.addEventListener('change', () => { if (sel.value) runFormat(cmd, sel.value); sel.value = ''; });
    return sel;
  };
  const sep = () => h('span', { class: 'comp-sep', 'aria-hidden': 'true' });
  const swatchBtn = (cmd, title, glyph) => iconBtn(cmd, title, glyph, { 'data-color': '1', on: { click: (e) => openColorPop(e.currentTarget, cmd) } });
  bar.replaceChildren(
    iconBtn('undo', 'Undo (Ctrl+Z)', '↶'), iconBtn('redo', 'Redo (Ctrl+Y)', '↷'), sep(),
    select('fontName', FONTS, 'Font'), select('fontSize', SIZES, 'Text size'), sep(),
    iconBtn('bold', 'Bold (Ctrl+B)', h('b', { text: 'B' })), iconBtn('italic', 'Italic (Ctrl+I)', h('i', { text: 'I' })),
    iconBtn('underline', 'Underline (Ctrl+U)', h('u', { text: 'U' })), iconBtn('strikeThrough', 'Strikethrough', h('s', { text: 'S' })), sep(),
    swatchBtn('foreColor', 'Text color', h('span', { class: 'glyph-a', text: 'A' })), swatchBtn('hiliteColor', 'Highlight color', h('span', { class: 'glyph-hl', text: 'ab' })), sep(),
    iconBtn('justifyLeft', 'Align left', alignIcon('left')), iconBtn('justifyCenter', 'Align center', alignIcon('center')), iconBtn('justifyRight', 'Align right', alignIcon('right')), sep(),
    iconBtn('insertUnorderedList', 'Bulleted list', '• List'), iconBtn('insertOrderedList', 'Numbered list', '1. List'),
    iconBtn('outdent', 'Decrease indent', '⇤'), iconBtn('indent', 'Increase indent', '⇥'), iconBtn('quote', 'Quote', '❝'), sep(),
    iconBtn('link', 'Insert link (Ctrl+K)', '🔗 Link'), iconBtn('image', 'Insert a picture', '🖼 Image ▾'), iconBtn('table', 'Insert or edit a table', 'Table ▾'), iconBtn('insertHorizontalRule', 'Insert a horizontal line', '― Line'),
    iconBtn('clear', 'Clear formatting', 'Tx'));
  $$('#comp-fmt button[data-cmd]').forEach((b) => {
    b.addEventListener('mousedown', (e) => e.preventDefault());
    if (b.dataset.color) return;
    b.addEventListener('click', (e) => {
      e.stopPropagation();
      const cmd = b.dataset.cmd;
      if (cmd === 'link') formatLink();
      else if (cmd === 'table') tableMenu(b);
      else if (cmd === 'image') imageMenu(b);
      else if (cmd === 'quote') runFormat('formatBlock', 'blockquote');
      else if (cmd === 'clear') { runFormat('removeFormat'); document.execCommand('unlink'); }
      else runFormat(cmd);
    });
  });
}

function refreshFormatButtons() {
  const inside = $('#comp-body').contains(getSelection().anchorNode);
  $$('#comp-fmt button[data-cmd]').forEach((b) => {
    if (!STATE_COMMANDS.includes(b.dataset.cmd)) return;
    b.setAttribute('aria-pressed', String(inside && document.queryCommandState(b.dataset.cmd)));
  });
}

buildToolbar();
document.addEventListener('selectionchange', () => { if ($('#dlg-compose').open) { saveRange(); refreshFormatButtons(); } });
$('#comp-body').addEventListener('keydown', (e) => {
  if ((e.ctrlKey || e.metaKey) && !e.shiftKey && e.key.toLowerCase() === 'k') { e.preventDefault(); formatLink(); }
});
