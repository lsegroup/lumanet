// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- address book ---------- */
function renderBooks() {
  const box = $('#books');
  const rows = [h('div', {
    class: `tree-row ${state.contacts.book === null ? 'selected' : ''}`, on: { click: () => { state.contacts.book = null; renderBooks(); loadContacts(); } },
  }, h('span', { class: 'twisty' }), h('span', { class: 'name', text: 'All contacts' }))];
  for (const b of state.books) {
    const on = state.contacts.book && state.contacts.book.href === b.href && state.contacts.book.account === b.account;
    rows.push(h('div', { class: `tree-row ${on ? 'selected' : ''}`, on: { click: () => { state.contacts.book = b; renderBooks(); loadContacts(); } } },
      h('span', { class: 'twisty' }), h('span', { class: 'name', text: `${b.name} (${b.account})`, title: b.href })));
  }
  box.replaceChildren(h('div', { class: 'tree' }, rows));
}

async function loadContacts() {
  const c = state.contacts, gen = ++c.gen, p = new URLSearchParams();
  const q = $('#contact-search').value.trim();
  if (q) p.set('q', q);
  if (c.book) { p.set('account', c.book.account); p.set('book', c.book.href); }
  try {
    const r = await api.get('/api/contacts?' + p);
    if (gen !== c.gen) return;
    c.items = r.contacts;
  } catch (e) { c.items = []; setStatus(e.message, true); }
  const box = $('#contact-list');
  if (!c.items.length) {
    box.replaceChildren(h('div', { class: 'empty' }, h('h3', { text: q ? 'No matching contacts' : 'No contacts yet' }),
      q ? null : h('div', {}, h('div', { text: 'There are no contacts in your address book yet.' }), h('div', { style: { 'margin-top': '12px' } }, h('button', { class: 'tool-btn primary', type: 'button', text: 'Import contacts…', on: { click: openImport } })))));
  } else {
    box.replaceChildren(...c.items.map((it) => h('div', {
      class: `contact ${c.selected === it.id ? 'selected' : ''}`, role: 'option', 'data-id': it.id, on: { click: () => selectContact(it.id) },
    }, h('div', { class: 'n', text: it.name || it.emails[0] || '(no name)' }),
       h('div', { class: 's', text: [it.org, it.emails[0]].filter(Boolean).join('  ·  ') }))));
  }
  updateStatusRight();
}

async function selectContact(id) {
  state.contacts.selected = id;
  $$('#contact-list .contact').forEach((r) => r.classList.toggle('selected', Number(r.dataset.id) === id));
  const pane = $('#contact-pane');
  try {
    const c = await api.get('/api/contacts/' + id);
    if (state.contacts.selected !== id) return;
    const rows = [];
    const add = (label, items) => items.forEach((it, i) => {
      rows.push(h('dt', { text: i === 0 ? label : '' }), h('dd', { text: it.value + (it.type ? `  (${it.type})` : '') }));
    });
    add('Email', c.emails); add('Phone', c.phones); add('Web', c.urls);
    c.addresses.forEach((a, i) => rows.push(h('dt', { text: i === 0 ? 'Address' : '' }), h('dd', { text: a })));
    if (c.note) rows.push(h('dt', { text: 'Note' }), h('dd', { text: c.note }));
    pane.replaceChildren(h('div', { class: 'card' },
      h('div', { class: 'avatar', text: (c.name || '?').trim().charAt(0).toUpperCase() }),
      h('h2', { text: c.name || '(no name)' }),
      h('div', { class: 'sub', text: [c.title, c.org].filter(Boolean).join(' · ') }),
      h('dl', {}, rows),
      h('div', { class: 'card-actions' },
        h('button', { class: 'tool-btn', type: 'button', text: 'Edit…', on: { click: () => openContact(c) } }),
        h('button', { class: 'tool-btn danger', type: 'button', text: 'Delete…', on: { click: () => deleteContact(c) } }))));
  } catch (e) {
    pane.replaceChildren(h('div', { class: 'empty' }, h('h3', { text: 'Cannot show this contact' }), h('div', { text: e.message })));
  }
}

let contactTimer = null;
$('#contact-search').addEventListener('input', () => { clearTimeout(contactTimer); contactTimer = setTimeout(loadContacts, 200); });
$('#contact-list').addEventListener('keydown', (e) => {
  const items = state.contacts.items;
  if (!items.length || !['ArrowDown', 'ArrowUp'].includes(e.key)) return;
  e.preventDefault();
  const i = items.findIndex((x) => x.id === state.contacts.selected);
  const n = e.key === 'ArrowDown' ? Math.min(items.length - 1, i + 1) : Math.max(0, i - 1);
  selectContact(items[n].id);
  $(`#contact-list [data-id="${items[n].id}"]`)?.scrollIntoView({ block: 'nearest' });
});
