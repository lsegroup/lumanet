// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- composer: quoting the original message in a reply or forward ---------- */
const QUOTE_KEEP_ATTRS = new Set(['colspan', 'rowspan', 'border', 'cellpadding', 'cellspacing', 'width', 'height', 'alt', 'align', 'valign', 'bgcolor', 'color']);
const DATA_IMG = /^data:image\/(png|jpeg|gif|webp);base64,/i;
const TABLE_PARTS = new Set(['TABLE', 'TBODY', 'THEAD', 'TFOOT', 'TR', 'UL', 'OL']);

// The original's HTML, reduced to what the editor can show and send: no scripts, no remote pictures
// (they would be fetched again by everybody who gets the reply), only safe links and styles.
function sanitizeQuoteHtml(html) {
  const doc = new DOMParser().parseFromString(html, 'text/html');
  doc.querySelectorAll('script,style,head,title,iframe,object,embed,link,meta,base,form,input,button,textarea,select,svg,video,audio,canvas,noscript').forEach((e) => e.remove());
  for (const e of [...doc.body.querySelectorAll('*')]) {
    if (e.tagName === 'IMG' && !DATA_IMG.test(e.getAttribute('src') || '')) { e.remove(); continue; }
    for (const a of [...e.attributes]) {
      const n = a.name.toLowerCase();
      if (n === 'style') { const st = cleanStyle(a.value); if (st) e.setAttribute('style', st); else e.removeAttribute('style'); }
      else if (n === 'href' && e.tagName === 'A') { if (!safeHref(a.value)) e.removeAttribute('href'); }
      else if (n === 'src' && e.tagName === 'IMG') continue;
      else if (!QUOTE_KEEP_ATTRS.has(n)) e.removeAttribute(n);
    }
  }
  // HTML source has line breaks between tags; in the editor they must not show up as blank lines.
  const walker = doc.createTreeWalker(doc.body, NodeFilter.SHOW_TEXT);
  const texts = [];
  while (walker.nextNode()) texts.push(walker.currentNode);
  for (const t of texts) {
    if (t.parentElement && t.parentElement.closest('pre')) continue;
    t.data = t.data.replace(/[ \t\r\n\f]+/g, ' ');
    if (!t.data.trim() && t.parentElement && TABLE_PARTS.has(t.parentElement.tagName)) t.remove();
  }
  return doc.body.innerHTML;
}

// What a reply or forward starts with: an empty line for the writer, then the original, quoted (reply) or plain (forward).
function buildQuoteNodes(pre) {
  const nodes = [h('div', {}, h('br'))];
  if (!pre.attribution || !(pre.quoteHtml || pre.quoteText)) return nodes;
  const box = h(pre.mode === 'forward' ? 'div' : 'blockquote', { 'data-quote': '1' });
  if (pre.quoteHtml && pre.quoteHtml.trim()) box.innerHTML = sanitizeQuoteHtml(pre.quoteHtml);
  else for (const line of String(pre.quoteText).replace(/\r\n?/g, '\n').replace(/\n+$/, '').split('\n')) box.append(h('div', { style: { 'white-space': 'pre-wrap' } }, line || h('br')));
  nodes.push(h('div', { text: pre.attribution }), box);
  return nodes;
}

function setEditorNodes(nodes) {
  const ed = $('#comp-body');
  ed.replaceChildren(...nodes);
  savedRange = null;
}
