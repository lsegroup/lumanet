// SPDX-License-Identifier: Apache-2.0
//
// Browser smoke test for the lumanet web UI (needs Node 22+ and Chromium).
//
//   lumanet ui --demo --no-browser          # prints a one-time link
//   node scripts/ui-smoke.mjs 'LINK' [screenshot-dir] [chromium-binary] ['LINK of a second server started on an empty home']
//
// It drives a real headless browser through the DevTools protocol, checks the
// header layout, menus, search, views, dialogs and theme switching, fails on
// any console error, and saves screenshots.
import { spawn } from 'node:child_process';
import { mkdirSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const LINK = process.argv[2];
const SHOTS = process.argv[3] || join(tmpdir(), 'lumanet-shots');
const BROWSER = process.argv[4] || 'chromium';
const EMPTY_LINK = process.argv[5];
if (!LINK) { console.error('usage: node ui-smoke.mjs LINK [screenshot-dir] [chromium]'); process.exit(2); }
mkdirSync(SHOTS, { recursive: true });

const PORT = 9333;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const chrome = spawn(BROWSER, ['--headless=new', '--no-sandbox', '--disable-gpu', `--remote-debugging-port=${PORT}`,
  `--user-data-dir=${join(tmpdir(), 'lumanet-smoke-profile')}`, '--window-size=1440,900', 'about:blank'], { stdio: 'ignore' });
let wsUrl;
for (let i = 0; i < 100 && !wsUrl; i++) {
  await sleep(200);
  try {
    const list = await (await fetch(`http://127.0.0.1:${PORT}/json`)).json();
    wsUrl = list.find((t) => t.type === 'page')?.webSocketDebuggerUrl;
  } catch { /* browser not up yet */ }
}
if (!wsUrl) { console.log('FAIL: browser did not start'); chrome.kill(); process.exit(1); }

const ws = new WebSocket(wsUrl);
await new Promise((r) => (ws.onopen = r));
let id = 0;
const pending = new Map();
const problems = [];
ws.onmessage = (m) => {
  const msg = JSON.parse(m.data);
  if (msg.id && pending.has(msg.id)) { pending.get(msg.id)(msg); pending.delete(msg.id); return; }
  if (msg.method === 'Runtime.exceptionThrown') problems.push('exception: ' + (msg.params.exceptionDetails.exception?.description || msg.params.exceptionDetails.text));
  if (msg.method === 'Runtime.consoleAPICalled' && ['error', 'warning'].includes(msg.params.type)) problems.push('console.' + msg.params.type + ': ' + msg.params.args.map((a) => a.value ?? a.description).join(' '));
  if (msg.method === 'Log.entryAdded' && ['error', 'warning'].includes(msg.params.entry.level)) {
    const text = msg.params.entry.text;
    // The negative tests below deliberately trigger HTTP 400 answers; anything else is a problem.
    if (/status of 400 \(Bad Request\)/.test(text)) return;
    problems.push('log: ' + text + ' ' + (msg.params.entry.url || ''));
  }
};
const send = (method, params = {}) => new Promise((res) => { const i = ++id; pending.set(i, res); ws.send(JSON.stringify({ id: i, method, params })); });
const ev = async (expr) => {
  const r = await send('Runtime.evaluate', { expression: expr, returnByValue: true, awaitPromise: true });
  if (r.result.exceptionDetails) throw new Error(r.result.exceptionDetails.exception?.description || 'eval failed: ' + expr);
  return r.result.result.value;
};
const key = (k, code, vk) => send('Input.dispatchKeyEvent', { type: 'keyDown', key: k, code, windowsVirtualKeyCode: vk })
  .then(() => send('Input.dispatchKeyEvent', { type: 'keyUp', key: k, code, windowsVirtualKeyCode: vk }));
const shot = async (name) => {
  const r = await send('Page.captureScreenshot', { format: 'png' });
  writeFileSync(join(SHOTS, `${name}.png`), Buffer.from(r.result.data, 'base64'));
};

let failed = 0;
const check = (name, ok, detail = '') => {
  console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${!ok && detail ? '  -> ' + detail : ''}`);
  if (!ok) failed++;
};

await send('Runtime.enable'); await send('Log.enable'); await send('Page.enable');
await send('Emulation.setDeviceMetricsOverride', { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false });
await send('Page.navigate', { url: LINK });
await sleep(2500);

// ---- header: logo, module icons, menus, Help on the right ----
check('title', (await ev('document.title')) === 'lumanet');
const hdr = await ev(`(() => {
  const r = (e) => { const b = e.getBoundingClientRect(); return { x: Math.round(b.x), w: Math.round(b.width), h: Math.round(b.height) }; };
  const brand = document.querySelector('#brand');
  return { brand: r(brand), brandLoaded: brand.complete && brand.naturalWidth > 0,
    spaces: [...document.querySelectorAll('.space-btn')].map((b) => ({ v: b.dataset.view, x: r(b).x, svg: b.querySelector('svg use').getAttribute('href') })),
    menus: [...document.querySelectorAll('#menubar .menu-btn')].map((b) => ({ t: b.textContent, x: r(b).x })),
    help: (() => { const b = document.querySelector('#menubar-right .menu-btn'); return { t: b.textContent, right: Math.round(b.getBoundingClientRect().right) }; })(),
    width: innerWidth };
})()`);
check('company logo is a 16px icon', hdr.brand.w === 16 && hdr.brand.h === 16 && hdr.brandLoaded, JSON.stringify(hdr.brand));
check('logo is the first item', hdr.brand.x < hdr.spaces[0].x);
check('three module icons in order mail, calendar, address book', hdr.spaces.map((s) => s.v).join() === 'mail,calendar,contacts' &&
  hdr.spaces[0].x < hdr.spaces[1].x && hdr.spaces[1].x < hdr.spaces[2].x, hdr.spaces.map((s) => s.svg).join(' '));
check('menus run left to right after the icons', hdr.menus.map((m) => m.t).join() === 'File,Edit,View,Message,Tools' && hdr.menus[0].x > hdr.spaces[2].x, hdr.menus.map((m) => m.t + '@' + m.x).join(' '));
check('Help is the last menu, at the far right', hdr.help.t === 'Help' && hdr.help.right > hdr.width - 24 && hdr.help.right <= hdr.width, JSON.stringify(hdr.help));

// ---- mail view ----
check('mail list shows all 16 demo messages', (await ev("document.querySelectorAll('#message-list .row').length")) === 16);
const tree = await ev("[...document.querySelectorAll('#folders .tree-row .name')].map((n) => n.textContent)");
check('folder tree: All mail, both accounts, nested Archive/2026', tree.length >= 8 && tree.includes('2026') && tree[0].startsWith('All mail'), tree.join(' | '));
await shot('1-mail');

await ev("(() => { const s = document.querySelector('#mail-search'); s.value = 'domain:northwind.example'; s.dispatchEvent(new Event('input')); })()");
await sleep(900);
check('domain search finds 6 messages across accounts and folders', (await ev("document.querySelectorAll('#message-list .row').length")) === 6);
check('search results name their account and folder', /store|admin/.test((await ev("document.querySelector('#message-list .row .where')?.textContent")) || ''));

await ev("(() => { const s = document.querySelector('#mail-search'); s.value = 'Weekly'; s.dispatchEvent(new Event('input')); })()");
await sleep(900);
await ev("document.querySelector('#message-list .row').click()");
await sleep(900);
const msg = await ev(`(() => { const f = document.querySelector('#message-pane iframe'); return { h2: document.querySelector('#message-pane h2')?.textContent,
  sandbox: f?.getAttribute('sandbox'), notice: document.querySelector('#message-pane .notice')?.textContent, embedded: f?.srcdoc.includes('data:image/png') }; })()`);
check('HTML message opens in a sandboxed frame without scripts', msg.sandbox === 'allow-popups allow-popups-to-escape-sandbox' && msg.embedded, JSON.stringify(msg));
check('remote content notice shown', /blocked/i.test(msg.notice || ''));
await shot('2-message');

// ---- read state, star, reply, compose ----
await ev("(() => { const s = document.querySelector('#mail-search'); s.value = 'subject:Q4'; s.dispatchEvent(new Event('input')); })()");
await sleep(900);
const unreadBefore = await ev("document.querySelectorAll('#message-list .row.unread').length");
await ev("document.querySelector('#message-list .row').click()");
await sleep(1200);
check('opening an unread message marks it read', unreadBefore >= 1 && (await ev("document.querySelectorAll('#message-list .row.unread').length")) === unreadBefore - 1,
  `unread rows ${unreadBefore} -> ${await ev("document.querySelectorAll('#message-list .row.unread').length")}`);
await ev("document.querySelector('#btn-star').click()");
await sleep(500);
check('star button stars the message and the list shows it', (await ev("document.querySelector('#btn-star').textContent")).includes('Starred') &&
  (await ev("document.querySelector('#message-list .row .flag').textContent")) === '★');
await ev("[...document.querySelectorAll('.msg-actions .tool-btn')].find((b) => b.textContent === 'Mark unread').click()");
await sleep(500);
check('Mark unread makes the row bold again', await ev("document.querySelector('#message-list .row').classList.contains('unread')"));

await ev("[...document.querySelectorAll('#menubar .menu-btn')].find((b) => b.textContent === 'Message').click()");
await sleep(150);
const msgMenu = await ev("[...document.querySelectorAll('.menu .menu-item')].map((i) => i.querySelector('span:nth-child(2)').textContent + (i.disabled ? ' (disabled)' : ''))");
check('Message menu offers New, Reply, Reply all, Forward, read, star, Archive and Delete', /^New message\|Reply\|Reply all\|Forward\|Mark as (read|unread)\|(Add|Remove) star\|Archive\|Delete$/.test(msgMenu.join('|')), msgMenu.join('|'));
await key('Escape', 'Escape', 27);

// ---- delete and archive (on messages the later checks do not need) ----
const clickRow = (text) => ev(`(() => { const r = [...document.querySelectorAll('#message-list .row')].find((x) => x.textContent.includes(${JSON.stringify(text)})); if (!r) return false; r.click(); return true; })()`);
const clickAction = (label) => ev(`[...document.querySelectorAll('.msg-actions .tool-btn')].find((b) => b.textContent === ${JSON.stringify(label)}).click()`);
await ev("(() => { const s = document.querySelector('#mail-search'); s.value = ''; s.dispatchEvent(new Event('input')); })()");
await sleep(900);
const countBefore = await ev("document.querySelectorAll('#message-list .row').length");
const pendingChanges = async () => Number(((await ev("document.querySelector('#status-right').textContent")).match(/(\d+) changes? waiting/) || [0, 0])[1]);
const pending0 = await pendingChanges();
check('found the message to archive', await clickRow('Lunch on Thursday'));
await sleep(700);
await clickAction('Archive');
await sleep(900);
const afterArchive = await ev("({ rows: document.querySelectorAll('#message-list .row').length, status: document.querySelector('#status-right').textContent, selected: !!document.querySelector('#message-list .row.selected') })");
check('Archive removes the message and counts a pending change', afterArchive.rows === countBefore - 1 && (await pendingChanges()) === pending0 + 1, JSON.stringify({ ...afterArchive, pending0 }));
check('the next message is selected automatically', afterArchive.selected);
check('found the message to delete', await clickRow('ticket #48213'));
await sleep(700);
await clickAction('Delete');
await sleep(900);
const afterDelete = await ev("({ rows: document.querySelectorAll('#message-list .row').length, status: document.querySelector('#status-right').textContent })");
check('Delete removes it too and the counter follows', afterDelete.rows === countBefore - 2 && (await pendingChanges()) === pending0 + 2, JSON.stringify({ ...afterDelete, pending0 }));
await shot('3b-after-delete');
await ev("(() => { const s = document.querySelector('#mail-search'); s.value = 'subject:Q4'; s.dispatchEvent(new Event('input')); })()");
await sleep(900);
await ev("document.querySelector('#message-list .row').click()");
await sleep(700);

await ev("[...document.querySelectorAll('.msg-actions .tool-btn')].find((b) => b.textContent === 'Reply').click()");
await sleep(800);
const rep = await ev(`({ open: document.querySelector('#dlg-compose').open, to: document.querySelector('#comp-to').value, subject: document.querySelector('#comp-subject').value,
  body: document.querySelector('#comp-body').value, from: document.querySelector('#comp-from').selectedOptions[0]?.textContent })`);
check('Reply opens the composer with recipient, subject and quoted text', rep.open && rep.to.includes('alex@northwind.example') && rep.subject.startsWith('Re: ') &&
  rep.body.includes('wrote:') && rep.body.includes('> Hi,') && rep.from === 'store@lumanet.info', JSON.stringify(rep));
await shot('4c-compose');
await key('Escape', 'Escape', 27);
await sleep(300);
check('an untouched reply closes with Escape', !(await ev("document.querySelector('#dlg-compose').open")));

await ev("document.querySelector('#btn-write').click()");
await sleep(300);
check('Write opens an empty composer with Cc/Bcc hidden', (await ev("document.querySelector('#dlg-compose').open && document.querySelector('#comp-to').value === '' && document.querySelector('#comp-cc').hidden")));
await ev("(() => { const t = document.querySelector('#comp-to'); t.focus(); t.value = 'alex'; t.dispatchEvent(new Event('input', {bubbles: true})); })()");
await sleep(700);
const sug = await ev("({ shown: !document.querySelector('#suggest').hidden, items: [...document.querySelectorAll('#suggest .opt')].map((o) => o.textContent) })");
check('typing a name in To suggests matching people', sug.shown && sug.items.some((t) => t.includes('alex@northwind.example')), JSON.stringify(sug));
await key('Enter', 'Enter', 13);
await sleep(300);
const picked = await ev("document.querySelector('#comp-to').value");
check('Enter picks the suggestion and starts the next address', /Alex Morgan <alex@northwind\.example>, $/.test(picked) && (await ev("document.querySelector('#suggest').hidden")), picked);
await shot('4d-suggest');
await ev("(() => { const t = document.querySelector('#comp-to'); t.value = 'bob@example.net'; t.dispatchEvent(new Event('input', {bubbles: true})); })()");
await ev("document.querySelector('#comp-send').click()");
await sleep(600);
check('sending in demo mode is refused with a clear message', /Demo mode/.test(await ev("document.querySelector('#comp-result').textContent")));
await ev("document.querySelector('#comp-discard').click()");
await sleep(400);
check('Discard of a changed message asks first', await ev("document.querySelector('#dlg-confirm').open"));
await ev("document.querySelector('#dlg-confirm button[value=ok]').click()");
await sleep(400);
check('confirming Discard closes the composer', !(await ev("document.querySelector('#dlg-compose').open")));

// ---- Help menu and About ----
await ev("document.querySelector('#menubar-right .menu-btn').click()");
await sleep(150);
const helpItems = await ev("[...document.querySelectorAll('#menubar-right .menu-item')].map((i) => i.querySelector('span:nth-child(2)').textContent)");
check('Help menu: Help, then About at the end', helpItems.join() === 'Help,About lumanet', helpItems.join());
const menuBox = await ev("(() => { const b = document.querySelector('#menubar-right .menu').getBoundingClientRect(); return { right: Math.round(b.right), w: innerWidth }; })()");
check('Help dropdown stays inside the window', menuBox.right <= menuBox.w, JSON.stringify(menuBox));
await shot('3-help-menu');
await ev("[...document.querySelectorAll('#menubar-right .menu-item')].find((i) => i.textContent.includes('About')).click()");
await sleep(300);
const about = await ev(`(() => ({ open: document.querySelector('#dlg-about').open, title: document.querySelector('#about-title').textContent,
  version: document.querySelector('#about-version').textContent, copy: document.querySelector('#about-copyright').textContent,
  url: document.querySelector('#about-url').textContent, href: document.querySelector('#about-url').href }))()`);
check('About shows version 0.1.0', about.open && about.version === 'Version 0.1.0', JSON.stringify(about));
check('About shows copyright and URL', about.copy.includes('LSE Group') && about.url === 'lumanet.info' && about.href === 'https://lumanet.info/', JSON.stringify(about));
await shot('4-about');
await key('Escape', 'Escape', 27);
await sleep(200);
check('Escape closes About', !(await ev("document.querySelector('#dlg-about').open")));

await key('F1', 'F1', 112);
await sleep(300);
check('F1 opens the Help dialog', await ev("document.querySelector('#dlg-help').open"));
await shot('4b-help');
await key('Escape', 'Escape', 27);

// ---- keyboard in menus ----
await ev("document.querySelector('#menubar .menu-btn').focus()");
await key('ArrowDown', 'ArrowDown', 40);
await sleep(150);
check('ArrowDown opens File menu and focuses its first item', await ev("document.activeElement.classList.contains('menu-item')"));
await key('ArrowRight', 'ArrowRight', 39);
await sleep(150);
check('ArrowRight moves to the Edit menu', (await ev("document.querySelector('.menu-btn[aria-expanded=true]')?.textContent")) === 'Edit');
await key('Escape', 'Escape', 27);
await sleep(150);
check('Escape closes the menu', (await ev("document.querySelectorAll('.menu').length")) === 0);

// ---- theme switch via View > Theme ----
const before = await ev('getComputedStyle(document.body).backgroundColor');
await ev("[...document.querySelectorAll('#menubar .menu-btn')].find((b) => b.textContent === 'View').click()");
await sleep(150);
await ev("[...document.querySelectorAll('.menu-item')].find((i) => i.textContent.startsWith('Theme')).dispatchEvent(new Event('mouseenter'))");
await sleep(150);
const themeNames = await ev("[...document.querySelectorAll('.menu.sub .menu-item')].map((i) => i.textContent)");
check('Theme submenu lists both themes', themeNames.length === 2, themeNames.join(' | '));
await ev("[...document.querySelectorAll('.menu.sub .menu-item')].find((i) => i.textContent.includes('Dark')).click()");
await sleep(700);
const after = await ev('getComputedStyle(document.body).backgroundColor');
check('switching to the dark theme restyles the page live', before !== after && after === 'rgb(22, 24, 29)', `${before} -> ${after}`);
await shot('5-mail-dark');

// ---- calendar ----
await ev("document.querySelector('.space-btn[data-view=calendar]').click()");
await sleep(900);
const cal = await ev("({ cells: document.querySelectorAll('.month .cell').length, chips: document.querySelectorAll('.month .ev').length })");
check('month view has 42 day cells and shows events', cal.cells === 42 && cal.chips > 5, JSON.stringify(cal));
await shot('6-calendar-dark');
await ev("document.querySelector('#cal-mode-agenda').click()");
await sleep(700);
check('agenda view lists events', (await ev("document.querySelectorAll('.agenda .ev').length")) > 5);
await shot('6b-agenda-dark');

// ---- address book ----
await ev("document.querySelector('.space-btn[data-view=contacts]').click()");
await sleep(900);
check('address book lists 5 contacts', (await ev("document.querySelectorAll('#contact-list .contact').length")) === 5);
await ev("document.querySelector('#contact-list .contact').click()");
await sleep(600);
const card = await ev("({ name: document.querySelector('.card h2')?.textContent, dl: document.querySelector('.card dl')?.textContent })");
check('contact card is shown', !!card.name && /@/.test(card.dl), JSON.stringify(card));
await shot('7-contacts-dark');

// ---- settings page ----
await ev("[...document.querySelectorAll('#menubar .menu-btn')].find((b) => b.textContent === 'Tools').click()");
await sleep(150);
await ev("[...document.querySelectorAll('.menu-item')].find((i) => i.textContent.startsWith('Settings')).click()");
await sleep(300);
check('Tools > Settings opens on Accounts and lists both accounts', (await ev("document.querySelector('#dlg-settings').open && document.querySelectorAll('#tab-accounts tbody tr').length")) === 2);
check('demo data cannot be changed: Add account is disabled', await ev("document.querySelector('#tab-accounts .tool-btn.primary').disabled"));
await ev("document.querySelector('.set-nav button[data-tab=appearance]').click()");
await sleep(200);
const cards = await ev("[...document.querySelectorAll('#tab-appearance .theme-card')].map((c) => c.textContent + ':' + c.getAttribute('aria-pressed'))");
check('Appearance shows both themes with the active one marked', cards.length === 2 && cards.some((c) => /Dark:true/.test(c)), cards.join(' | '));
await ev("[...document.querySelectorAll('#tab-appearance .theme-card')].find((c) => c.textContent.includes('Light')).click()");
await sleep(600);
check('choosing a theme card restyles the page', (await ev('getComputedStyle(document.body).backgroundColor')) === 'rgb(255, 255, 255)');
await shot('9-settings-appearance');
await ev("document.querySelector('.set-nav button[data-tab=mail]').click()");
await sleep(200);
check('Mail settings: automatic check and mark-as-read', (await ev("!!document.querySelector('#set-sync') && !!document.querySelector('#set-markread')")) && (await ev("document.querySelector('#set-sync').value")) === '15');
await ev("document.querySelector('.set-nav button[data-tab=about]').click()");
await sleep(200);
const aboutTab = await ev("document.querySelector('#tab-about').textContent");
check('About and data shows the version and the data folder', aboutTab.includes('0.1.0') && aboutTab.includes('lumanet-demo-'), aboutTab.slice(0, 160));
await key('Escape', 'Escape', 27);
await sleep(200);
check('Escape closes Settings', !(await ev("document.querySelector('#dlg-settings').open")));

if (EMPTY_LINK) {
  await send('Page.navigate', { url: EMPTY_LINK });
  await sleep(2500);
  check('first run says there are no accounts yet and offers a button', /No accounts yet/.test(await ev("document.querySelector('#message-list').textContent")) && await ev("!!document.querySelector('#message-list .tool-btn.primary')"));
  await ev("document.querySelector('#message-list .tool-btn.primary').click()");
  await sleep(400);
  check('the simple add-account form opens: name, email, password only', await ev("document.querySelector('#dlg-account-form').open && !document.querySelector('#accf-adv').open && document.querySelector('#accf-title').textContent === 'Add your mail account'"));
  const guards = await ev("['display', 'email', 'pass', 'host', 'user'].map((id) => document.querySelector('#accf-' + id)).every((e) => e.dataset.lpignore === 'true' && e.dataset['1pIgnore'] !== undefined || e.dataset.lpignore === 'true')");
  check('password managers are told to leave the fields alone', guards);
  await ev("document.querySelector('#accf-show').click()");
  check('Show reveals the password', (await ev("document.querySelector('#accf-pass').type")) === 'text');
  await ev("document.querySelector('#accf-show').click()");
  await ev("document.querySelector('#accf-save').click()");
  await sleep(400);
  check('Add account with nothing entered explains what is missing', /email address and password/i.test(await ev("document.querySelector('#accf-result').textContent")));
  await ev("(() => { document.querySelector('#accf-adv').open = true; const set = (id, v) => { document.querySelector('#accf-' + id).value = v; }; set('email', 'me@example.org'); set('pass', 'x'); set('host', 'bad host name'); })()");
  await ev("document.querySelector('#accf-save').click()");
  await sleep(700);
  check('a bad server name is refused before any connection is made', /mail server name/i.test(await ev("document.querySelector('#accf-result').textContent")));
  check('buttons are usable again after an error', !(await ev("document.querySelector('#accf-save').disabled")));
  await shot('8-account-form');
  await ev("document.querySelector('#accf-cancel').click()");
  await sleep(300);
  check('Cancel closes the form', !(await ev("document.querySelector('#dlg-account-form').open")));
  await key('F1', 'F1', 112);
  await sleep(200);
  await key('Escape', 'Escape', 27);
}

check('no console errors or exceptions', problems.length === 0, problems.join(' || '));
console.log(failed === 0 ? '\nALL CHECKS PASSED' : `\n${failed} CHECK(S) FAILED`);
console.log('screenshots in ' + SHOTS);
chrome.kill();
process.exit(failed ? 1 : 0);
