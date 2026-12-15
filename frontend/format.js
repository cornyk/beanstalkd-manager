// Display helpers: syntax highlighting of decoded job bodies, durations, numbers.

function escapeHtml(s) {
  return String(s).replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
}

// Bodies larger than this are shown without highlighting (it gets slow).
const HIGHLIGHT_LIMIT = 128 * 1024;

// JSON-like text as rendered by the backend: JSON, PHP and MessagePack trees
// (with `Class {` prefixes, /* comments */ and protected/private markers).
// Class names only start at a word boundary and are at most 200 characters:
// otherwise a long run of letters makes the regex backtrack for ages.
const JSON_TOKENS = /("(?:[^"\\\n]|\\.)*")(\s*:)?|(\/\*.*?\*\/)|\b(true|false|null)\b|(-?\b\d+(?:\.\d+)?(?:[eE][+-]?\d+)?\b)|\b(protected|private)\b|(\b[A-Za-z_][\w\\]{0,200}(?=\s*\{))/g;

function highlightJSON(text) {
  let out = '';
  let last = 0;
  text.replace(JSON_TOKENS, (m, str, colon, comment, lit, num, vis, cls, offset) => {
    out += escapeHtml(text.slice(last, offset));
    if (str) out += colon ? `<span class="tk-key">${escapeHtml(str)}</span>${colon}` : `<span class="tk-str">${escapeHtml(str)}</span>`;
    else if (comment) out += `<span class="tk-com">${escapeHtml(comment)}</span>`;
    else if (lit) out += `<span class="tk-lit">${lit}</span>`;
    else if (num) out += `<span class="tk-num">${num}</span>`;
    else if (vis) out += `<span class="tk-com">${vis}</span>`;
    else if (cls) out += `<span class="tk-cls">${escapeHtml(cls)}</span>`;
    last = offset + m.length;
    return m;
  });
  return out + escapeHtml(text.slice(last));
}

const XML_TOKENS = /(<\/?)([\w:.-]+)|([\w:.-]+)(=)("[^"]*"|'[^']*')|(\/?>)|(<!--[\s\S]*?-->)/g;

function highlightXML(text) {
  let out = '';
  let last = 0;
  text.replace(XML_TOKENS, (m, open, tag, attr, eq, val, close, comment, offset) => {
    out += escapeHtml(text.slice(last, offset));
    if (tag) out += `${escapeHtml(open)}<span class="tk-key">${escapeHtml(tag)}</span>`;
    else if (attr) out += `<span class="tk-cls">${escapeHtml(attr)}</span>${eq}<span class="tk-str">${escapeHtml(val)}</span>`;
    else if (close) out += escapeHtml(close);
    else if (comment) out += `<span class="tk-com">${escapeHtml(comment)}</span>`;
    last = offset + m.length;
    return m;
  });
  return out + escapeHtml(text.slice(last));
}

function highlight(text, syntax) {
  if (text == null) return '';
  if (text.length > HIGHLIGHT_LIMIT) return escapeHtml(text);
  if (syntax === 'json') return highlightJSON(text);
  if (syntax === 'xml') return highlightXML(text);
  return escapeHtml(text);
}

// indentJSON re-indents JSON text (0: on one line). Only the white space
// changes: parsing and writing it again would round large numbers such as
// 64-bit IDs and turn 1.0 into 1. It throws when the text is not JSON.
function indentJSON(text, indent) {
  JSON.parse(text);
  const pad = () => (indent ? '\n' + ' '.repeat(depth * indent) : '');
  let out = '', depth = 0, empty = false; // empty: an object or array has just been opened
  for (let i = 0; i < text.length;) {
    const c = text[i];
    if (c <= ' ') { i++; continue; }
    let end = i + 1;
    if (c === '"') { // no regular expression: very long strings overflow its stack
      while (text[end] !== '"') end += text[end] === '\\' ? 2 : 1;
      end++;
    } else if (!'{}[],:'.includes(c)) while (end < text.length && !' \t\r\n{}[],:'.includes(text[end])) end++;
    if (c === '}' || c === ']') {
      depth--;
      out += (empty ? '' : pad()) + c; // empty ones stay on one line
    } else {
      if (empty) out += pad();
      if (c === '{' || c === '[') { depth++; out += c; }
      else if (c === ',') out += c + pad();
      else if (c === ':') out += indent ? ': ' : ':';
      else out += text.slice(i, end);
    }
    empty = c === '{' || c === '[';
    i = end;
  }
  return out;
}

// Durations in seconds: "45s", "3m 12s", "2h 5m", "3d 4h".
function fmtDur(sec) {
  if (sec == null || isNaN(sec)) return '';
  sec = Math.max(0, Math.round(sec));
  if (sec < 60) return sec + 's';
  const d = Math.floor(sec / 86400), h = Math.floor((sec % 86400) / 3600), m = Math.floor((sec % 3600) / 60), s = sec % 60;
  if (d) return d + 'd' + (h ? ' ' + h + 'h' : '');
  if (h) return h + 'h' + (m ? ' ' + m + 'm' : '');
  return m + 'm' + (s ? ' ' + s + 's' : '');
}

function fmtNum(n) {
  if (n == null || n === '' || isNaN(n)) return n ?? '';
  return Number(n).toLocaleString('en-US');
}

function fmtSize(n) {
  if (n == null || isNaN(n)) return '';
  const u = ['B', 'KB', 'MB', 'GB'];
  let i = 0;
  while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
  return (i === 0 ? n : n.toFixed(n < 10 ? 1 : 0)) + ' ' + u[i];
}

// Base64 <-> text / hex for the body editor (UTF-8 aware).
function b64ToBytes(b64) {
  const bin = atob(b64.replace(/\s+/g, ''));
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}
function bytesToB64(bytes) {
  let bin = '';
  for (let i = 0; i < bytes.length; i += 0x8000) bin += String.fromCharCode.apply(null, bytes.subarray(i, i + 0x8000));
  return btoa(bin);
}
function bytesToHex(bytes) {
  const parts = [];
  for (let i = 0; i < bytes.length; i++) parts.push(bytes[i].toString(16).padStart(2, '0'));
  // 16 bytes per line, like the hex view.
  const lines = [];
  for (let i = 0; i < parts.length; i += 16) lines.push(parts.slice(i, i + 16).join(' '));
  return lines.join('\n');
}
function hexToBytes(hex) {
  const clean = hex.replace(/0x/gi, '').replace(/\s+/g, '');
  if (clean.length % 2 || /[^0-9a-f]/i.test(clean)) throw new Error('hex');
  const out = new Uint8Array(clean.length / 2);
  for (let i = 0; i < out.length; i++) out[i] = parseInt(clean.substr(i * 2, 2), 16);
  return out;
}
// bytesToText returns the text, or null when the bytes are not valid UTF-8.
function bytesToText(bytes) {
  try { return new TextDecoder('utf-8', { fatal: true }).decode(bytes); } catch (e) { return null; }
}
function textToBytes(text) { return new TextEncoder().encode(text); }
