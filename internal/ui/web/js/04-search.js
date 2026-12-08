// SPDX-License-Identifier: Apache-2.0
'use strict';

/* ---------- search box ---------- */
let searchTimer = null;
$('#mail-search').addEventListener('input', () => {
  clearTimeout(searchTimer);
  searchTimer = setTimeout(() => loadMessages(false), 250);
});
$('#mail-search').addEventListener('keydown', (e) => {
  if (e.key === 'Enter') { clearTimeout(searchTimer); loadMessages(false); $('#message-list').focus(); }
});
$('#mail-scope').addEventListener('change', () => { if ($('#mail-search').value.trim()) loadMessages(false); });

function focusSearch() {
  setView('mail');
  const s = $('#mail-search');
  s.focus();
  s.select();
}
function clearSearch() {
  const s = $('#mail-search');
  if (s.value) { s.value = ''; loadMessages(false); }
}
