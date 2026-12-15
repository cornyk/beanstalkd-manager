// The UI logic in app.js: what each action asks of the backend, and what the
// page shows when answers come late, fail, or belong to another page.
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const { load, plain, settle, deferred, element, key } = require('./harness.js');

const CONNS = [{ name: 'a', host: 'h1' }, { name: 'b', host: 'h2' }];
const state = (connections = CONNS, kept = [], more = {}) => ({ configPath: '/c.yaml', error: '', created: false, connections, kept, ...more });
const tube = (name, more) => ({ name, ready: 2, delayed: 0, reserved: 0, buried: 1, pause: 0, ...more });
const overview = (tubes = [tube('default'), tube('mail')], more = {}) => ({
  stats: { version: '1.13', uptime: '3700', 'current-jobs-ready': '4', 'current-jobs-buried': '2', 'current-connections': '1200', 'current-workers': '3' }, tubes, readOnly: false, ...more,
});
const job = (id, more) => ({ id, tube: 'default', state: 'ready', pri: 100, age: 5, ttr: 60, delay: 0, timeLeft: 0, ...more });
const body = (id, more = {}) => ({
  stats: { ...job(id), reserves: 0, timeouts: 0, releases: 0, buries: 0, kicks: 0, file: 0, ...more.stats },
  body: 'aGk=', bodyText: 'hi', decoded: { size: 2, views: [{ kind: 'json', text: '{}', layers: [] }, { kind: 'text', text: 'hi', layers: ['base64'] }] }, ...more.job,
});
const page = (ids, next = 0) => ({ jobs: ids.map((id) => job(id)), next, newest: ids[0] || 0 });

async function start(backend = {}, options = {}) {
  const p = load({
    ...options,
    backend: {
      GetSettings: () => ({ theme: 'dark', language: 'en' }), ApplyLanguage: () => null, LoadConfig: () => state(), SaveSettings: (s) => s,
      Connect: () => ({ overview: overview() }), Overview: () => overview(), ListJobs: () => page([3, 2, 1]), Disconnect: () => null,
      ConsoleHeld: () => 0, ConsoleState: () => ({ using: 'default' }), ConsoleClose: () => null, GetJob: (c, id) => body(id), ...backend,
    },
  });
  const ready = p.ui.init();
  await p.advance(100);
  await ready;
  return p;
}
async function open(backend, options) {
  const p = await start(backend, options);
  await p.ui.selectConn('a');
  return p;
}
const names = (p) => p.calls.map((c) => c[0]);

test('start: settings, language before the config, no connection opened', async () => {
  const p = await start({ LoadConfig: () => state([CONNS[0]]) });
  assert.deepEqual(names(p), ['GetSettings', 'ApplyLanguage', 'LoadConfig']);
  assert.equal(p.ui.conn, '', 'a single connection must not open by itself');
  assert.deepEqual([p.root.dataset.theme, p.document.title], ['dark', p.ui.t('app.title')]);

  const q = load({ runtime: false });
  const ready = q.ui.init();
  await q.advance(6000);
  await ready;
  assert.equal(q.ui.configError, q.ui.t('err.runtime'));
});

test('preferences', async () => {
  const p = await start({ GetSettings: () => Promise.reject('x') });
  p.ui.setTheme('light');
  p.ui.setLanguage('zh-CN');
  await settle();
  assert.deepEqual([p.root.dataset.theme, p.root.lang, p.storage['bsm-theme']], ['light', 'zh-CN', 'light']);
  p.backend.SaveSettings = () => Promise.reject('disk');
  p.ui.setTheme('auto');
  await settle();
  assert.deepEqual([p.toasts(), 'theme' in p.root.dataset], [['err: disk'], false]);
  p.backend.OpenConfig = () => Promise.reject('no editor');
  await p.ui.openConfig();
  assert.equal(p.toasts().at(-1), 'err: no editor');
});

test('connecting shows the overview and the jobs', async () => {
  const p = await open();
  const { ui } = p;
  assert.deepEqual([ui.connecting, ui.status.a, ui.jobs.length, ui.newest, ui.scanDone], [false, 'ok', 3, 3, true]);
  const chips = Object.fromEntries(ui.serverChips.map((c) => [c.k, c.v]));
  assert.deepEqual([chips[ui.t('state.ready')], chips[ui.t('srv.conns')], chips[ui.t('srv.uptime')]], ['4', '1,200', '1h 1m']);
  ui.ov.stats.draining = 'true';
  assert.equal(ui.serverChips.at(-1).v, 'draining');
  assert.equal(ui.statsRows(' READY').length, 1);
  assert.equal(ui.statsRows('1.13').length, 1);
  assert.equal(ui.statsRows().length, Object.keys(ui.ov.stats).length);
  await ui.selectConn('nope');
  assert.equal(ui.conn, 'a');
});

test('connection errors, and an attempt that was left', async () => {
  const p = await start({ Connect: () => Promise.reject('refused') });
  const { ui } = p;
  await ui.selectConn('a');
  assert.deepEqual([ui.connectError, ui.status.a, ui.ov, ui.connecting], ['refused', 'error', null, false]);
  for (const end of ['resolve', 'reject']) {
    const slow = deferred();
    p.backend.Connect = (name) => (name === 'a' ? slow.promise : { overview: overview([tube('only-b')]) });
    ui.selectConn('a');
    await ui.selectConn('b');
    slow[end](end === 'resolve' ? { overview: overview() } : 'late');
    await settle();
    assert.deepEqual([ui.conn, ui.connectError, ui.ov.tubes[0].name], ['b', '', 'only-b']);
  }
  const slow = deferred();
  p.backend.Connect = () => slow.promise;
  ui.selectConn('a');
  await ui.disconnect('a');
  slow.resolve({ overview: overview() });
  await settle();
  assert.deepEqual([ui.conn, ui.ov, ui.connecting], ['', null, false]);
});

test('an unknown jump host must be confirmed', async () => {
  const p = await start({ Connect: () => ({ hostKey: { host: 'jump', fingerprint: 'SHA256:x' } }), TrustHostKey: () => null });
  const { ui } = p;
  await ui.selectConn('a');
  assert.deepEqual([ui.modal.type, ui.hostKeyPending, ui.ov, ui.connecting], ['hostKey', true, null, false]);
  p.backend.Connect = () => ({ overview: overview() });
  ui.onKey(key('Enter'));
  await settle();
  assert.deepEqual([p.called('TrustHostKey'), ui.modal.type, ui.hostKeyPending, !!ui.ov], [[['a', 'SHA256:x']], '', false, true]);
});

test('reloading the config keeps open connections that did not change', async () => {
  const p = await open();
  const { ui } = p;
  ui.selectTube('mail');
  await settle();
  p.backend.LoadConfig = () => state(CONNS, ['a']);
  await ui.reloadConfig();
  assert.deepEqual([ui.tube, p.called('Connect').length, p.toasts()], ['mail', 1, ['ok: ' + ui.t('cfg.reloaded')]]);
  await ui.applyState(state(CONNS, []));
  assert.deepEqual([ui.tube, p.called('Connect').length], ['', 2], 'a changed connection connects again');
  await ui.applyState(state([CONNS[1]], []));
  assert.deepEqual([ui.conn, ui.ov, plain(ui.status)], ['', null, {}]);
  p.backend.LoadConfig = () => state(null, [], { error: 'line 3' });
  await ui.reloadConfig();
  assert.equal(ui.configError, 'line 3');
});

test('connection editor: required fields, secrets, test, copy', async () => {
  const p = await start({ GetConnection: () => ({ name: 'a', host: 'h', useSsh: true, sshHost: 'j', sshUser: 'u', authMode: 'password', hasPassword: true }), ConsoleHeld: () => 2 });
  const { ui } = p;
  p.document.invalid = element();
  assert.deepEqual([plain(ui.connMissing), ui.connMissingText], [[], '']);
  await ui.openConnEditor();
  Object.assign(ui.modal.form, { useSsh: true, authMode: 'key' });
  assert.equal(ui.bad('name'), false, 'nothing is marked before the first attempt');
  await ui.testConn();
  await settle();
  assert.deepEqual(plain(ui.connMissing), ['name', 'host', 'sshHost', 'sshUser', 'sshKeyFile']);
  assert.deepEqual([ui.bad('name'), p.document.invalid.focused, p.called('TestConnection').length], [true, 1, 0]);
  assert.ok(ui.connMissingText.includes(ui.t('field.sshKeyFile')));
  ui.modal.form.authMode = 'password';
  assert.ok(ui.connMissing.includes('sshPassword'));
  await ui.confirmModal();
  assert.deepEqual([ui.modal.type, ui.modal.busy, p.called('SaveConnection').length], ['conn', false, 0]);

  await ui.openConnEditor('a');
  assert.deepEqual([ui.modal.held, ui.modal.form.sshPassword, ui.modal.form.secretsFrom, ui.connMissing.length], [2, '', 'a', 0]);
  p.backend.TestConnection = () => ({ hostKey: { host: 'j', fingerprint: 'F' } });
  await ui.testConn();
  assert.equal(ui.modal.test.warn, true);
  p.backend.TrustTestHostKey = () => null;
  p.backend.TestConnection = () => ({ overview: overview() });
  await ui.trustTestKey();
  assert.deepEqual(plain(ui.modal.test), { ok: true, text: ui.t('conn.testOk', { v: '1.13', n: 2 }) });
  p.backend.TestConnection = () => Promise.reject('refused');
  await ui.testConn();
  assert.deepEqual([ui.modal.test.ok, ui.modal.test.text, ui.modal.testing], [false, 'refused', false]);
  ui.modal.test = { hostKey: { fingerprint: 'F' } };
  p.backend.TrustTestHostKey = () => Promise.reject('changed');
  await ui.trustTestKey();
  assert.equal(ui.modal.test.text, 'changed');
  ui.duplicateConn();
  assert.deepEqual([ui.modal.key, ui.modal.held, ui.modal.form.name], ['', 0, ui.t('conn.copyOf', { name: 'a' })]);
  ui.closeModal();
  p.backend.GetConnection = () => Promise.reject('gone');
  await ui.openConnEditor('a');
  assert.deepEqual([ui.modal.type, p.toasts().at(-1)], ['', 'err: gone']);
});

test('saving: new connections open, edited ones do not, a rename is followed', async () => {
  const p = await open({ GetConnection: (name) => ({ name, host: 'h' }), SaveConnection: () => state(CONNS, ['a']) });
  const { ui } = p;
  await ui.openConnEditor('b');
  await ui.confirmModal();
  assert.deepEqual([ui.conn, p.called('Connect').length], ['a', 1], 'editing b must neither open b nor touch a');
  p.backend.SaveConnection = () => state([{ name: 'a2' }, CONNS[1]]);
  await ui.openConnEditor('a');
  ui.modal.form.name = ' a2 ';
  await ui.confirmModal();
  assert.deepEqual([ui.conn, p.called('Connect').at(-1)], ['a2', ['a2']]);
  p.backend.SaveConnection = () => state([{ name: 'a2' }, CONNS[1], { name: 'c' }], ['a2']);
  await ui.openConnEditor();
  Object.assign(ui.modal.form, { name: 'c', host: 'h' });
  await ui.confirmModal();
  assert.equal(ui.conn, 'c');
  p.backend.SaveConnection = () => Promise.reject('name taken');
  await ui.openConnEditor('c');
  await ui.confirmModal();
  assert.deepEqual([ui.modal.type, ui.modal.error], ['conn', 'name taken']);
  p.backend.DeleteConnection = () => state([CONNS[1]]);
  await ui.askDeleteConn('c');
  await ui.confirmModal();
  assert.deepEqual([ui.conn, ui.ov, p.toasts().at(-1)], ['', null, 'ok: ' + ui.t('conn.deleted')]);
});

test('disconnect asks first while the console holds jobs', async () => {
  const p = await open({ ConsoleHeld: () => 3 });
  const { ui } = p;
  await ui.disconnect('a');
  assert.deepEqual([ui.modal.type, ui.modal.held, ui.modal.what, p.called('Disconnect').length], ['disconnect', 3, 'conn', 0]);
  await ui.confirmModal();
  assert.deepEqual([p.called('Disconnect'), ui.conn, ui.ov, plain(ui.status), ui.modal.type], [[['a']], '', null, {}, '']);
  p.backend.ConsoleHeld = () => 0;
  await ui.selectConn('a');
  p.backend.Disconnect = () => Promise.reject('busy');
  await ui.disconnect('a');
  assert.deepEqual([ui.conn, p.toasts().at(-1)], ['a', 'err: busy']);
  p.backend.Disconnect = () => null;
  await ui.disconnect('b');
  assert.equal(ui.conn, 'a', 'closing another connection keeps this page');
});

test('a connection closed while idle leaves the page as it is', async () => {
  const p = await open();
  const { ui } = p;
  ui.consoleState = { using: 'x' };
  p.emit('conn:idle', 'b');
  assert.equal(p.toasts().length, 0);
  p.emit('conn:idle', 'a');
  assert.deepEqual([ui.conn, ui.jobs.length, plain(ui.status), plain(ui.consoleState)], ['a', 3, {}, {}]);
  assert.deepEqual(p.toasts(), ['info: ' + ui.t('conn.idleClosed', { name: 'a' })]);
  await ui.refreshAll();
  assert.equal(ui.status.a, 'ok');
  p.backend.Connect = () => Promise.reject('refused');
  await ui.selectConn('b');
  p.emit('conn:idle', 'b');
  assert.equal(ui.status.b, 'error', 'an error shown stays');
});

test('automatic refresh: not hidden, not twice, can be turned off', async () => {
  const p = await open({}, { storage: { 'bsm-auto': '2' } });
  const { ui } = p;
  const n = () => p.called('Overview').length;
  await p.advance(2000);
  assert.equal(n(), 1);
  p.document.hidden = true;
  await p.advance(4000);
  assert.equal(n(), 1);
  p.document.hidden = false;
  const slow = deferred();
  p.backend.Overview = () => slow.promise;
  await p.advance(6000);
  assert.equal(n(), 2, 'one request at a time');
  slow.reject('lost');
  await settle();
  assert.deepEqual([ui.status.a, ui.lastRefresh, p.toasts().length], ['error', ui.t('tb.refreshFailed'), 0]);
  ui.autoRefresh = 0;
  ui.saveAutoRefresh();
  await p.advance(9000);
  assert.deepEqual([n(), p.storage['bsm-auto']], [2, '0']);
  await ui.refreshOverview();
  assert.equal(p.toasts().length, 1, 'a refresh by hand reports the error');
});

test('refresh: an answer for a connection that was left is ignored', async () => {
  const p = await open();
  const { ui } = p;
  for (const end of ['resolve', 'reject']) {
    await ui.selectConn('a');
    const slow = deferred();
    p.backend.Overview = () => slow.promise;
    ui.refreshOverview();
    p.backend.Overview = () => overview();
    await ui.selectConn('b');
    slow[end](end === 'resolve' ? overview([tube('from-a')]) : 'late');
    await settle();
    assert.deepEqual([ui.ov.tubes[0].name, ui.status.b], ['default', 'ok']);
  }
  await ui.disconnect('b');
  const n = p.calls.length;
  await ui.refreshAll();
  await ui.refreshOverview();
  assert.equal(p.calls.length, n);
  p.backend.Connect = () => Promise.reject('refused');
  await ui.selectConn('a');
  p.backend.Connect = () => ({ overview: overview() });
  await ui.refreshAll();
  assert.ok(ui.ov, 'refresh connects again after an error');
});

test('tubes: filter, counts, selection', async () => {
  const p = await open();
  const { ui } = p;
  ui.tubeFilter = 'MA';
  assert.deepEqual(plain(ui.visibleTubes.map((t) => t.name)), ['mail']);
  assert.deepEqual([ui.stateCount(''), ui.stateCount('ready'), ui.tubeInfo], [6, 4, null]);
  ui.selectTube('mail');
  ui.selectTube('mail');
  ui.setState('buried');
  ui.setState('buried');
  await settle();
  assert.deepEqual([ui.stateCount(''), ui.stateCount('buried')], [3, 1]);
  assert.deepEqual(p.called('ListJobs').slice(1).map((c) => [c[1].tube, c[1].state, c[1].want]), [['mail', '', 3], ['mail', 'buried', 1]]);
  ui.openKick();
  assert.equal(ui.modal.value, 1);
  ui.ov = overview([tube('default')]);
  assert.equal(ui.tubeInfo, undefined);
  assert.equal(ui.stateCount('ready'), 0, 'a tube that is gone has no jobs');
});

test('listing jobs: goes on until all are found, asks after a while', async () => {
  const p = await open();
  const { ui } = p;
  const answers = [page([9, 8], 8), page([8, 5], 5), page([4], 4), page([3, 1], 1)];
  p.backend.ListJobs = () => answers.shift();
  await ui.loadJobs();
  assert.deepEqual(plain(ui.jobs.map((j) => j.id)), [9, 8, 5, 4, 3, 1], 'no job twice');
  assert.deepEqual([ui.scanDone, ui.newest, ui.next], [true, 9, 1]);
  assert.deepEqual(p.called('ListJobs').slice(1).map((c) => [c[1].below, c[1].want]), [[0, 6], [8, 4], [5, 3], [4, 2]]);

  p.backend.ListJobs = (c, r) => { p.skip(4000); return page([], (r.below || 100) - 1); };
  const n = p.called('ListJobs').length;
  await ui.loadJobs();
  assert.ok(p.called('ListJobs').length - n <= 4, 'the scan must pause');
  assert.deepEqual([ui.scanDone, ui.scanning], [false, false]);
  const from = ui.next;
  p.backend.ListJobs = () => page([7], 0);
  await ui.loadJobs(true);
  assert.deepEqual([p.called('ListJobs').at(-1)[1].below, ui.jobs.length, ui.scanDone], [from, 1, true]);

  p.backend.ListJobs = () => Promise.reject('lost');
  await ui.loadJobs();
  assert.deepEqual([ui.jobsError, ui.scanning], ['lost', false]);
});

test('listing jobs: an answer for another tube is ignored', async () => {
  const p = await open();
  for (const end of ['resolve', 'reject']) {
    const slow = deferred();
    p.backend.ListJobs = (c, r) => (r.tube === 'mail' ? slow.promise : page([77]));
    p.ui.selectTube('mail');
    p.ui.selectTube('default');
    slow[end](end === 'resolve' ? page([1, 2]) : 'late');
    await settle();
    assert.deepEqual([plain(p.ui.jobs.map((j) => j.id)), p.ui.jobsError, p.ui.scanning], [[77], '', false]);
  }
});

test('selecting jobs opens the clicked one', async () => {
  const p = await open();
  const { ui } = p;
  ui.clickRow(ui.jobs[0], {});
  await settle();
  assert.deepEqual([ui.detail.id, ui.detail.loading, ui.currentView.kind], [3, false, 'json']);
  ui.clickRow(ui.jobs[2], { shiftKey: true });
  assert.deepEqual([ui.allChecked, ui.someChecked, ui.selectedJobs.length, ui.detail.id], [true, false, 3, 3]);
  ui.clickRow(ui.jobs[1], { metaKey: true });
  assert.deepEqual(plain(ui.selected), [3, 1]);
  ui.toggleAll(false);
  assert.equal(ui.someChecked, false);
  ui.lastClicked = 99;
  ui.clickRow(ui.jobs[1], { shiftKey: true });
  assert.deepEqual(plain(ui.selected), [2]);
  assert.equal(ui.leftText(job(1, { state: 'delayed', timeLeft: 65 })), '1m 5s');
  assert.equal(ui.leftText(job(1)), '—');
});

test('finding a job by ID', async () => {
  const p = await open();
  const { ui } = p;
  for (const bad of ['', 'x', '-1', '1.5']) { ui.findId = bad; await ui.findJob(); }
  assert.equal(p.called('GetJob').length, 0);
  ui.findId = ' #1,234 ';
  await ui.findJob();
  assert.equal(ui.detail.id, 1234);
  p.backend.GetJob = () => Promise.reject('not found');
  await ui.findJob();
  assert.deepEqual([ui.detail.id, p.toasts().at(-1)], [0, 'err: not found']);
});

test('job panel: an answer for another server never shows up', async () => {
  const p = await open();
  const { ui } = p;
  const slow = deferred();
  p.backend.GetJob = (c) => (c === 'a' ? slow.promise : body(5, { job: { bodyText: 'of b' } }));
  ui.showDetail(5);
  await ui.selectConn('b');
  await ui.showDetail(5); // the same ID on the other server
  slow.resolve(body(5, { job: { bodyText: 'of a' } }));
  await settle();
  assert.equal(ui.detail.data.bodyText, 'of b');
});

test('job panel: views and details', async () => {
  const p = await open();
  const { ui } = p;
  await ui.reloadDetail();
  assert.deepEqual([p.called('GetJob').length, plain(ui.detailMeta)], [0, []]);
  await ui.showDetail(2);
  ui.detail.view = 1;
  assert.equal(ui.viewLabel(ui.currentView), ui.t('fmt.base64') + ' › ' + ui.t('fmt.text'));
  await ui.reloadDetail();
  assert.equal(ui.detail.view, 1, 'reloading keeps the tab');
  p.backend.GetJob = () => body(2, { stats: { state: 'delayed', timeLeft: 30, delay: 60, pri: 2000, timeouts: 1, buries: 1, file: 4 }, job: { decoded: { size: 2, views: [{ kind: 'text', text: 'x' }] } } });
  await ui.reloadDetail();
  assert.equal(ui.detail.view, 0);
  const meta = Object.fromEntries(ui.detailMeta.map((m) => [m.k, m.v]));
  assert.deepEqual([meta[ui.t('job.delayLeft')], meta[ui.t('job.binlog')], meta[ui.t('col.pri')]], ['30s / 1m', 4, '2000']);
  p.backend.GetJob = () => body(2, { stats: { state: 'reserved', timeLeft: 9 } });
  await ui.reloadDetail();
  assert.ok(ui.detailMeta.some((m) => m.k === ui.t('job.ttrLeft') && m.v === '9s'));
  assert.equal(ui.viewTitle({ kind: 'nope' }), '');
  p.backend.CopyText = () => null;
  await ui.copyView();
  assert.deepEqual([p.called('CopyText'), p.toasts().at(-1)], [[['{}']], 'ok: ' + ui.t('toast.copied')]);
  p.backend.CopyText = () => Promise.reject('no clipboard');
  await ui.copyView();
  assert.equal(p.toasts().at(-1), 'err: no clipboard');
  for (const [answer, want] of [[() => '/x.bin', 'ok: ' + ui.t('toast.saved', { path: '/x.bin' })], [() => Promise.reject('full'), 'err: full']]) {
    p.backend.SaveBody = answer;
    await ui.saveBody();
    assert.equal(p.toasts().at(-1), want);
  }
  const n = p.toasts().length;
  p.backend.SaveBody = () => ''; // cancelled
  await ui.saveBody();
  assert.equal(p.toasts().length, n);
});

test('adding a job', async () => {
  const p = await open({ PutJob: () => ({ id: 9, buried: false }) });
  const { ui } = p;
  ui.openPut();
  assert.equal(ui.modal.form.tube, 'default');
  ui.openPut('mail', body(4));
  assert.deepEqual([ui.modal.form.pri, ui.modal.form.body, ui.modal.form.encoding], [100, 'hi', 'text']);
  Object.assign(ui.modal.form, { tube: ' mail ', pri: '7', delay: '', ready: 1 });
  await ui.confirmModal();
  assert.deepEqual(p.called('PutJob'), [['a', { tube: 'mail', pri: 7, delay: 0, ttr: 60, body: 'hi', encoding: 'text', ready: true }]]);
  p.backend.PutJob = () => ({ id: 10, buried: true });
  ui.openPut('', body(4, { job: { bodyText: null } }));
  assert.deepEqual([ui.modal.form.body, ui.modal.form.encoding], ['aGk=', 'base64']);
  await ui.confirmModal();
  assert.ok(p.toasts().at(-1).startsWith('err: '), 'buried right away: the server is out of memory');
  p.backend.PutJob = () => Promise.reject('too big');
  ui.openPut();
  await ui.confirmModal();
  assert.deepEqual([ui.modal.type, ui.modal.error, ui.modal.busy], ['put', 'too big', false]);
});

test('editing a job shows the replacement', async () => {
  const p = await open({ UpdateJob: () => 50 });
  const { ui } = p;
  p.backend.GetJob = (c, id) => body(id, { stats: { state: 'delayed', timeLeft: 12, pri: 3 } });
  await ui.showDetail(2);
  ui.openEdit();
  assert.deepEqual([ui.modal.form.delay, ui.modal.form.state, ui.modal.key], [12, 'delayed', 2]);
  await ui.confirmModal();
  assert.deepEqual([p.called('UpdateJob')[0].slice(0, 2), ui.detail.id, ui.detail.data.stats.id], [['a', 2], 50, 50]);
});

test('the body editor converts between text, Base64 and hex', async () => {
  const { ui } = await open();
  assert.equal(ui.bodyHint, '');
  ui.openPut();
  const f = ui.modal.form;
  f.body = 'é!';
  assert.equal(ui.bodyHint, ui.t('put.bytes', { n: '3' }));
  ui.setEncoding('hex');
  assert.equal(f.body, 'c3 a9 21');
  ui.setEncoding('base64');
  assert.equal(f.body, 'w6kh');
  ui.setEncoding('base64');
  ui.setEncoding('text');
  assert.equal(f.body, 'é!');
  ui.setEncoding('hex');
  f.body = 'ff';
  ui.setEncoding('text');
  assert.deepEqual([f.encoding, ui.modal.error], ['hex', ui.t('put.notText')]);
  f.body = 'xyz';
  ui.setEncoding('text');
  assert.deepEqual([f.body, ui.modal.error, ui.bodyHint], ['xyz', ui.t('put.badBody', { enc: ui.t('enc.hex') }), ui.t('put.badBody', { enc: ui.t('enc.hex') })]);
  f.encoding = 'text';
  f.body = '{"id":12345678901234567890}';
  ui.formatJSON(true);
  assert.equal(f.body, '{\n  "id": 12345678901234567890\n}');
  ui.formatJSON(false);
  assert.deepEqual([f.body, ui.modal.error], ['{"id":12345678901234567890}', '']);
  f.body = '{';
  ui.formatJSON(true);
  assert.deepEqual([f.body, ui.modal.error !== ''], ['{', true]);
});

test('changing jobs: kick, bury, move, delete, and partial failures', async () => {
  const p = await open({ KickJobs: () => ({ done: 2, failed: [] }), BuryJobs: () => ({ done: 1, failed: [{ id: 2, error: 'gone' }] }) });
  const { ui } = p;
  ui.selected = [3, 2];
  await ui.bulk('kick');
  assert.deepEqual([p.called('KickJobs'), p.toasts()], [[['a', [3, 2]]], ['ok: ' + ui.t('toast.kick', { n: 2 })]]);
  await ui.bulk('bury', [1, 2]);
  assert.equal(p.toasts().at(-1), 'err: ' + ui.t('toast.someFailed', { n: 1, err: 'gone' }));
  p.backend.BuryJobs = () => Promise.reject('lost');
  await ui.bulk('bury', [1]);
  assert.equal(p.toasts().at(-1), 'err: lost');

  for (const [type, method, args] of [['move', 'MoveJobs', [[2, 3], 'mail']], ['delete', 'DeleteJobs', [[2, 3]]]]) {
    p.backend[method] = () => ({ done: 2, failed: [] });
    await ui.showDetail(2);
    if (type === 'move') { ui.openMove([2, 3]); ui.modal.value = ' mail '; } else ui.openModal('delete', [2, 3]);
    await ui.confirmModal();
    assert.deepEqual([p.called(method), ui.detail.id, ui.modal.type], [[['a', ...args]], 0, '']);
  }
  await ui.showDetail(3);
  ui.openModal('delete', [2]);
  await ui.confirmModal();
  assert.equal(ui.detail.id, 3, 'the panel of another job stays');
});

test('changing a tube: kick, pause, resume', async () => {
  const p = await open({ KickTube: () => 4, PauseTube: () => null });
  const { ui } = p;
  ui.selectTube('mail');
  await settle();
  ui.openKick();
  ui.modal.value = '4';
  await ui.confirmModal();
  assert.deepEqual([p.called('KickTube'), p.toasts()], [[['a', 'mail', 4]], ['ok: ' + ui.t('toast.kick', { n: 4 })]]);
  ui.openModal('pause');
  ui.modal.value = '60';
  await ui.confirmModal();
  ui.ov = overview([tube('mail', { pause: 60 })]);
  ui.openModal('pause');
  await ui.confirmModal();
  assert.deepEqual(p.called('PauseTube'), [['a', 'mail', 60], ['a', 'mail', 0]]);
});

test('clearing a tube needs its name; the progress dialog', async () => {
  const p = await open({ ClearTube: () => 'op1', CancelOp: () => null });
  const { ui } = p;
  assert.deepEqual([ui.opPct, ui.opText], [0, '']);
  ui.cancelOp();
  ui.selectTube('mail');
  await settle();
  ui.askClear('buried');
  await ui.confirmModal();
  assert.equal(p.called('ClearTube').length, 0);
  ui.modal.confirmText = 'mail';
  await ui.confirmModal();
  assert.deepEqual([p.called('ClearTube'), ui.modal.type, ui.opText], [[['a', 'mail', 'buried']], 'op', ui.t('op.working')]);
  p.emit('op:progress', { id: 'other', done: 99, total: 100 });
  p.emit('op:progress', { id: 'op1', done: 25, total: 100 });
  assert.deepEqual([ui.opPct, ui.opText], [25, ui.t('op.progress', { done: '25', total: '100' })]);
  ui.onKey(key('Escape'));
  assert.equal(ui.modal.type, 'op', 'a running operation cannot be hidden by accident');
  ui.cancelOp();
  assert.deepEqual(p.called('CancelOp'), [['op1']]);
  const n = p.called('ListJobs').length;
  p.emit('op:done', { id: 'op1', done: 30, total: 0, canceled: true, error: '' });
  await settle();
  assert.deepEqual([ui.opPct, ui.opText, p.called('ListJobs').length], [100, ui.t('op.canceled', { n: '30' }), n + 1]);
  ui.onKey(key('Escape'));
  assert.equal(ui.modal.type, '');
  p.emit('op:done', { id: 'op0', done: 1, error: '' });
  await settle();
  assert.equal(p.called('ListJobs').length, n + 2, 'an operation without its dialog refreshes too');
});

test('an operation that ends before its dialog opens does not hang', async () => {
  const p = await open();
  const { ui } = p;
  p.backend.ExportJobs = () => { p.emit('op:done', { id: 'op7', done: 0, error: 'disk full', canceled: false }); return 'op7'; };
  await ui.exportJobs({ tube: 'mail' });
  assert.deepEqual([ui.modal.op.finished, ui.modal.op.error, ui.opPct], [true, 'disk full', 100]);
  assert.deepEqual(p.called('ExportJobs'), [['a', { ids: [], tube: 'mail', state: '' }]]);
});

test('import and export: cancelled dialogs and errors', async () => {
  const p = await open({ ExportJobs: () => '', ImportJobs: () => '' });
  const { ui } = p;
  await ui.exportJobs({ ids: [1] });
  await ui.importJobs();
  assert.equal(ui.modal.type, '');
  p.backend.ExportJobs = p.backend.ImportJobs = () => Promise.reject('bad file');
  await ui.exportJobs({});
  await ui.importJobs('mail');
  assert.deepEqual(p.toasts(), ['err: bad file', 'err: bad file']);
  p.backend.ImportJobs = () => 'op3';
  await ui.importJobs('mail');
  p.emit('op:done', { id: 'op3', done: 1200, total: 1200, error: '' });
  assert.equal(ui.opText, ui.t('op.done', { n: '1,200' }));
});

test('console: opening, sending, history', async () => {
  const p = await open({ ConsoleSend: (c, line) => ({ reply: line === 'bad' ? 'UNKNOWN_COMMAND' : 'INSERTED 5', millis: 150, data: null, decoded: null, state: { using: 'mail' } }) });
  const { ui } = p;
  p.refs.conInput = element();
  p.refs.conLog = element();
  await ui.toggleConsole();
  assert.equal(p.refs.conInput.focused, 0);
  await p.advance(40);
  assert.deepEqual([ui.consoleState.using, p.refs.conInput.focused], ['default', 1], 'focus once the console is displayed');
  assert.ok(ui.consoleQuick.includes('put 1024 0 60'));
  ui.consoleLine = ' put 0 0 60 ';
  ui.consoleBody = '中';
  assert.equal(ui.consoleNeedsBody, true);
  await ui.consoleSend();
  await settle();
  const e = ui.consoleLog[0];
  assert.deepEqual([e.reply, e.cls, e.bodySize, ui.consoleBody, ui.consoleLine, ui.consoleState.using, ui.consoleBusy], ['INSERTED 5  (150 ms)', 'ok', 3, '', '', 'mail', false]);
  assert.deepEqual(p.called('ConsoleSend'), [['a', 'put 0 0 60', '中', 'text']]);
  assert.deepEqual([p.called('Overview').length, p.refs.conLog.scrollTop], [1, 500], 'a write refreshes the numbers');
  await ui.consoleRun('bad');
  await ui.consoleRun('bad');
  assert.equal(ui.consoleLog[1].cls, 'err');
  ui.historyStep(-1);
  assert.equal(ui.consoleLine, 'bad');
  ui.historyStep(-1);
  ui.historyStep(-1);
  assert.equal(ui.consoleLine, 'put 0 0 60');
  ui.historyStep(1);
  ui.historyStep(1);
  assert.equal(ui.consoleLine, '');
  await ui.consoleSend(); // nothing typed
  assert.equal(ui.consoleLog.length, 3);
  p.backend.ConsoleSend = () => Promise.reject('closed');
  await ui.consoleRun('stats');
  assert.deepEqual([ui.consoleLog[3].error, ui.consoleBusy, ui.consoleState.using], ['closed', false, 'default']);
  ui.ov.readOnly = true;
  assert.ok(!ui.consoleQuick.includes('put 1024 0 60'));
  await ui.toggleConsole();
  assert.equal(ui.consoleOpen, false);
  p.backend.ConsoleState = () => Promise.reject('lost');
  await ui.toggleConsole();
  assert.equal(p.toasts().at(-1), 'err: lost');
});

test('console: busy, cancelled, closed, left', async () => {
  const p = await open({ ConsoleState: () => ({ busy: true }), ConsoleCancel: () => null, ConsoleHeld: () => 1 });
  const { ui } = p;
  await ui.toggleConsole();
  assert.equal(ui.consoleBusy, true, 'a reserve is still waiting');
  await ui.consoleRun('stats');
  assert.equal(p.called('ConsoleSend').length, 0);
  ui.consoleCancel();
  assert.deepEqual(p.called('ConsoleCancel'), [['a']]);
  await ui.closeConsole('a');
  assert.deepEqual([ui.modal.what, p.called('ConsoleClose').length], ['console', 0]);
  await ui.confirmModal();
  assert.deepEqual([p.called('ConsoleClose'), ui.consoleLog.at(-1).cls, ui.conn], [[['a']], 'muted', 'a']);

  ui.consoleBusy = false;
  for (const end of ['resolve', 'reject']) {
    await ui.selectConn('a');
    const slow = deferred();
    p.backend.ConsoleSend = () => slow.promise;
    ui.consoleRun('reserve');
    await ui.selectConn('b');
    slow[end](end === 'resolve' ? { reply: 'OK', millis: 1, state: { using: 'of-a' } } : 'late');
    await settle();
    assert.deepEqual([ui.consoleLog.length, plain(ui.consoleState), ui.consoleBusy], [0, {}, false]);
  }
  const slow = deferred();
  p.backend.ConsoleState = () => slow.promise;
  ui.toggleConsole();
  await ui.selectConn('a');
  slow.resolve({ using: 'of-b' });
  await settle();
  assert.deepEqual(plain(ui.consoleState), {});
  p.backend.ConsoleHeld = () => 0;
  await ui.closeConsole('b');
  assert.equal(ui.consoleLog.length, 0);
});

test('keyboard', async () => {
  const p = await open();
  const { ui } = p;
  const press = (k, props) => { const ev = key(k, props); ui.onKey(ev); return ev; };
  const input = { target: { tagName: 'INPUT', type: 'text' } };
  p.refs.find = element();
  press('g', { ctrlKey: true });
  assert.equal(p.refs.find.focused, 1);
  press('a', { ctrlKey: true, ...input });
  assert.equal(ui.selected.length, 0);
  press('Delete');
  assert.equal(ui.modal.type, '', 'nothing selected');
  press('a', { metaKey: true });
  assert.equal(ui.selected.length, 3);
  press('a', { metaKey: true });
  press('Backspace');
  assert.equal(ui.modal.type, '', 'only Cmd+Backspace deletes');
  press('Delete', input);
  assert.equal(ui.modal.type, '');
  ui.ov.readOnly = true;
  press('Delete');
  assert.equal(ui.modal.type, '', 'read-only');
  ui.ov.readOnly = false;
  press('Backspace', { metaKey: true });
  assert.deepEqual([ui.modal.type, plain(ui.modal.ids)], ['delete', [3, 2, 1]]);
  p.backend.DeleteJobs = () => ({ done: 3, failed: [] });
  press('Enter', { target: { tagName: 'BUTTON' } });
  press('Enter');
  await settle();
  assert.equal(p.called('DeleteJobs').length, 1);
  ui.menu = 'x';
  press('Escape');
  assert.equal(ui.menu, '');
  await ui.showDetail(1);
  press('Escape');
  assert.equal(ui.detail.id, 0);
  ui.selected = [1];
  press('Escape');
  assert.equal(ui.selected.length, 0);
  press('b', { ctrlKey: true, ...input });
  assert.equal(ui.sideCollapsed, false);
  press('b', { ctrlKey: true });
  assert.deepEqual([ui.sideCollapsed, p.storage['bsm-side']], [true, 'collapsed']);
  ui.toggleSide();
  const n = p.called('Overview').length;
  assert.equal(press('F5').prevented, 1);
  await settle();
  assert.equal(p.called('Overview').length, n + 1);
  press('`', { ctrlKey: true });
  assert.equal(ui.consoleOpen, true);
});

test('Tab stays inside an open dialog', async () => {
  const p = await open();
  const { ui } = p;
  ui.openPut();
  ui.onKey(key('Tab')); // no elements yet
  const [first, off, last] = [element(), element({ disabled: true }), element()];
  p.document.modal = { querySelectorAll: () => [first, off, last] };
  p.document.activeElement = last;
  const ev = key('Tab');
  ui.onKey(ev);
  assert.deepEqual([ev.prevented, first.focused], [1, 1]);
  p.document.activeElement = first;
  ui.onKey(key('Tab', { shiftKey: true }));
  assert.equal(last.focused, 1);
  const inside = key('Tab');
  ui.onKey(inside);
  assert.equal(inside.prevented, 0);
});

test('dragging pane edges and the console', async () => {
  const p = await start({}, { storage: { 'bsm-widths': '{"side":220}' } });
  const { ui } = p;
  p.refs.side = element({ width: 220 });
  p.refs.detail = element({ width: 400, parentElement: element({ width: 1000 }) });
  ui.startDrag('tubes', { button: 0, clientX: 0 }); // not on this page
  ui.startDrag('side', { button: 2, clientX: 0 });
  assert.equal(ui.drag, null);
  for (const [which, to, want] of [['side', 50, 270], ['side', 900, 360], ['side', -900, 180], ['detail', -100, 500], ['detail', -900, 800], ['detail', 900, 320]]) {
    ui.startDrag(which, { button: 0, clientX: 0 });
    ui.startDrag('side', { button: 0, clientX: 7 });
    p.fire('mousemove', { buttons: 1, clientX: to });
    p.fire('mouseup');
    assert.deepEqual([ui.widths[which], ui.drag, p.listening('mousemove')], [want, null, 0], which + to);
  }
  ui.startDrag('side', { button: 0, clientX: 0 });
  p.fire('mousemove', { buttons: 0, clientX: 90 });
  assert.equal(ui.drag, null, 'released outside the window');
  ui.resetWidth('detail');
  assert.equal(p.storage['bsm-widths'], '{"side":180,"tubes":null,"detail":null}');
  assert.equal(p.run("clampWidth('detail', 9999, null)"), 800);
  ui.startResize({ clientY: 500 });
  p.fire('mousemove', { clientY: 400 });
  assert.equal(ui.consoleHeight, 400);
  p.fire('mousemove', { clientY: -900 });
  p.fire('mouseup');
  assert.equal(p.storage['bsm-console-h'], '600', 'at most three quarters of the window');
  assert.equal(load({ storage: { 'bsm-widths': '{oops' } }).ui.widths.side, null);
});

test('messages go away by themselves', async () => {
  const p = await start();
  p.ui.openModal('');
  assert.equal(p.ui.modal.type, '');
  p.ui.toast('a');
  p.ui.toast('b', 'err');
  await p.advance(3100);
  assert.deepEqual(p.toasts(), ['err: b']);
  await p.advance(5000);
  assert.deepEqual(p.toasts(), []);
  p.ui.openModal('unknown');
  await p.ui.confirmModal();
  assert.equal(p.ui.modal.type, '');
});
