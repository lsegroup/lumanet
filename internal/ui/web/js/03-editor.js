// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- composer editor: plain text and HTML output ---------- */
const safeHref = (v) => /^(https?:|mailto:)/i.test((v || '').trim());
const escHtml = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
const TEXT_BLOCKS = new Set(['DIV', 'P', 'UL', 'OL', 'LI', 'BLOCKQUOTE', 'TABLE', 'TR', 'TD', 'TH', 'H1', 'H2', 'H3']);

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
    if (n.nodeType === Node.TEXT_NODE) { const d = n.data.replace(/ /g, ' '); out += collapse ? d.replace(/\s+/g, ' ') : d; return; }
    if (n.nodeType !== Node.ELEMENT_NODE) return;
    const tag = n.tagName;
    if (tag === 'SCRIPT' || tag === 'STYLE') return;
    if (n.dataset && n.dataset.html) { nl(); out += '\n' + tidyLines(editorText(n, true)) + '\n'; return; }
    if (tag === 'BR') { out += '\n'; return; }
    if (tag === 'HR') { nl(); out += '----------\n'; return; }
    if (tag === 'TABLE' && !collapse) {
      nl();
      for (const tr of n.querySelectorAll('tr')) {
        const cells = [...tr.children].filter((c) => /^T[DH]$/.test(c.tagName)).map((c) => tidyLines(editorText(c, true)).replace(/\n+/g, ' '));
        out += cells.join(' | ') + '\n';
      }
      return;
    }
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

// Only these style properties and plain values leave the editor.
const STYLE_PROPS = new Set(['color', 'background-color', 'background', 'font-family', 'font-size', 'font-weight', 'font-style', 'text-decoration',
  'text-align', 'vertical-align', 'line-height', 'border', 'border-top', 'border-right', 'border-bottom', 'border-left', 'border-color', 'border-width',
  'border-style', 'border-collapse', 'padding', 'padding-top', 'padding-right', 'padding-bottom', 'padding-left', 'margin', 'margin-top', 'margin-right',
  'margin-bottom', 'margin-left', 'width', 'height', 'min-width', 'max-width', 'white-space']);
const SAFE_VALUE = /^[\w\s#%.,()+\-'"/]+$/;

function cleanStyle(text) {
  const out = [];
  for (const decl of String(text || '').split(';')) {
    const i = decl.indexOf(':');
    if (i < 0) continue;
    const prop = decl.slice(0, i).trim().toLowerCase(), val = decl.slice(i + 1).trim();
    if (!STYLE_PROPS.has(prop) || !val || !SAFE_VALUE.test(val) || /url\(|expression|javascript|@import/i.test(val)) continue;
    out.push(`${prop}:${val}`);
  }
  return out.join(';');
}

const FONT_PX = { 1: '10px', 2: '13px', 3: '16px', 4: '18px', 5: '24px', 6: '32px', 7: '48px' };
const COLOR_VALUE = /^(#[0-9a-f]{3,8}|[a-z]{3,20})$/i;

function styleAttr(n, extra) {
  const s = cleanStyle((n.getAttribute('style') || '') + (extra ? ';' + extra : ''));
  return s ? ` style="${escHtml(s)}"` : '';
}

const numAttr = (n, name, max) => { const v = n.getAttribute(name); return v && /^\d{1,4}$/.test(v) && Number(v) <= max ? ` ${name}="${v}"` : ''; };
const IMG_SRC = /^(data:image\/(png|jpeg|gif|webp);base64,[A-Za-z0-9+/=]+|https?:\/\/[^\s"'<>]+)$/i;

// The HTML part: only a fixed set of tags, attributes and styles survives; everything else keeps its text.
function editorHtml(root) {
  const walk = (n) => {
    if (n.nodeType === Node.TEXT_NODE) return escHtml(n.data).replace(/ /g, '&nbsp;').replace(/\n/g, '<br>');
    if (n.nodeType !== Node.ELEMENT_NODE) return '';
    const tag = n.tagName;
    if (tag === 'BR') return '<br>';
    if (tag === 'HR') return '<hr>';
    if (tag === 'IMG') {
      const src = n.getAttribute('src') || '';
      return IMG_SRC.test(src) ? `<img src="${escHtml(src)}" alt="${escHtml(n.getAttribute('alt') || '')}"${numAttr(n, 'width', 2000)}${numAttr(n, 'height', 2000)}${styleAttr(n)}>` : '';
    }
    if (tag === 'SCRIPT' || tag === 'STYLE') return '';
    if (n.dataset && n.dataset.html) return `<br><div>${sanitizeSigHtml(n.innerHTML)}</div>`;
    const kids = [...n.childNodes].map(walk).join('');
    switch (tag) {
      case 'B': case 'STRONG': return `<b${styleAttr(n)}>${kids}</b>`;
      case 'I': case 'EM': return `<i${styleAttr(n)}>${kids}</i>`;
      case 'U': return `<u${styleAttr(n)}>${kids}</u>`;
      case 'S': case 'STRIKE': case 'DEL': return `<s${styleAttr(n)}>${kids}</s>`;
      case 'SUB': return `<sub>${kids}</sub>`;
      case 'SUP': return `<sup>${kids}</sup>`;
      case 'SPAN': { const st = styleAttr(n); return st ? `<span${st}>${kids}</span>` : kids; }
      case 'FONT': {
        const extra = [];
        if (COLOR_VALUE.test(n.getAttribute('color') || '')) extra.push('color:' + n.getAttribute('color'));
        if (FONT_PX[n.getAttribute('size')]) extra.push('font-size:' + FONT_PX[n.getAttribute('size')]);
        if (n.getAttribute('face') && SAFE_VALUE.test(n.getAttribute('face'))) extra.push('font-family:' + n.getAttribute('face'));
        const st = styleAttr(n, extra.join(';'));
        return st ? `<span${st}>${kids}</span>` : kids;
      }
      case 'UL': case 'OL': case 'LI': { const t = tag.toLowerCase(); return `<${t}${styleAttr(n)}>${kids}</${t}>`; }
      case 'BLOCKQUOTE': return `<blockquote style="margin:0 0 0 .5em;padding-left:.8em;border-left:3px solid #aaa">${kids}</blockquote>`;
      case 'H1': case 'H2': case 'H3': { const t = tag.toLowerCase(); return `<${t}${styleAttr(n)}>${kids}</${t}>`; }
      case 'A': return safeHref(n.getAttribute('href')) ? `<a href="${escHtml(n.getAttribute('href').trim())}"${styleAttr(n)}>${kids}</a>` : kids;
      case 'DIV': case 'P': return `<div${styleAttr(n)}>${kids}</div>`;
      case 'TABLE': return `<table${styleAttr(n, 'border-collapse:collapse')}${numAttr(n, 'border', 20)}${numAttr(n, 'cellpadding', 50)}${numAttr(n, 'cellspacing', 50)}>${kids}</table>`;
      case 'THEAD': case 'TBODY': case 'TFOOT': { const t = tag.toLowerCase(); return `<${t}>${kids}</${t}>`; }
      case 'TR': return `<tr${styleAttr(n)}>${kids}</tr>`;
      case 'TD': case 'TH': { const t = tag.toLowerCase(); return `<${t}${numAttr(n, 'colspan', 50)}${numAttr(n, 'rowspan', 50)}${styleAttr(n)}>${kids}</${t}>`; }
      default: return kids;
    }
  };
  return [...root.childNodes].map(walk).join('');
}

const hasFormatting = (html) => /<(b|i|u|s|sub|sup|ul|ol|li|blockquote|a|table|img|hr|h[1-3]|span|font)[\s>]|\sstyle="/.test(html);

let savedRange = null;

function setEditorText(text) {
  const ed = $('#comp-body');
  ed.replaceChildren();
  if (text) ed.textContent = text; else ed.append(h('div', {}, h('br')));
  savedRange = null;
}

function focusEditorStart() {
  const ed = $('#comp-body');
  ed.focus();
  const r = document.createRange();
  let n = ed;
  while (n.firstChild && n.firstChild.nodeType === Node.ELEMENT_NODE && n.firstChild.tagName !== 'BR') n = n.firstChild;
  r.setStart(n, 0);
  r.collapse(true);
  const sel = getSelection();
  sel.removeAllRanges();
  sel.addRange(r);
  ed.scrollTop = 0;
}

function saveRange() {
  const sel = getSelection();
  if (sel.rangeCount && $('#comp-body').contains(sel.anchorNode)) savedRange = sel.getRangeAt(0).cloneRange();
}

function restoreRange() {
  if (!savedRange) return;
  const sel = getSelection();
  sel.removeAllRanges();
  sel.addRange(savedRange);
}

// Pasted text goes in as plain text so no foreign markup or styles get into the message.
$('#comp-body').addEventListener('paste', (e) => {
  e.preventDefault();
  document.execCommand('insertText', false, (e.clipboardData || window.clipboardData).getData('text/plain'));
});
