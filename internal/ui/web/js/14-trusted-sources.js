// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- settings: trusted sources ---------- */
function renderTrustedTab() {
  const list = trustedList(), own = ownDomains();
  const result = h('span', { id: 'trust-result', role: 'status' });
  const input = h('input', { id: 'trust-add', placeholder: 'example.com', 'aria-label': 'Domain to trust', autocomplete: 'off', spellcheck: 'false' });
  const add = async () => {
    const d = normalizeDomain(input.value);
    if (!d) { result.replaceChildren(h('span', { class: 'bad', text: '  ✗ Enter a domain such as example.com' })); return; }
    try { await saveTrusted([...trustedList(), d]); renderTrustedTab(); } catch (e) { result.replaceChildren(h('span', { class: 'bad', text: '  ✗ ' + e.message })); }
  };
  input.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); add(); } });
  const rows = list.map((d) => h('tr', {}, h('td', { text: d }),
    h('td', {}, h('button', { class: 'tool-btn', type: 'button', text: 'Remove', 'aria-label': `Remove ${d}`,
      on: { click: async () => { try { await saveTrusted(trustedList().filter((t) => t !== d)); renderTrustedTab(); } catch (e) { setStatus(e.message, true); } } } }))));
  const ownRows = own.map((d) => h('tr', {}, h('td', { text: d }), h('td', { class: 'muted', text: 'Your own account domain: always trusted' })));
  $('#tab-trusted').replaceChildren(
    h('h3', { text: 'Trusted sources' }),
    h('p', { class: 'sub', text: 'Remote images load by themselves from these domains, and in every message sent from an address in them. Everything else stays blocked until you press Show images.' }),
    h('div', { class: 'set-row' }, h('span', { text: 'Add a domain' }), h('div', { class: 'inline' }, input, h('button', { class: 'tool-btn primary', type: 'button', text: 'Add', on: { click: add } }), result)),
    list.length || own.length
      ? h('table', { class: 'acc-table trust-table' }, h('thead', {}, h('tr', {}, h('th', { text: 'Trusted domain' }), h('th', { text: '' }))), h('tbody', {}, ownRows, rows))
      : h('p', { class: 'muted', text: 'No trusted sources yet. Open a message with blocked images and use Trust ▾ to add its sender or image sources.' }),
    h('p', { class: 'muted small', text: 'A domain also covers its subdomains: trusting example.com includes img.example.com.' }));
}
