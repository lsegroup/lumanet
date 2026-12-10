// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- mail: reading pane ---------- */
const SHOW_RECIPIENTS = 3;

function showPlaceholder() {
  $('#message-pane').replaceChildren(h('div', { class: 'empty placeholder' }, h('div', { text: 'Select a message to read it.' })));
}

// More than SHOW_RECIPIENTS people: the first few, then a link to the full list.
function recipientRow(label, list, msg) {
  if (!list || !list.length) return null;
  const more = list.length - SHOW_RECIPIENTS;
  return [h('dt', { text: label }), h('dd', {}, list.slice(0, SHOW_RECIPIENTS).join(', '),
    more > 0 ? [` and ${more} more `, h('button', { class: 'linklike', type: 'button', text: '[view all]', on: { click: () => showRecipients(msg) } })] : null)];
}

function showRecipients(msg) {
  const section = (title, list) => (list && list.length ? [h('h3', { text: `${title} (${list.length})` }), h('ul', { class: 'rcpt-list' }, list.map((a) => h('li', { text: a })))] : []);
  $('#rcpt-body').replaceChildren(...section('To', msg.toList), ...section('Cc', msg.ccList));
  $('#dlg-recipients').showModal();
}

async function showMessage(id, images) {
  const inReader = readerOpen();
  const pane = inReader ? $('#reader-pane') : $('#message-pane');
  try {
    const msg = await api.get('/api/messages/' + id + (images ? '?images=' + images : ''));
    if (state.mail.selected !== id || readerOpen() !== inReader) return;
    const meta = h('dl', { class: 'msg-meta' },
      h('dt', { text: 'From' }), h('dd', { text: msg.from }),
      recipientRow('To', msg.toList, msg),
      recipientRow('Cc', msg.ccList, msg),
      h('dt', { text: 'Date' }), h('dd', { text: msg.date ? new Date(msg.date).toLocaleString([], { dateStyle: 'full', timeStyle: 'short' }) : '' }),
      h('dt', { text: 'In' }), h('dd', { text: `${msg.account} · ${msg.folder}` }));
    state.mail.shown = msg;
    if (READER_ID) {
      document.title = msg.subject || '(no subject)';
      Object.assign(state.mail.items[0], { account: msg.account, folder: msg.folder });
    }
    const item = state.mail.items.find((x) => x.id === id);
    state.mail.current = { id, account: msg.account, unread: item ? item.unread : false, flagged: item ? item.flagged : false };
    const actions = h('div', { class: 'msg-actions' },
      inReader ? h('button', { id: 'btn-reader-close', class: 'tool-btn primary', type: 'button', text: '← Close', title: 'Back to the list (Esc)', on: { click: closeReader } }) : null,
      h('button', { class: 'tool-btn', type: 'button', text: 'Reply', on: { click: () => replyTo('reply') } }),
      h('button', { class: 'tool-btn', type: 'button', text: 'Reply all', on: { click: () => replyTo('all') } }),
      h('button', { class: 'tool-btn', type: 'button', text: 'Forward', on: { click: () => replyTo('forward') } }),
      h('button', { class: 'tool-btn', type: 'button', text: 'Redirect…', title: 'Send this message on to someone else, unchanged', on: { click: openRedirect } }),
      h('button', { id: 'btn-star', class: 'tool-btn' + (state.mail.current.flagged ? ' on' : ''), type: 'button', title: 'Star', text: state.mail.current.flagged ? '★ Starred' : '☆ Star', on: { click: () => actOn(state.mail.current && state.mail.current.flagged ? 'unstar' : 'star') } }),
      h('button', { class: 'tool-btn', type: 'button', text: 'Mark unread', on: { click: () => actOn('unread') } }),
      h('button', { id: 'btn-spam', class: 'tool-btn', type: 'button', title: 'Move to the Junk folder', text: spamLabel(), on: { click: () => actOn('junk') } }),
      h('button', { class: 'tool-btn', type: 'button', text: 'Print', on: { click: () => printCurrent() } }),
      h('button', { class: 'tool-btn', type: 'button', text: 'Archive', on: { click: () => actOn('archive') } }),
      h('button', { class: 'tool-btn danger', type: 'button', text: 'Delete', on: { click: () => actOn('trash') } }),
      imagesButton(msg),
      h('button', { id: 'btn-more', class: 'tool-btn', type: 'button', text: 'More ▾', title: 'All actions for this message', on: { click: (e) => { e.stopPropagation(); const r = e.currentTarget.getBoundingClientRect(); popupMenu(messageMenuItems(), r.left, r.bottom + 2); } } }));
    const head = h('div', { class: 'msg-head', on: { contextmenu: (e) => { e.preventDefault(); popupMenu(messageMenuItems(), e.clientX, e.clientY); } } }, actions, h('h2', { text: msg.subject || '(no subject)' }), meta,
      attachmentChips(id, msg.attachments), inviteCards(msg));
    const body = h('div', { class: 'msg-body' });
    if (msg.frameUrl) {
      body.append(h('iframe', { sandbox: 'allow-popups allow-popups-to-escape-sandbox', referrerpolicy: 'no-referrer', title: 'Message content', src: msg.frameUrl }));
    } else {
      body.append(h('pre', { text: msg.text }));
    }
    pane.replaceChildren(head, body);
    if (item && item.unread && store.get('markRead', '1') === '1') setFlags(id, { seen: true });
  } catch (e) {
    pane.replaceChildren(h('div', { class: 'empty' }, h('h3', { text: 'Cannot show this message' }), h('div', { text: e.message })));
  }
}

