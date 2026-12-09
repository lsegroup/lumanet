// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- composer editor: images, and the editor's own right-click menu ---------- */
const IMAGE_TYPES = ['image/png', 'image/jpeg', 'image/gif', 'image/webp'];
const MAX_IMAGE = 5 * 1024 * 1024;
const MAX_IMAGE_WIDTH = 600;

function insertImage(src, alt, width) {
  restoreRange();
  $('#comp-body').focus();
  const w = width ? ` width="${Math.min(width, MAX_IMAGE_WIDTH)}"` : '';
  document.execCommand('insertHTML', false, `<img src="${escHtml(src)}" alt="${escHtml(alt || '')}"${w} style="max-width:100%;height:auto"><br>`);
  comp.dirty = true;
}

function pickImageFile() {
  saveRange();
  $('#comp-imgfile').click();
}

$('#comp-imgfile').addEventListener('change', (e) => {
  const file = e.target.files[0];
  e.target.value = '';
  if (!file) return;
  const say = (text) => $('#comp-result').replaceChildren(h('span', { class: 'bad', text: '✗ ' + text }));
  if (!IMAGE_TYPES.includes(file.type)) { say('Choose a PNG, JPEG, GIF or WebP picture.'); return; }
  if (file.size > MAX_IMAGE) { say(`That picture is ${fmtSize(file.size)}; the limit is ${fmtSize(MAX_IMAGE)}.`); return; }
  const reader = new FileReader();
  reader.onload = () => {
    const probe = new Image();
    probe.onload = () => insertImage(reader.result, file.name.replace(/\.[^.]+$/, ''), probe.naturalWidth);
    probe.onerror = () => say('That picture could not be read.');
    probe.src = reader.result;
  };
  reader.readAsDataURL(file);
});

async function imageFromUrl() {
  saveRange();
  const v = await askFields('Insert image from the web', 'Insert', [
    { id: 'url', label: 'Address', value: 'https://', placeholder: 'https://example.com/picture.png' },
    { id: 'alt', label: 'Description', value: '', placeholder: 'shown if the picture is blocked (optional)' },
  ]);
  if (!v) return;
  const url = v.url.trim();
  if (!/^https?:\/\/[^\s"'<>]+$/i.test(url)) { setStatus('Only http and https picture addresses are allowed.', true); return; }
  insertImage(url, v.alt.trim(), 0);
}

function imageMenu(anchor) {
  saveRange();
  const r = anchor.getBoundingClientRect();
  popupMenu([{ label: 'Picture from this computer…', run: pickImageFile }, { label: 'Picture from a web address…', run: imageFromUrl }], r.left, r.bottom + 2);
}

// Pictures pasted or inserted as data: links travel inside the message as attached images (cid:), which every mail program shows.
function extractInlineImages(html) {
  const inline = [], seen = new Map();
  const out = html.replace(/src="data:image\/(png|jpeg|gif|webp);base64,([A-Za-z0-9+/=]+)"/g, (m, type, data) => {
    if (!seen.has(data)) {
      const n = inline.length + 1, ext = type === 'jpeg' ? 'jpg' : type;
      seen.set(data, `image${n}.${ext}@lumanet`);
      inline.push({ cid: seen.get(data), name: `image${n}.${ext}`, data });
    }
    return `src="cid:${seen.get(data)}"`;
  });
  return { html: out, inline };
}

async function pasteFromClipboard() {
  try {
    const text = await navigator.clipboard.readText();
    restoreRange();
    $('#comp-body').focus();
    document.execCommand('insertText', false, text);
    comp.dirty = true;
  } catch {
    $('#comp-result').replaceChildren(h('span', { class: 'bad', text: '✗ The system would not hand over the clipboard here. Press Ctrl+V to paste.' }));
  }
}

function editorMenuItems() {
  const has = !!savedRange && !savedRange.collapsed;
  const exec = (cmd) => () => { restoreRange(); $('#comp-body').focus(); document.execCommand(cmd); comp.dirty = true; };
  return [
    { label: 'Cut', key: 'Ctrl+X', disabled: !has, run: exec('cut') },
    { label: 'Copy', key: 'Ctrl+C', disabled: !has, run: exec('copy') },
    { label: 'Paste', key: 'Ctrl+V', run: pasteFromClipboard },
    { label: 'Select all', key: 'Ctrl+A', run: () => { $('#comp-body').focus(); document.execCommand('selectAll'); } },
    '-',
    { label: 'Insert picture from this computer…', run: pickImageFile },
    { label: 'Insert picture from a web address…', run: imageFromUrl },
    { label: 'Insert horizontal line', run: () => runFormat('insertHorizontalRule') },
    { label: 'Insert table…', run: insertTable },
    { label: 'Insert link…', key: 'Ctrl+K', run: formatLink },
    '-',
    { label: 'Clear formatting', run: () => { runFormat('removeFormat'); document.execCommand('unlink'); } },
  ];
}

$('#comp-body').addEventListener('contextmenu', (e) => {
  e.preventDefault();
  saveRange();
  popupMenu(editorMenuItems(), e.clientX, e.clientY);
});
