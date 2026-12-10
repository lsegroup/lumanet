// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- remote images and trusted sources ---------- */
const DOMAIN_RE = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$/;

function normalizeDomain(v) {
  const d = String(v || '').trim().toLowerCase().replace(/^[a-z]+:\/\//, '').replace(/^.*@/, '').replace(/^\*\./, '').replace(/[/?#:].*$/, '');
  return DOMAIN_RE.test(d) ? d : '';
}

function trustedList() { return (store.get('trustedSources', '') || '').split(/[\n,;\s]+/).map(normalizeDomain).filter(Boolean); }
function ownDomains() { return [...new Set((state.accounts || []).map((a) => normalizeDomain(a.email)).filter(Boolean))]; }
const covers = (t, domain) => domain === t || domain.endsWith('.' + t);
function isTrusted(domain) { return [...ownDomains(), ...trustedList()].some((t) => covers(t, domain)); }

// Saved at once (not through the delayed store.set) because the message is fetched again right after.
// Saves run one after the other so the last change always wins.
let trustSave = Promise.resolve();
function saveTrusted(list) {
  const value = [...new Set(list)].join('\n');
  clearTimeout(store.timers.trustedSources);
  store.prefs.trustedSources = value;
  const run = trustSave.then(() => api.post('/api/prefs', { key: 'trustedSources', value })).then((r) => { announce({ type: 'prefs' }); return r; });
  trustSave = run.catch(() => {});
  return run;
}

async function setTrust(domain, on) {
  const rest = trustedList().filter((t) => t !== domain);
  await saveTrusted(on ? [...rest, domain] : rest);
}

function reloadCurrentMessage() {
  const c = state.mail.current;
  if (c) showMessage(c.id);
}

function trustItem(domain, label) {
  const exact = trustedList().includes(domain), via = !exact && isTrusted(domain);
  return {
    label: label + (via ? (ownDomains().some((t) => covers(t, domain)) ? ' (your own domain, always trusted)' : ' (trusted through its main domain)') : ''), checked: exact || via, disabled: via,
    run: async () => { try { await setTrust(domain, !exact); reloadCurrentMessage(); } catch (e) { setStatus(e.message, true); } },
  };
}

function trustMenuItems(msg) {
  const items = [];
  if (msg.fromDomain) items.push(trustItem(msg.fromDomain, `Trust the sender ${msg.fromDomain}: show all its images`));
  for (const r of msg.remote || []) if (r.domain !== msg.fromDomain) items.push(trustItem(r.domain, `Trust the image source ${r.domain}`));
  items.push('-', { label: 'Manage trusted sources…', run: () => openSettings('trusted') });
  return items;
}

const IMAGE_STATE_TEXT = {
  blocked: 'Remote images are blocked',
  all: 'Remote images are shown for this message',
  sender: 'Remote images are shown because you trust the sender',
  trusted: 'Remote images are shown from your trusted sources',
  partial: 'Some remote images are shown (trusted sources only)',
};

// What to show, hide or trust, as a menu. Nothing about images is shown inside the message itself.
function imagesMenuItems(msg) {
  const loaded = msg.images !== 'blocked';
  const n = msg.remote.length;
  return [
    { label: `${IMAGE_STATE_TEXT[msg.images] || IMAGE_STATE_TEXT.blocked} (${n} source${n === 1 ? '' : 's'})`, disabled: true },
    { label: loaded ? 'Hide images' : 'Show images', run: () => showMessage(msg.id, loaded ? 'none' : 'all') },
    '-',
    ...trustMenuItems(msg),
  ];
}

// The "Images" button in the message toolbar; only messages with remote images have it.
function imagesButton(msg) {
  if (!msg.remote || !msg.remote.length) return null;
  const loaded = msg.images !== 'blocked';
  return h('button', {
    id: 'btn-images-menu', class: 'tool-btn', type: 'button', text: loaded ? 'Images shown ▾' : 'Images blocked ▾', 'aria-pressed': String(loaded),
    title: 'Show or hide the remote images of this message, and choose sources to trust',
    on: { click: (e) => { e.stopPropagation(); const r = e.currentTarget.getBoundingClientRect(); popupMenu(imagesMenuItems(msg), r.left, r.bottom + 2); } },
  });
}
