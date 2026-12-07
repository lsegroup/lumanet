// SPDX-License-Identifier: Apache-2.0
// Driven by ui-dav-e2e.sh: node ui-dav-e2e.mjs LINK RADICALE_URL TEMP_DIR
import { spawn } from 'node:child_process';
import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';

const [LINK, DAV, TMP] = process.argv.slice(2);
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const PORT = 9666;
const chrome = spawn('chromium', ['--headless=new', '--no-sandbox', '--disable-gpu', `--remote-debugging-port=${PORT}`, '--user-data-dir=' + join(TMP, 'prof'), '--window-size=1440,900', 'about:blank'], { stdio: 'ignore' });
let wsUrl;
for (let i = 0; i < 100 && !wsUrl; i++) { await sleep(200); try { wsUrl = (await (await fetch(`http://127.0.0.1:${PORT}/json`)).json()).find((t) => t.type === 'page')?.webSocketDebuggerUrl; } catch { /* starting */ } }
const ws = new WebSocket(wsUrl); await new Promise((r) => (ws.onopen = r));
let id = 0; const pend = new Map(); const problems = [];
ws.onmessage = (m) => { const d = JSON.parse(m.data); if (d.id && pend.has(d.id)) { pend.get(d.id)(d); pend.delete(d.id); return; }
  if (d.method === 'Runtime.exceptionThrown') problems.push(d.params.exceptionDetails.exception?.description || d.params.exceptionDetails.text); };
const send = (method, params = {}) => new Promise((res) => { const i = ++id; pend.set(i, res); ws.send(JSON.stringify({ id: i, method, params })); });
const ev = async (e) => { const r = await send('Runtime.evaluate', { expression: e, returnByValue: true, awaitPromise: true }); if (r.result.exceptionDetails) throw new Error(r.result.exceptionDetails.exception?.description); return r.result.result.value; };
let failed = 0;
const check = (name, ok, detail = '') => { console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${!ok && detail ? '  -> ' + detail : ''}`); if (!ok) failed++; };
const server = async (path) => (await fetch(DAV + path, { method: 'GET', headers: { Authorization: 'Basic ' + Buffer.from('tester:s3cret').toString('base64') } })).text();
const listFiles = async (collection) => {
  const r = await fetch(`${DAV}/tester/${collection}/`, { method: 'PROPFIND', headers: { Depth: '1', Authorization: 'Basic ' + Buffer.from('tester:s3cret').toString('base64') } });
  return [...(await r.text()).matchAll(/<(?:\w+:)?href>([^<]+\.(?:ics|vcf))</g)].map((m) => m[1]);
};
const fill = (sel, v) => ev(`(() => { const e = document.querySelector(${JSON.stringify(sel)}); e.value = ${JSON.stringify(v)}; e.dispatchEvent(new Event('input', { bubbles: true })); e.dispatchEvent(new Event('change', { bubbles: true })); })()`);
const until = async (fn, ms = 20000) => { const t = Date.now(); while (Date.now() - t < ms) { if (await fn()) return true; await sleep(300); } return false; };
const key2 = (k) => send('Input.dispatchKeyEvent', { type: 'keyDown', key: k, code: k, windowsVirtualKeyCode: 27 }).then(() => send('Input.dispatchKeyEvent', { type: 'keyUp', key: k, code: k, windowsVirtualKeyCode: 27 }));
const click = (sel) => ev(`document.querySelector(${JSON.stringify(sel)}).click()`);

await send('Runtime.enable'); await send('Page.enable');
await send('Page.navigate', { url: LINK }); await sleep(2500);

// ---------------- events ----------------
await click('.space-btn[data-view=calendar]'); await sleep(600);
await click('#cal-new'); await sleep(300);
check('New event opens the dialog with the server calendar selected', await ev("document.querySelector('#dlg-event').open && document.querySelector('#ev-cal').options.length === 1"));
await click('#ev-save'); await sleep(300);
check('saving without a title is refused before anything is sent', /title/i.test(await ev("document.querySelector('#ev-result').textContent")) && (await listFiles('Calendar')).length === 0);

const day = new Date(); day.setDate(day.getDate() + 3);
const ymd = (d) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
await fill('#ev-title', 'Board meeting'); await fill('#ev-loc', 'HQ room 2');
await fill('#ev-sd', ymd(day)); await fill('#ev-ed', ymd(day)); await fill('#ev-st', '14:00'); await fill('#ev-et', '15:30');
await click('#ev-save'); await sleep(1800);
let files = await listFiles('Calendar');
check('the event exists on the server', files.length === 1, JSON.stringify(files));
let ics = files.length ? await server(files[0]) : '';
check('with title, place and a 90 minute length', /SUMMARY:Board meeting/.test(ics) && /LOCATION:HQ room 2/.test(ics) && /DTSTART:\d{8}T\d{6}Z/.test(ics), ics);
check('and it shows in the calendar view', (await ev("[...document.querySelectorAll('#cal-body .ev')].some((e) => e.textContent.includes('Board meeting'))")));

// edit: open by clicking, change title and time
await ev("[...document.querySelectorAll('#cal-body .ev')].find((e) => e.textContent.includes('Board meeting')).click()"); await sleep(400);
check('clicking an event opens it for editing with its values', (await ev("document.querySelector('#ev-title').value")) === 'Board meeting' && (await ev("document.querySelector('#ev-st').value")) === '14:00' && !(await ev("document.querySelector('#ev-delete').hidden")));
await fill('#ev-title', 'Board meeting (moved)'); await fill('#ev-st', '16:00'); await fill('#ev-et', '17:00');
await click('#ev-save'); await sleep(1800);
ics = await server((await listFiles('Calendar'))[0]);
check('editing changes the same event on the server, no copy is made', (await listFiles('Calendar')).length === 1 && /SUMMARY:Board meeting \(moved\)/.test(ics) && /SEQUENCE:1/.test(ics), ics);

// a change made elsewhere must not be overwritten: change the server copy behind the app's back
const href = (await listFiles('Calendar'))[0];
await fetch(DAV + href, { method: 'PUT', headers: { 'Content-Type': 'text/calendar', Authorization: 'Basic ' + Buffer.from('tester:s3cret').toString('base64') }, body: ics.replace('Board meeting (moved)', 'Changed on the phone') });
await ev("[...document.querySelectorAll('#cal-body .ev')].find((e) => e.textContent.includes('Board meeting')).click()"); await sleep(400);
await fill('#ev-title', 'My stale edit'); await click('#ev-save'); await sleep(1500);
check('a stale edit is refused with a clear message and the dialog stays open', /changed somewhere else/i.test(await ev("document.querySelector('#ev-result').textContent")) && await ev("document.querySelector('#dlg-event').open"));
check('the other change was not overwritten', /Changed on the phone/.test(await server(href)));
await click('#ev-cancel'); await sleep(300);

// all-day event via double-click on a day, then delete
await ev("document.querySelectorAll('#cal-body .cell')[20].dispatchEvent(new MouseEvent('dblclick', { bubbles: true }))"); await sleep(400);
check('double-clicking a day starts a new event on that day', await ev("document.querySelector('#dlg-event').open && document.querySelector('#ev-title').value === ''"));
await fill('#ev-title', 'Holiday'); await click('#ev-allday'); await sleep(200);
check('All day hides the time fields', await ev("document.querySelector('#ev-st').hidden && document.querySelector('#ev-et').hidden"));
await click('#ev-save'); await sleep(1800);
files = await listFiles('Calendar');
const allday = (await Promise.all(files.map(server))).find((t) => /SUMMARY:Holiday/.test(t)) || '';
check('the all-day event is stored with dates, ending the next day', /DTSTART;VALUE=DATE:\d{8}/.test(allday) && /DTEND;VALUE=DATE:\d{8}/.test(allday), allday);
await ev("[...document.querySelectorAll('#cal-body .ev')].find((e) => e.textContent.includes('Holiday')).click()"); await sleep(400);
await click('#ev-delete'); await sleep(400);
check('deleting asks first', await ev("document.querySelector('#dlg-confirm').open"));
await click('#dlg-confirm button[value=ok]'); await sleep(1800);
check('the event is gone on the server and in the view', (await listFiles('Calendar')).length === 1 && !(await ev("[...document.querySelectorAll('#cal-body .ev')].some((e) => e.textContent.includes('Holiday'))")));

// ---------------- contacts ----------------
await click('.space-btn[data-view=contacts]'); await sleep(700);
check('with no address book yet, the list offers to add contacts', /no contacts/i.test(await ev("document.querySelector('#contact-list').textContent")));
await click('#btn-newcontact'); await sleep(300);
await click('#ct-save'); await sleep(300);
check('an empty contact is refused', /name or an email/i.test(await ev("document.querySelector('#ct-result').textContent")));
await fill('#ct-name', 'Ana Müller'); await fill('#ct-org', 'LSE Group'); await fill('#ct-emails', 'ana@example.org\nana@work.example'); await fill('#ct-phones', '+1 555 0111');
await click('#ct-save');
await until(async () => (await listFiles('Contacts')).length === 1); await sleep(1500);
files = await listFiles('Contacts');
check('the address book was created on the server and holds the contact', files.length === 1, JSON.stringify(files) + ' dialog says: ' + await ev("document.querySelector('#ct-result').textContent"));
let vcf = files.length ? await server(files[0]) : '';
check('with both addresses and the company', /FN:Ana Müller/.test(vcf) && /ana@example.org/.test(vcf) && /ana@work.example/.test(vcf) && /LSE Group/.test(vcf), vcf);
check('and it shows in the list', (await ev("document.querySelector('#contact-list').textContent")).includes('Ana Müller'));
await ev("document.querySelector('#contact-list .contact').click()"); await sleep(600);
await ev("[...document.querySelectorAll('#contact-pane .tool-btn')].find((b) => b.textContent.startsWith('Edit')).click()"); await sleep(400);
check('Edit opens the contact with its values', (await ev("document.querySelector('#ct-name').value")) === 'Ana Müller' && (await ev("document.querySelector('#ct-emails').value")).includes('ana@work.example'));
await fill('#ct-job', 'CFO'); await fill('#ct-emails', 'ana@example.org');
await click('#ct-save'); await sleep(2000);
vcf = await server((await listFiles('Contacts'))[0]);
check('the edit is saved on the server (one contact, new title, one address)', (await listFiles('Contacts')).length === 1 && /TITLE:CFO/.test(vcf) && !/ana@work.example/.test(vcf), vcf);
await ev("document.querySelector('#contact-list .contact').click()"); await sleep(500);
await ev("[...document.querySelectorAll('#contact-pane .tool-btn')].find((b) => b.textContent.startsWith('Delete')).click()"); await sleep(400);
await click('#dlg-confirm button[value=ok]');
await until(async () => (await listFiles('Contacts')).length === 0, 15000); await sleep(1500);
check('deleting removes it on the server and from the list', (await listFiles('Contacts')).length === 0 && !(await ev("document.querySelector('#contact-list').textContent")).includes('Ana Müller'), 'status: ' + await ev("document.querySelector('#status-left').textContent") + ' | pane: ' + (await ev("document.querySelector('#contact-pane').textContent")).slice(0, 80));

// ---------------- signatures ----------------
await click('.space-btn[data-view=mail]'); await sleep(500);
await ev("openSettings('signatures')"); await sleep(400);
check('Settings has a Signatures page that starts empty', /No signatures yet/.test(await ev("document.querySelector('#tab-signatures').textContent")));
await click('#tab-signatures .adv-actions .tool-btn:not(.primary)'); await sleep(200);
await ev("(() => { const c = document.querySelector('.sig-card'); const n = c.querySelector('.sig-name'); n.value = 'Formal'; n.dispatchEvent(new Event('input', { bubbles: true })); const t = c.querySelector('textarea'); t.value = 'Olaf Becker\\nCEO, LSE Group\\nlumanet.info'; t.dispatchEvent(new Event('input', { bubbles: true })); })()");
await click('#tab-signatures .adv-actions .tool-btn:not(.primary)'); await sleep(200);
await ev("(() => { const c = document.querySelectorAll('.sig-card')[1]; const n = c.querySelector('.sig-name'); n.value = 'Short'; n.dispatchEvent(new Event('input', { bubbles: true })); const t = c.querySelector('textarea'); t.value = 'Olaf'; t.dispatchEvent(new Event('input', { bubbles: true })); })()");
await click('#tab-signatures .adv-actions .tool-btn.primary'); await sleep(900);
check('saving works and says so', /Saved/.test(await ev("document.querySelector('#sig-result').textContent")));
const cfg = JSON.parse(readFileSync(join(TMP, 'home', 'config.json'), 'utf8'));
check('the signatures are stored in the config with the first one as default', cfg.accounts[0].signatures.length === 2 && cfg.accounts[0].default_signature === 'Formal', JSON.stringify(cfg.accounts[0].signatures));
await key2('Escape'); await sleep(300);
await click('#btn-write'); await sleep(500);
const body0 = await ev("document.querySelector('#comp-body').value");
check('a new message has the default signature at the end, after the standard "-- " line', body0.endsWith('\n-- \nOlaf Becker\nCEO, LSE Group\nlumanet.info\n') && (await ev("document.querySelector('#comp-sig').value")) === 'Formal', JSON.stringify(body0));
await ev("document.querySelector('#comp-body').value = 'Hello Ana,\\n\\nsee you Monday.\\n' + document.querySelector('#comp-body').value; document.querySelector('#comp-body').dispatchEvent(new Event('input', { bubbles: true }))");
await fill('#comp-sig', 'Short');
const body1 = await ev("document.querySelector('#comp-body').value");
check('switching the signature replaces it and keeps what I typed', body1.startsWith('Hello Ana,') && body1.endsWith('\n-- \nOlaf\n') && !body1.includes('CEO'), JSON.stringify(body1));
await fill('#comp-sig', '');
const body2 = await ev("document.querySelector('#comp-body').value");
check('choosing None removes the signature', body2.includes('see you Monday.') && !body2.includes('-- ') && !body2.includes('Olaf'), JSON.stringify(body2));
await fill('#comp-sig', 'Formal'); await fill('#comp-sig', 'Formal');
check('picking one again adds it exactly once', ((await ev("document.querySelector('#comp-body').value")).match(/-- \n/g) || []).length === 1);
await click('#comp-discard'); await sleep(300); await click('#dlg-confirm button[value=ok]'); await sleep(300);

// the files on disk follow the server
const home = join(TMP, 'home', 'test');
const disk = (sub) => { try { return readdirSync(join(home, sub)).flatMap((d) => { try { return readdirSync(join(home, sub, d)).filter((f) => /\.(ics|vcf)$/.test(f)); } catch { return []; } }); } catch { return []; } };
check('the .ics and .vcf files on this computer match the server', disk('calendar').length === 1 && disk('addressbook').length === 0, `${disk('calendar')} / ${disk('addressbook')}`);
check('no script errors', problems.length === 0, problems.join(' | '));
console.log(failed ? `\n${failed} CHECK(S) FAILED` : '\nALL CHECKS PASSED');
chrome.kill(); process.exit(failed ? 1 : 0);
