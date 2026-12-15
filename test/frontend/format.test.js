// Display helpers and the conversions of the job body editor (format.js).
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const { load } = require('./harness.js');

const { run } = load();
const call = (name, ...args) => run(`(...a) => ${name}(...a)`)(...args);
const text = (html) => html.replace(/<[^>]+>/g, '').replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&quot;/g, '"').replace(/&#39;/g, "'").replace(/&amp;/g, '&');

test('highlighting keeps the text and never lets markup through', () => {
  const json = `App\\Job {\n  protected "a<b>": "x & \\"y\\"", /* <i>note</i> */\n  "n": -1.5e+3, "t": true, "z": null\n}`;
  const html = call('highlight', json, 'json');
  assert.equal(text(html), json);
  for (const cls of ['tk-key', 'tk-str', 'tk-com', 'tk-lit', 'tk-num', 'tk-cls']) assert.ok(html.includes(cls), cls);
  assert.ok(!/<(?!\/?span)/.test(html));
  const xml = `<a:b id="1&2" x='y'><!-- <script> --> t </a:b><br/>`;
  const x = call('highlight', xml, 'xml');
  assert.equal(text(x), xml);
  assert.ok(!/<(?!\/?span)/.test(x));
  assert.equal(call('highlight', '<b>', 'text'), '&lt;b&gt;');
  assert.equal(call('highlight', null, 'json'), '');
  const big = '"' + 'a'.repeat(200 * 1024) + '"';
  assert.ok(!call('highlight', big, 'json').includes('span'), 'large texts are not highlighted');
});

test('highlighting does not stall on long words', () => {
  const t = Date.now();
  call('highlight', 'a'.repeat(120 * 1024), 'json');
  assert.ok(Date.now() - t < 3000);
});

test('durations, numbers and sizes', () => {
  for (const [s, want] of [[0, '0s'], [-5, '0s'], [59.6, '1m'], [192, '3m 12s'], [7200, '2h'], [7500, '2h 5m'], [86400, '1d'], [273600, '3d 4h'], [null, ''], ['x', '']]) assert.equal(call('fmtDur', s), want, String(s));
  for (const [n, want] of [[1234567, '1,234,567'], ['12000', '12,000'], [null, ''], ['', ''], ['abc', 'abc'], [0, '0']]) assert.equal(call('fmtNum', n), want);
  for (const [n, want] of [[0, '0 B'], [1536, '1.5 KB'], [20480, '20 KB'], [5 * 1024 ** 4, '5120 GB'], [null, '']]) assert.equal(call('fmtSize', n), want);
});

test('body conversions are exact', () => {
  run('globalThis.__bytes = Uint8Array.from({ length: 70000 }, (_, i) => i % 256)');
  assert.equal(run("bytesToB64(b64ToBytes(bytesToB64(__bytes))) === bytesToB64(__bytes)"), true);
  assert.equal(run("bytesToHex(hexToBytes(bytesToHex(__bytes))) === bytesToHex(__bytes)"), true);
  assert.equal(run("bytesToHex(__bytes).split('\\n')[1]"), '10 11 12 13 14 15 16 17 18 19 1a 1b 1c 1d 1e 1f');
  assert.equal(run("bytesToText(b64ToBytes(' 5Lit\\n5paH '))"), '中文');
  assert.equal(run('bytesToText(new Uint8Array([0xff]))'), null);
  assert.equal(run("bytesToHex(hexToBytes('0x41 0X42'))"), '41 42');
  for (const bad of ['abc', 'zz']) assert.throws(() => run(`hexToBytes('${bad}')`));
});

test('JSON is re-indented without touching its values', () => {
  const src = ' {"id":12345678901234567890, "f":1.0,"e":[ ],"o":{ },"a":[1,{"s":"a, b: {\\"x\\"} \\\\"}],"n":null}';
  assert.equal(call('indentJSON', src, 2), `{
  "id": 12345678901234567890,
  "f": 1.0,
  "e": [],
  "o": {},
  "a": [
    1,
    {
      "s": "a, b: {\\"x\\"} \\\\"
    }
  ],
  "n": null
}`);
  assert.equal(call('indentJSON', src, 0), '{"id":12345678901234567890,"f":1.0,"e":[],"o":{},"a":[1,{"s":"a, b: {\\"x\\"} \\\\"}],"n":null}');
  for (const one of ['"x y"', '-1', '[]']) assert.equal(call('indentJSON', one, 2), one);
  const long = '{"a":"' + 'x\\n'.repeat(5e6) + '"}';
  assert.ok(call('indentJSON', long, 0) === long, 'very long strings');
  assert.throws(() => call('indentJSON', '{a:1}', 2));
});
