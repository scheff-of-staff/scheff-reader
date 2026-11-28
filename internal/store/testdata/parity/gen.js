#!/usr/bin/env node
// Generates parity goldens for internal/store from the n8n workflows
// scheff-reader replaces. It runs each workflow's own JavaScript (read
// straight from the exported workflow JSON) against a small synthetic
// vault at a fixed clock, and records the resulting files.
//
//   node gen.js <scheffofstaff>/workflows <this dir>
//
// Output (committed):
//   base/                 the fixture vault every scenario starts from
//   <scenario>/over/      files that replace base/ for this scenario
//   <scenario>/out/       the vault after the workflow ran
//   <scenario>/result.json  the workflow's return value, or {"error"}
//
// Fixtures are synthetic. Never put real vault content here.

'use strict';
const fs = require('fs');
const path = require('path');
const os = require('os');

const [, , wfDir, outDir] = process.argv;
if (!wfDir || !outDir) {
  console.error('usage: node gen.js <workflows dir> <out dir>');
  process.exit(2);
}

const FIXED = '2026-11-22T10:00:00.000Z';
const RealDate = Date;
class FixedDate extends RealDate {
  constructor(...a) { if (a.length === 0) super(FIXED); else super(...a); }
  static now() { return RealDate.parse(FIXED); }
}

function codeOf(file) {
  const w = JSON.parse(fs.readFileSync(path.join(wfDir, file), 'utf8'));
  const nodes = w.nodes.filter(n => n.type === 'n8n-nodes-base.code');
  if (nodes.length !== 1) throw new Error(file + ': expected one Code node');
  return nodes[0].parameters.jsCode;
}

// ── base fixture vault ───────────────────────────────────────────────
const BASE = {
  '07_Reading/queue/2026-11-01-alpha-old.md':
    '---\nkind: reading-item\nurl: "https://example.org/alpha"\ntitle: "Alpha old"\nsource: web\ninterest: "Space"\nscore: 8\nvalidity: 0.7\nadded_at: 2026-11-01T06:30:00.000Z\npublished_at: ""\npeople: []\nvia: direct\n---\n\n## Alpha old\n\nAn old item.\n\n[Read the source ↗](https://example.org/alpha)\n',
  '07_Reading/queue/2026-11-20-beta.md':
    '---\nkind: reading-item\nurl: "https://example.org/beta"\ntitle: "Beta \\"quoted\\""\nsource: rss\ninterest: "Security"\nscore: 9\nvalidity: 0.81\nadded_at: 2026-11-20T06:30:00.000Z\npublished_at: "2026-11-19"\npeople: ["A. Writer"]\nvia: direct\nextra_unknown: keep me\n---\n\n## Beta "quoted"\n\nSummary of beta.\n\n- point one\n- point two\n\n[Read the source ↗](https://example.org/beta)\n',
  '07_Reading/queue/2026-11-05-gamma.md':
    '---\nkind: reading-item\nurl: "https://example.org/gamma-queue"\ntitle: "Gamma (queue copy)"\nsource: web\ninterest: "Space"\nscore: 7\nvalidity: 0.5\nadded_at: 2026-11-21T06:30:00.000Z\npublished_at: ""\npeople: []\nvia: wayback\n---\n\n## Gamma (queue copy)\n\n[Read the source ↗](https://example.org/gamma-queue)\n',
  '07_Reading/saved/2026-11-05-gamma.md':
    '---\nsaved_at: 2026-11-05T12:00:00.000Z\nsource_digest: 07_Reading/2026-11-05.md\nurl: "https://example.org/gamma"\ninterest: "Space"\nscore: 8\nkind: reading-saved\nsource: brief\ncapture_source: brief\nsource_brief: 01_Daily/2026-11-05.md\nreason: "Looked useful"\n---\n\n## Gamma\n\n*Interest:* Space  ·  *Relevance:* 8/10\n\n- a bullet\n\n[Read the source ↗](https://example.org/gamma)\n',
  '07_Reading/archive/2026-11-15-delta.md':
    '---\nkind: reading-item\nurl: "https://example.org/delta"\ntitle: "Delta"\nsource: web\ninterest: "Space"\nscore: 7\nvalidity: 0.6\nadded_at: 2026-11-15T06:30:00.000Z\npublished_at: ""\npeople: []\nvia: direct\narchived_at: 2026-11-16T08:00:00.000Z\narchive_reason: discarded\n---\n\n## Delta\n\n[Read the source ↗](https://example.org/delta)\n',
  '07_Reading/2026-11-05.md':
    '---\ndate: 2026-11-05\nkind: reading\nsaved: ["https://example.org/gamma", "https://example.org/other"]\ndiscarded: []\n---\n\n# Reading — 2026-11-05\n',
  '07_Reading/discarded_urls.txt': '# one URL per line\nhttps://example.org/old-discard\n',
  '07_Reading/gather_state.json': '{\n  "legacy_imported": "2026-11-16T02:54:51.117Z"\n}\n',
  '06_Reference/interests.md':
    '---\ntype: reference\nnotes: |\n  Topics for the reading list.\n  - not a bullet, inside front matter\n---\n\n## Work\n- Security\n- AI safety\n\n## Added via chat\n- Space\n\n## Later\n* Particle accelerators\n- https://example.org/not-a-topic\n',
  '06_Reference/reading_sources.md':
    '# Feeds, one per line\nhttps://feeds.example.org/a.xml\n  https://feeds.example.org/b.xml  \nhttps://feeds.example.org/c?points=250   # trailing comment\nnot a url\n',
};
const NO_HEADING_INTERESTS = '---\ntype: reference\n---\n\n## Work\n- Security\n';

// ── full gather run (network faked) ───────────────────────────────────
// Read by gen.js and by the Go gather test, so both sides use the same
// fakes. Web results are keyed by query, RSS seeds by "seeds".
const RSS = `<?xml version="1.0"?><rss version="2.0"><channel><title>Feed</title>
<item><title><![CDATA[Rocket &amp; launch <b>news</b>]]></title><link>https://news.example.org/rocket#utm</link><pubDate>Sat, 21 Nov 2026 08:00:00 GMT</pubDate><description><![CDATA[<p>A rocket &quot;flew&quot; &nbsp;today.</p>]]></description></item>
<item><title>Old story</title><link>https://news.example.org/old</link><pubDate>Mon, 02 Nov 2026 08:00:00 GMT</pubDate><description>Too old</description></item>
<item><title>Seen already</title><link>https://example.org/beta</link><pubDate>Sat, 21 Nov 2026 09:00:00 GMT</pubDate></item>
<item><title>Undated item</title><link>https://news.example.org/undated</link><description>No date &lt;here&gt;</description></item>
<item><title>Not http</title><link>ftp://news.example.org/x</link></item>
</channel></rss>`;
const ATOM = `<?xml version="1.0"?><feed xmlns="http://www.w3.org/2005/Atom"><title>Atom</title>
<entry><title type="html">Collider upgrade</title><link rel="alternate" href="https://atom.example.org/collider"/><published>2026-11-21T12:00:00Z</published><summary>Bigger beams.</summary></entry>
<entry><title>Quantum thing</title><link href="https://atom.example.org/quantum"/><updated>2026-11-20T00:00:00Z</updated><content>Some content</content></entry>
</feed>`;
const doc = (url, title, weight, validity, extra) => Object.assign({ source: { provider: 'tavily', url, via: 'direct' }, title, mime: 'text/html', text: 'x', summary: 'Summary of ' + title, people: [], published_at: '', weight, validity }, extra || {});
const FAKES = {
  feeds: { 'https://feeds.example.org/rss.xml': RSS, 'https://feeds.example.org/atom.xml': ATOM },
  web: {
    'Security': { docs: [
      doc('https://sec.example.org/a', 'Sec A', 0.95, 0.9, { people: ['P1', 'P2'], published_at: '2026-11-20' }),
      doc('https://sec.example.org/b#frag', 'Sec B', 0.9, 0.8),
      doc('https://sec.example.org/c', 'Sec C', 0.85, 0.95),
      doc('https://sec.example.org/d', 'Sec D', 0.8, 0.99, { source: { provider: 'tavily', url: 'https://sec.example.org/d', via: 'wayback' } }),
      doc('https://example.org/alpha', 'Already seen', 0.99, 0.99),
    ], errors: [{ url: 'https://sec.example.org/e', stage: 'process', message: 'score: model timeout' }, { url: 'https://sec.example.org/f', stage: 'fetch', message: 'HTTP 403' }] },
    'AI safety': { docs: [doc('https://ai.example.org/low', 'Too weak', 0.6, 0.9), doc('https://ai.example.org/untitled', '', 0.7, 0.4)], errors: [] },
    'Space': { docs: [doc('https://news.example.org/rocket', 'Rocket (web)', 0.95, 0.7)], errors: [] },
    'Particle accelerators': { error: 'forager HTTP 500: boom' },
  },
  seeds: { docs: [doc('https://news.example.org/rocket', 'Rocket (fetched)', 0.8, 0.9, { people: ['Ann'], published_at: '2026-11-21', source: { provider: 'seeds', url: 'https://news.example.org/rocket', via: 'direct' } })], errors: [] },
  llm: { matches: [
    { item: 1, interest: 'Space', score: 8 },
    { item: 2, interest: 'Security', score: 6 },
    { item: 3, interest: 'Particle accelerators', score: '9' },
    { item: 4, interest: 'Knitting', score: 10 },
    { item: 9, interest: 'Space', score: 10 },
  ] },
};
const FEEDS_FILE = 'https://feeds.example.org/rss.xml\nhttps://feeds.example.org/atom.xml\nhttps://feeds.example.org/missing.xml\n';

// Network functions appended after the gather code: function
// declarations are hoisted and the last one wins, so these replace the
// real request / llmJSON / gather everywhere in it.
const FAKE_NETWORK = `
function request(method, urlStr, headers, body, timeoutMs) {
  globalThis.__cap.requests.push({ method, url: urlStr, headers, timeoutMs });
  const t = globalThis.__fakes.feeds[urlStr];
  return Promise.resolve(t === undefined ? { status: 404, text: 'not found' } : { status: 200, text: t });
}
async function llmJSON(system, user, maxTokens) {
  globalThis.__cap.llm.push({ system, user, maxTokens });
  return JSON.parse(JSON.stringify(globalThis.__fakes.llm));
}
async function gather(body) {
  globalThis.__cap.gathers.push(JSON.parse(JSON.stringify(body)));
  const f = body.seeds ? globalThis.__fakes.seeds : globalThis.__fakes.web[body.queries[0]];
  if (f.error) throw new Error(f.error);
  return JSON.parse(JSON.stringify(f));
}
`;

// ── newsletter run (reading_email's code; model faked) ─────────────
const b64u = (t) => Buffer.from(t, 'utf8').toString('base64').replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
const gmailMsg = (id, headers, plain, html) => ({ id, threadId: 't-' + id, payload: { mimeType: 'multipart/alternative',
  headers: Object.entries(headers).map(([name, value]) => ({ name, value })),
  parts: [].concat(plain != null ? [{ mimeType: 'text/plain', body: { data: b64u(plain) } }] : [],
                   html != null ? [{ mimeType: 'text/html', body: { data: b64u(html) } }] : []) } });
const LONG = ' Plenty of newsletter text to pass the two hundred character floor. '.repeat(4);
const NEWSLETTER_MSGS = [
  gmailMsg('nl-direct', { From: 'TLDR <Hello@TLDR.example>', Subject: 'Fwd: Re: TLDR Daily' },
    'plain fallback',
    '<html><style>.x{}</style><body><p>Top <a href="https://news.example/one" class="l">Story &amp; <b>one</b></a></p>' +
    '<p><a href=\'https://tldr.example/web/1\'>View online</a></p><div>' + LONG + '</div><script>x()</script></body></html>'),
  gmailMsg('nl-fwd', { From: 'Me <me@personal.example>', Subject: 'Fwd: Weekly' },
    'Notes first.\n\n---------- Forwarded message ---------\nFrom: Writer <News@Sub.Substack.example>\nDate: Fri\n\n' + LONG + '\nRead it on the web (https://sub.substack.example/p/weekly)', null),
  gmailMsg('nl-stranger', { From: 'Spam <spam@bad.example>', Subject: 'Buy now' }, LONG, null),
  gmailMsg('nl-short', { From: 'TLDR <hello@tldr.example>', Subject: 'Tiny' }, 'too short', null),
  gmailMsg('nl-llmfail', { From: 'TLDR <hello@tldr.example>', Subject: 'Broken' }, LONG, null),
];
const NEWSLETTER_LLM = {
  'TLDR Daily': { stories: [
    { title: 'Story one, rewritten', highlight: ' What happened. Why it matters. ', url: 'https://news.example/one).', score: 8.6, interest: 'Security' },
    { title: 'Linkless but good', highlight: 'H2', url: '', score: 7, interest: 'Not an interest' },
    { title: 'Weak', highlight: 'H3', url: 'https://news.example/weak', score: 3, interest: 'Space' },
    { title: 'Seen before', highlight: 'H4', url: 'https://example.org/beta', score: 9, interest: 'Space' },
    { title: '', highlight: 'no title', url: 'https://news.example/x', score: 9, interest: '' },
    { title: 'Story one, rewritten', highlight: 'same title again', url: 'https://news.example/two', score: 12, interest: 'AI safety' },
    { title: 'Seventh is cut', highlight: 'H7', url: 'https://news.example/seven', score: 9, interest: '' },
  ] },
  'Weekly': { stories: [{ title: 'Weekly lead', highlight: 'Lead.', url: '', score: 6, interest: 'Space' }] },
};
const NEWSLETTER_SENDERS = '---\ntype: reference\n---\n\n- hello@tldr.example\n* @substack.example   note after\n';
const NEWSLETTER_SEEN = '{\n  "ids": {\n    "old-id": {\n      "at": "2026-11-01T00:00:00.000Z",\n      "sender": "x@y.example",\n      "result": "included"\n    }\n  }\n}\n';
const FAKE_LLM = `
function llm(system, user) {
  globalThis.__cap.llm.push({ system, user });
  const subj = (user.match(/\\nSUBJECT: (.*)\\n/) || [])[1];
  if (subj === 'Broken') return Promise.reject(new Error('llm HTTP 500: upstream down'));
  return Promise.resolve(JSON.parse(JSON.stringify(globalThis.__nlFakes[subj] || { stories: [] })));
}
`;

// ── scenarios ─────────────────────────────────────────────────────────
const tok = 'tok';
const envProxy = new Proxy({}, { get: () => tok });
const triage = (item_path, action) => ({ wf: 'reading_triage.json', body: { item_path, action } });
const SCENARIOS = {
  triage_save_queue: triage('07_Reading/queue/2026-11-20-beta.md', 'save'),
  triage_done_queue: triage('07_Reading/queue/2026-11-20-beta.md', 'done'),
  triage_discard_queue: triage('07_Reading/queue/2026-11-20-beta.md', 'discard'),
  triage_restore_archive: triage('07_Reading/archive/2026-11-15-delta.md', 'restore'),
  triage_save_archive: triage('07_Reading/archive/2026-11-15-delta.md', 'save'),
  triage_save_name_clash: triage('07_Reading/queue/2026-11-05-gamma.md', 'save'),
  triage_save_saved_in_place: triage('07_Reading/saved/2026-11-05-gamma.md', 'save'),
  triage_done_saved_refused: triage('07_Reading/saved/2026-11-05-gamma.md', 'done'),
  triage_restore_queue_refused: triage('07_Reading/queue/2026-11-20-beta.md', 'restore'),
  triage_bad_path: triage('07_Reading/queue/../saved/x.md', 'save'),
  triage_missing: triage('07_Reading/queue/2026-01-01-nope.md', 'save'),
  untriage_with_digest: { wf: 'reading_untriage.json', body: { saved_path: '07_Reading/saved/2026-11-05-gamma.md' } },
  untriage_missing: { wf: 'reading_untriage.json', body: { saved_path: '07_Reading/saved/2026-01-01-nope.md' } },
  interests_add_existing_heading: { wf: 'reading_interests_update.json', body: { action: 'add', topic: '  Quantum   computing ' } },
  interests_add_new_heading: { wf: 'reading_interests_update.json', body: { action: 'add', topic: 'Quantum computing' }, over: { '06_Reference/interests.md': NO_HEADING_INTERESTS } },
  interests_add_duplicate: { wf: 'reading_interests_update.json', body: { action: 'add', topic: 'ai SAFETY' } },
  interests_add_url_refused: { wf: 'reading_interests_update.json', body: { action: 'add', topic: 'see www.example.org' } },
  interests_remove: { wf: 'reading_interests_update.json', body: { action: 'remove', topic: 'particle ACCELERATORS' } },
  interests_remove_missing: { wf: 'reading_interests_update.json', body: { action: 'remove', topic: 'Knitting' } },
  gather_write_and_age: { gather: true },
  gather_full: { full: true, over: { '06_Reference/reading_sources.md': FEEDS_FILE } },
  newsletter: { newsletter: true, over: { '06_Reference/newsletter_senders.md': NEWSLETTER_SENDERS, '07_Reading/newsletter_seen.json': NEWSLETTER_SEEN } },
  saved_capture: { saved: 'capture.json' },
  saved_brief: { saved: 'morning_brief.json' },
};

// ── saved links (P5a): capture's link branch and the brief's links ──
// Single-line capture texts only: multi-line ones are folded by the
// reader on purpose (see internal/store/saved.go).
const SAVED_CAPTURES = [
  { text: 'Great read on battery chemistry https://example.org/battery-chem.', source: 'capture-webhook', sourceEmailId: '' },
  { text: 'https://example.com/only-a-link', source: 'capture-webhook', sourceEmailId: '' },
  { text: 'Café — "quoted" \\ title: https://example.net/x?y=1&z=2)', source: 'capture-webhook', sourceEmailId: '' },
  { text: 'Two links https://example.org/first and https://example.org/second', source: 'capture-webhook', sourceEmailId: '' },
  { text: 'Forwarded find https://example.org/emailed', source: 'capture-email', sourceEmailId: '18c0ffee01' },
];
const SAVED_BRIEF = {
  filename: '2026-11-22-brief.md',
  content: [
    '## Today',
    '- Read [The battery paper](https://example.org/battery-paper) before the call.',
    '- **Space**: https://example.org/space-news, and again https://example.org/space-news',
    '- tracker https://list-manage.com/track?u=1 and https://example.org/pic.png',
    '- Already saved: https://example.org/gamma',
    '- "Quotes" \\ and café https://example.net/cafe',
    '- https://example.org/bare',
  ].join('\n'),
};
const CAPTURE_ANCHOR = "return [{ json: { path: readingPath,";
const BRIEF_ANCHOR = "fs.writeFileSync(filepath, front + '\\n' + body);";

// Runs capture's Format Note + Write Markdown on one link capture, with
// the classifier's answer faked, recording what the new workflow sends.
async function runCapture(w, vault, c) {
  const node = (name) => w.nodes.find(n => n.name === name).parameters.jsCode;
  const AsyncFunction = Object.getPrototypeOf(async function () {}).constructor;
  const fmt = node('Format Note').split('/vault/ScheffVault').join(vault).replace(CAPTURE_ANCHOR,
    'globalThis.__saved.push({ url: rawUrl, title: readingTitle, source: "capture", capture_source: source, source_email_id: sourceEmailId, original_text: text });\n  ' + CAPTURE_ANCHOR);
  const upstream = { text: c.text, category: 'link', today: '2026-11-22', source: c.source, sourceEmailId: c.sourceEmailId, projects: [] };
  const llm = { choices: [{ message: { content: '{"project":{"type":"none"},"due":null,"priority":null}' } }] };
  const $ = () => ({ first: () => ({ json: upstream }) });
  const out = await new AsyncFunction('$', '$json', '$input', 'require', 'Date', fmt)($, llm, { first: () => ({ json: llm }) }, require, FixedDate);
  const write = node('Write Markdown').split('/vault/ScheffVault').join(vault);
  return new AsyncFunction('$input', 'require', 'Date', write)({ first: () => out[0] }, require, FixedDate);
}

// Runs the brief's Persist Brief Links on SAVED_BRIEF.
async function runBrief(w, vault) {
  const code = w.nodes.find(n => n.name === 'Persist Brief Links').parameters.jsCode.split('/vault/ScheffVault').join(vault)
    .replace(BRIEF_ANCHOR, 'globalThis.__saved.push({ url, title, source: "brief", source_brief: briefFilename, reason: line.trim().slice(0, 200) });\n    ' + BRIEF_ANCHOR);
  const AsyncFunction = Object.getPrototypeOf(async function () {}).constructor;
  const $ = () => ({ first: () => ({ json: SAVED_BRIEF }) });
  return new AsyncFunction('$', 'require', 'Date', code)($, require, FixedDate);
}

// Queue items written in gather_write_and_age (the Go test writes the same).
const GATHER_ITEMS = [
  { url: 'https://example.org/new-one', title: 'Café Déjà Vu: "quotes" & \\back\\slashes\nnew line', source: 'web', interest: 'AI safety', score: 8, validity: 0.73, summary: '  First line.\nSecond line.  ', bullets: [], published_at: '2026-11-21', people: ['Jane "J" Doe', 'Bob'], via: 'direct' },
  { url: 'https://example.org/new-two', title: 'Café Déjà Vu: "quotes" & \\back\\slashes\nnew line', source: 'web', interest: 'AI safety', score: 7, validity: 0.5, summary: '', bullets: [], published_at: '', people: [], via: 'wayback' },
  { url: 'https://example.org/new-three', title: '', source: 'rss', interest: '', score: 9, validity: 1, summary: 'S', bullets: ['b one', 'b two'], published_at: 'Fri, 20 Nov 2026 10:00:00 GMT', people: ['A', 'B', 'C', 'D', 'E', 'F'], via: 'direct' },
  { url: 'https://example.org/new-four', title: 'A very long title that keeps going well past the sixty character slug limit for files', source: 'newsletter', interest: 'Space', score: 10, validity: 0.123456789, summary: '', bullets: ['only bullet'], published_at: '', people: [], via: 'direct' },
];

// Titles whose slugs the Go port must reproduce exactly.
const SLUG_SAMPLES = [
  '', '   ', 'Hello, World!', 'Café Déjà Vu', 'Straße & Æsir øre', 'Ｆｕｌｌｗｉｄｔｈ ＡＢＣ １２３',
  'ﬁnance ﬂow', 'Tiếng Việt có dấu', '½ price — ① deal', 'İstanbul ŞİŞLİ', 'naïve coöperation',
  '日本語のタイトル', 'Ελληνικά', 'emoji 🚀 launch', '---dashes---', 'A'.repeat(70),
  'x'.repeat(59) + ' yz', 'Quote "this" \\ that', 'Tab\there\nnewline', 'Ångström Ōsaka Łódź',
];

function writeTree(root, files) {
  for (const [rel, content] of Object.entries(files)) {
    const abs = path.join(root, rel);
    fs.mkdirSync(path.dirname(abs), { recursive: true });
    fs.writeFileSync(abs, content);
  }
}
function readTree(root) {
  const out = {};
  (function walk(d) {
    for (const e of fs.readdirSync(d, { withFileTypes: true })) {
      const abs = path.join(d, e.name);
      if (e.isDirectory()) walk(abs); else out[path.relative(root, abs)] = fs.readFileSync(abs, 'utf8');
    }
  })(root);
  return out;
}

async function runCode(code, vault, body, items) {
  const src = code.split('/vault/ScheffVault').join(vault);
  const AsyncFunction = Object.getPrototypeOf(async function () {}).constructor;
  const fn = new AsyncFunction('$input', '$env', 'require', 'Date', src);
  const input = { first: () => ({ json: { headers: { 'x-scheff-token': tok }, body } }),
    all: () => (items || []).map(json => ({ json })) };
  return fn(input, envProxy, require, FixedDate);
}

// The gather is one big Code node that also does network I/O. Run its
// setup, helpers, config loading, writeItem and age-out sections only,
// then call writeItem for GATHER_ITEMS and report what it parsed.
function gatherHarness(code) {
  const cut = code.indexOf('// ── one-time import');
  if (cut < 0) throw new Error('gather: marker "one-time import" not found');
  return code.slice(0, cut) + `
for (const it of ${JSON.stringify(GATHER_ITEMS)}) writeItem(Object.assign({ added_at: iso }, it));
return [{ json: { aged: stats.aged, interests, feeds, seen: [...seen].sort(), slugs: ${JSON.stringify(SLUG_SAMPLES)}.map(t => [t, slugify(t)]) } }];
`;
}

(async () => {
  fs.rmSync(path.join(outDir, 'base'), { recursive: true, force: true });
  writeTree(path.join(outDir, 'base'), BASE);
  for (const [name, sc] of Object.entries(SCENARIOS)) {
    const dir = path.join(outDir, name);
    // Retired workflows are gone from the scheffofstaff tree; never
    // overwrite their goldens with an error. Regenerate those from git
    // history, e.g. make parity WORKFLOWS_REF=f31f681^ (see the Makefile).
    const wfFile = sc.saved || (sc.newsletter ? 'reading_email.json' : (sc.full || sc.gather) ? 'reading_gather.json' : sc.wf);
    if (!fs.existsSync(path.join(wfDir, wfFile))) {
      console.log('· ' + name + ' (kept: ' + wfFile + ' not in ' + wfDir + ')');
      continue;
    }
    // capture and the brief stopped writing 07_Reading/ in P5a; their
    // goldens come from the code before that (make parity WORKFLOWS_REF=…).
    if (sc.saved && !fs.readFileSync(path.join(wfDir, wfFile), 'utf8').includes(JSON.stringify(sc.saved === 'capture.json' ? CAPTURE_ANCHOR : BRIEF_ANCHOR).slice(1, -1))) {
      console.log('· ' + name + ' (kept: ' + wfFile + ' no longer writes 07_Reading/)');
      continue;
    }
    fs.rmSync(dir, { recursive: true, force: true });
    fs.mkdirSync(dir, { recursive: true });
    const vault = fs.mkdtempSync(path.join(os.tmpdir(), 'parity-'));
    writeTree(vault, BASE);
    if (sc.over) { writeTree(vault, sc.over); writeTree(path.join(dir, 'over'), sc.over); }
    let result;
    try {
      if (sc.saved) {
        globalThis.__saved = [];
        const w = JSON.parse(fs.readFileSync(path.join(wfDir, sc.saved), 'utf8'));
        const returned = [];
        if (sc.saved === 'capture.json') {
          for (const c of SAVED_CAPTURES) {
            const j = (await runCapture(w, vault, c))[0].json;
            returned.push(Object.assign({}, j, { written: path.relative(vault, j.written) }));
          }
        } else {
          returned.push((await runBrief(w, vault))[0].json);
        }
        result = { returned, requests: globalThis.__saved };
      } else if (sc.newsletter) {
        globalThis.__cap = { llm: [] };
        globalThis.__nlFakes = NEWSLETTER_LLM;
        fs.writeFileSync(path.join(dir, 'fakes.json'), JSON.stringify({ messages: NEWSLETTER_MSGS, llm: NEWSLETTER_LLM }, null, 2) + '\n');
        const w = JSON.parse(fs.readFileSync(path.join(wfDir, 'reading_email.json'), 'utf8'));
        const code = w.nodes.find(n => n.name === 'Allowlist + Extract Stories + Queue').parameters.jsCode + FAKE_LLM;
        const r = await runCode(code, vault, {}, NEWSLETTER_MSGS);
        result = { returned: r.map(x => x.json), captured: globalThis.__cap };
      } else if (sc.full) {
        globalThis.__cap = { requests: [], llm: [], gathers: [] };
        globalThis.__fakes = FAKES;
        fs.writeFileSync(path.join(dir, 'fakes.json'), JSON.stringify(FAKES, null, 2) + '\n');
      }
      if (!sc.newsletter && !sc.saved) {
        const code = sc.full ? codeOf('reading_gather.json') + FAKE_NETWORK
          : sc.gather ? gatherHarness(codeOf('reading_gather.json')) : codeOf(sc.wf);
        const r = await runCode(code, vault, sc.body || {});
        result = sc.full ? { returned: r[0].json, captured: globalThis.__cap } : r[0].json;
      }
    } catch (e) {
      result = { error: e.message };
    }
    writeTree(path.join(dir, 'out'), readTree(vault));
    fs.writeFileSync(path.join(dir, 'result.json'), JSON.stringify(result, null, 2) + '\n');
    fs.rmSync(vault, { recursive: true, force: true });
    console.log((result.error ? '· ' : '✓ ') + name + (result.error ? ' (error: ' + result.error.slice(0, 60) + ')' : ''));
  }
})().catch(e => { console.error(e); process.exit(1); });
