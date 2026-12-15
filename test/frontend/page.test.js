// Every Alpine expression in index.html must compile, and the names it uses
// must exist: a typo there shows only as a dead button or an empty field.
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { load, html, scripts, ROOT } = require('./harness.js');

const GLOBALS = new Set(['$event', '$refs', '$el', '$nextTick', '$watch', '$dispatch', 'true', 'false', 'null', 'undefined',
  'typeof', 'in', 'of', 'new', 'return', 'if', 'else', 'const', 'let', 'instanceof', 'Math', 'Number', 'String', 'Object',
  'Array', 'JSON', 'Date', 'document', 'window', 'event', 'isNaN', 'decodeURIComponent', 'encodeURIComponent']);

// names returns the variables an expression uses (no properties, no keys).
function names(expr) {
  const found = [];
  const params = new Set();
  // Template literals: keep only the ${…} parts.
  let code = expr.replace(/`(?:[^`\\]|\\.)*`/g, (s) => ' (' + [...s.matchAll(/\$\{([^}]*)\}/g)].map((m) => m[1]).join('),(') + ') ');
  code = code.replace(/'(?:[^'\\]|\\.)*'|"(?:[^"\\]|\\.)*"/g, "''").replace(/([(,=:]\s*)\/(?:[^/\\\s]|\\.)+\/[gimu]*/g, "$1''");
  for (const m of code.matchAll(/\(?([\w$,\s]+)\)?\s*=>/g)) for (const p of m[1].split(',')) params.add(p.trim());
  for (const m of code.matchAll(/[A-Za-z_$][\w$]*/g)) {
    const before = code.slice(0, m.index).trimEnd();
    const after = code.slice(m.index + m[0].length).trimStart();
    if (/[\w$]$/.test(code.slice(0, m.index))) continue; // the e of 1e3
    if (before.endsWith('.') && !before.endsWith('...')) continue;
    if (after.startsWith(':') && /[{,]$/.test(before)) continue;
    if (!params.has(m[0])) found.push(m[0]);
  }
  return found;
}

// compile does what Alpine does with an expression: the value of a statement is
// assigned, so only "if", "let" and "const" may start one.
function compile(expr, statement) {
  const block = statement && (/^\s*if.*\(.*\)/.test(expr) || /^\s*(let|const)\s/.test(expr));
  return new Function(`with (this) { const r = ${block ? `(async () => { ${expr} })()` : expr} }`);
}

// attributes lists the Alpine attributes with the loop variables they can see.
function attributes() {
  const out = [];
  const stack = [];
  const VOID = new Set(['input', 'br', 'img', 'meta', 'link', 'hr', 'path']);
  const body = html.replace(/<!--[\s\S]*?-->/g, (c) => c.replace(/[^\n]/g, ' ')).replace(/<script[\s\S]*?<\/script>/g, (c) => c.replace(/[^\n]/g, ' '));
  for (const m of body.matchAll(/<(\/?)([a-zA-Z][\w-]*)((?:[^>"']|"[^"]*"|'[^']*')*)>/g)) {
    const [, close, tag, attrs] = m;
    const line = body.slice(0, m.index).split('\n').length;
    if (close) {
      const top = stack.pop();
      assert.equal(top?.tag, tag, `index.html:${line}: </${tag}> closes <${top?.tag}> of line ${top?.line}`);
      continue;
    }
    const vars = [];
    const list = [...attrs.matchAll(/([@:\w.-]+)="([^"]*)"/g)].map((a) => [a[1], a[2].replace(/&quot;/g, '"').replace(/&amp;/g, '&').replace(/&lt;/g, '<').replace(/&gt;/g, '>')]);
    for (const [k, v] of list) if (k === 'x-for') vars.push(...v.split(/\s+(?:in|of)\s+/)[0].replace(/[()\s]/g, '').split(','));
    const scope = stack.flatMap((s) => s.vars).concat(vars);
    for (const [name, value] of list) if (/^(@|:|x-)/.test(name)) out.push({ line, name, value, scope });
    if (!VOID.has(tag) && !attrs.trimEnd().endsWith('/')) stack.push({ tag, line, vars });
  }
  assert.deepEqual(stack, [], 'elements left open');
  return out;
}

test('index.html: expressions compile and use existing names', () => {
  const { ui, run } = load();
  const isGlobal = (n) => run(`typeof ${n} !== 'undefined'`); // functions and constants of the scripts
  const attrs = attributes();
  assert.ok(attrs.length > 150, `only ${attrs.length} Alpine attributes found`);
  const refs = new Set(attrs.filter((a) => a.name === 'x-ref').map((a) => a.value));
  const problems = [];
  for (const { line, name, value, scope } of attrs) {
    if (['x-ref', 'x-cloak', 'x-data', 'x-teleport'].includes(name) || name.startsWith('x-transition')) continue;
    const at = `index.html:${line} ${name}="${value}"`;
    const expr = name === 'x-for' ? value.split(/\s+(?:in|of)\s+/).slice(1).join(' in ') : value;
    const statement = name.startsWith('@') || name.startsWith('x-on') || ['x-init', 'x-effect'].includes(name);
    if (!expr.trim()) { if (!statement) problems.push(`${at}: empty`); continue; }
    try {
      compile(expr, statement);
    } catch (e) { problems.push(`${at}: ${e.message}`); continue; }
    if (name.startsWith('x-model')) assert.doesNotThrow(() => new Function(`with (this) { ${expr} = 1 }`), at);
    for (const n of names(expr)) if (!(n in ui) && !scope.includes(n) && !GLOBALS.has(n) && !isGlobal(n)) problems.push(`${at}: ${n} does not exist`);
    for (const r of expr.matchAll(/\$refs\.(\w+)/g)) if (!refs.has(r[1])) problems.push(`${at}: no element has x-ref="${r[1]}"`);
  }
  assert.deepEqual(problems, []);
});

test('the scripts only use $refs that index.html defines', () => {
  const refs = new Set([...html.matchAll(/x-ref="(\w+)"/g)].map((m) => m[1]));
  for (const s of scripts.filter((x) => !x.startsWith('vendor/'))) {
    for (const m of fs.readFileSync(path.join(ROOT, s), 'utf8').matchAll(/\$refs\.(\w+)/g)) assert.ok(refs.has(m[1]), `${s}: ${m[0]}`);
  }
});

test('every icon used exists', () => {
  const { run } = load();
  const files = scripts.filter((x) => !x.startsWith('vendor/')).map((s) => path.join(ROOT, s)).concat(path.join(ROOT, 'index.html'));
  const used = new Set(files.flatMap((f) => [...fs.readFileSync(f, 'utf8').matchAll(/\bicon\('([\w-]+)'/g)].map((m) => m[1])));
  assert.ok(used.size > 10);
  const known = run('Object.keys(ICON_PATHS)');
  for (const n of used) assert.ok(known.includes(n), `icon ${n}`);
  for (const n of known) assert.match(run('icon')(n, 20), /^<svg[^>]*20[^>]*>.+<\/svg>$/s, n);
});

test('languages: detection, fallback, placeholders and plurals', () => {
  const { run } = load();
  for (const [from, to] of [['zh-Hant-TW', 'zh-TW'], ['zh_HK', 'zh-TW'], ['zh', 'zh-CN'], ['zh-Hans', 'zh-CN'], ['de-DE', 'en'], ['', '']]) {
    assert.equal(run(`normalizeLang(${JSON.stringify(from)})`), to, from);
  }
  for (const [languages, want] of [[['zh-TW', 'en'], 'zh-TW'], [['fr'], 'en'], [[], 'en']]) {
    assert.equal(load({ languages }).ui.lang, want);
  }
  run("MESSAGES.en['x.n'] = 'one {n}|many {n} {other}'; MESSAGES['zh-CN']['x.only'] = 'zh'");
  assert.equal(run("translate('en', 'x.n', { n: 1 })"), 'one 1');
  assert.equal(run("translate('en', 'x.n', { n: 2 })"), 'many 2 {other}');
  assert.equal(run("translate('en', 'x.only')"), 'zh');
  assert.equal(run("translate('en', 'x.none')"), 'x.none');
});
