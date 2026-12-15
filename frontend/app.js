// UI logic (Alpine.js component). Backend methods are called through
// window.go.main.App (injected by Wails, returning Promises); events come
// through window.runtime. There is no build step.
// Depends on i18n.js (translate, LANGS, systemLang), icons.js (icon) and
// format.js (highlight, fmtDur, fmtNum, fmtSize, byte helpers).

const api = new Proxy({}, {
  get: (_, name) => (...args) => window.go.main.App[name](...args),
});

function waitForWails(timeoutMs = 5000) {
  return new Promise((resolve, reject) => {
    const start = Date.now();
    (function check() {
      if (window.go?.main?.App && window.runtime) return resolve();
      if (Date.now() - start > timeoutMs) return reject(new Error('runtime'));
      setTimeout(check, 20);
    })();
  });
}

const errText = (e) => (typeof e === 'string' ? e : e?.message || String(e));
const store = {
  get(k) { try { return localStorage.getItem(k); } catch (e) { return null; } },
  set(k, v) { try { localStorage.setItem(k, v); } catch (e) { /* ignore */ } },
};
const emptyModal = () => ({
  type: '', value: '', key: '', ids: [], error: '', busy: false, confirmText: '', held: 0, what: '',
  form: null, test: null, testing: false, // editors
  hostKey: null, op: null, title: '', // host key prompt, long operations
});
const emptyDetail = () => ({ id: 0, loading: false, error: '', data: null, view: 0 });
const PAGE = 100;
// A page that found few jobs continues scanning by itself (each round looks
// at up to 50,000 IDs) for this long before asking.
const AUTO_SCAN_MS = 6000;
const STATES = ['ready', 'delayed', 'reserved', 'buried'];
// Pane widths the user dragged, in pixels; null keeps the default.
const WIDTH_LIMITS = { side: [180, 360], tubes: [160, 420], detail: [320, null] };
function loadWidths() {
  const w = { side: null, tubes: null, detail: null };
  try { Object.assign(w, JSON.parse(store.get('bsm-widths') || '{}')); } catch (e) { /* defaults */ }
  return w;
}
function saveWidths(w) { store.set('bsm-widths', JSON.stringify(w)); }
function clampWidth(which, px, parent) {
  const [lo, hi] = WIDTH_LIMITS[which];
  // The job panel may cover at most 80% of the area it sits in.
  const max = hi ?? Math.max(lo, (parent?.getBoundingClientRect().width || 1000) * 0.8);
  return Math.round(Math.min(max, Math.max(lo, px)));
}
const WRITE_VERBS = ['put', 'delete', 'release', 'bury', 'touch', 'kick', 'kick-job', 'pause-tube', 'reserve', 'reserve-with-timeout', 'reserve-job'];

document.addEventListener('alpine:init', () => {
  Alpine.data('bsm', () => ({
    // Preferences
    settings: { theme: store.get('bsm-theme') || 'auto', language: '' },
    lang: systemLang(),
    langs: LANGS,
    // Config
    configPath: '', configError: '', configCreated: false, connections: [],
    // Server
    conn: '', ov: null, connecting: false, connectError: '', hostKeyPending: false, status: {},
    autoRefresh: Number(store.get('bsm-auto') ?? 5), refreshing: false, lastRefresh: '', timer: null, connSeq: 0,
    // Tubes and jobs
    tube: '', tubeFilter: '', stateFilter: '', menu: '',
    jobs: [], next: 0, newest: 0, scanning: false, scanDone: false, jobsError: '', scanSeq: 0, expected: 0,
    selected: [], lastClicked: null, findId: '',
    detail: emptyDetail(),
    // Console
    consoleOpen: false, consoleHeight: Number(store.get('bsm-console-h')) || 300,
    consoleLog: [], consoleLine: '', consoleBody: '', consoleBusy: false, consoleState: {}, consoleSeq: 0,
    history: [], historyPos: -1,
    // Layout: pane widths (null = default) and the collapsed connection list
    widths: loadWidths(), sideCollapsed: store.get('bsm-side') === 'collapsed', drag: null,
    // Modal, toasts
    modal: emptyModal(), endedOps: {},
    toasts: [], toastSeq: 0,

    icon, highlight, fmtDur, fmtNum, fmtSize,
    t(key, vars) { return translate(this.lang, key, vars); },

    async init() {
      this.applyTheme();
      try {
        await waitForWails();
      } catch (e) {
        this.configError = this.t('err.runtime');
        return;
      }
      // Settle the language before loading the config: a first start writes the
      // config template in that language.
      try {
        const s = await api.GetSettings();
        this.settings = { theme: s.theme, language: s.language };
      } catch (e) { /* keep defaults */ }
      this.applyTheme();
      this.applyLanguage();
      await api.ApplyLanguage(this.lang);
      window.runtime.EventsOn('op:progress', (p) => this.onOp(p, false));
      window.runtime.EventsOn('op:done', (p) => this.onOp(p, true));
      window.runtime.EventsOn('conn:idle', (name) => this.onIdle(name));
      this.startTimer();
      await this.reloadConfig(false);
    },

    // ---------- Preferences ----------
    applyTheme() {
      const th = this.settings.theme;
      const root = document.documentElement;
      if (th === 'light' || th === 'dark') root.dataset.theme = th;
      else delete root.dataset.theme;
      store.set('bsm-theme', th);
    },
    applyLanguage() {
      this.lang = this.settings.language || systemLang();
      document.documentElement.lang = this.lang;
      document.title = this.t('app.title');
    },
    async saveSettings() {
      try {
        const s = await api.SaveSettings(this.settings, systemLang());
        this.settings = { theme: s.theme, language: s.language };
      } catch (e) {
        this.toast(errText(e), 'err');
      }
    },
    setTheme(th) { this.settings.theme = th; this.applyTheme(); this.saveSettings(); },
    setLanguage(l) { this.settings.language = l; this.applyLanguage(); this.saveSettings(); },
    saveAutoRefresh() { store.set('bsm-auto', String(this.autoRefresh)); this.startTimer(); },
    startTimer() {
      clearInterval(this.timer);
      if (this.autoRefresh > 0) this.timer = setInterval(() => this.tick(), this.autoRefresh * 1000);
    },
    tick() {
      // Do not refresh behind a dialog or while the previous refresh still runs.
      if (this.conn && this.ov && !this.refreshing && !document.hidden) this.refreshOverview(true);
    },

    // ---------- Config ----------
    async reloadConfig(manual = true) {
      await this.applyState(await api.LoadConfig());
      if (!this.configError && manual) this.toast(this.t('cfg.reloaded'), 'ok');
    },
    // applyState shows a (re)loaded config. Connections that did not change stay
    // open (st.kept), and so does the page of the open one.
    async applyState(st) {
      this.configPath = st.configPath;
      this.configError = st.error;
      this.configCreated = st.created;
      this.connections = st.connections || [];
      const kept = st.kept || [];
      this.status = Object.fromEntries(Object.entries(this.status).filter(([name]) => kept.includes(name)));
      const keep = this.connInfo;
      if (keep && this.ov && kept.includes(keep.name)) {
        await this.refreshOverview(true);
        return;
      }
      this.connSeq++; // ignore a connection attempt still running
      this.connecting = false;
      this.resetServer();
      if (keep) await this.selectConn(keep.name);
      else this.conn = '';
    },
    async openConfig() {
      try { await api.OpenConfig(); } catch (e) { this.toast(errText(e), 'err'); }
    },
    get connInfo() { return this.connections.find((c) => c.name === this.conn); },

    // ---------- Connection editor ----------
    async openConnEditor(name = '') {
      let form = {
        name: '', host: '', port: '', readOnly: false, useSsh: false, sshHost: '', sshPort: '', sshUser: '',
        authMode: 'agent', sshKeyFile: '', sshPassphrase: '', sshPassword: '', clearPassphrase: false, clearPassword: false,
        secretsFrom: '', hasPassphrase: false, hasPassword: false,
      };
      if (name) {
        try {
          const f = await api.GetConnection(name);
          // Stored passwords never come back from the backend; empty fields keep them.
          form = { ...form, ...f, authMode: f.authMode || 'agent', sshPassphrase: '', sshPassword: '', secretsFrom: name };
        } catch (e) { this.toast(errText(e), 'err'); return; }
      }
      const held = name ? await api.ConsoleHeld(name) : 0;
      this.openModal('conn', name);
      Object.assign(this.modal, { form, held });
    },
    duplicateConn() {
      const m = this.modal;
      m.form = { ...m.form, name: this.t('conn.copyOf', { name: m.key }) };
      m.key = ''; m.test = null; m.error = ''; m.held = 0;
    },
    // Required fields of the connection form that are still empty (shown after
    // the first attempt to test or save).
    get connMissing() {
      const f = this.modal.form;
      if (!f) return [];
      const miss = [];
      if (!f.name.trim()) miss.push('name');
      if (!f.host.trim()) miss.push('host');
      if (f.useSsh) {
        if (!f.sshHost.trim()) miss.push('sshHost');
        if (!f.sshUser.trim()) miss.push('sshUser');
        if (f.authMode === 'key' && !f.sshKeyFile.trim()) miss.push('sshKeyFile');
        if (f.authMode === 'password' && !f.sshPassword && !f.hasPassword) miss.push('sshPassword');
      }
      return miss;
    },
    bad(field) { return !!this.modal.checked && this.connMissing.includes(field); },
    // checkConn reports missing required fields; it returns false when there are some.
    checkConn() {
      this.modal.checked = true;
      if (!this.connMissing.length) return true;
      this.$nextTick(() => document.querySelector('.modal .invalid')?.focus());
      return false;
    },
    // The list of missing fields, kept up to date while the user fills them in.
    get connMissingText() {
      const miss = this.modal.checked ? this.connMissing : [];
      if (!miss.length) return '';
      return this.t('conn.missing', { fields: miss.map((k) => this.t('field.' + k)).join(this.lang === 'en' ? ', ' : '、') });
    },
    async testConn() {
      const m = this.modal;
      m.test = null; m.error = '';
      if (!this.checkConn()) return;
      m.testing = true;
      try {
        const r = await api.TestConnection(m.form);
        if (r.hostKey) m.test = { ok: false, warn: true, text: this.t('hk.title'), hostKey: r.hostKey };
        else m.test = { ok: true, text: this.t('conn.testOk', { v: r.overview.stats.version, n: r.overview.tubes.length }) };
      } catch (e) {
        m.test = { ok: false, text: errText(e) };
      } finally {
        m.testing = false;
      }
    },
    async trustTestKey() {
      try {
        await api.TrustTestHostKey(this.modal.test.hostKey.fingerprint);
        await this.testConn();
      } catch (e) { this.modal.test = { ok: false, text: errText(e) }; }
    },
    async askDeleteConn(name) {
      const held = await api.ConsoleHeld(name);
      this.openModal('connDelete', name);
      this.modal.held = held;
    },

    // ---------- Server ----------
    resetServer() {
      this.ov = null; this.connectError = ''; this.tube = ''; this.stateFilter = ''; this.tubeFilter = '';
      this.jobs = []; this.selected = []; this.next = 0; this.newest = 0; this.scanDone = false; this.jobsError = '';
      this.detail = emptyDetail(); this.lastRefresh = '';
      this.consoleLog = []; this.consoleState = {}; this.consoleBusy = false;
      this.scanSeq++;
    },
    async selectConn(name) {
      if (!this.connections.some((c) => c.name === name)) return;
      if (name !== this.conn) {
        this.conn = name;
        this.resetServer();
        this.consoleOpen = false;
      }
      await this.connect();
    },
    // disconnect closes a connection; the open one leaves the choice to the user.
    // It asks first when the console would give back jobs it has reserved.
    async disconnect(name, sure = false) {
      if (!sure && await this.askHeld(name, 'conn')) return;
      try { await api.Disconnect(name); } catch (e) { this.toast(errText(e), 'err'); return; }
      this.clearStatus(name);
      if (this.conn === name) {
        this.connSeq++; // ignore a connection attempt still running
        this.connecting = false; this.hostKeyPending = false; this.conn = '';
        this.resetServer();
        this.consoleOpen = false;
      }
      this.toast(this.t('conn.disconnected', { name }), 'ok');
    },
    // askHeld opens the confirmation if the console of name holds jobs. what is
    // closed then: the whole connection ('conn') or the console ('console').
    async askHeld(name, what) {
      const n = await api.ConsoleHeld(name);
      if (!n) return false;
      this.openModal('disconnect', name);
      Object.assign(this.modal, { what, held: n });
      return true;
    },
    clearStatus(name) {
      const { [name]: _, ...rest } = this.status;
      this.status = rest;
    },
    // onIdle: the backend closed a connection that was not used for a while.
    // The page stays as it is; the next request connects again.
    onIdle(name) {
      if (this.conn === name && !this.ov) return; // never connected: keep the error shown
      this.clearStatus(name);
      if (this.conn !== name) return;
      this.consoleState = {};
      this.toast(this.t('conn.idleClosed', { name }), 'info');
    },
    async connect() {
      const name = this.conn;
      const seq = ++this.connSeq;
      this.connecting = true; this.connectError = '';
      try {
        const r = await api.Connect(name);
        if (seq !== this.connSeq) return;
        if (r.hostKey) {
          // Shown behind the prompt, and after it if the user cancels.
          this.connectError = this.t('hk.pending', { host: r.hostKey.host });
          this.hostKeyPending = true;
          this.openModal('hostKey');
          this.modal.hostKey = r.hostKey;
          this.connecting = false;
          return;
        }
        this.hostKeyPending = false;
        this.status = { ...this.status, [name]: 'ok' };
        this.setOverview(r.overview);
        if (this.tube && !this.ov.tubes.some((x) => x.name === this.tube)) this.tube = '';
        await this.loadJobs();
      } catch (e) {
        if (seq !== this.connSeq) return;
        this.ov = null;
        this.hostKeyPending = false;
        this.connectError = errText(e);
        this.status = { ...this.status, [name]: 'error' };
      } finally {
        if (seq === this.connSeq) this.connecting = false;
      }
    },
    setOverview(ov) {
      this.ov = ov;
      this.lastRefresh = new Date().toLocaleTimeString(this.lang, { hour12: false });
    },
    async refreshOverview(quiet = false) {
      const name = this.conn;
      if (!name) return;
      this.refreshing = true;
      try {
        const ov = await api.Overview(name);
        if (name !== this.conn) return;
        this.setOverview(ov);
        this.status = { ...this.status, [name]: 'ok' };
      } catch (e) {
        if (name !== this.conn) return;
        this.status = { ...this.status, [name]: 'error' };
        if (!quiet) this.toast(errText(e), 'err');
        else this.lastRefresh = this.t('tb.refreshFailed');
      } finally {
        this.refreshing = false;
      }
    },
    async refreshAll() {
      if (!this.conn) return;
      if (!this.ov) return this.connect();
      await this.refreshOverview();
      await this.loadJobs();
      if (this.detail.id) this.reloadDetail();
    },
    get serverChips() {
      const s = this.ov?.stats || {};
      const chips = STATES.map((st) => ({ k: this.t('state.' + st), v: fmtNum(s['current-jobs-' + st] || 0), cls: st }));
      chips.push({ k: this.t('srv.conns'), v: fmtNum(s['current-connections'] || 0), title: this.t('srv.connsHint', { w: s['current-workers'] || 0, p: s['current-producers'] || 0 }) });
      chips.push({ k: this.t('srv.uptime'), v: fmtDur(Number(s.uptime || 0)) });
      if (s.draining === 'true') chips.push({ k: '', v: 'draining', cls: 'buried' });
      return chips;
    },
    statsRows(filter) {
      const f = (filter || '').trim().toLowerCase();
      return Object.entries(this.ov?.stats || {}).filter(([k, v]) => !f || k.includes(f) || String(v).toLowerCase().includes(f));
    },

    // ---------- Tubes ----------
    get visibleTubes() {
      const f = this.tubeFilter.trim().toLowerCase();
      const list = this.ov?.tubes || [];
      return f ? list.filter((x) => x.name.toLowerCase().includes(f)) : list;
    },
    get tubeInfo() { return this.tube ? (this.ov?.tubes || []).find((x) => x.name === this.tube) : null; },
    get totals() {
      const s = this.ov?.stats || {};
      return Object.fromEntries(STATES.map((st) => [st, Number(s['current-jobs-' + st] || 0)]));
    },
    stateCount(s) {
      const src = this.tube ? this.tubeInfo || {} : this.totals;
      if (s) return src[s] || 0;
      return STATES.reduce((n, st) => n + (src[st] || 0), 0);
    },
    selectTube(name) {
      if (this.tube === name) return;
      this.tube = name;
      this.selected = [];
      this.loadJobs();
    },
    setState(s) {
      if (this.stateFilter === s) return;
      this.stateFilter = s;
      this.loadJobs();
    },
    openKick() {
      this.openModal('kick');
      this.modal.value = this.tubeInfo?.buried || this.tubeInfo?.delayed || 1;
    },
    askClear(state) { this.openModal('clear'); this.modal.value = state; },

    // ---------- Jobs ----------
    async loadJobs(more = false) {
      if (!this.conn || !this.ov) return;
      const seq = more ? this.scanSeq : ++this.scanSeq;
      const { conn, tube, stateFilter: state } = this;
      if (!more) {
        this.jobs = []; this.next = 0; this.scanDone = false; this.selected = [];
        this.expected = this.stateCount(state);
      }
      this.scanning = true; this.jobsError = '';
      try {
        const startLen = this.jobs.length;
        const started = Date.now();
        for (let round = 0; ; round++) {
          // Want: how many jobs the statistics say are still to be found, so
          // the backend stops scanning once it has them.
          const want = Math.max(this.expected - this.jobs.length, 0);
          const page = await api.ListJobs(conn, { tube, state, below: more || round > 0 ? this.next : 0, limit: PAGE, want });
          if (seq !== this.scanSeq) return;
          if (!more && round === 0) this.newest = page.newest;
          const seen = new Set(this.jobs.map((j) => j.id));
          this.jobs = this.jobs.concat(page.jobs.filter((j) => !seen.has(j.id)));
          this.next = page.next;
          this.scanDone = page.next === 0 || this.jobs.length >= this.expected;
          // Stop when the page is full, the scan ended, every job was found, or
          // it took long enough to ask the user first.
          if (this.scanDone || this.jobs.length - startLen >= PAGE || this.jobs.length >= this.expected || Date.now() - started > AUTO_SCAN_MS) break;
        }
      } catch (e) {
        if (seq === this.scanSeq) this.jobsError = errText(e);
      } finally {
        if (seq === this.scanSeq) this.scanning = false;
      }
    },
    jobById(id) { return this.jobs.find((j) => j.id === id); },
    leftText(j) {
      if (j.state === 'delayed' || j.state === 'reserved') return fmtDur(j.timeLeft);
      return '—';
    },
    get selectedJobs() { return this.selected.map((id) => this.jobById(id)).filter(Boolean); },
    isSelected(id) { return this.selected.includes(id); },
    toggle(id) {
      this.selected = this.isSelected(id) ? this.selected.filter((x) => x !== id) : this.selected.concat(id);
      this.lastClicked = id;
    },
    get allChecked() { return this.jobs.length > 0 && this.jobs.every((j) => this.isSelected(j.id)); },
    get someChecked() { return this.selected.length > 0 && !this.allChecked; },
    toggleAll(on) { this.selected = on ? this.jobs.map((j) => j.id) : []; },
    clickRow(j, ev) {
      if (ev.metaKey || ev.ctrlKey) return this.toggle(j.id);
      if (ev.shiftKey && this.lastClicked) {
        const ids = this.jobs.map((x) => x.id);
        const a = ids.indexOf(this.lastClicked), b = ids.indexOf(j.id);
        if (a >= 0 && b >= 0) {
          this.selected = Array.from(new Set(this.selected.concat(ids.slice(Math.min(a, b), Math.max(a, b) + 1))));
          return;
        }
      }
      this.selected = [j.id];
      this.lastClicked = j.id;
      this.showDetail(j.id);
    },
    async findJob() {
      const id = Number(String(this.findId).replace(/[#,\s]/g, ''));
      if (!Number.isInteger(id) || id <= 0) { this.toast(this.t('find.bad'), 'err'); return; }
      await this.showDetail(id);
      if (this.detail.error) { this.toast(this.detail.error, 'err'); this.closeDetail(); }
    },

    // ---------- Job detail ----------
    async showDetail(id) {
      this.detail = { ...emptyDetail(), id, loading: true };
      await this.reloadDetail();
    },
    async reloadDetail() {
      // Compare the panel, not the ID: another server has jobs with the same IDs.
      const d = this.detail;
      if (!d.id) return;
      d.loading = true; d.error = '';
      try {
        const data = await api.GetJob(this.conn, d.id);
        // A job opens in the format its body matched (the backend lists the best
        // match first); reloading the same job keeps the tab.
        d.view = d.data ? Math.min(d.view, data.decoded.views.length - 1) : 0;
        d.data = data;
      } catch (e) {
        d.error = errText(e);
        d.data = null;
      } finally {
        d.loading = false;
      }
    },
    closeDetail() { this.detail = emptyDetail(); },
    get currentView() { return this.detail.data?.decoded.views[this.detail.view]; },
    viewLabel(v) {
      return (v.layers || []).map((l) => this.t('fmt.' + l)).concat(this.t('fmt.' + v.kind)).join(' › ');
    },
    viewTitle(v) { return this.t('fmtHint.' + v.kind) === 'fmtHint.' + v.kind ? '' : this.t('fmtHint.' + v.kind); },
    get detailMeta() {
      const d = this.detail.data;
      if (!d) return [];
      const s = d.stats;
      const m = [
        { k: this.t('col.tube'), v: s.tube },
        { k: this.t('col.pri'), v: String(s.pri) + (s.pri < 1024 ? ' · ' + this.t('job.urgent') : ''), cls: s.pri < 1024 ? 'urgent' : '' },
        { k: this.t('col.age'), v: fmtDur(s.age) },
        { k: 'TTR', v: fmtDur(s.ttr) },
      ];
      if (s.state === 'delayed') m.push({ k: this.t('job.delayLeft'), v: fmtDur(s.timeLeft) + ' / ' + fmtDur(s.delay) });
      if (s.state === 'reserved') m.push({ k: this.t('job.ttrLeft'), v: fmtDur(s.timeLeft) });
      m.push(
        { k: this.t('col.size'), v: fmtSize(d.decoded.size) },
        { k: this.t('job.reserves'), v: s.reserves, title: this.t('job.reservesHint') },
        { k: this.t('job.timeouts'), v: s.timeouts, cls: s.timeouts ? 'warn' : '' },
        { k: this.t('job.releases'), v: s.releases },
        { k: this.t('job.buries'), v: s.buries, cls: s.buries ? 'warn' : '' },
        { k: this.t('job.kicks'), v: s.kicks },
      );
      if (s.file) m.push({ k: this.t('job.binlog'), v: s.file });
      return m;
    },
    async copyView() {
      try { await api.CopyText(this.currentView?.text || ''); this.toast(this.t('toast.copied'), 'ok'); } catch (e) { this.toast(errText(e), 'err'); }
    },
    async saveBody() {
      try {
        const p = await api.SaveBody(this.conn, this.detail.id);
        if (p) this.toast(this.t('toast.saved', { path: p }), 'ok');
      } catch (e) { this.toast(errText(e), 'err'); }
    },

    // ---------- Put / edit ----------
    openPut(tube, from) {
      const form = { tube: tube || this.tube || 'default', pri: 1024, delay: 0, ttr: 60, body: '', encoding: 'text', state: 'ready', ready: false };
      if (from) {
        Object.assign(form, { pri: from.stats.pri, ttr: from.stats.ttr });
        this.setFormBody(form, from);
      }
      this.openModal('put');
      this.modal.form = form;
    },
    openEdit() {
      const d = this.detail.data;
      const s = d.stats;
      const form = { tube: s.tube, pri: s.pri, delay: s.state === 'delayed' ? s.timeLeft : 0, ttr: s.ttr, body: '', encoding: 'text', state: s.state, ready: false };
      this.setFormBody(form, d);
      this.openModal('edit', s.id);
      this.modal.form = form;
    },
    setFormBody(form, d) {
      if (d.bodyText != null) { form.body = d.bodyText; form.encoding = 'text'; } else { form.body = d.body; form.encoding = 'base64'; }
    },
    formBytes(f) {
      if (f.encoding === 'base64') return b64ToBytes(f.body);
      if (f.encoding === 'hex') return hexToBytes(f.body);
      return textToBytes(f.body);
    },
    setEncoding(e) {
      const f = this.modal.form;
      if (f.encoding === e) return;
      let bytes;
      try { bytes = this.formBytes(f); } catch (err) { this.modal.error = this.t('put.badBody', { enc: this.t('enc.' + f.encoding) }); return; }
      if (e === 'text') {
        const s = bytesToText(bytes);
        if (s == null) { this.modal.error = this.t('put.notText'); return; }
        f.body = s;
      } else f.body = e === 'base64' ? bytesToB64(bytes) : bytesToHex(bytes);
      f.encoding = e;
      this.modal.error = '';
    },
    formatJSON(pretty) {
      const f = this.modal.form;
      try {
        f.body = indentJSON(f.body, pretty ? 2 : 0);
        this.modal.error = '';
      } catch (e) { this.modal.error = this.t('put.badJson', { err: e.message }); }
    },
    get bodyHint() {
      const f = this.modal.form;
      if (!f) return '';
      try { return this.t('put.bytes', { n: fmtNum(this.formBytes(f).length) }); } catch (e) { return this.t('put.badBody', { enc: this.t('enc.' + f.encoding) }); }
    },

    // ---------- Changing jobs ----------
    openMove(ids) { this.openModal('move', ids); },
    async bulk(action, ids = this.selected) {
      try {
        const r = action === 'kick' ? await api.KickJobs(this.conn, ids) : await api.BuryJobs(this.conn, ids);
        this.reportBulk(r, action);
      } catch (e) { this.toast(errText(e), 'err'); }
      await this.afterChange();
    },
    reportBulk(r, action) {
      if (r.done) this.toast(this.t('toast.' + action, { n: r.done }), 'ok');
      if (r.failed.length) this.toast(this.t('toast.someFailed', { n: r.failed.length, err: r.failed[0].error }), 'err');
    },
    async afterChange() {
      await this.refreshOverview(true);
      await this.loadJobs();
      if (this.detail.id) await this.reloadDetail();
    },

    // ---------- Long operations ----------
    startOp(id, title) {
      if (!id) return; // the user cancelled the file dialog
      this.openModal('op');
      Object.assign(this.modal, { title, op: { id, done: 0, total: 0, finished: false, error: '' } });
      const ended = this.endedOps[id];
      if (ended) this.onOp(ended, true);
    },
    onOp(p, finished) {
      const op = this.modal.op;
      if (!op || op.id !== p.id) {
        if (!finished) return;
        // A quick operation can end before its dialog opens (see startOp).
        this.endedOps[p.id] = p;
        this.afterChange();
        return;
      }
      Object.assign(op, { done: p.done, total: p.total || op.total });
      if (finished) {
        op.finished = true;
        op.error = p.error;
        op.canceled = p.canceled;
        this.afterChange();
      }
    },
    get opPct() {
      const op = this.modal.op;
      if (!op) return 0;
      if (op.finished) return 100;
      return op.total > 0 ? Math.min(100, (op.done / op.total) * 100) : 0;
    },
    get opText() {
      const op = this.modal.op;
      if (!op) return '';
      if (op.finished) return op.canceled ? this.t('op.canceled', { n: fmtNum(op.done) }) : this.t('op.done', { n: fmtNum(op.done) });
      return op.total ? this.t('op.progress', { done: fmtNum(op.done), total: fmtNum(op.total) }) : this.t('op.working');
    },
    cancelOp() { if (this.modal.op) api.CancelOp(this.modal.op.id); },
    async exportJobs(req) {
      try { this.startOp(await api.ExportJobs(this.conn, { ids: req.ids || [], tube: req.tube || '', state: req.state || '' }), this.t('op.export')); } catch (e) { this.toast(errText(e), 'err'); }
    },
    async importJobs(tube) {
      try { this.startOp(await api.ImportJobs(this.conn, tube || ''), this.t('op.import')); } catch (e) { this.toast(errText(e), 'err'); }
    },

    // ---------- Console ----------
    async toggleConsole() {
      this.consoleOpen = !this.consoleOpen;
      if (this.consoleOpen) {
        const conn = this.conn;
        try {
          const st = await api.ConsoleState(conn);
          if (conn !== this.conn) return;
          this.consoleState = st;
          if (st.busy) this.consoleBusy = true;
        } catch (e) { this.toast(errText(e), 'err'); }
        // x-show displays the console in the next frame; before that it cannot get the focus.
        requestAnimationFrame(() => requestAnimationFrame(() => this.$refs.conInput?.focus()));
      }
    },
    async closeConsole(conn, sure = false) {
      if (!sure && await this.askHeld(conn, 'console')) return;
      await api.ConsoleClose(conn);
      if (conn !== this.conn) return;
      this.consoleState = {};
      this.consoleLog.push({ id: ++this.consoleSeq, cmd: this.t('con.disconnected'), reply: '', cls: 'muted' });
      await this.refreshOverview(true);
    },
    get consoleQuick() {
      const tb = this.tube || 'default';
      const q = ['stats', 'list-tubes', 'stats-tube ' + tb, 'use ' + tb, 'peek-ready', 'peek-delayed', 'peek-buried'];
      if (!this.ov?.readOnly) q.push('watch ' + tb, 'reserve-with-timeout 5', 'put 1024 0 60');
      return q;
    },
    get consoleNeedsBody() { return /^put\b/.test(this.consoleLine.trim()); },
    historyStep(d) {
      if (!this.history.length) return;
      this.historyPos = Math.max(0, Math.min(this.history.length, (this.historyPos < 0 ? this.history.length : this.historyPos) + d));
      this.consoleLine = this.history[this.historyPos] ?? '';
    },
    async consoleRun(line) { this.consoleLine = line; await this.consoleSend(); },
    async consoleSend() {
      const line = this.consoleLine.trim();
      if (!line || this.consoleBusy) return;
      const needsBody = this.consoleNeedsBody;
      const e = { id: ++this.consoleSeq, cmd: line, body: needsBody ? this.consoleBody : null, bodySize: needsBody ? textToBytes(this.consoleBody).length : 0, reply: '', cls: '', data: null, decoded: null, view: 0, error: '' };
      this.consoleLog.push(e);
      if (this.history[this.history.length - 1] !== line) this.history.push(line);
      this.historyPos = -1;
      this.consoleLine = '';
      this.consoleBusy = true;
      this.scrollConsole();
      const entry = this.consoleLog[this.consoleLog.length - 1];
      const conn = this.conn;
      try {
        const r = await api.ConsoleSend(conn, line, needsBody ? this.consoleBody : '', 'text');
        // The user may have switched to another connection meanwhile.
        if (!r || conn !== this.conn) return;
        entry.reply = r.reply + (r.millis >= 100 ? `  (${r.millis} ms)` : '');
        entry.cls = /^(INSERTED|USING|WATCHING|RESERVED|FOUND|OK|DELETED|RELEASED|BURIED|TOUCHED|KICKED|PAUSED)\b/.test(r.reply) ? 'ok' : 'err';
        entry.data = r.data;
        entry.decoded = r.decoded;
        this.consoleState = r.state;
        if (needsBody && entry.cls === 'ok') this.consoleBody = '';
        if (WRITE_VERBS.includes(line.split(/\s+/)[0])) this.refreshOverview(true);
      } catch (err) {
        if (conn !== this.conn) return;
        entry.error = errText(err);
        try { this.consoleState = await api.ConsoleState(conn); } catch (e2) { /* shown above */ }
      } finally {
        if (conn === this.conn) this.consoleBusy = false;
        this.scrollConsole();
        this.$nextTick(() => this.$refs.conInput?.focus());
      }
    },
    consoleCancel() { api.ConsoleCancel(this.conn); },
    scrollConsole() { this.$nextTick(() => { const el = this.$refs.conLog; if (el) el.scrollTop = el.scrollHeight; }); },
    startResize(ev) {
      const startY = ev.clientY, startH = this.consoleHeight;
      const move = (e) => { this.consoleHeight = Math.max(160, Math.min(window.innerHeight * 0.75, startH + startY - e.clientY)); };
      const up = () => { window.removeEventListener('mousemove', move); window.removeEventListener('mouseup', up); store.set('bsm-console-h', String(Math.round(this.consoleHeight))); };
      window.addEventListener('mousemove', move);
      window.addEventListener('mouseup', up);
    },

    // ---------- Layout ----------
    toggleSide() {
      this.sideCollapsed = !this.sideCollapsed;
      store.set('bsm-side', this.sideCollapsed ? 'collapsed' : '');
    },
    // startDrag resizes a pane with the mouse: the connection list and the
    // tube list from their right edge, the job panel from its left edge.
    startDrag(which, ev) {
      const el = this.$refs[which];
      if (!el || ev.button !== 0 || this.drag) return;
      const startX = ev.clientX, startW = el.getBoundingClientRect().width;
      this.drag = which;
      const move = (e) => {
        if (!(e.buttons & 1)) return up(); // released outside the window
        const dx = e.clientX - startX;
        this.widths[which] = clampWidth(which, which === 'detail' ? startW - dx : startW + dx, el.parentElement);
      };
      const up = () => {
        window.removeEventListener('mousemove', move);
        window.removeEventListener('mouseup', up);
        this.drag = null;
        saveWidths(this.widths);
      };
      window.addEventListener('mousemove', move);
      window.addEventListener('mouseup', up);
    },
    resetWidth(which) {
      this.widths[which] = null;
      saveWidths(this.widths);
    },

    // ---------- Keyboard ----------
    onKey(ev) {
      const tag = ev.target.tagName;
      const typing = tag === 'TEXTAREA' || tag === 'SELECT' || (tag === 'INPUT' && !['checkbox', 'radio', 'button'].includes(ev.target.type));
      const mod = ev.metaKey || ev.ctrlKey;
      // Keep keyboard focus inside an open dialog (the page behind is covered).
      if (ev.key === 'Tab' && this.modal.type) {
        const box = document.querySelector('.modal');
        const items = box ? [...box.querySelectorAll('button, input, select, textarea, [tabindex]')]
          .filter((el) => !el.disabled && el.tabIndex >= 0 && el.offsetParent !== null) : [];
        if (items.length) {
          const i = items.indexOf(document.activeElement);
          if (i < 0 || (ev.shiftKey && i === 0) || (!ev.shiftKey && i === items.length - 1)) {
            ev.preventDefault();
            items[ev.shiftKey ? items.length - 1 : 0].focus();
          }
        }
        return;
      }
      if (ev.key === 'Escape') {
        if (this.modal.type) { if (this.modal.type !== 'op' || this.modal.op?.finished) this.closeModal(); }
        else if (this.menu) this.menu = '';
        else if (this.detail.id) this.closeDetail();
        else this.selected = [];
        return;
      }
      // Enter confirms dialogs without a form of their own (forms submit themselves).
      if (ev.key === 'Enter' && ['hostKey', 'delete', 'clear', 'connDelete', 'disconnect'].includes(this.modal.type) && !['TEXTAREA', 'BUTTON'].includes(tag)) {
        ev.preventDefault(); this.confirmModal(); return;
      }
      if (ev.key === 'F5' || (mod && ev.key === 'r')) { ev.preventDefault(); this.refreshAll(); return; }
      if (mod && ev.key === '`') { ev.preventDefault(); if (this.ov) this.toggleConsole(); return; }
      // After the typing check: Ctrl+B moves the cursor back in macOS text fields.
      if (!typing && !this.modal.type && mod && (ev.key === 'b' || ev.key === 'B')) { ev.preventDefault(); this.toggleSide(); return; }
      if (typing || this.modal.type || !this.ov) return;
      if (mod && ev.key === 'g') { ev.preventDefault(); this.$refs.find?.focus(); }
      else if ((ev.key === 'Delete' || (ev.metaKey && ev.key === 'Backspace')) && this.selected.length && !this.ov.readOnly) this.openModal('delete', this.selected.slice());
      else if (mod && ev.key === 'a') { ev.preventDefault(); this.toggleAll(true); }
    },

    // ---------- Modals ----------
    openModal(type, key = '') {
      if (!type) return;
      document.activeElement?.blur?.(); // so Enter does not re-trigger the button that opened the modal
      this.menu = '';
      this.modal = { ...emptyModal(), type };
      if (Array.isArray(key)) this.modal.ids = key.slice();
      else this.modal.key = key;
    },
    closeModal() { this.modal = emptyModal(); },
    async confirmModal() {
      const m = this.modal;
      if (m.busy || (m.type === 'clear' && m.confirmText !== this.tube)) return;
      m.busy = true; m.error = '';
      const conn = this.conn;
      try {
        switch (m.type) {
          case 'put': {
            const r = await api.PutJob(conn, this.jobInput(m.form));
            this.closeModal();
            this.toast(this.t(r.buried ? 'toast.putBuried' : 'toast.put', { id: r.id, tube: m.form.tube }), r.buried ? 'err' : 'ok');
            await this.afterChange();
            break;
          }
          case 'edit': {
            const id = await api.UpdateJob(conn, Number(m.key), this.jobInput(m.form));
            this.closeModal();
            this.toast(this.t('toast.edited', { id }), 'ok');
            this.detail = { ...emptyDetail(), id };
            await this.afterChange();
            break;
          }
          case 'move': {
            const r = await api.MoveJobs(conn, m.ids, m.value.trim());
            this.closeModal();
            this.reportBulk(r, 'move');
            if (m.ids.includes(this.detail.id)) this.closeDetail();
            await this.afterChange();
            break;
          }
          case 'delete': {
            const r = await api.DeleteJobs(conn, m.ids);
            this.closeModal();
            this.reportBulk(r, 'delete');
            if (m.ids.includes(this.detail.id)) this.closeDetail();
            await this.afterChange();
            break;
          }
          case 'kick': {
            const n = await api.KickTube(conn, this.tube, Number(m.value) || 1);
            this.closeModal();
            this.toast(this.t('toast.kick', { n }), 'ok');
            await this.afterChange();
            break;
          }
          case 'pause': {
            const secs = this.tubeInfo?.pause > 0 ? 0 : Number(m.value) || 0;
            await api.PauseTube(conn, this.tube, secs);
            this.closeModal();
            await this.refreshOverview(true);
            break;
          }
          case 'clear': {
            const id = await api.ClearTube(conn, this.tube, m.value);
            this.startOp(id, this.t('op.clear', { state: this.t('state.' + m.value), tube: this.tube }));
            return;
          }
          case 'hostKey': {
            await api.TrustHostKey(conn, m.hostKey.fingerprint);
            this.closeModal();
            await this.connect();
            break;
          }
          case 'conn': {
            if (!this.checkConn()) return;
            const st = await api.SaveConnection(m.key, m.form);
            const name = m.form.name.trim();
            this.closeModal();
            if (m.key && m.key === this.conn) this.conn = name; // follow a rename
            await this.applyState(st);
            // Open a new connection; editing another one does not leave this page.
            if (!m.key) await this.selectConn(name);
            this.toast(this.t('conn.saved'), 'ok');
            break;
          }
          case 'disconnect': {
            this.closeModal();
            if (m.what === 'console') await this.closeConsole(m.key, true);
            else await this.disconnect(m.key, true);
            break;
          }
          case 'connDelete': {
            const st = await api.DeleteConnection(m.key);
            this.closeModal();
            if (this.conn === m.key) this.conn = '';
            await this.applyState(st);
            this.toast(this.t('conn.deleted'), 'ok');
            break;
          }
          default:
            this.closeModal();
        }
      } catch (e) {
        if (this.modal === m) m.error = errText(e);
        else this.toast(errText(e), 'err');
      } finally {
        m.busy = false;
      }
    },
    jobInput(f) {
      return { tube: f.tube.trim(), pri: Number(f.pri) || 0, delay: Number(f.delay) || 0, ttr: Number(f.ttr) || 0, body: f.body, encoding: f.encoding, ready: !!f.ready };
    },

    // ---------- Helpers ----------
    toast(text, kind = 'info') {
      const id = ++this.toastSeq;
      this.toasts = this.toasts.concat({ id, text, kind }).slice(-4);
      setTimeout(() => { this.toasts = this.toasts.filter((x) => x.id !== id); }, kind === 'err' ? 8000 : 3000);
    },
  }));
});
