// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- composer editor: formatting toolbar, plain text and HTML output ---------- */
const safeHref = (v) => /^(https?:|mailto:)/i.test((v || '').trim());
const escHtml = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
const TEXT_BLOCKS = new Set(['DIV', 'P', 'UL', 'OL', 'LI', 'BLOCKQUOTE', 'TABLE', 'TR', 'TD']);

const sigIsHtml = (t) => /<(table|div|p|a|img|span|br|b|i|u|font|center|strong|em|ul|ol|li|h[1-6])[\s>/]/i.test(t || '');

// A signature is the owner's own HTML, shown as written; scripts, styles, forms and event handlers are removed.
function sanitizeSigHtml(html) {
  const doc = new DOMParser().parseFromString(html, 'text/html');
  doc.querySelectorAll('script,style,iframe,object,embed,link,meta,base,form,input,button,textarea,select').forEach((e) => e.remove());
  doc.querySelectorAll('*').forEach((e) => {
    for (const a of [...e.attributes]) {
      const bad = /^(href|src|background|action|formaction|xlink:href)$/i.test(a.name) && /^\s*(javascript|vbscript|data(?!:image\/))/i.test(a.value);
      if (/^on/i.test(a.name) || bad) e.removeAttribute(a.name);
    }
  });
  return doc.body.innerHTML;
}

const tidyLines = (t) => t.split('\n').map((l) => l.trim()).join('\n').replace(/\n{3,}/g, '\n\n').trim();

// The plain text part of the message, built from what the editor shows.
function editorText(root, collapse = false) {
  let out = '';
  const nl = () => { if (out && !out.endsWith('\n')) out += '\n'; };
  const walk = (n) => {
    if (n.nodeType === Node.TEXT_NODE) { const d = n.data.replace(/\u00a0/g, ' '); out += collapse ? d.replace(/\s+/g, ' ') : d; return; }
    if (n.nodeType !== Node.ELEMENT_NODE) return;
    const tag = n.tagName;
    if (tag === 'SCRIPT' || tag === 'STYLE') return;
    if (n.dataset && n.dataset.html) { nl(); out += '\n' + tidyLines(editorText(n, true)) + '\n'; return; }
    if (tag === 'BR') { out += '\n'; return; }
    if (tag === 'BLOCKQUOTE') {
      nl();
      out += editorText(n).replace(/\n+$/, '').split('\n').map((l) => '> ' + l).join('\n') + '\n';
      return;
    }
    if (TEXT_BLOCKS.has(tag)) nl();
    if (n.dataset && n.dataset.sig) out += '\n';
    if (tag === 'LI') out += n.parentNode.tagName === 'OL' ? `${[...n.parentNode.children].indexOf(n) + 1}. ` : '• ';
    n.childNodes.forEach(walk);
    if (tag === 'A') {
      const href = n.getAttribute('href');
      if (safeHref(href) && n.textContent.trim() !== href.trim()) out += ` (${href.trim()})`;
    }
    if (TEXT_BLOCKS.has(tag)) nl();
  };
  root.childNodes.forEach(walk);
  out = out.replace(/\n+$/, '');
  return out ? out + '\n' : '';
}

// The HTML part: only a fixed set of tags survives, everything else keeps its text.
function editorHtml(root) {
  const walk = (n) => {
    if (n.nodeType === Node.TEXT_NODE) return escHtml(n.data).replace(/\u00a0/g, '&nbsp;').replace(/\n/g, '<br>');
    if (n.nodeType !== Node.ELEMENT_NODE) return '';
    if (n.tagName === 'BR') return '<br>';
    if (n.tagName === 'SCRIPT' || n.tagName === 'STYLE') return '';
    if (n.dataset && n.dataset.html) return `<br><div>${sanitizeSigHtml(n.innerHTML)}</div>`;
    const kids = [...n.childNodes].map(walk).join('');
    switch (n.tagName) {
      case 'B': case 'STRONG': return `<b>${kids}</b>`;
      case 'I': case 'EM': return `<i>${kids}</i>`;
      case 'U': return `<u>${kids}</u>`;
      case 'UL': return `<ul>${kids}</ul>`;
      case 'OL': return `<ol>${kids}</ol>`;
      case 'LI': return `<li>${kids}</li>`;
      case 'BLOCKQUOTE': return `<blockquote style="margin:0 0 0 .5em;padding-left:.8em;border-left:3px solid #aaa">${kids}</blockquote>`;
      case 'A': return safeHref(n.getAttribute('href')) ? `<a href="${escHtml(n.getAttribute('href').trim())}">${kids}</a>` : kids;
      case 'DIV': case 'P': return (n.dataset.sig ? '<br>' : '') + `<div>${kids}</div>`;
      default: return kids;
    }
  };
  return [...root.childNodes].map(walk).join('');
}

const hasFormatting = (html) => /<(b|i|u|ul|ol|li|blockquote|a|table|img)[\s>]/.test(html);

function setEditorText(text) {
  const ed = $('#comp-body');
  ed.replaceChildren();
  ed.textContent = text || '';
}

function focusEditorStart() {
  const ed = $('#comp-body');
  ed.focus();
  const r = document.createRange();
  r.setStart(ed, 0);
  r.collapse(true);
  const sel = getSelection();
  sel.removeAllRanges();
  sel.addRange(r);
  ed.scrollTop = 0;
}

const FMT_STATE = { bold: 'bold', italic: 'italic', underline: 'underline', insertUnorderedList: 'ul', insertOrderedList: 'ol' };

function refreshFormatButtons() {
  const ed = $('#comp-body');
  const inside = ed.contains(getSelection().anchorNode);
  $$('#comp-fmt button[data-cmd]').forEach((b) => {
    const on = inside && FMT_STATE[b.dataset.cmd] && document.queryCommandState(b.dataset.cmd);
    b.setAttribute('aria-pressed', String(!!on));
  });
}

function formatLink() {
  const ed = $('#comp-body');
  const sel = getSelection();
  const saved = sel.rangeCount && ed.contains(sel.anchorNode) ? sel.getRangeAt(0).cloneRange() : null;
  let url = (prompt('Link address (https://… or mailto:…)', 'https://') || '').trim();
  if (!url || url === 'https://') return;
  if (!/^[a-z][a-z0-9+.-]*:/i.test(url)) url = 'https://' + url;
  if (!safeHref(url)) { setStatus('Only http, https and mailto links are allowed.', true); return; }
  ed.focus();
  if (saved) { sel.removeAllRanges(); sel.addRange(saved); }
  if (sel.isCollapsed) document.execCommand('insertHTML', false, `<a href="${escHtml(url)}">${escHtml(url)}</a>`);
  else document.execCommand('createLink', false, url);
  comp.dirty = true;
}

function formatCommand(cmd) {
  const ed = $('#comp-body');
  ed.focus();
  document.execCommand('styleWithCSS', false, false);
  if (cmd === 'link') formatLink();
  else if (cmd === 'quote') document.execCommand('formatBlock', false, 'blockquote');
  else if (cmd === 'clear') { document.execCommand('removeFormat'); document.execCommand('unlink'); }
  else document.execCommand(cmd);
  comp.dirty = true;
  refreshFormatButtons();
}

$$('#comp-fmt button[data-cmd]').forEach((b) => {
  b.addEventListener('mousedown', (e) => e.preventDefault());
  b.addEventListener('click', () => formatCommand(b.dataset.cmd));
});
document.addEventListener('selectionchange', () => { if ($('#dlg-compose').open) refreshFormatButtons(); });

// Pasted text goes in as plain text so no foreign markup or styles get into the message.
$('#comp-body').addEventListener('paste', (e) => {
  e.preventDefault();
  document.execCommand('insertText', false, (e.clipboardData || window.clipboardData).getData('text/plain'));
});
$('#comp-body').addEventListener('keydown', (e) => {
  if ((e.ctrlKey || e.metaKey) && !e.shiftKey && e.key.toLowerCase() === 'k') { e.preventDefault(); formatCommand('link'); }
});
