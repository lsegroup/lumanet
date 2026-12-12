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
import { execFileSync } from 'node:child_process';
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
const imgLogs = []; // browser messages about the demo tracking image (console noise filter)
const frameNet = []; // network events of the message frame, which is a browser target of its own
ws.onmessage = (m) => {
  const msg = JSON.parse(m.data);
  if (msg.id && pending.has(msg.id)) { pending.get(msg.id)(msg); pending.delete(msg.id); return; }
  if (msg.sessionId && msg.method === 'Network.requestWillBeSent') frameNet.push({ type: 'request', id: msg.params.requestId, url: msg.params.request.url });
  if (msg.sessionId && msg.method === 'Network.loadingFailed') frameNet.push({ type: 'failed', id: msg.params.requestId, reason: msg.params.blockedReason || msg.params.errorText });
  if (msg.sessionId) return;
  if (msg.method === 'Runtime.exceptionThrown') problems.push('exception: ' + (msg.params.exceptionDetails.exception?.description || msg.params.exceptionDetails.text));
  if (msg.method === 'Runtime.consoleAPICalled' && ['error', 'warning'].includes(msg.params.type)) problems.push('console.' + msg.params.type + ': ' + msg.params.args.map((a) => a.value ?? a.description).join(' '));
  if (msg.method === 'Log.entryAdded' && ['error', 'warning'].includes(msg.params.entry.level)) {
    const text = msg.params.entry.text;
    if (/tracker\.example/.test(text + ' ' + (msg.params.entry.url || ''))) imgLogs.push(text + ' ' + (msg.params.entry.url || ''));
    // The negative tests below deliberately trigger HTTP 400 answers; anything else is a problem.
    if (/status of 400 \(Bad Request\)/.test(text)) return;
    if (/tracker\.example.*Content Security Policy/.test(text)) return; // the blocked tracking pixel: the privacy protection working
    if (/tracker\.example.*ERR_(NAME_NOT_RESOLVED|INTERNET_DISCONNECTED|CONNECTION)/.test(text + ' ' + (msg.params.entry.url || ''))) return; // images shown on purpose; the demo host does not exist
    problems.push('log: ' + text + ' ' + (msg.params.entry.url || ''));
  }
};
const send = (method, params = {}) => new Promise((res) => { const i = ++id; pending.set(i, res); ws.send(JSON.stringify({ id: i, method, params })); });
const sessionSend = (sessionId, method, params = {}) => new Promise((res) => { const i = ++id; pending.set(i, res); ws.send(JSON.stringify({ id: i, method, params, sessionId })); });
const ev = async (expr) => {
  const r = await send('Runtime.evaluate', { expression: expr, returnByValue: true, awaitPromise: true });
  if (r.result.exceptionDetails) throw new Error(r.result.exceptionDetails.exception?.description || 'eval failed: ' + expr);
  return r.result.result.value;
};
const key = (k, code, vk) => send('Input.dispatchKeyEvent', { type: 'keyDown', key: k, code, windowsVirtualKeyCode: vk })
  .then(() => send('Input.dispatchKeyEvent', { type: 'keyUp', key: k, code, windowsVirtualKeyCode: vk }));
const mouse = (type, x, y, extra = {}) => send('Input.dispatchMouseEvent', { type, x, y, button: 'left', clickCount: 1, ...extra });
const rect = (sel) => ev(`(() => { const r = document.querySelector(${JSON.stringify(sel)}).getBoundingClientRect(); return { x: r.x, y: r.y, w: r.width, h: r.height, r: r.right, b: r.bottom }; })()`);
// True when the element is really on screen: the browser's own hit test finds it (or a child) at its centre.
const vis = (sel) => ev(`(() => { const el = document.querySelector(${JSON.stringify(sel)}); if (!el) return false; const r = el.getBoundingClientRect(); const t = document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2); return !!t && el.contains(t); })()`);
const frameInfo = () => ev(`(async () => { const f = document.querySelector('#message-pane iframe'); const r = await fetch(f.getAttribute('src'), { credentials: 'same-origin' }); return { src: f.getAttribute('src'), csp: r.headers.get('content-security-policy'), html: await r.text() }; })()`);
// What the message frame asks the network for. The frame is its own browser target, so attach to it and reload it.
const imageRequest = async () => {
  const t = (await send('Target.getTargets')).result.targetInfos.find((x) => x.type === 'iframe' && /\/frame/.test(x.url));
  const sessionId = (await send('Target.attachToTarget', { targetId: t.targetId, flatten: true })).result.sessionId;
  frameNet.length = 0;
  await sessionSend(sessionId, 'Network.enable');
  await ev("(() => { const f = document.querySelector('#message-pane iframe'); f.src = f.getAttribute('src'); })()");
  await sleep(2500);
  const req = frameNet.find((e) => e.type === 'request' && /tracker\.example/.test(e.url));
  const failed = req && frameNet.find((e) => e.type === 'failed' && e.id === req.id);
  await send('Target.detachFromTarget', { sessionId });
  return { requested: !!req, reason: failed ? failed.reason : null };
};
const menuItems = () => ev("[...document.querySelectorAll('.menu.popup .menu-item')].map((i) => i.textContent.replace(/^✓/, ''))");
const clickMenu = (re) => ev(`[...document.querySelectorAll('.menu.popup .menu-item')].find((i) => ${re}.test(i.textContent)).click()`);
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
// Current headless Chromium keeps a real window.print() pending and then refuses Page.printToPDF ("already being printed").
// The page's print layout is captured with printToPDF instead, so print() is a no-op on every page load.
await send('Page.addScriptToEvaluateOnNewDocument', { source: 'window.print = () => {};' });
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
check('company logo is shown at 24 px in the top bar', hdr.brand.w === 24 && hdr.brand.h === 24 && hdr.brandLoaded, JSON.stringify(hdr.brand));
check('logo is the first item', hdr.brand.x < hdr.spaces[0].x);
check('three module icons in order mail, calendar, address book', hdr.spaces.map((s) => s.v).join() === 'mail,calendar,contacts' &&
  hdr.spaces[0].x < hdr.spaces[1].x && hdr.spaces[1].x < hdr.spaces[2].x, hdr.spaces.map((s) => s.svg).join(' '));
check('menus run left to right after the icons', hdr.menus.map((m) => m.t).join() === 'File,Edit,View,Message,Tools' && hdr.menus[0].x > hdr.spaces[2].x, hdr.menus.map((m) => m.t + '@' + m.x).join(' '));
check('Help is the last menu, at the far right', hdr.help.t === 'Help' && hdr.help.right > hdr.width - 24 && hdr.help.right <= hdr.width, JSON.stringify(hdr.help));

// ---- mail view ----
check('mail list shows all 17 demo messages', (await ev("document.querySelectorAll('#message-list .row').length")) === 17);
const tree = await ev("[...document.querySelectorAll('#folders .tree-row .name')].map((n) => n.textContent)");
check('folder tree: All mail and both accounts; the nested Archive/2026 is closed on opening', tree.length >= 8 && !tree.includes('2026') && tree[0].startsWith('All mail'), tree.join(' | '));
const archiveToggle = "[...document.querySelectorAll('#folders .tree-row')].find((r) => r.querySelector('.name')?.textContent === 'Archive' && r.querySelector('.twisty')?.textContent.trim()).querySelector('.twisty').click()";
await ev(archiveToggle);
await sleep(200);
check('clicking the arrow of Archive opens its subfolder 2026', await ev("[...document.querySelectorAll('#folders .tree-row .name')].some((n) => n.textContent === '2026')"));
await ev(archiveToggle);
await sleep(200);
check('and clicking it again closes it', await ev("![...document.querySelectorAll('#folders .tree-row .name')].some((n) => n.textContent === '2026')"));
await shot('1-mail');
const logo = await ev("(() => { const i = document.querySelector('#brand'); return { w: i.naturalWidth, shown: Math.round(i.getBoundingClientRect().width), icons: [...document.querySelectorAll('link[rel=icon]')].map((l) => l.sizes.value).join(',') }; })()");
check('the top bar shows the 24 px logo, the page offers 16, 32 and 48 px icons', logo.w === 24 && logo.shown === 24 && logo.icons === '16x16,32x32,48x48', JSON.stringify(logo));
const folderLook = await ev(`(() => { const rows = [...document.querySelectorAll('#folders .tree-row')]; const accounts = rows.filter((r) => r.classList.contains('account')).length; const unfolded = rows.filter((r) => r.querySelector('.twisty')?.textContent === '▾').length; const nm = document.querySelector('#folders .tree-row.has-unread:not(.account) .name'); return { accounts, unfolded, weight: nm ? Number(getComputedStyle(nm).fontWeight) : null }; })()`);
check('on opening only the accounts are unfolded: every folder with subfolders starts closed', folderLook.unfolded === folderLook.accounts, JSON.stringify(folderLook));
check('folder names are not bold; the counter shows what is unread', folderLook.weight === null || folderLook.weight < 600, JSON.stringify(folderLook));

await ev("(() => { const s = document.querySelector('#mail-search'); s.value = 'domain:northwind.example'; s.dispatchEvent(new Event('input')); })()");
await sleep(900);
check('domain search finds 6 messages across accounts and folders', (await ev("document.querySelectorAll('#message-list .row').length")) === 6);
check('search results name their account and folder', /store|admin/.test((await ev("document.querySelector('#message-list .row .where')?.textContent")) || ''));

await ev("(() => { const s = document.querySelector('#mail-search'); s.value = 'Weekly'; s.dispatchEvent(new Event('input')); })()");
await sleep(900);
await ev("document.querySelector('#message-list .row').click()");
await sleep(900);
const msg = await ev(`(() => { const f = document.querySelector('#message-pane iframe'); return { h2: document.querySelector('#message-pane h2')?.textContent,
  sandbox: f?.getAttribute('sandbox'), notice: document.querySelector('#message-pane .notice')?.textContent, images: document.querySelector('#btn-images-menu')?.textContent }; })()`);
const fr0 = await frameInfo();
check('HTML message opens in a sandboxed frame without scripts', msg.sandbox === 'allow-popups allow-popups-to-escape-sandbox' && fr0.html.includes('data:image/png') && /default-src 'none'/.test(fr0.csp), JSON.stringify({ sandbox: msg.sandbox, csp: fr0.csp }));
check('the message is its own document with its own image policy (blocked by default)', /^\/api\/messages\/\d+\/frame$/.test(fr0.src) && /img-src data:;/.test(fr0.csp), JSON.stringify(fr0.src + ' ' + fr0.csp));
check('the header toolbar has an Images button saying remote images are blocked', msg.images === 'Images blocked ▾');
check('nothing about blocked or trusted images is written inside the message area', msg.notice === undefined && await ev("!document.querySelector('#message-pane .msg-body').textContent.includes('Remote images')"));
await shot('2-message');

// ---- remote images: show / hide / trust, all from the Images menu ----
await ev("document.querySelector('#btn-images-menu').click()");
await sleep(300);
const im = await menuItems();
check('the Images menu offers Show images, the sender and every image source', im.some((t) => /Remote images are blocked/.test(t)) && im.includes('Show images') && im.some((t) => /Trust the sender/.test(t)) && im.some((t) => /tracker\.example/.test(t)), JSON.stringify(im));
check('and that menu is really visible', await vis('.menu.popup .menu-item'));
await clickMenu('/^Show images$/');
await sleep(900);
const fi = await frameInfo();
const shown = await imageRequest();
check('Show images lets the browser really request the images (not blocked by a policy)', /img-src data: https: http:;/.test(fi.csp) && /\?images=all$/.test(fi.src) && shown.requested && shown.reason !== 'csp', JSON.stringify({ csp: fi.csp, src: fi.src, shown }));
check('the toolbar button then says the images are shown', (await ev("document.querySelector('#btn-images-menu').textContent")) === 'Images shown ▾');
await ev("document.querySelector('#btn-images-menu').click()");
await sleep(300);
await clickMenu('/^Hide images$/');
await sleep(900);
const fh = await frameInfo();
const hidden = await imageRequest();
check('Hide images blocks them again: the browser refuses the image by policy', /img-src data:;/.test(fh.csp) && /\?images=none$/.test(fh.src) && hidden.reason === 'csp', JSON.stringify({ csp: fh.csp, hidden }));
await ev("document.querySelector('#btn-images-menu').click()");
await sleep(300);
await clickMenu('/Trust the image source tracker/');
await sleep(1500);
const ft = await frameInfo();
const tr = await ev("({ list: trustedList(), btn: document.querySelector('#btn-images-menu').textContent })");
check('trusting an image source loads its images at once and remembers it', /img-src data: https:\/\/tracker\.example http:\/\/tracker\.example;/.test(ft.csp) && tr.list.includes('tracker.example') && tr.btn === 'Images shown ▾', JSON.stringify({ csp: ft.csp, tr }));
await ev("openSettings('trusted')");
await sleep(300);
check('your own account domains are listed as always trusted', await ev("/always trusted/.test(document.querySelector('#tab-trusted').textContent) && ownDomains().length > 0"));
check('Settings has a Trusted sources tab listing the domain', await ev("document.querySelector('#tab-trusted')?.textContent.includes('tracker.example') && !document.querySelector('#tab-trusted').hidden"));
await ev("document.querySelector('#trust-add').value = 'news.example.org'; document.querySelector('#tab-trusted .tool-btn.primary').click()");
await sleep(600);
check('a domain can be added there', await ev("trustedList().includes('news.example.org')"));
await ev("[...document.querySelectorAll('#tab-trusted tbody tr')].forEach((r) => r.querySelector('button')?.click())");
await sleep(800);
check('and removed again', await ev('trustedList().length === 0'));
await ev("document.querySelector('#dlg-settings').close()");
await sleep(200);

// ---- recipients: first three, then [view all] ----
const rr = await ev(`(() => { const row = (n) => recipientRow('To', Array.from({ length: n }, (_, i) => 'p' + i + '@x.org'), { toList: [], ccList: [] }); const a = row(3)[1], b = row(5)[1]; return { three: a.textContent, threeLink: !!a.querySelector('.linklike'), five: b.textContent, fiveLink: b.querySelector('.linklike')?.textContent }; })()`);
check('up to 3 recipients are listed in full, with no link', rr.three === 'p0@x.org, p1@x.org, p2@x.org' && !rr.threeLink, JSON.stringify(rr));
check('more than 3 shows the first three and a [view all] link', rr.five.startsWith('p0@x.org, p1@x.org, p2@x.org and 2 more') && rr.fiveLink === '[view all]', JSON.stringify(rr));
await ev("showRecipients({ toList: ['a@x.org','b@x.org','c@x.org','d@x.org','e@x.org'], ccList: ['f@x.org'] })");
await sleep(200);
check('[view all] opens a window with every recipient, To and Cc', await ev("document.querySelector('#dlg-recipients').open && document.querySelectorAll('#rcpt-body li').length === 6 && /To \\(5\\)/.test(document.querySelector('#rcpt-body').textContent)"));
await ev("document.querySelector('#dlg-recipients').close()");

// ---- message menus: right click, More, Redirect ----
await ev("document.querySelector('#message-list .row').dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX: 320, clientY: 260 }))");
await sleep(500);
const cm = await ev("[...document.querySelectorAll('.menu.popup .menu-item')].map((i) => i.textContent.replace(/^✓/, ''))");
check('right click on a message offers reply, forward, redirect, spam, archive, delete, print and images', ['Reply', 'Reply all', 'Forward', 'Redirect…', 'Spam', 'Archive', 'Delete', 'Print…', 'remote images', 'Trusted sources'].every((l) => cm.some((t) => t.includes(l))), JSON.stringify(cm));
await key('Escape', 'Escape', 27);
await sleep(200);
check('Escape closes the menu', !(await ev("!!document.querySelector('.menu.popup')")));

// ---- Move to / Copy to, folder menu, Empty Trash ----
const rowsBeforeCopy = await ev("document.querySelectorAll('#message-list .row').length");
await ev("document.querySelector('#message-list .row').dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX: 320, clientY: 260 }))");
await sleep(400);
const mv = await menuItems();
check('the message menu offers Move to… and Copy to…', mv.includes('Move to…') && mv.includes('Copy to…'), JSON.stringify(mv));
await clickMenu('/^Copy to/');
await sleep(400);
const fpl = await ev("({ open: document.querySelector('#dlg-folderpick').open, title: document.querySelector('#fp-title').textContent, items: [...document.querySelectorAll('#fp-list .fp-item')].map((b) => b.dataset.folder), focus: document.activeElement.id })");
check('Copy to… opens a folder picker for the message’s account, without the folder it is already in', fpl.open && /^Copy/.test(fpl.title) && fpl.items.length >= 4 && fpl.items.includes('Sent') && !fpl.items.includes('INBOX') && fpl.focus === 'fp-filter', JSON.stringify(fpl));
await ev("(() => { const f = document.querySelector('#fp-filter'); f.value = 'arch'; f.dispatchEvent(new Event('input')); })()");
await sleep(200);
const fpf = await ev("[...document.querySelectorAll('#fp-list .fp-item')].map((b) => b.dataset.folder)");
check('typing narrows the folder list', fpf.length >= 1 && fpf.length < fpl.items.length && fpf.every((n) => /arch/i.test(n)), JSON.stringify(fpf));
await ev("window.__realPost2 = api.post; window.__bulk = []; api.post = async function (path, body) { if (path === '/api/messages/bulk') { window.__bulk.push(body); return { done: body.ids.length, failed: [], accounts: [] }; } return window.__realPost2.call(api, path, body); }");
await key('Enter', 'Enter', 13);
await sleep(500);
const bulk = await ev('window.__bulk.slice()');
check('Enter picks the first match and sends copy with that folder', bulk.length === 1 && bulk[0].action === 'copy' && bulk[0].dest === fpf[0] && bulk[0].ids.length === 1 && !(await ev("document.querySelector('#dlg-folderpick').open")), JSON.stringify(bulk));
check('a copy leaves the message in the list', (await ev("document.querySelectorAll('#message-list .row').length")) === rowsBeforeCopy && rowsBeforeCopy > 0, String(rowsBeforeCopy));
await ev('api.post = window.__realPost2');
await ev('clearSearch()');
await sleep(500);
await ev("selectFolder({ kind: 'folder', account: 'store', folder: 'INBOX' })");
await sleep(500);
check('the Empty button is hidden in an ordinary folder, and so is the folder menu', await ev("document.querySelector('#btn-empty').hidden") && await (async () => { await ev("[...document.querySelectorAll('#folders .tree-row')].find((r) => r.querySelector('.name')?.textContent === 'INBOX').dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX: 100, clientY: 200 }))"); await sleep(200); return !(await ev("!!document.querySelector('.menu.popup')")); })());
await ev("selectFolder({ kind: 'folder', account: 'store', folder: 'Trash' })");
await sleep(600);
const eb = await ev("({ hidden: document.querySelector('#btn-empty').hidden, text: document.querySelector('#btn-empty').textContent, rows: document.querySelectorAll('#message-list .row').length })");
check('in the Trash a button Empty Trash… appears in the toolbar', !eb.hidden && eb.text === 'Empty Trash…' && eb.rows === 1, JSON.stringify(eb));
await ev("[...document.querySelectorAll('#folders .tree-row')].find((r) => r.querySelector('.name')?.textContent === 'Trash' && r.classList.contains('selected')).dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX: 100, clientY: 200 }))");
await sleep(250);
const folderMenuItems = await menuItems();
check('right click on the Trash folder offers Empty Trash…, really visible', folderMenuItems[0] === 'Empty Trash…' && await vis('.menu.popup .menu-item'), JSON.stringify(folderMenuItems));
await key('Escape', 'Escape', 27);
await sleep(200);
await ev("document.querySelector('#btn-empty').click()");
await sleep(300);
const cf = await ev("({ open: document.querySelector('#dlg-confirm').open, title: document.querySelector('#confirm-title').textContent, text: document.querySelector('#confirm-text').textContent, ok: document.querySelector('#confirm-ok').textContent })");
check('Empty asks first, says it is permanent and how many messages', cf.open && /Empty the Trash/.test(cf.title) && /1 message/.test(cf.text) && /permanently/.test(cf.text) && cf.ok === 'Empty Trash', JSON.stringify(cf));
await ev("document.querySelector('#dlg-confirm button[value=cancel]').click()");
await sleep(300);
check('Cancel leaves the Trash alone', (await ev("document.querySelectorAll('#message-list .row').length")) === 1);
await ev("selectFolder({ kind: 'all' })");
await sleep(600);
// back to the state the next steps expect: the newsletter found by search is open
await ev("(() => { const q = document.querySelector('#mail-search'); q.value = 'Weekly'; q.dispatchEvent(new Event('input')); })()");
await sleep(900);
await ev("document.querySelector('#message-list .row').click()");
await sleep(900);
await ev("document.querySelector('#btn-more').click()");
await sleep(300);
check('the More button opens the same actions with a left click', await ev("[...document.querySelectorAll('.menu.popup .menu-item')].some((i) => /Redirect/.test(i.textContent))"));
await ev("[...document.querySelectorAll('.menu.popup .menu-item')].find((i) => /Redirect/.test(i.textContent)).click()");
await sleep(300);
check('Redirect asks for the address', await ev("document.querySelector('#dlg-redirect').open && document.activeElement.id === 'redir-to'"));
await ev("document.querySelector('#redir-to').value = 'bob@example.net'; document.querySelector('#redir-send').click()");
await sleep(700);
check('redirecting in demo mode is refused with a clear message', /Demo mode/.test(await ev("document.querySelector('#redir-result').textContent")));
await ev("document.querySelector('#redir-cancel').click()");
await sleep(200);

// ---- full-window reader: double click (or Enter) on a message ----
// Here the system refuses a second window, so the reader falls back to the full-window dialog.
await ev('window.__realOpen = window.open; window.open = () => null');
await ev("document.querySelector('#message-list .row.selected').dispatchEvent(new MouseEvent('dblclick', { bubbles: true, cancelable: true }))");
await sleep(1100);
const rd = await ev(`(() => { const d = document.querySelector('#dlg-reader'), r = d.getBoundingClientRect(); const pane = document.querySelector('#reader-pane'); return { open: d.open, full: Math.round(r.width) === innerWidth && Math.round(r.height) === innerHeight, h2: pane.querySelector('h2')?.textContent, close: pane.querySelector('#btn-reader-close')?.textContent, body: !!pane.querySelector('.msg-body iframe, .msg-body pre'), bodyH: Math.round(pane.querySelector('.msg-body')?.getBoundingClientRect().height || 0), mainEmpty: document.querySelector('#message-pane').children.length === 0, dupIds: document.querySelectorAll('#btn-star').length }; })()`);
check('a double click on a message opens it in a full-window reader', rd.open && rd.full && !!rd.h2 && rd.close === '← Close' && rd.body, JSON.stringify(rd));
check('the message body gets most of the window', rd.bodyH > 400, JSON.stringify(rd));
check('while it is open the list pane shows nothing, so there are no duplicate buttons', rd.mainEmpty && rd.dupIds === 1, JSON.stringify(rd));
await ev("document.querySelector('#reader-pane #btn-more').click()");
await sleep(250);
check('More in the reader opens its menu, really visible above the reader', await vis('.menu.popup .menu-item') && (await menuItems()).some((t) => /^Reply/.test(t)));
await key('Escape', 'Escape', 27);
await sleep(200);
check('Escape closes only the menu first', await ev("document.querySelector('#dlg-reader').open && !document.querySelector('.menu.popup')"));
const replyPos = await ev("(() => { const r = [...document.querySelectorAll('#reader-pane .msg-actions .tool-btn')].find((b) => b.textContent === 'Reply').getBoundingClientRect(); return { x: r.x + r.width / 2, y: r.y + r.height / 2 }; })()");
await mouse('mousePressed', replyPos.x, replyPos.y);
await mouse('mouseReleased', replyPos.x, replyPos.y);
await sleep(900);
check('Reply from the reader opens the composer on top of it', await ev("document.querySelector('#dlg-compose').open && document.querySelector('#dlg-reader').open") && await vis('#comp-to'));
await key('Escape', 'Escape', 27);
await sleep(400);
check('closing the untouched reply returns to the reader', await ev("!document.querySelector('#dlg-compose').open && document.querySelector('#dlg-reader').open"));
await ev("document.querySelector('#btn-reader-close').click()");
await sleep(900);
check('Close returns to the list and the reading pane shows the message again', await ev("!document.querySelector('#dlg-reader').open && !!document.querySelector('#message-pane h2') && document.querySelector('#reader-pane').children.length === 0"));
await ev("document.querySelector('#message-list').dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }))");
await sleep(1000);
check('Enter on a selected message opens the reader too', await ev("document.querySelector('#dlg-reader').open && !!document.querySelector('#reader-pane h2')"));
await key('Escape', 'Escape', 27);
await sleep(900);
check('and Escape closes the reader', await ev("!document.querySelector('#dlg-reader').open && !!document.querySelector('#message-pane h2')"));

// ---- the reader in a window of its own (second screen), talking to the main window ----
await ev('window.open = window.__realOpen');
const evg = (expr) => send('Runtime.evaluate', { expression: expr, returnByValue: true, awaitPromise: true, userGesture: true }).then((r) => r.result.result.value);
const pageTargets = async () => (await send('Target.getTargets')).result.targetInfos.filter((t) => t.type === 'page');
const pagesBefore = (await pageTargets()).length;
const openedId = await ev('state.mail.selected');
await evg('openReader(state.mail.selected)');
await sleep(2500);
const pagesNow = await pageTargets();
const readerTarget = pagesNow.find((t) => /[?&]reader=\d+/.test(t.url));
check('opening a message creates a second window with its own address', pagesNow.length === pagesBefore + 1 && !!readerTarget && readerTarget.url.endsWith('reader=' + openedId), JSON.stringify(pagesNow.map((t) => t.url.slice(-30))));
const readerSession = (await send('Target.attachToTarget', { targetId: readerTarget.targetId, flatten: true })).result.sessionId;
const rev = async (expr) => (await sessionSend(readerSession, 'Runtime.evaluate', { expression: expr, returnByValue: true, awaitPromise: true })).result.result.value;
await sleep(500);
const rw = await rev(`({ mode: document.body.classList.contains('reader-window'), open: document.querySelector('#dlg-reader').open, h2: document.querySelector('#reader-pane h2')?.textContent, title: document.title, topbarHidden: getComputedStyle(document.querySelector('#topbar')).display === 'none', closeBtn: !!document.querySelector('#btn-reader-close'), bodyH: Math.round(document.querySelector('#reader-pane .msg-body')?.getBoundingClientRect().height || 0), w: innerWidth })`);
check('that window shows only the message: full size, no menus or lists, the subject as its title', rw.mode && rw.open && !!rw.h2 && rw.title === rw.h2 && rw.topbarHidden && rw.closeBtn && rw.bodyH > 300, JSON.stringify(rw));
await rev("[...document.querySelectorAll('#reader-pane .msg-actions .tool-btn')].find((b) => b.textContent === 'Reply').click()");
await sleep(1800);
check('Reply in the reader window opens the composer in the MAIN window', await ev("document.querySelector('#dlg-compose').open && document.querySelector('#comp-subject').value.startsWith('Re:')") && /main window/.test(await rev("document.querySelector('.reader-note')?.textContent || ''")));
await key('Escape', 'Escape', 27);
await sleep(500);
const wasStarred = await ev("state.mail.items.find((x) => x.id === state.mail.selected).flagged");
await rev("document.querySelector('#btn-star').click()");
await sleep(1500);
check('a star set in the reader window shows up in the main list', (await ev("state.mail.items.find((x) => x.id === state.mail.selected).flagged")) === !wasStarred);
await rev("document.querySelector('#btn-star').click()");
await sleep(1200);
await rev("document.querySelector('#btn-reader-close').click()");
await sleep(1500);
check('Close in the reader window closes that window; the main window stays', (await pageTargets()).length === pagesBefore && await ev("!document.querySelector('#dlg-compose').open && !!document.querySelector('#message-list')"));

// ---- calendar invitations: the bar with Accept / Tentative / Decline, the calendar chooser, .ics handled inside ----
await ev(`(() => {
  window.__realGet = api.get; window.__realPost = api.post; window.__posts = [];
  state.calendars = [{ account: 'store', href: '/c/work/', name: 'Work' }, { account: 'store', href: '/c/home/', name: 'Personal' }];
  window.__inv = { method: 'REQUEST', uid: 'inv-1', summary: 'Clinic review', location: 'Room 4', description: 'Bring the numbers', start: '2026-12-11T15:00:00Z', end: '2026-12-11T15:30:00Z', allDay: false, recurrence: '',
    organizer: { name: 'Martin Warner', email: 'martin@example.com' }, attendees: [{ name: 'Olaf', email: 'store@lumanet.info', status: 'NEEDS-ACTION' }, { name: 'Dana', email: 'dana@example.com', status: 'ACCEPTED' }],
    sequence: 0, cancelled: false, me: { name: 'Olaf', email: 'store@lumanet.info', status: 'NEEDS-ACTION' } };
  api.get = async function (path) { const r = await window.__realGet.call(api, path); if (path.startsWith('/api/messages/') && !path.slice(14).includes('/') && !path.includes('?')) { r.invites = [window.__inv]; r.attachments = [{ name: 'invitation.ics', type: 'text/calendar', size: 700, invite: 0 }, ...r.attachments]; } return r; };
  api.post = async function (path, body) { if (path.endsWith('/invite')) { window.__posts.push(body); return { replied: body.response !== 'add', added: body.response !== 'declined' }; } return window.__realPost.call(api, path, body); };
})()`);
await ev('showMessage(state.mail.selected)');
await sleep(900);
const ic = await ev(`(() => { const c = document.querySelector('#message-pane .msg-head .invite-card'); return { inHeader: !!c, inBody: !!document.querySelector('#message-pane .msg-body .invite-card'), text: c ? c.textContent : '', buttons: c ? [...c.querySelectorAll('button')].map((b) => b.textContent) : [], chip: [...document.querySelectorAll('#message-pane .chip.attach')].map((b) => b.textContent) }; })()`);
check('an invitation shows a bar in the message header (not in the message body)', ic.inHeader && !ic.inBody && /Invitation/.test(ic.text) && /Clinic review/.test(ic.text), JSON.stringify(ic));
check('the bar shows when, where, who organizes it and who is invited', /Room 4/.test(ic.text) && /Martin Warner/.test(ic.text) && /Dana \(accepted\)/.test(ic.text) && /2026/.test(ic.text), JSON.stringify(ic.text.slice(0, 300)));
check('and offers Accept, Tentative and Decline', ['✓ Accept', '? Tentative', '✗ Decline'].every((b) => ic.buttons.includes(b)), JSON.stringify(ic.buttons));
await ev("document.querySelector('#btn-inv-accept-0').click()");
await sleep(300);
const cm2 = await menuItems();
check('with several calendars, Accept asks which one in a pop-up that is really visible', cm2.some((t) => /Work/.test(t)) && cm2.some((t) => /Personal/.test(t)) && await vis('.menu.popup .menu-item'), JSON.stringify(cm2));
await clickMenu('/Personal/');
await sleep(1200);
const sent = await ev('window.__posts.slice()');
check('the answer goes out with the chosen calendar', sent.length === 1 && sent[0].response === 'accepted' && sent[0].calendar === '/c/home/' && sent[0].account === 'store' && sent[0].index === 0, JSON.stringify(sent));
check('and the bar says what happened', /You accepted\. The organizer was told\./.test(await ev("document.querySelector('#message-pane .invite-card .inv-state')?.textContent || ''")));
await ev("state.calendars = [{ account: 'store', href: '/c/work/', name: 'Work' }]; showMessage(state.mail.selected)");
await sleep(900);
await ev("document.querySelector('#btn-inv-decline-0').click()");
await sleep(900);
const sent2 = await ev('window.__posts.slice()');
check('Decline needs no calendar and asks nothing', sent2.length === 2 && sent2[1].response === 'declined' && !sent2[1].calendar && !(await ev("!!document.querySelector('.menu.popup')")));
await ev("document.querySelector('#btn-inv-tentative-0').click()");
await sleep(900);
check('with a single calendar Tentative goes straight into it', (await ev('window.__posts.slice()'))[2]?.calendar === '/c/work/' && (await ev('window.__posts.slice()'))[2]?.response === 'tentative');
await ev("document.querySelector('#message-pane .chip.attach').click()");
await sleep(250);
const im2 = await menuItems();
check('the .ics attachment offers Add to calendar and is never handed to another program', im2[0] === 'Add to calendar…' && !im2.some((t) => /^Open /.test(t)) && im2.some((t) => /^Save to Downloads/.test(t)), JSON.stringify(im2));
await clickMenu('/^Add to calendar/');
await sleep(900);
check('Add to calendar sends the event to the chosen calendar without answering the organizer', (await ev('window.__posts.slice()'))[3]?.response === 'add' && (await ev('window.__posts.slice()'))[3]?.calendar === '/c/work/');
await ev("window.__inv = { ...window.__inv, method: 'CANCEL', cancelled: true, existing: { account: 'store', calendar: 'Work', href: '/c/work/inv-1.ics' } }; showMessage(state.mail.selected)");
await sleep(900);
check('a cancelled event offers to remove it from my calendar', await ev("document.querySelector('#btn-inv-remove-0')?.textContent === 'Remove from my calendar' && /Cancelled event/.test(document.querySelector('.invite-card').textContent) && /In your calendar/.test(document.querySelector('.invite-card').textContent)"));
await ev("window.__inv = { ...window.__inv, method: '', cancelled: false, organizer: { name: '', email: '' }, existing: null }; showMessage(state.mail.selected)");
await sleep(900);
check('a plain .ics file with no organizer offers only Add to calendar', JSON.stringify(await ev("[...document.querySelectorAll('.invite-card button')].map((b) => b.textContent)")) === '["Add to calendar…"]');
await ev('api.get = window.__realGet; api.post = window.__realPost; showMessage(state.mail.selected)');
await sleep(700);

// ---- printing: a real PDF from the browser engine ----
const pdfText = async (name) => {
  let r = await send('Page.printToPDF', { printBackground: true, preferCSSPageSize: true });
  for (let i = 0; i < 6 && !r.result && /already being printed/.test(JSON.stringify(r.error || {})); i++) {
    await sleep(700);
    r = await send('Page.printToPDF', { printBackground: true, preferCSSPageSize: true });
  }
  if (!r.result) throw new Error('printToPDF failed for ' + name + ': ' + JSON.stringify(r.error || r).slice(0, 300));
  const f = join(SHOTS, name + '.pdf');
  writeFileSync(f, Buffer.from(r.result.data, 'base64'));
  const text = execFileSync('pdftotext', ['-layout', f, '-']).toString();
  const pages = Number((execFileSync('pdfinfo', [f]).toString().match(/Pages:\s+(\d+)/) || [0, 0])[1]);
  return { text, pages };
};
await ev("window.print = () => { window.__printed = (window.__printed || 0) + 1; }; window.__printed = 0");
await ev("(async () => { await printCurrent(); })()");
await sleep(900);
check('Print on an open HTML message calls the print dialog', (await ev('window.__printed')) === 1);
let pdf = await pdfText('print-message');
check('the printed message has subject, sender and the HTML body', pdf.text.includes('This week: Go 1.27 tips') && pdf.text.includes('Dev Weekly') && pdf.text.includes('Top stories this week') && pdf.text.includes('Read the full issue'), pdf.text.replace(/\s+/g, ' ').slice(0, 300));
check('the printout contains none of the application (menus, search, folders)', !/Search all mail|All mail \(all accounts\)|Message\s+Tools|Syncing/.test(pdf.text), pdf.text.replace(/\s+/g, ' ').slice(0, 200));
// a very long HTML message must run over several pages and keep its last line
await ev(`(() => { const rows = Array.from({ length: 160 }, (_, i) => '<p>Paragraph number ' + i + ' of the long message.</p>').join('') + '<p>THE-VERY-LAST-LINE</p>';
  state.mail.shown = { ...state.mail.shown, frame: '<!doctype html><html><body style="margin:12px">' + rows + '</body></html>' }; })()`);
await ev('$("#print-area").replaceChildren()');
await ev("(async () => { await printCurrent(); })()");
await sleep(1200);
pdf = await pdfText('print-long-message');
check('a long HTML message is printed in full over several pages', pdf.pages >= 3 && pdf.text.includes('Paragraph number 0 ') && pdf.text.includes('THE-VERY-LAST-LINE'), `${pdf.pages} pages`);
await ev('$("#print-area").replaceChildren()');
await ev("document.querySelector('.msg-actions .tool-btn')"); // keep the pane as is
// the message list when nothing is open
await ev("(() => { state.mail.sel = new Set(); paintSelection(); showSelection(); })()");
await ev("(async () => { await printCurrent(); })()");
await sleep(500);
pdf = await pdfText('print-list');
check('with nothing open, Print prints the message list', pdf.text.includes('Message list') && pdf.text.includes('Dev Weekly') && pdf.text.includes('This week: Go 1.27'), pdf.text.replace(/\s+/g, ' ').slice(0, 200));
await ev('$("#print-area").replaceChildren()');
await ev("document.querySelector('#message-list .row').click()");
await sleep(600);

// ---- columns, sorting, attachment column, saved settings ----
await ev("(() => { const s = document.querySelector('#mail-search'); s.value = ''; s.dispatchEvent(new Event('input')); })()");
await sleep(900);
const heads = () => ev("[...document.querySelectorAll('#list-head .hcell')].map((c) => c.dataset.col)");
check('default columns: star, attachment, from, subject, date', (await heads()).join() === 'star,attach,from,subject,date', (await heads()).join());
await ev("(() => { const s = document.querySelector('#mail-search'); s.value = 'agenda'; s.dispatchEvent(new Event('input')); })()");
await sleep(800);
check('the attachment column shows a paperclip for a message with a file', (await ev("document.querySelector('#message-list .row .c-attach').textContent")) === '📎');
await ev("(() => { const s = document.querySelector('#mail-search'); s.value = ''; s.dispatchEvent(new Event('input')); })()");
await sleep(800);
const noClip = await ev("[...document.querySelectorAll('#message-list .row')].filter((r) => r.querySelector('.c-attach').textContent === '📎').length");
check('only that one message shows a paperclip', noClip === 1, String(noClip));
await ev("(() => { const s = document.querySelector('#mail-search'); s.value = 'agenda'; s.dispatchEvent(new Event('input')); })()");
await sleep(800);
await ev("document.querySelector('#message-list .row').click()");
await sleep(900);
check('an attachment is a button, not a plain download link', await ev("!!document.querySelector('#message-pane .msg-head button.chip.attach') && !document.querySelector('#message-pane .msg-head a.chip')"));
await ev("document.querySelector('#message-pane .msg-head button.chip.attach').click()");
await sleep(300);
const am = await menuItems();
check('clicking an attachment offers Open and Save to Downloads, really visible', am.some((t) => /^Open .+\.pdf/.test(t)) && am.some((t) => /^Save to Downloads/.test(t)) && await vis('.menu.popup .menu-item'), JSON.stringify(am));
await key('Escape', 'Escape', 27);
await sleep(200);
await ev("(() => { const s = document.querySelector('#mail-search'); s.value = ''; s.dispatchEvent(new Event('input')); })()");
await sleep(800);

await ev("document.querySelector('#list-head [data-col=subject]').click()");
await sleep(700);
let subs = await ev("[...document.querySelectorAll('#message-list .row .c-subject')].map((c) => c.firstChild.textContent.toLowerCase())");
check('clicking Subject sorts A to Z (done by the server)', subs.length > 10 && subs.every((v, i) => i === 0 || subs[i - 1] <= v) && (await ev("document.querySelector('#list-head [data-col=subject]').getAttribute('aria-sort')")) === 'ascending');
await ev("document.querySelector('#list-head [data-col=subject]').click()");
await sleep(700);
subs = await ev("[...document.querySelectorAll('#message-list .row .c-subject')].map((c) => c.firstChild.textContent.toLowerCase())");
check('clicking again sorts Z to A', subs.every((v, i) => i === 0 || subs[i - 1] >= v));
await ev("document.querySelector('#list-head [data-col=date]').click()");
await sleep(700);

// column picker
await ev("document.querySelector('.hpicker').click()");
await sleep(200);
const picker = await ev("[...document.querySelectorAll('#col-picker .menu-item')].map((i) => i.textContent.trim())");
check('the column picker lists every column and a reset', picker.length === 11 && picker.some((t) => t.startsWith('Size')) && picker.some((t) => t.startsWith('Reset')), picker.join('|'));
await ev("[...document.querySelectorAll('#col-picker .menu-item')].find((i) => i.textContent.includes('Size')).click()");
await ev("[...document.querySelectorAll('#col-picker .menu-item')].find((i) => i.textContent.includes('Account')).click()");
await sleep(300);
check('adding Size and Account adds them to the header and every row', (await heads()).join() === 'star,attach,from,subject,size,account,date' && (await ev("document.querySelectorAll('#message-list .row .c-size').length")) > 10, (await heads()).join());
await shot('2b-columns');
await key('Escape', 'Escape', 27);

// drag to reorder: move Date in front of From
const dragEvents = (srcCol, overSel, x, endY) => ev(`(() => {
  const head = document.querySelector('#list-head'), src = head.querySelector('[data-col=${srcCol}]');
  const dt = new DataTransfer();
  const fire = (el, type, init) => el.dispatchEvent(new DragEvent(type, { bubbles: true, cancelable: true, dataTransfer: dt, ...init }));
  fire(src, 'dragstart', {});
  ${overSel ? `fire(head, 'dragover', { clientX: ${x}, clientY: head.getBoundingClientRect().top + 5 }); fire(head, 'drop', { clientX: ${x}, clientY: head.getBoundingClientRect().top + 5 });` : ''}
  fire(src, 'dragend', { clientX: ${endY === null ? 0 : 400}, clientY: ${endY === null ? 0 : endY} });
})()`);
const fromRect = await rect('#list-head [data-col=from]');
await dragEvents('date', true, Math.round(fromRect.x + 3), null);
await sleep(400);
check('dragging a header to a new place reorders the columns and rows', (await heads()).join() === 'star,attach,date,from,subject,size,account' &&
  (await ev("[...document.querySelectorAll('#message-list .row')][0].children[2].className.includes('c-date')")), (await heads()).join());

// drag a header out of the header bar to remove it
const headBox = await rect('#list-head');
await dragEvents('size', false, 0, Math.round(headBox.b + 120));
await sleep(400);
check('dragging a header out of the bar removes the column', !(await heads()).includes('size'), (await heads()).join());
await dragEvents('account', false, 0, null); // cancelled drag (no position): must not remove
await sleep(200);
check('a cancelled drag keeps the column', (await heads()).includes('account'));

// resize with the real mouse
const sb = await rect('#list-head [data-col=subject] .resizer');
const widthBefore = (await rect('#list-head [data-col=subject]')).w;
await mouse('mousePressed', sb.x + sb.w / 2, sb.y + sb.h / 2);
await mouse('mouseMoved', sb.x + sb.w / 2 - 70, sb.y + sb.h / 2, { buttons: 1 });
await mouse('mouseReleased', sb.x + sb.w / 2 - 70, sb.y + sb.h / 2);
await sleep(300);
const widthAfter = (await rect('#list-head [data-col=subject]')).w;
check('dragging the edge of a header resizes the column', widthAfter < widthBefore - 40, `${Math.round(widthBefore)} -> ${Math.round(widthAfter)}`);
await sleep(600);

// settings survive a restart of the page (they are stored on the server)
const saved = await ev("fetch('/api/state').then((r) => r.json()).then((s) => s.prefs.columns)");
check('the column setup is saved on the server', typeof saved === 'string' && JSON.parse(saved).map((c) => c.id).join() === 'star,attach,date,from,subject,account', saved);
await send('Page.reload');
await sleep(2200);
check('after reloading the page the columns are as I left them', (await heads()).join() === 'star,attach,date,from,subject,account', (await heads()).join());

// reset
await ev("document.querySelector('.hpicker').click()");
await sleep(150);
await ev("[...document.querySelectorAll('#col-picker .menu-item')].find((i) => i.textContent.includes('Reset')).click()");
await sleep(300);
await key('Escape', 'Escape', 27);
check('Reset to default restores the original columns', (await heads()).join() === 'star,attach,from,subject,date');

// ---- many messages at once, and spam ----
await ev("(() => { const s = document.querySelector('#mail-search'); s.value = 'from:priya'; s.dispatchEvent(new Event('input')); })()");
await sleep(900);
const priya = await ev("document.querySelectorAll('#message-list .row').length");
const unreadP = await ev("document.querySelectorAll('#message-list .row.unread').length");
await ev("document.querySelector('#message-list').focus()");
await key('a', 'KeyA', 65).catch(() => {});
await send('Input.dispatchKeyEvent', { type: 'keyDown', key: 'a', code: 'KeyA', windowsVirtualKeyCode: 65, modifiers: 2 });
await send('Input.dispatchKeyEvent', { type: 'keyUp', key: 'a', code: 'KeyA', windowsVirtualKeyCode: 65, modifiers: 2 });
await sleep(400);
check('Ctrl+A selects every listed message and the pane says how many', (await ev("document.querySelectorAll('#message-list .row.selected').length")) === priya && new RegExp(`${priya} messages selected`).test(await ev("document.querySelector('#message-pane').textContent")), `${priya} rows`);
await ev("[...document.querySelectorAll('#message-pane .tool-btn')].find((b) => b.textContent === 'Mark read').click()");
await sleep(800);
check('Mark read applies to all selected at once', unreadP > 0 && (await ev("document.querySelectorAll('#message-list .row.unread').length")) === 0, `${unreadP} unread before`);

// ctrl+click adds one, shift+click selects a range
await ev(`(() => { const rows = [...document.querySelectorAll('#message-list .row')]; const ck = (r, init) => r.dispatchEvent(new MouseEvent('click', { bubbles: true, ...init })); ck(rows[0], {}); ck(rows[2], { ctrlKey: true }); })()`);
await sleep(300);
check('Ctrl+click adds a message to the selection', (await ev("document.querySelectorAll('#message-list .row.selected').length")) === 2);
await ev(`(() => { const rows = [...document.querySelectorAll('#message-list .row')]; rows[0].dispatchEvent(new MouseEvent('click', { bubbles: true })); rows[2].dispatchEvent(new MouseEvent('click', { bubbles: true, shiftKey: true })); })()`);
await sleep(300);
check('Shift+click selects the whole range', (await ev("document.querySelectorAll('#message-list .row.selected').length")) === 3);

// spam / not spam
await ev("(() => { const s = document.querySelector('#mail-search'); s.value = 'subject:Invoice'; s.dispatchEvent(new Event('input')); })()");
await sleep(800);
await ev("document.querySelector('#message-list .row').click()");
await sleep(700);
check('the message pane offers Spam', (await ev("document.querySelector('#btn-spam').textContent")) === 'Spam');
const totalBefore = await ev("(async () => { const r = await fetch('/api/messages?limit=500').then((x) => x.json()); return r.messages.length; })()");
await ev("document.querySelector('#btn-spam').click()");
await sleep(900);
const totalAfter = await ev("(async () => { const r = await fetch('/api/messages?limit=500').then((x) => x.json()); return r.messages.length; })()");
check('Spam moves the message out of the lists at once', totalAfter === totalBefore - 1, `${totalBefore} -> ${totalAfter}`);
await ev("(() => { const s = document.querySelector('#mail-search'); s.value = 'prize'; s.dispatchEvent(new Event('input')); })()");
await sleep(800);
await ev("document.querySelector('#message-list .row').click()");
await sleep(700);
check('a message in the Junk folder offers Not spam instead', (await ev("document.querySelector('#btn-spam').textContent")) === 'Not spam');
await shot('2c-spam');
await ev("(() => { const s = document.querySelector('#mail-search'); s.value = ''; s.dispatchEvent(new Event('input')); })()");
await sleep(800);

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
  (await ev("document.querySelector('#message-list .row .c-star').textContent")) === '★');
await ev("[...document.querySelectorAll('.msg-actions .tool-btn')].find((b) => b.textContent === 'Mark unread').click()");
await sleep(500);
check('Mark unread makes the row bold again', await ev("document.querySelector('#message-list .row').classList.contains('unread')"));

await ev("[...document.querySelectorAll('#menubar .menu-btn')].find((b) => b.textContent === 'Message').click()");
await sleep(150);
const msgMenu = await ev("[...document.querySelectorAll('.menu .menu-item')].map((i) => i.querySelector('span:nth-child(2)').textContent + (i.disabled ? ' (disabled)' : ''))");
check('Message menu offers New, Reply, Reply all, Forward, read, star, Spam, Archive, Move to, Copy to and Delete', /^New message\|Reply\|Reply all\|Forward\|Mark as (read|unread)\|(Add|Remove) star\|(Not spam|Spam)\|Archive\|Move to…\|Copy to…\|Delete$/.test(msgMenu.join('|')), msgMenu.join('|'));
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

// reply to an HTML message: the original is quoted as HTML, the signature goes where the cursor is
await ev("(() => { const s = document.querySelector('#mail-search'); s.value = 'Weekly'; s.dispatchEvent(new Event('input')); })()");
await sleep(900);
await ev("document.querySelector('#message-list .row').click()");
await sleep(900);
await ev("[...document.querySelectorAll('.msg-actions .tool-btn')].find((b) => b.textContent === 'Reply').click()");
await sleep(900);
const hq = await ev(`(() => { const b = document.querySelector('#comp-body'); const q = b.querySelector('blockquote[data-quote]'); return { hasQuote: !!q, heading: !!(q && q.querySelector('h2')), literal: !!(q && q.textContent.includes('> ')), mono: getComputedStyle(b).fontFamily.toLowerCase().includes('mono'), firstEmpty: b.firstElementChild?.textContent === '', html: editorHtml(b).slice(0, 300), text: editorText(b).slice(0, 120), caretLine: getSelection().anchorNode === b.firstElementChild || b.firstElementChild.contains(getSelection().anchorNode) }; })()`);
check('a reply to an HTML mail quotes it as formatted HTML (heading kept), not as "> " text', hq.hasQuote && hq.heading && !hq.literal, JSON.stringify(hq));
check('the quote is not shown in a monospace font', !hq.mono, JSON.stringify(hq));
check('the cursor waits in an empty first line above the quote', hq.firstEmpty && hq.caretLine, JSON.stringify(hq));
check('what is sent: an HTML blockquote, and a plain text part with > quoting', /<blockquote/.test(hq.html) && /wrote:/.test(await ev("editorText(document.querySelector('#comp-body'))")) && (await ev("editorText(document.querySelector('#comp-body'))")).includes('> '), JSON.stringify(hq));
await ev(`state.accounts.forEach((a) => { a.signatures = [{ name: 'Plain', text: 'Ana\\nCTO' }]; })`);
await ev("document.querySelector('#comp-sigbtn').click()");
await sleep(250);
await ev("[...document.querySelectorAll('.menu.popup .menu-item')].find((i) => i.textContent.includes('Plain')).click()");
await sleep(250);
const sp = await ev(`(() => { const b = document.querySelector('#comp-body'), sig = b.querySelector('[data-sig]'); const kids = [...b.children]; return { at: kids.indexOf(sig), quoteAt: kids.findIndex((k) => k.matches('blockquote')), last: kids[kids.length - 1] === sig }; })()`);
check('the signature lands under the cursor line, above the quoted mail, not at the bottom', sp.at === 1 && sp.quoteAt > sp.at && !sp.last, JSON.stringify(sp));
await ev("(() => { const s = document.querySelector('#comp-sig'); s.value = ''; })()");
await ev("document.querySelector('#comp-more').click(); document.querySelector('#comp-more').click()");
await key('Escape', 'Escape', 27);
await sleep(300);
await ev("document.querySelector('#dlg-confirm button[value=ok]')?.click()");
await sleep(300);
await ev("(() => { const s = document.querySelector('#mail-search'); s.value = 'subject:Q4'; s.dispatchEvent(new Event('input')); })()");
await sleep(900);
await ev("document.querySelector('#message-list .row').click()");
await sleep(700);
await ev("[...document.querySelectorAll('.msg-actions .tool-btn')].find((b) => b.textContent === 'Reply').click()");
await sleep(800);
const rep = await ev(`({ open: document.querySelector('#dlg-compose').open, to: document.querySelector('#comp-to').value, subject: document.querySelector('#comp-subject').value,
  body: editorText(document.querySelector('#comp-body')), from: document.querySelector('#comp-from').selectedOptions[0]?.textContent })`);
check('Reply opens the composer with recipient, subject and quoted text', rep.open && rep.to.includes('alex@northwind.example') && rep.subject.startsWith('Re: ') &&
  rep.body.includes('wrote:') && rep.body.includes('> Hi,') && rep.from === 'store@lumanet.info', JSON.stringify(rep));
await shot('4c-compose');
await key('Escape', 'Escape', 27);
await sleep(300);
check('an untouched reply closes with Escape', !(await ev("document.querySelector('#dlg-compose').open")));

await ev("document.querySelector('#btn-write').click()");
await sleep(300);
check('Write opens an empty composer with Cc/Bcc hidden', (await ev("document.querySelector('#dlg-compose').open && document.querySelector('#comp-to').value === '' && document.querySelector('#comp-cc').hidden")));
const cg = await ev(`(() => { const r = (q) => document.querySelector(q).getBoundingClientRect(), d = r('#dlg-compose'), b = r('#comp-body'), bar = r('#dlg-compose .comp-bar'), grid = r('#dlg-compose .form-grid'); return { dw: Math.round(d.width), dh: Math.round(d.height), iw: innerWidth, ih: innerHeight, bodyH: Math.round(b.height), barTop: Math.round(bar.top), barBottom: Math.round(bar.bottom), gridTop: Math.round(grid.top), sendInBar: !!document.querySelector('#dlg-compose .comp-bar #comp-send'), fmtButtons: document.querySelectorAll('#comp-fmt button[data-cmd]').length }; })()`);
check('the composer fills the whole window, like a compose window', cg.dw === cg.iw && cg.dh === cg.ih, JSON.stringify(cg));
check('the message area takes the free space', cg.bodyH > cg.ih * 0.4, JSON.stringify(cg));
check('Send sits in a bar at the top, above the address fields', cg.barTop <= 2 && cg.barBottom <= cg.gridTop && cg.sendInBar, JSON.stringify(cg));
check('the toolbar offers undo, fonts, colors, align, lists, link, table and more', cg.fmtButtons >= 20, JSON.stringify(cg));
const fw = await ev(`(() => { const r = (q) => document.querySelector(q).getBoundingClientRect(); const s = r('#comp-subject'), t = r('#comp-to'), f = r('#comp-fmt'), b = r('#comp-body'), d = r('#dlg-compose'); return { subjH: Math.round(s.height), toH: Math.round(t.height), subjW: Math.round(s.width), bodyW: Math.round(b.width), dw: Math.round(d.width), fmtTop: Math.round(f.top), subjBottom: Math.round(s.bottom), bodyTop: Math.round(b.top), fmtBottom: Math.round(f.bottom) }; })()`);
check('address and subject fields are compact (32 px high at most)', fw.subjH <= 32 && fw.toH <= 32, JSON.stringify(fw));
check('fields and message area use the full window width', fw.subjW > fw.dw - 160 && fw.bodyW >= fw.dw - 2, JSON.stringify(fw));
check('the formatting toolbar sits between the subject line and the message area', fw.fmtTop >= fw.subjBottom && fw.fmtBottom <= fw.bodyTop + 1, JSON.stringify(fw));
await ev("(() => { const b = document.querySelector('#comp-body'); b.focus(); document.execCommand('selectAll'); document.execCommand('insertText', false, 'Hello team'); document.execCommand('selectAll'); })()");
await ev("document.querySelector('#comp-fmt [data-cmd=bold]').click()");
const fm = await ev("({ html: editorHtml(document.querySelector('#comp-body')), text: editorText(document.querySelector('#comp-body')) })");
check('Bold in the toolbar formats the selection; the plain text part stays clean', /<b>Hello team<\/b>/.test(fm.html) && fm.text.startsWith('Hello team\n') && !/[<>]/.test(fm.text), JSON.stringify(fm));
await ev("(() => { const b = document.querySelector('#comp-body'); b.focus(); document.execCommand('selectAll'); })()");
await ev("document.querySelector('#comp-fmt [data-cmd=foreColor]').click()");
await sleep(200);
check('the text color button opens a palette, really visible above the composer', (await ev("document.querySelectorAll('.color-pop .swatch').length")) === 32 && await vis('.color-pop .swatch'));
await ev("document.querySelectorAll('.color-pop .swatch')[8].click()");
await sleep(200);
const col = await ev("editorHtml(document.querySelector('#comp-body'))");
check('picking a color colors the selected text', /style="color:rgb\(230, 0, 0\)"/.test(col) && !(await ev("!!document.querySelector('.color-pop')")), col);
await ev("document.querySelector('#comp-fmt [data-cmd=table]').click()");
await sleep(250);
check('the Table menu is really visible above the composer', await vis('.menu.popup .menu-item'));
await ev("[...document.querySelectorAll('.menu.popup .menu-item')].find((i) => /Insert table/.test(i.textContent)).click()");
await sleep(300);
check('Insert table asks for rows and columns in an in-app window', await ev("document.querySelector('#dlg-fmt').open && !!document.querySelector('#fmt-rows') && !!document.querySelector('#fmt-cols')"));
await ev("document.querySelector('#fmt-rows').value = '2'; document.querySelector('#fmt-cols').value = '3'; document.querySelector('#fmt-ok').click()");
await sleep(400);
const tb = await ev("({ cells: document.querySelectorAll('#comp-body td, #comp-body th').length, html: editorHtml(document.querySelector('#comp-body')), text: editorText(document.querySelector('#comp-body')) })");
check('a 2 x 3 table is inserted, sent as HTML and as a plain text grid', tb.cells === 6 && /<table style="border-collapse:collapse"><tbody><tr><th /.test(tb.html) && / \| /.test(tb.text), JSON.stringify({ cells: tb.cells, text: tb.text }));
await ev("(() => { const c = document.querySelector('#comp-body td'); const r = document.createRange(); r.selectNodeContents(c); const s = getSelection(); s.removeAllRanges(); s.addRange(r); })()");
await sleep(100);
await ev("document.querySelector('#comp-fmt [data-cmd=table]').click()");
await sleep(250);
await ev("[...document.querySelectorAll('.menu.popup .menu-item')].find((i) => /Add row/.test(i.textContent)).click()");
await sleep(200);
check('Add row below grows the table', (await ev("document.querySelectorAll('#comp-body tr').length")) === 3);
await ev("(() => { const b = document.querySelector('#comp-body'); b.focus(); document.execCommand('selectAll'); })()");
await ev("document.querySelector('#comp-fmt [data-cmd=link]').click()");
await sleep(300);
await ev("document.querySelector('#fmt-url').value = 'lumanet.info'; document.querySelector('#fmt-ok').click()");
await sleep(300);
check('Link asks for an address in-app and adds an https link', /<a href="https:\/\/lumanet\.info">/.test(await ev("editorHtml(document.querySelector('#comp-body'))")));
// ---- pictures, horizontal line, the editor's own right-click menu ----
const PNG1 = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==';
await ev("(() => { const b = document.querySelector('#comp-body'); b.focus(); document.execCommand('selectAll'); document.execCommand('insertText', false, 'Pic'); })()");
await ev("document.querySelector('#comp-fmt [data-cmd=image]').click()");
await sleep(250);
const imn = await menuItems();
check('the Image button offers a picture from the computer or from a web address, really visible', imn.some((t) => /from this computer/.test(t)) && imn.some((t) => /web address/.test(t)) && await vis('.menu.popup .menu-item'), JSON.stringify(imn));
await key('Escape', 'Escape', 27);
await sleep(150);
await ev(`(() => { const bytes = Uint8Array.from(atob('${PNG1}'), (c) => c.charCodeAt(0)); const dt = new DataTransfer(); dt.items.add(new File([bytes], 'logo.png', { type: 'image/png' })); const i = document.querySelector('#comp-imgfile'); i.files = dt.files; i.dispatchEvent(new Event('change')); })()`);
await sleep(700);
const pic = await ev(`(async () => { const p = await composePayload(); return { imgs: document.querySelectorAll('#comp-body img').length, inline: p.inline.map((i) => i.cid + '|' + i.name), html: p.html }; })()`);
check('a picture from the computer appears in the message and is sent as an inline image', pic.imgs === 1 && pic.inline.length === 1 && pic.inline[0] === 'image1.png@lumanet|image1.png' && /<img src="cid:image1\.png@lumanet"/.test(pic.html) && !/data:image/.test(pic.html), JSON.stringify(pic));
await ev("document.querySelector('#comp-fmt [data-cmd=insertHorizontalRule]').click()");
await sleep(150);
check('the Line button is labelled and inserts a horizontal line', (await ev("editorHtml(document.querySelector('#comp-body'))")).includes('<hr>') && (await ev("document.querySelector('#comp-fmt [data-cmd=insertHorizontalRule]').textContent")).includes('Line'));
await ev("document.querySelector('#comp-body').dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX: 300, clientY: 400 }))");
await sleep(250);
const cmi = await menuItems();
check('right click in the message offers cut, copy, paste, pictures, line, table, link and clear formatting', ['Cut', 'Copy', 'Paste', 'Select all', 'Insert picture from this computer', 'Insert horizontal line', 'Insert table', 'Insert link', 'Clear formatting'].every((l) => cmi.some((t) => t.includes(l))), JSON.stringify(cmi));
check('and that menu is really visible', await vis('.menu.popup .menu-item'));
await key('Escape', 'Escape', 27);
await sleep(150);
await shot('4f-compose-rich');
await ev("(() => { const b = document.querySelector('#comp-body'); b.focus(); document.execCommand('selectAll'); document.execCommand('insertText', false, 'x'); })()");
await shot('4e-compose-full');
await ev("(() => { const t = document.querySelector('#comp-to'); t.focus(); t.value = 'alex'; t.dispatchEvent(new Event('input', {bubbles: true})); })()");
await sleep(700);
const sug = await ev("({ shown: !document.querySelector('#suggest').hidden, items: [...document.querySelectorAll('#suggest .opt')].map((o) => o.textContent) })");
check('the suggestions are really visible above the composer', await vis('#suggest .opt'));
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

// ---- composer: top bar order, Draft, signature never added on its own, typing ----
check('the Mail tab has a New message button, first on the left of its toolbar', (await ev("document.querySelector('#btn-write').textContent")) === 'New message' && await ev("document.querySelector('#btn-write').getBoundingClientRect().left < document.querySelector('#mail-scope').getBoundingClientRect().left"));
await ev(`state.accounts.forEach((a) => { a.signatures = [{ name: 'HTML', text: '<table cellpadding="0" cellspacing="0"><tr><td id="sigdiv" width="1" style="background:#1a5fad"></td><td><img src="{{LSE_Group_Corporation}}" width="100"></td></tr></table>' }, { name: 'Plain', text: 'Ana\\nCTO' }]; a.defaultSignature = 'HTML'; })`);
await ev("document.querySelector('#btn-write').click()");
await sleep(400);
const order = await ev(`(() => { const ids = ['comp-send', 'comp-draft', 'comp-discard', 'comp-more', 'comp-attach', 'comp-sigbtn']; const r = ids.map((i) => document.getElementById(i).getBoundingClientRect()); return { texts: ids.map((i) => document.getElementById(i).textContent), asc: r.every((b, i) => i === 0 || b.x > r[i - 1].x), top: Math.round(r[0].top), sameRow: new Set(r.map((b) => Math.round(b.top))).size === 1 }; })()`);
check('the first line is Send | Draft | Discard | Cc / Bcc | Attachment | Signature', order.texts.join('|') === 'Send|Draft|Discard|Cc / Bcc|📎 Attachment|Signature ▾' && order.asc && order.sameRow, JSON.stringify(order));
check('the signature is not added by itself, even when one is marked as default', await ev("!document.querySelector('#comp-body [data-sig]') && document.querySelector('#comp-sig').value === ''"));
await ev("focusEditorStart(); document.execCommand('insertText', false, 'Hi')");
check('the message body can be typed in', (await ev("editorText(document.querySelector('#comp-body'))")).startsWith('Hi'));
await ev("(() => { const s = document.querySelector('#comp-sig'); s.value = 'HTML'; s.dispatchEvent(new Event('change')); })()");
await sleep(200);
const sg = await ev(`(() => { const b = document.querySelector('#comp-body'), sig = b.querySelector('[data-sig]'), d = sig && sig.querySelector('#sigdiv'); return { has: !!sig, src: sig && sig.querySelector('img').getAttribute('src'), divW: d && Math.round(d.getBoundingClientRect().width), minW: d && getComputedStyle(d).minWidth, editableBefore: sig && b.firstChild !== sig, text: editorText(b).slice(0, 3), html: editorHtml(b) }; })()`);
check('a chosen HTML signature keeps its layout (the 1 px divider stays thin) and shows the company logo', sg.has && sg.src === '/brand/lse-logo-256.png' && sg.divW <= 3 && sg.minW !== '36px', JSON.stringify(sg));
check('choosing it keeps what was typed and leaves an editable line above it', sg.editableBefore && sg.text === 'Hi\n' && sg.html.includes('src="/brand/lse-logo-256.png"'), JSON.stringify(sg));
await ev("document.querySelector('#comp-sigbtn').click()");
await sleep(250);
const sm = await ev("[...document.querySelectorAll('.menu.popup .menu-item')].map((i) => i.textContent.replace(/^✓/, ''))");
check("the Signature button opens a menu of this account's signatures", ['None', 'HTML', 'Plain', 'Manage signatures…'].every((l) => sm.some((t) => t.startsWith(l))), JSON.stringify(sm));
check('and that menu is really visible above the composer', await vis('.menu.popup .menu-item'));
await ev("[...document.querySelectorAll('.menu.popup .menu-item')].find((i) => i.textContent.includes('Plain')).click()");
await sleep(250);
check('picking Plain swaps the signature and marks the button', await ev("document.querySelector('#comp-body [data-sig]')?.textContent.startsWith('-- ') && document.querySelector('#comp-sigbtn').getAttribute('aria-pressed') === 'true'"));

await ev("document.querySelector('#comp-more').click()");
await sleep(150);
check('Cc / Bcc turns the fields on', await ev("!document.querySelector('#comp-cc').hidden && document.querySelector('#comp-more').getAttribute('aria-pressed') === 'true'"));
await ev("document.querySelector('#comp-more').click()");
await sleep(150);
check('and a second click turns them off again', await ev("document.querySelector('#comp-cc').hidden && document.querySelector('#comp-bcc').hidden"));
await ev("document.querySelector('#comp-more').click(); document.querySelector('#comp-cc').value = 'x@y.org'; document.querySelector('#comp-more').click()");
await sleep(150);
check('with an address inside it refuses to hide them and says why', await ev("!document.querySelector('#comp-cc').hidden && /Remove the Cc/.test(document.querySelector('#comp-result').textContent)"));
await ev("document.querySelector('#comp-cc').value = ''; document.querySelector('#comp-more').click()");
await sleep(100);
await ev("document.querySelector('#comp-files').dispatchEvent(new Event('cancel', { bubbles: true }))");
await sleep(300);
check('cancelling the file chooser does not ask to discard the message', await ev("!document.querySelector('#dlg-confirm').open && document.querySelector('#dlg-compose').open"));

await ev("document.querySelector('#comp-to').value = 'bob@example.net'");
await ev("document.querySelector('#comp-draft').click()");
await sleep(600);
check('Draft in demo mode is refused with a clear message', /Demo mode/.test(await ev("document.querySelector('#comp-result').textContent")));
await ev("document.querySelector('#comp-discard').click()");
await sleep(400);
await ev("document.querySelector('#dlg-confirm button[value=ok]').click()");
await sleep(300);

// ---- every tab has its New button, in the same place ----
for (const [view, id, text, next] of [['calendar', 'cal-new', 'New event', 'cal-today'], ['contacts', 'btn-newcontact', 'New contact', 'btn-import']]) {
  await ev(`setView('${view}')`);
  await sleep(500);
  const nb = await ev(`(() => { const b = document.getElementById('${id}'), r = b.getBoundingClientRect(); return { text: b.textContent, visible: r.width > 0 && r.height > 0, primary: b.classList.contains('primary') }; })()`);
  check(`the ${view} tab shows a primary "${text}" button`, nb.text === text && nb.visible && nb.primary, JSON.stringify(nb));
  check(`and it is the first thing on the left of the ${view} toolbar`, await ev(`document.getElementById('${id}').getBoundingClientRect().left < document.getElementById('${next}').getBoundingClientRect().left`));
  await ev(`document.getElementById('${id}').click()`);
  await sleep(300);
  check(`"${text}" reacts: it opens its form, or the status bar explains why not (demo data is read-only)`, await ev("[...document.querySelectorAll('dialog')].some((d) => d.open) || /cannot be changed|account|no calendar/i.test(document.querySelector('#status-left').textContent)"));
  await ev("document.querySelectorAll('dialog[open]').forEach((d) => d.close())");
}
await ev("setView('mail')");
await sleep(300);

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

// ---- Day and Week views, hours shown, profile time zone and office hours ----
const modeBtns = await ev("[...document.querySelectorAll('#view-calendar [data-mode]')].map((b) => b.textContent)");
check('the calendar offers Day, Week, Month and Agenda', modeBtns.join() === 'Day,Week,Month,Agenda', modeBtns.join());
await ev("store.set('calHours', '24'); document.querySelector('#cal-mode-week').click()");
await sleep(900);
const wk = await ev(`(() => ({ cols: document.querySelectorAll('.tg-col').length, heads: document.querySelectorAll('.tg-daylabel').length, bodyH: Math.round(document.querySelector('.tg-body').getBoundingClientRect().height), hoursSelect: !document.querySelector('#cal-hours').hidden, pressed: document.querySelector('#cal-mode-week').getAttribute('aria-pressed') }))()`);
check('Week shows seven days as columns with an hours selector', wk.cols === 7 && wk.heads === 7 && wk.hoursSelect && wk.pressed === 'true', JSON.stringify(wk));
check('24 hours is a full day: 24 rows high', wk.bodyH === 24 * 48, JSON.stringify(wk));
await shot('6c-week');
await ev("document.querySelector('#cal-hours').value = 'office'; document.querySelector('#cal-hours').dispatchEvent(new Event('change'))");
await sleep(700);
const gridInfo = () => ev(`(() => { const sc = document.querySelector('.tg-scroll'), hpx = parseFloat(sc.style.getPropertyValue('--hpx')), h = document.querySelector('.tg-body').getBoundingClientRect().height; return { rows: Math.round(h / hpx), hpx, bodyH: Math.round(h), fits: sc.scrollHeight <= sc.clientHeight, scrollH: sc.scrollHeight, viewH: sc.clientHeight }; })()`);
const bh = await ev("({ h: Math.round(document.querySelector('.tg-body').getBoundingClientRect().height), opts: [...document.querySelectorAll('#cal-hours option')].map((o) => o.textContent) })");
const bg = await gridInfo();
check('Business hours shows only the office day (09:00 to 17:00 = 8 rows) and offers the three choices', bg.rows === 8 && bh.opts.length === 3 && /Business hours/.test(bh.opts[2]), JSON.stringify({ bg, opts: bh.opts }));
check('with fewer hours the rows grow to fill the window: taller than 48 px and no scrolling needed', bg.hpx > 48 && bg.fits, JSON.stringify(bg));
await ev("document.querySelector('#cal-hours').value = '12'; document.querySelector('#cal-hours').dispatchEvent(new Event('change'))");
await sleep(700);
const g12 = await gridInfo();
check('12 hours is a daytime window of 12 rows, also filling the window', g12.rows === 12 && g12.hpx >= 48 && (g12.fits || g12.hpx === 48), JSON.stringify(g12));
await ev("document.querySelector('#cal-mode-day').click()");
await sleep(700);
const dy = await ev(`(() => ({ cols: document.querySelectorAll('.tg-col').length, title: document.querySelector('#cal-title').textContent, today: !!document.querySelector('.tg-col.today') }))()`);
check('Day shows one column, titled with the full date, for today', dy.cols === 1 && dy.today && /20\d\d/.test(dy.title), JSON.stringify(dy));
await ev("document.querySelector('#cal-next').click()");
await sleep(600);
check('the arrows move by one day in Day and by seven in Week', (await ev("document.querySelectorAll('.tg-col.today').length")) === 0);
await ev("document.querySelector('#cal-today').click(); document.querySelector('#cal-mode-week').click()");
await sleep(600);
await ev("document.querySelector('#cal-next').click()");
await sleep(600);
check('Week moves a whole week', await ev("(() => { const d = [...document.querySelectorAll('.tg-col')].map((c) => c.dataset.day); return d.length === 7 && !d.includes(ymd(calNow())); })()"));
await ev("document.querySelector('#cal-today').click()");
await sleep(600);
// events side by side when they overlap, and zone conversion
const lanes = await ev(`(() => { const t = (a, b) => ({ s: a * 60, e: b * 60 }); const r = layoutLanes([t(9, 10), t(9.5, 11), t(10, 11), t(13, 14)]); return r.map((x) => x.lane + '/' + x.lanes).join(' '); })()`);
check('overlapping events share the width, others use all of it', lanes === '0/2 1/2 0/2 0/1', lanes);
const zn = await ev(`(() => { const d = new Date('2026-12-10T12:00:00Z'); store.prefs.timezone = 'Asia/Tokyo'; const tokyo = calWall(d); const back = calUnwall(tokyo).toISOString(); store.prefs.timezone = 'America/New_York'; const ny = calWall(d); const nyBack = calUnwall(ny).toISOString(); store.prefs.timezone = ''; return { tokyo: tokyo.getHours() + ':' + tokyo.getDate(), back, ny: ny.getHours(), nyBack }; })()`);
check('a profile time zone shows the event on that zone’s clock and converts back exactly', zn.tokyo === '21:10' && zn.back === '2026-12-10T12:00:00.000Z' && zn.ny === 7 && zn.nyBack === '2026-12-10T12:00:00.000Z', JSON.stringify(zn));
await ev("openSettings('profile')");
await sleep(400);
const pf = await ev(`(() => ({ zone: !!document.querySelector('#prof-zone'), zones: document.querySelectorAll('#prof-zone option').length, start: document.querySelector('#prof-start')?.value, end: document.querySelector('#prof-end')?.value, days: [...document.querySelectorAll('.wd input')].filter((c) => c.checked).length }))()`);
check('Settings has a Profile tab with time zone, office hours and working days', pf.zone && pf.zones > 20 && pf.start === '09:00' && pf.end === '17:00' && pf.days === 5, JSON.stringify(pf));
await ev("(() => { const s = document.querySelector('#prof-start'); s.value = '08:00'; s.dispatchEvent(new Event('change')); const e = document.querySelector('#prof-end'); e.value = '18:00'; e.dispatchEvent(new Event('change')); })()");
await sleep(300);
await ev("document.querySelector('#dlg-settings').close()");
await sleep(500);
await ev("document.querySelector('#cal-mode-day').click(); document.querySelector('#cal-hours').value = 'office'; document.querySelector('#cal-hours').dispatchEvent(new Event('change'))");
await sleep(700);
check('Business hours follow the profile (08:00 to 18:00 = 10 rows)', (await gridInfo()).rows === 10 && /8:00|08:00/.test(await ev("document.querySelector('#cal-hours option[value=office]').textContent")));
await ev("store.set('calHours', '24'); document.querySelector('#cal-mode-week').click()");
await sleep(800);
const shade = await ev(`(() => { const cols = [...document.querySelectorAll('.tg-col')]; return cols.map((c) => c.querySelectorAll('.tg-off').length).join(''); })()`);
check('in a 24 hour week the time before and after office hours is shaded, and weekends fully (Mon-Fri 2 bands, Sat and Sun 1)', ['2222211', '1222221', '1122222', '2112222', '2211222', '2221122', '2222112'].includes(shade) || /^[12]{7}$/.test(shade) && (shade.match(/1/g) || []).length === 2, shade);
await ev("store.prefs.officeStart = '09:00'; store.prefs.officeEnd = '17:00'; store.set('officeStart', '09:00'); store.set('officeEnd', '17:00'); document.querySelector('#cal-mode-agenda').click()");
await sleep(600);

await ev("(async () => { await printCurrent(); })()");
await sleep(500);
pdf = await pdfText('print-calendar');
check('the calendar view prints with its month title and events', /[A-Z][a-z]{2} \d+ – [A-Z][a-z]{2} \d+, 20\d\d/.test(pdf.text) && pdf.text.includes('Board meeting'), pdf.text.replace(/\s+/g, ' ').slice(0, 200));
await ev('$("#print-area").replaceChildren()');
// ---- address book ----
await ev("document.querySelector('.space-btn[data-view=contacts]').click()");
await sleep(900);
check('address book lists 5 contacts', (await ev("document.querySelectorAll('#contact-list .contact').length")) === 5);
await ev("document.querySelector('#contact-list .contact').click()");
await sleep(600);
const card = await ev("({ name: document.querySelector('.card h2')?.textContent, dl: document.querySelector('.card dl')?.textContent })");
check('contact card is shown', !!card.name && /@/.test(card.dl), JSON.stringify(card));
await shot('7-contacts-dark');
await ev("(async () => { await printCurrent(); })()");
await sleep(500);
pdf = await pdfText('print-contact');
check('a contact card prints with name and email', pdf.text.includes('Alex Morgan') && pdf.text.includes('alex@northwind.example') && !/Search contacts/.test(pdf.text), pdf.text.replace(/\s+/g, ' ').slice(0, 200));
await ev('$("#print-area").replaceChildren()');
await ev("document.querySelector('#btn-import').click()");
await sleep(600);
check('Import… opens the import dialog (demo mode: nothing can be imported)', await ev("document.querySelector('#dlg-import').open"));
await key('Escape', 'Escape', 27);


// ---- settings page ----
await ev("[...document.querySelectorAll('#menubar .menu-btn')].find((b) => b.textContent === 'Tools').click()");
await sleep(150);
await ev("[...document.querySelectorAll('.menu-item')].find((i) => i.textContent.startsWith('Settings')).click()");
await sleep(300);
check('Settings is a full-screen page with Close in a top bar', await ev("(() => { const d = document.querySelector('#dlg-settings').getBoundingClientRect(); return d.width === innerWidth && d.height === innerHeight && !!document.querySelector('#dlg-settings .set-bar button[value=close]'); })()"));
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
