package sitesvc

// The CMS content pipeline (slice B of the Astro Sites plan) runs inside
// the site's environment: a node script walks the Astro project's content
// collections, dumps every collection's Zod schema in JSON-Schema form
// plus the entry file list, and the save path validates incoming data
// against the real schema before writing. The scripts are plain ESM
// (no build step), written into the environment's /tmp from base64 blobs
// so no shell quoting can corrupt them.
//
// Two runtime adaptations keep them working across Astro projects:
//
//   - 'astro:content' and 'astro/loaders' are virtual modules only the
//     Astro toolchain resolves. A module.register() hook maps them to a
//     local shim: defineCollection becomes an identity, glob records its
//     base/pattern, and z comes from the project's own zod (astro's
//     dependency, always present in node_modules).
//
//   - The collection config is TypeScript. Node strips types natively on
//     import from 22.18 / 23.6 on; only older runtimes fall back to an
//     esbuild transpile — and current Astro starters ship no esbuild at
//     all (vite runs on rolldown), so a missing binary degrades to the
//     native import attempt instead of crashing with ENOENT. Both paths
//     import the config through the same hook, so a config written for
//     Astro works for the dump unchanged.

// contentScriptsDir is where the scripts land inside the environment.
const contentScriptsDir = "/tmp/paca-site-content"

// contentBootstrapConfig is the collection config written when a starter
// ships none (the plan's minimal-starter risk): a posts collection with a
// small, form-friendly schema. dump.mjs reads it from the scripts directory
// when bootstrapping.
//
// The loader pattern covers markdown as well as JSON on purpose. The CMS
// treats both as first-class — the new-entry hint names posts/2026/intro.md,
// the read/save scripts parse frontmatter, the import pass writes markdown
// bodies and the dump lists every ENTRY_EXT — so a JSON-only pattern would
// leave the editor listing entries that Astro never loads: the entry saves
// fine, appears in the collection, and renders nowhere.
const contentBootstrapConfig = `import { defineCollection, z } from 'astro:content';
import { glob } from 'astro/loaders';

const posts = defineCollection({
  loader: glob({ pattern: ['**/*.md', '**/*.json'], base: './src/content/posts' }),
  schema: z.object({
    title: z.string().describe('The post title'),
    description: z.string().optional().describe('A short summary for lists and SEO'),
    tags: z.array(z.string()).optional().describe('Topic tags'),
    pubDate: z.string().describe('Publish date, ISO 8601 (YYYY-MM-DD)'),
  }),
});

export const collections = { posts };
`

// pacaHookScript maps the Astro virtual modules to the local shim.
const pacaHookScript = `export function resolve(specifier, context, nextResolve) {
  if (specifier === 'astro:content' || specifier === 'astro/loaders') {
    return { url: 'file://' + process.env.PACA_SHIM, shortCircuit: true };
  }
  return nextResolve(specifier, context);
}
`

// pacaShimScript stands in for astro:content / astro/loaders outside the
// Astro toolchain. z resolves from the project's node_modules — astro
// depends on zod, so it is there in every scaffolded site.
const pacaShimScript = `import { createRequire } from 'node:module';

const require = createRequire(process.env.PACA_PROJECT + '/noop.js');
let zmod;
try {
  zmod = require('zod');
} catch {
  zmod = { object: () => ({ _def: { typeName: 'ZodObject', shape: () => ({}) } }) };
}

export const z = zmod.z ?? zmod;
export const defineCollection = (def) => def;
export const glob = (opts) => ({ __pacaGlob: true, pattern: opts && opts.pattern, base: opts && opts.base });
`

// pacaDumpScript walks the project: bootstraps a config when none exists,
// imports it (type-stripped or esbuild-transpiled), inspects every
// collection's Zod schema and lists the entry files. Prints one JSON
// object on stdout: {"collections":[{"name","schema","entry_paths"}]}.
const pacaDumpScript = `import fs from 'node:fs';
import path from 'node:path';
import { createRequire } from 'node:module';
import { register } from 'node:module';
import { execFileSync } from 'node:child_process';
import { pathToFileURL } from 'node:url';

const require = createRequire(process.cwd() + '/noop.js');
const dir = '/tmp/paca-site-content';
process.env.PACA_SHIM = path.join(dir, 'shim.mjs');
process.env.PACA_PROJECT = process.cwd();
register(path.join(dir, 'hook.mjs'), import.meta.url);

const CANDIDATES = [
  'src/content.config.ts',
  'src/content.config.mjs',
  'src/content.config.js',
  'content.config.ts',
  'content.config.mjs',
  'content.config.js',
  'src/content/config.ts',
  'src/content/config.js',
];

function inspect(schema) {
  const def = schema && schema._def;
  if (!def) return { type: 'object', properties: {} };
  // Zod 4 drops typeName and spells wrappers as def.type strings; the
  // description can sit on the outer wrapper, so it is carried through
  // the unwrap below instead of being lost with the wrapper.
  const outerDesc = def.description;
  let inner = schema;
  let cur = def;
  const isWrapper = (t) =>
    t === 'ZodOptional' || t === 'ZodDefault' || t === 'ZodNullable' ||
    t === 'ZodCatch' || t === 'ZodPipe' ||
    t === 'optional' || t === 'default' || t === 'nullable' ||
    t === 'catch' || t === 'pipe' || t === 'nonoptional';
  while (cur && isWrapper(cur.typeName || cur.type)) {
    inner = inner._def.innerType || inner._def.in || inner._def.out;
    if (!inner) break;
    cur = inner._def;
  }
  const d = cur || def;
  const t = d.typeName || d.type;
  switch (t) {
    case 'ZodObject':
    case 'object': {
      const shape = typeof d.shape === 'function' ? d.shape() : d.shape;
      const properties = {};
      const required = [];
      for (const key of Object.keys(shape || {})) {
        properties[key] = inspect(shape[key]);
        if (!isOptional(shape[key])) required.push(key);
      }
      return withDesc({ type: 'object', properties, required }, d, outerDesc);
    }
    case 'ZodString':
    case 'string':
      return withDesc({ type: 'string' }, d, outerDesc);
    case 'ZodNumber':
    case 'number':
      return withDesc({ type: 'number' }, d, outerDesc);
    case 'ZodBoolean':
    case 'boolean':
      return withDesc({ type: 'boolean' }, d, outerDesc);
    case 'ZodBigInt':
    case 'bigint':
      return withDesc({ type: 'integer' }, d, outerDesc);
    case 'ZodDate':
    case 'date':
      return withDesc({ type: 'string', format: 'date' }, d, outerDesc);
    case 'ZodEnum':
    case 'enum': {
      const values = typeof d.values === 'function' ? d.values() : d.values;
      const list = Array.isArray(values) ? values : Object.keys(d.entries || {});
      return withDesc({ type: 'string', enum: list }, d, outerDesc);
    }
    case 'ZodNativeEnum':
      return withDesc({ type: 'string' }, d, outerDesc);
    case 'ZodLiteral':
    case 'literal': {
      const v = d.value !== undefined ? d.value : (d.values || [])[0];
      return withDesc({ const: v }, d, outerDesc);
    }
    case 'ZodArray':
    case 'array':
      return withDesc({ type: 'array', items: inspect(d.element || d.itemSchema || d.type) }, d, outerDesc);
    case 'ZodSet':
    case 'set':
      return withDesc({ type: 'array', items: inspect(d.valueType) }, d, outerDesc);
    case 'ZodUnion':
    case 'ZodDiscriminatedUnion':
    case 'union':
      return withDesc({ anyOf: (d.options || []).map(inspect) }, d, outerDesc);
    case 'ZodRecord':
    case 'record':
      return withDesc({ type: 'object', additionalProperties: inspect(d.valueType) }, d, outerDesc);
    case 'ZodTuple':
    case 'tuple':
      return withDesc({ type: 'array', items: { anyOf: (d.items || []).map(inspect) } }, d, outerDesc);
    default:
      return withDesc({}, d, outerDesc);
  }
}

function withDesc(out, def, extra) {
  const desc = (def && def.description) || extra;
  if (desc) out.description = desc;
  return out;
}

function isOptional(schema) {
  let cur = schema;
  while (cur && cur._def) {
    const t = cur._def.typeName || cur._def.type;
    if (t === 'ZodOptional' || t === 'ZodDefault' || t === 'optional' || t === 'default') return true;
    if (t === 'ZodNullable' || t === 'ZodCatch' || t === 'ZodPipe' ||
        t === 'nullable' || t === 'catch' || t === 'pipe') {
      cur = cur._def.innerType || cur._def.in;
      continue;
    }
    return false;
  }
  return false;
}

const ENTRY_EXTS = ['.json', '.md', '.mdx', '.yaml', '.yml'];

function walk(dirPath) {
  const out = [];
  if (!fs.existsSync(dirPath)) return out;
  for (const ent of fs.readdirSync(dirPath, { withFileTypes: true })) {
    const full = path.join(dirPath, ent.name);
    if (ent.isDirectory()) out.push(...walk(full));
    else if (ENTRY_EXTS.includes(path.extname(ent.name))) out.push(full);
  }
  return out;
}

async function loadCollections(configPath) {
  let importPath = configPath;
  let tmpFile = null;
  if (configPath.endsWith('.ts')) {
    const parts = process.versions.node.split('.').map(Number);
    const nativeTs = parts[0] > 22 || (parts[0] === 22 && parts[1] >= 18);
    if (!nativeTs) {
      // Older node: transpile with the esbuild binary when the project
      // ships one. The outfile sits next to the config so its relative
      // imports resolve. Current starters bundle no esbuild (vite runs on
      // rolldown), so a missing binary falls through to the native import
      // below instead of crashing the dump with ENOENT.
      const esbuild = path.join(process.cwd(), 'node_modules', '.bin', 'esbuild');
      if (fs.existsSync(esbuild)) {
        tmpFile = configPath.slice(0, -3) + '.paca-tmp.mjs';
        execFileSync(esbuild, [configPath, '--format=esm', '--outfile=' + tmpFile], { stdio: 'pipe' });
        importPath = tmpFile;
      }
    }
  }
  try {
    const mod = await import(pathToFileURL(importPath).href);
    return (mod && mod.collections) || (mod && mod.default && mod.default.collections) || {};
  } finally {
    if (tmpFile && fs.existsSync(tmpFile)) fs.unlinkSync(tmpFile);
  }
}

let configPath = CANDIDATES.map((c) => path.join(process.cwd(), c)).find((c) => fs.existsSync(c));
if (!configPath) {
  // The plan's minimal-starter bootstrap: a starter without collections
  // gets the posts config, so the CMS always has a form to show.
  fs.mkdirSync(path.join(process.cwd(), 'src'), { recursive: true });
  configPath = path.join(process.cwd(), 'src', 'content.config.ts');
  fs.writeFileSync(configPath, fs.readFileSync(path.join(dir, 'bootstrap.ts'), 'utf8'));
} else {
  // Sites bootstrapped before the pattern widened carry the legacy line
  // verbatim. Their markdown entries show up in the CMS list and never reach
  // the build, which reads as a silently broken editor, so the config is
  // repaired here — the same place that writes a new one. The match is the
  // whole legacy loader call, not a loose extension grep: a project author
  // who chose JSON-only entries deliberately keeps their config untouched.
  const LEGACY = "glob({ pattern: '**/*.json', base: './src/content/posts' })";
  const WIDE = "glob({ pattern: ['**/*.md', '**/*.json'], base: './src/content/posts' })";
  const configSrc = fs.readFileSync(configPath, 'utf8');
  if (configSrc.includes(LEGACY)) {
    fs.writeFileSync(configPath, configSrc.split(LEGACY).join(WIDE));
  }
}

const collections = await loadCollections(configPath);
const result = { collections: [] };
for (const name of Object.keys(collections)) {
  const def = collections[name] || {};
  let base = def.loader && def.loader.base ? def.loader.base : './src/content/' + name;
  base = path.resolve(process.cwd(), base.replace(/^\.\//, ''));
  const entries = walk(base)
    .map((p) => path.relative(process.cwd(), p).split(path.sep).join('/'))
    .sort();
  result.collections.push({
    name,
    schema: inspect(def.schema),
    entry_paths: entries,
  });
}
console.log(JSON.stringify(result));
`

// pacaReadScript prints one content file as
// {"path","data","body"} — JSON files parse straight through; markdown
// frontmatter goes through a minimal YAML-subset reader (the starter
// schemas are flat key/value; anything richer fails validation downstream,
// never silently).
const pacaReadScript = `import fs from 'node:fs';
import path from 'node:path';

function parseFrontmatter(text) {
  const m = text.match(/^---\r?\n([\s\S]*?)\r?\n---\r?\n?/);
  if (!m) return { data: {}, body: text };
  const data = {};
  for (const line of m[1].split(/\r?\n/)) {
    if (!line.trim() || line.trim().startsWith('#')) continue;
    const idx = line.indexOf(':');
    if (idx < 1) continue;
    const key = line.slice(0, idx).trim();
    let value = line.slice(idx + 1).trim();
    if ((value.startsWith('"') && value.endsWith('"')) || (value.startsWith("'") && value.endsWith("'"))) {
      value = value.slice(1, -1);
    } else if (value === 'true') value = true;
    else if (value === 'false') value = false;
    else if (value === 'null' || value === '') value = null;
    else if (value.startsWith('[') && value.endsWith(']')) {
      value = value.slice(1, -1).split(',').map((s) => s.trim().replace(/^['"]|['"]$/g, '')).filter((s) => s !== '');
    } else if (value !== '' && !isNaN(Number(value))) value = Number(value);
    data[key] = value;
  }
  return { data, body: text.slice(m[0].length) };
}

const rel = process.argv[2];
const full = path.resolve(process.cwd(), rel);
if (!fs.existsSync(full)) {
  console.error('entry not found: ' + rel);
  process.exit(1);
}
const text = fs.readFileSync(full, 'utf8');
const ext = path.extname(full);
let data;
let body = null;
if (ext === '.json') {
  data = JSON.parse(text);
} else if (ext === '.md' || ext === '.mdx') {
  const fm = parseFrontmatter(text);
  data = fm.data;
  body = fm.body;
} else {
  console.error('unsupported entry extension: ' + ext);
  process.exit(1);
}
console.log(JSON.stringify({ path: rel, data, body }));
`

// pacaSaveScript validates incoming data against the collection's real Zod
// schema BEFORE writing, then rewrites the entry atomically (tmp file +
// rename) while keeping the file's shape (growth-plan slice J, J5): JSON
// entries keep the stored key order (changed values move in place, new
// keys append), markdown frontmatter rewrites only the lines whose value
// changed so comments, blank lines and untouched formatting survive. A
// schema refusal never touches the workspace (the write comes after
// validation), prints the zod error and exits 2 — the service maps
// that to CONTENT_ENTRY_INVALID.
const pacaSaveScript = `import fs from 'node:fs';
import path from 'node:path';
import { createRequire } from 'node:module';
import { register } from 'node:module';
import { execFileSync } from 'node:child_process';
import { pathToFileURL } from 'node:url';

const require = createRequire(process.cwd() + '/noop.js');
const dir = '/tmp/paca-site-content';
process.env.PACA_SHIM = path.join(dir, 'shim.mjs');
process.env.PACA_PROJECT = process.cwd();
register(path.join(dir, 'hook.mjs'), import.meta.url);

const CANDIDATES = [
  'src/content.config.ts',
  'src/content.config.mjs',
  'src/content.config.js',
  'content.config.ts',
  'content.config.mjs',
  'content.config.js',
  'src/content/config.ts',
  'src/content/config.js',
];

async function loadCollections(configPath) {
  let importPath = configPath;
  let tmpFile = null;
  if (configPath.endsWith('.ts')) {
    const parts = process.versions.node.split('.').map(Number);
    const nativeTs = parts[0] > 22 || (parts[0] === 22 && parts[1] >= 18);
    if (!nativeTs) {
      // Older node without native type stripping: esbuild when the project
      // ships one, otherwise fall through to the native import attempt.
      const esbuild = path.join(process.cwd(), 'node_modules', '.bin', 'esbuild');
      if (fs.existsSync(esbuild)) {
        tmpFile = configPath.slice(0, -3) + '.paca-tmp.mjs';
        execFileSync(esbuild, [configPath, '--format=esm', '--outfile=' + tmpFile], { stdio: 'pipe' });
        importPath = tmpFile;
      }
    }
  }
  try {
    const mod = await import(pathToFileURL(importPath).href);
    return (mod && mod.collections) || (mod && mod.default && mod.default.collections) || {};
  } finally {
    if (tmpFile && fs.existsSync(tmpFile)) fs.unlinkSync(tmpFile);
  }
}

// An unquoted YAML scalar is re-read as whatever it looks like, so a value the
// CMS wrote — and validated — as a string can come back as another type and
// the collection schema rejects it. The one that bites is a date: the
// bootstrap schema declares pubDate as z.string(), frontmatter written plain
// gives Astro a Date object, and its glob loader fails the entry with
// InvalidContentEntryDataError, which stops the whole build. Reserved words,
// numbers, sexagesimal ratios and the empty string break the same way, so
// anything matching these three is quoted on write.
const YAML_RESERVED = /^(true|false|yes|no|on|off|null|~|nan|inf)$/i;
const YAML_NUMBER = /^[-+]?(\.inf|0[xX][0-9a-fA-F_]+|0[oO][0-7_]+|0[bB][01_]+|[0-9][0-9_]*(\.[0-9_]*)?([eE][-+]?[0-9]+)?|[0-9][0-9_]*:[0-9][0-9_]*)$/;
const YAML_DATE = /^[0-9]{4}-[0-9]{1,2}(-[0-9]{1,2}([Tt ][0-9:.]+(Z|[+-][0-9]{2}:?[0-9]{2})?)?)?$/;

function scalarToYaml(value) {
  if (typeof value === 'number' || typeof value === 'boolean') return String(value);
  const s = String(value);
  if (s === '' || YAML_RESERVED.test(s) || YAML_NUMBER.test(s) || YAML_DATE.test(s)) return JSON.stringify(s);
  return /[:#\n"\[\]{}&*!|>'"%@]/.test(s) ? JSON.stringify(s) : s;
}

// valueToYaml renders one frontmatter value. Arrays of scalars keep the
// inline [a, b] shape; anything with objects/arrays inside serializes as
// JSON flow style (valid YAML) so block entries survive the round trip.
function valueToYaml(value) {
  if (value === null || value === undefined) return '';
  if (typeof value === 'object') {
    if (Array.isArray(value) && value.every((v) => v === null || typeof v !== 'object')) {
      return '[' + value.map(scalarToYaml).join(', ') + ']';
    }
    return JSON.stringify(value);
  }
  return scalarToYaml(value);
}

function frontmatterLine(key, value) {
  const out = valueToYaml(value);
  return key + ':' + (out === '' ? '' : ' ' + out);
}

function serializeFrontmatter(data) {
  return Object.keys(data).map((key) => frontmatterLine(key, data[key])).join('\n');
}

// mergeFrontmatter rewrites only the lines whose value changed: comments,
// blank lines and the untouched formatting survive, removed keys lose
// their line and new keys append at the end (astroadmin keeps the entry
// formatting on save; the starter frontmatter is a flat YAML subset).
function mergeFrontmatter(existing, data) {
  const seen = new Set();
  const out = [];
  for (const line of existing.split('\n')) {
    const m = line.match(/^([A-Za-z0-9_-]+):(.*)$/);
    if (!m) {
      out.push(line);
      continue;
    }
    const key = m[1];
    if (!Object.prototype.hasOwnProperty.call(data, key)) continue;
    seen.add(key);
    const rebuilt = frontmatterLine(key, data[key]);
    const oldRaw = m[2];
    let same = rebuilt === line;
    if (!same) {
      const trimmed = oldRaw.trim();
      if (trimmed.charAt(0) === '"') {
        try { same = JSON.parse(trimmed) === data[key]; } catch (e) {}
      }
    }
    out.push(same ? line : rebuilt);
  }
  for (const key of Object.keys(data)) {
    if (!seen.has(key)) out.push(frontmatterLine(key, data[key]));
  }
  return out.join('\n');
}

// orderLike rebuilds newVal following oldVal's key order (recursively):
// stored keys keep their places, keys absent from the old file append.
function orderLike(oldVal, newVal) {
  if (newVal === null || typeof newVal !== 'object' || Array.isArray(newVal)) return newVal;
  if (oldVal === null || typeof oldVal !== 'object' || Array.isArray(oldVal)) return newVal;
  const out = {};
  for (const key of Object.keys(oldVal)) {
    if (Object.prototype.hasOwnProperty.call(newVal, key)) out[key] = orderLike(oldVal[key], newVal[key]);
  }
  for (const key of Object.keys(newVal)) {
    if (!Object.prototype.hasOwnProperty.call(out, key)) out[key] = newVal[key];
  }
  return out;
}

function atomicWrite(file, text) {
  const tmp = file + '.paca-tmp';
  fs.writeFileSync(tmp, text);
  fs.renameSync(tmp, file);
}

const collection = process.argv[2];
const rel = process.argv[3];
const payload = JSON.parse(Buffer.from(process.argv[4], 'base64').toString('utf8'));

// Optional markdown body (growth-plan slice L, the import pass): '@path' reads
// a staged file — a page's prose is far larger than one exec argument may
// carry — anything else is inline base64. Absent means 'keep the file's body',
// which is what the CMS editor sends: it edits frontmatter only.
let bodyArg = null;
if (process.argv[5]) {
  if (process.argv[5].startsWith('@')) {
    bodyArg = fs.readFileSync(process.argv[5].slice(1), 'utf8');
  } else {
    bodyArg = Buffer.from(process.argv[5], 'base64').toString('utf8');
  }
}

if (!rel || rel.startsWith('/') || rel.split('/').includes('..') || rel.includes('\\')) {
  console.error('invalid entry path');
  process.exit(1);
}
const ext = path.extname(rel);
if (!['.json', '.md', '.mdx', '.yaml', '.yml'].includes(ext)) {
  console.error('unsupported entry extension: ' + ext);
  process.exit(1);
}

const configPath = CANDIDATES.map((c) => path.join(process.cwd(), c)).find((c) => fs.existsSync(c));
if (!configPath) {
  console.error('no content config found');
  process.exit(1);
}
const collections = await loadCollections(configPath);
const def = collections[collection];
if (!def) {
  console.error('unknown collection: ' + collection);
  process.exit(1);
}

// Validate BEFORE writing — a refused entry never touches the workspace.
if (def.schema && def.schema.parse) {
  try {
    def.schema.parse(payload);
  } catch (err) {
    console.error(String((err && err.message) || err));
    process.exit(2);
  }
}

const target = path.resolve(process.cwd(), 'src', 'content', collection, rel);
fs.mkdirSync(path.dirname(target), { recursive: true });
if (ext === '.json') {
  let oldData = null;
  if (fs.existsSync(target)) {
    try { oldData = JSON.parse(fs.readFileSync(target, 'utf8')); } catch (e) {}
  }
  atomicWrite(target, JSON.stringify(orderLike(oldData, payload), null, 2) + '\n');
} else if (ext === '.md' || ext === '.mdx') {
  let body = bodyArg === null ? '' : bodyArg;
  let oldFm = null;
  if (fs.existsSync(target)) {
    const text = fs.readFileSync(target, 'utf8');
    const m = text.match(/^---\r?\n([\s\S]*?)\r?\n---\r?\n?/);
    if (m) {
      oldFm = m[1];
      if (bodyArg === null) body = text.slice(m[0].length);
    }
  }
  const fm = oldFm === null ? serializeFrontmatter(payload) : mergeFrontmatter(oldFm, payload);
  atomicWrite(target, '---\n' + fm + '\n---\n' + (body ? '\n' + body : ''));
} else {
  let oldData = null;
  if (fs.existsSync(target)) {
    try { oldData = JSON.parse(fs.readFileSync(target, 'utf8')); } catch (e) {}
  }
  atomicWrite(target, JSON.stringify(orderLike(oldData, payload), null, 2) + '\n');
}
console.log(JSON.stringify({ path: path.relative(process.cwd(), target).split(path.sep).join('/') }));
`

// previewDevScript brings the site's astro dev server up inside the
// environment for the CMS preview (growth-plan slice J): when port 4321 is
// not answering it launches `astro dev` detached (PACA_PREVIEW=1 marks the
// run so the injected integration knows it serves the preview), then polls
// until the server responds. Prints {"ready":true} when it came up and
// {"ready":false,"log":"<tail>"} when it didn't — the service maps the
// latter to ErrPreviewFailed.
const previewDevScript = `import net from 'node:net';
import fs from 'node:fs';

const LOG = '/tmp/paca-preview.log';
const MARKER = '/tmp/paca-preview.pid';

function probe() {
  return new Promise((resolve) => {
    const sock = net.connect(4321, '127.0.0.1');
    const done = (up) => { sock.destroy(); resolve(up); };
    sock.setTimeout(1000);
    sock.on('connect', done.bind(null, true));
    sock.on('error', done.bind(null, false));
    sock.on('timeout', done.bind(null, false));
  });
}

if (!(await probe())) {
  fs.rmSync(MARKER, { force: true });
  const { spawn } = await import('node:child_process');
  const child = spawn('setsid', ['nohup', 'npx', 'astro', 'dev', '--host', '0.0.0.0', '--port', '4321'], {
    cwd: process.cwd(),
    detached: true,
    stdio: ['ignore', fs.openSync(LOG, 'a'), fs.openSync(LOG, 'a')],
    env: { ...process.env, PACA_PREVIEW: '1' },
  });
  child.unref();
  fs.writeFileSync(MARKER, String(child.pid));
}

const deadline = Date.now() + 90000;
while (Date.now() < deadline) {
  if (await probe()) {
    console.log(JSON.stringify({ ready: true }));
    process.exit(0);
  }
  await new Promise((r) => setTimeout(r, 2000));
}
let log = '';
try {
  log = fs.readFileSync(LOG, 'utf8').slice(-2000);
} catch {}
console.log(JSON.stringify({ ready: false, log }));
`

// previewInjectScript writes the click-to-edit runtime into the project and
// wires it into the Astro config — idempotently and defensively (ported from
// astroadmin's integration, decision 7: no second UI, Paca's editor drives
// it). The runtime only acts inside the preview iframe (PACA_PREVIEW=1):
// it turns clicks on data-paca-field elements into fieldFocus postMessages,
// highlights fields the editor focuses and restores the scroll. A config it
// cannot patch safely stays untouched — the preview still runs, only the
// click-to-edit runtime is missing. Prints one JSON object on stdout.
const previewInjectScript = `import fs from 'node:fs';
import path from 'node:path';

const MARKER = 'paca-preview.mjs';
const CONFIGS = ['astro.config.mjs', 'astro.config.ts', 'astro.config.js'];
const dir = process.cwd();

// The client runtime, ported from astroadmin's adminPreviewScript. Plain
// quotes only — this file travels through a Go raw string.
const RUNTIME = [
  '(function () {',
  '  if (window.parent === window) return;',
  '  var currentHighlight = null;',
  '  var highlightTimer = null;',
  '  var affordance = document.createElement("style");',
  '  affordance.textContent = "[data-paca-field]{cursor:pointer}" +',
  '    "[data-paca-field]:hover{outline:2px dashed rgba(59,130,246,.7);outline-offset:3px}" +',
  '    ".paca-highlight{outline:2px solid #3b82f6;outline-offset:3px}";',
  '  document.head.appendChild(affordance);',
  '  window.parent.postMessage({ type: "pageNavigation", pathname: window.location.pathname }, "*");',
  '  var NAVIGATING_LINK = "a[href], area[href]";',
  '  document.addEventListener("click", function (event) {',
  '    var target = event.target;',
  '    if (!target || typeof target.closest !== "function") return;',
  '    if (target.closest(NAVIGATING_LINK)) return;',
  '    var el = target.closest("[data-paca-field]");',
  '    if (!el) return;',
  '    window.parent.postMessage({ type: "fieldFocus", field: el.getAttribute("data-paca-field") }, "*");',
  '  });',
  '  function highlightEl(el) {',
  '    if (currentHighlight) currentHighlight.classList.remove("paca-highlight");',
  '    if (highlightTimer) clearTimeout(highlightTimer);',
  '    el.scrollIntoView({ behavior: "smooth", block: "center" });',
  '    el.classList.add("paca-highlight");',
  '    currentHighlight = el;',
  '    highlightTimer = setTimeout(function () {',
  '      el.classList.remove("paca-highlight");',
  '      if (currentHighlight === el) currentHighlight = null;',
  '      highlightTimer = null;',
  '    }, 1500);',
  '  }',
  '  window.addEventListener("message", function (event) {',
  '    var data = event.data || {};',
  '    if (data.type === "restoreScroll") { window.scrollTo(0, data.scrollY); return; }',
  '    if (data.type === "highlightField") {',
  '      var field = data.field;',
  '      if (typeof field !== "string" || field === "") return;',
  '      var els = document.querySelectorAll("[data-paca-field]");',
  '      var el = null;',
  '      for (var i = 0; i < els.length; i++) {',
  '        if (els[i].getAttribute("data-paca-field") === field) { el = els[i]; break; }',
  '      }',
  '      if (el) highlightEl(el);',
  '    }',
  '  });',
  '})();',
].join('\n');

// The Astro integration: injects the runtime into every page, but only in
// the preview run (PACA_PREVIEW=1) — a developer's own astro dev stays
// untouched, the same guard astroadmin's integration uses.
const INTEGRATION = [
  "import fs from 'node:fs';",
  "import path from 'node:path';",
  "import { fileURLToPath } from 'node:url';",
  '',
  "const here = path.dirname(fileURLToPath(import.meta.url));",
  "const runtime = fs.readFileSync(path.join(here, 'paca-preview-runtime.mjs'), 'utf8');",
  '',
  'export default function pacaPreview() {',
  '  return {',
  "    name: 'paca-preview',",
  '    hooks: {',
  "      'astro:config:setup': ({ injectScript }) => {",
  "        if (process.env.PACA_PREVIEW !== '1') return;",
  "        injectScript('page', runtime);",
  '      },',
  '    },',
  '  };',
  '}',
].join('\n');

fs.writeFileSync(path.join(dir, 'paca-preview-runtime.mjs'), RUNTIME);
fs.writeFileSync(path.join(dir, MARKER), INTEGRATION);

const configPath = CONFIGS.map((c) => path.join(dir, c)).find((c) => fs.existsSync(c));
if (!configPath) {
  console.log(JSON.stringify({ patched: false, reason: 'no-astro-config' }));
  process.exit(0);
}
const text = fs.readFileSync(configPath, 'utf8');
if (text.includes(MARKER)) {
  console.log(JSON.stringify({ patched: true, already: true }));
  process.exit(0);
}
let out = text;
const importLine = "import pacaPreview from './" + MARKER + "';\n";
const firstImport = out.match(/import[^\n]*\n/);
if (firstImport) {
  const at = firstImport.index + firstImport[0].length;
  out = out.slice(0, at) + importLine + out.slice(at);
} else out = importLine + out;
const arr = out.match(/integrations\s*:\s*\[/);
if (arr) {
  const at = arr.index + arr[0].length;
  out = out.slice(0, at) + '\n    pacaPreview(),' + out.slice(at);
} else {
  const dm = out.match(/defineConfig\s*\(\s*\{/);
  if (!dm) {
    console.log(JSON.stringify({ patched: false, reason: 'config-shape' }));
    process.exit(0);
  }
  const at = dm.index + dm[0].length;
  out = out.slice(0, at) + '\n  integrations: [pacaPreview()],' + out.slice(at);
}
fs.writeFileSync(configPath, out);
console.log(JSON.stringify({ patched: true }));
`

// languagesScript carries a site's language set into its workspace (growth
// plan slice L, decision 15). Two writes, both idempotent and both
// marker-guarded in preview-inject.mjs's style: the Astro config gains
// Astro's own i18n routing block on a line the product owns, and every content
// collection schema declares an optional locale field so an entry keeps its
// language through the build. A config that declares i18n of its own is left
// alone — the author's file wins. Clearing the language set removes the block
// (a declared schema field stays: dropping a field a file may use is the
// author's call, not ours). Prints one JSON object on stdout.
const languagesScript = `import fs from 'node:fs';
import path from 'node:path';

const ASTRO_CONFIGS = ['astro.config.mjs', 'astro.config.ts', 'astro.config.js'];
const CONTENT_CONFIGS = [
  'src/content.config.ts',
  'src/content.config.mjs',
  'src/content.config.js',
  'content.config.ts',
  'content.config.mjs',
  'content.config.js',
  'src/content/config.ts',
  'src/content/config.js',
];
const BEGIN = '/* paca:i18n begin */';
const END = '/* paca:i18n end */';
const BACKTICK = String.fromCharCode(96);
const QUOTES = ['"', "'", BACKTICK];
// The field is optional on purpose: an entry written before the site went
// multilingual has no language, and a build must not start failing over it.
const LOCALE_FIELD = "locale: z.string().optional().describe('Which language this entry is written in'),";
const dir = process.cwd();

const locales = [];
try {
  const parsed = JSON.parse(process.argv[2] || '[]');
  if (Array.isArray(parsed)) {
    for (const l of parsed) {
      if (typeof l === 'string' && l !== '') locales.push(l);
    }
  }
} catch {}
const defaultLocale = process.argv[3] || locales[0] || '';

function findFile(candidates) {
  for (const c of candidates) {
    const full = path.join(dir, c);
    if (fs.existsSync(full)) return full;
  }
  return null;
}

// The single line the product owns inside the Astro config. The trailing comma
// lives between the markers, so removing the line leaves valid JS.
// prefixDefaultLocale false is what keeps the default language at '/' — the
// shape a marketing site wants (/, /ru/, /de/).
function blockLine() {
  return '  ' + BEGIN + ' i18n: { defaultLocale: ' + JSON.stringify(defaultLocale) +
    ', locales: ' + JSON.stringify(locales) +
    ', routing: { prefixDefaultLocale: false } } ' + END + ',';
}

// splitBlock separates the file from the block line the product wrote. A
// marker that spans several lines means someone edited it by hand, so the
// config is reported and left alone rather than guessed at.
function splitBlock(text) {
  const kept = [];
  let ours = 0;
  let foreign = 0;
  for (const line of text.split('\n')) {
    if (line.includes(BEGIN) && line.includes(END)) { ours++; continue; }
    if (line.includes(BEGIN) || line.includes(END)) { foreign++; }
    kept.push(line);
  }
  return { text: kept.join('\n'), ours, foreign };
}

// matchBrace returns the index of the '}' closing the one at open, skipping
// string literals and comments. -1 when the object is not balanced — a config
// this script cannot read is a config it must not rewrite.
function matchBrace(text, open) {
  let depth = 0;
  let str = null;
  let i = open;
  while (i < text.length) {
    const ch = text[i];
    if (str !== null) {
      if (ch === '\\') { i += 2; continue; }
      if (ch === str) str = null;
      i++;
      continue;
    }
    if (QUOTES.indexOf(ch) >= 0) { str = ch; i++; continue; }
    if (ch === '/' && text[i + 1] === '/') {
      const nl = text.indexOf('\n', i);
      i = nl < 0 ? text.length : nl + 1;
      continue;
    }
    if (ch === '/' && text[i + 1] === '*') {
      const close = text.indexOf('*/', i + 2);
      i = close < 0 ? text.length : close + 2;
      continue;
    }
    if (ch === '{') depth++;
    else if (ch === '}') {
      depth--;
      if (depth === 0) return i;
    }
    i++;
  }
  return -1;
}

// --- 1. the Astro config's i18n routing ---
let astro = 'none';
const astroPath = findFile(ASTRO_CONFIGS);
if (!astroPath) {
  astro = 'no-astro-config';
} else {
  const parts = splitBlock(fs.readFileSync(astroPath, 'utf8'));
  if (parts.foreign > 0) {
    astro = 'block-shape';
  } else if (locales.length === 0) {
    if (parts.ours > 0) {
      fs.writeFileSync(astroPath, parts.text);
      astro = 'removed';
    }
  } else if (/(^|[{,])\s*i18n\s*:/.test(parts.text)) {
    astro = 'config-owned';
  } else {
    const dm = parts.text.match(/defineConfig\s*\(\s*\{/);
    if (!dm) {
      astro = 'config-shape';
    } else {
      const at = dm.index + dm[0].length;
      fs.writeFileSync(astroPath, parts.text.slice(0, at) + '\n' + blockLine() + parts.text.slice(at));
      astro = parts.ours > 0 ? 'updated' : 'added';
    }
  }
}

// --- 2. the content collections' locale field ---
let content = 'none';
let patched = 0;
if (locales.length === 0) {
  content = 'off';
} else {
  const contentPath = findFile(CONTENT_CONFIGS);
  if (!contentPath) {
    // dump.mjs bootstraps a config when a starter ships none; the caller
    // refreshes the schemas first so this path means "not yet", never "no".
    content = 'no-content-config';
  } else {
    const src = fs.readFileSync(contentPath, 'utf8');
    const re = /schema\s*:\s*(?:\([^)]*\)\s*=>\s*)?z\.object\(\s*\{/g;
    const spans = [];
    let m;
    while ((m = re.exec(src)) !== null) {
      const open = m.index + m[0].length - 1;
      const close = matchBrace(src, open);
      if (close < 0) continue;
      spans.push({ at: open + 1, body: src.slice(open + 1, close) });
    }
    let out = src;
    for (const span of spans.slice().reverse()) {
      if (/(^|[,{])\s*locale\s*:/.test(span.body)) continue;
      out = out.slice(0, span.at) + '\n    ' + LOCALE_FIELD + out.slice(span.at);
      patched++;
    }
    if (patched > 0) {
      fs.writeFileSync(contentPath, out);
      content = 'patched';
    } else if (spans.length > 0) {
      content = 'already';
    } else {
      content = 'no-schema-objects';
    }
  }
}

console.log(JSON.stringify({ ok: true, astro, content, patched, locales: locales.length }));
`

// -------------------------------------------------------------------------
// Image library (slice J) — the site's public/images directory
// -------------------------------------------------------------------------

// imagesListScript reports the library: the files of public/images with
// their size and the details stored in .metadata.json beside them (the
// cherry-pick of astroadmin's metadata file, keyed by filename).
const imagesListScript = `import fs from 'node:fs';
import path from 'node:path';

const dir = path.join(process.cwd(), 'public', 'images');
const metaPath = path.join(dir, '.metadata.json');
let meta = {};
try {
  const parsed = JSON.parse(fs.readFileSync(metaPath, 'utf8'));
  if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) meta = parsed;
} catch {
  meta = {};
}
const out = [];
if (fs.existsSync(dir)) {
  for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
    if (!ent.isFile() || ent.name.startsWith('.')) continue;
    const st = fs.statSync(path.join(dir, ent.name));
    const raw = Object.hasOwn(meta, ent.name) ? meta[ent.name] : null;
    const entry = raw && typeof raw === 'object' && !Array.isArray(raw) ? raw : {};
    out.push({
      name: ent.name,
      url: '/images/' + ent.name,
      size: st.size,
      alt: typeof entry.alt === 'string' ? entry.alt : undefined,
      focalPoint: entry.focalPoint && typeof entry.focalPoint === 'object' ? entry.focalPoint : undefined,
      crop: entry.crop && typeof entry.crop === 'object' ? entry.crop : undefined,
    });
  }
}
out.sort((a, b) => a.name.localeCompare(b.name));
console.log(JSON.stringify({ images: out }));
`

// imagesWriteScript lands one uploaded image: the service appended its
// base64 content to a staging file in chunks (argv cannot carry megabytes —
// the kernel caps one argument at 128KB), this script decodes, caps and
// writes the file into public/images.
const imagesWriteScript = `import fs from 'node:fs';
import path from 'node:path';

const name = process.argv[2];
const staging = '/tmp/paca-image-upload.b64';
const MAX = 10 * 1024 * 1024;

const fail = (reason) => {
  console.log(JSON.stringify({ ok: false, reason }));
  process.exit(1);
};

if (!name || name.includes('/') || name.includes('\\\\') || name.startsWith('.')) fail('bad-name');
let raw;
try {
  raw = Buffer.from(fs.readFileSync(staging, 'utf8'), 'base64');
} catch {
  fail('staging-missing');
}
if (!raw.length) fail('empty');
if (raw.length > MAX) fail('too-large');
const dir = path.join(process.cwd(), 'public', 'images');
fs.mkdirSync(dir, { recursive: true });
fs.writeFileSync(path.join(dir, name), raw);
try { fs.unlinkSync(staging); } catch {}
console.log(JSON.stringify({ ok: true, name, size: raw.length }));
`

// imagesMetaScript updates one image's details in public/images/.metadata.json:
// only the keys the patch carries change, a null value clears one. Shapes
// mirror astroadmin's: alt text; focalPoint {x, y} as 0..100 percentages;
// crop {x, y, width, height} as percentages inside the image.
const imagesMetaScript = `import fs from 'node:fs';
import path from 'node:path';

const name = process.argv[2];
const patch = JSON.parse(Buffer.from(process.argv[3], 'base64').toString('utf8'));
const dir = path.join(process.cwd(), 'public', 'images');
const metaPath = path.join(dir, '.metadata.json');
const fail = (reason) => {
  console.log(JSON.stringify({ ok: false, reason }));
  process.exit(1);
};

if (!name || name.includes('/') || name.includes('\\\\') || name.startsWith('.')) fail('bad-name');
if (!fs.existsSync(path.join(dir, name))) fail('not-found');

const isPct = (v) => typeof v === 'number' && Number.isFinite(v) && v >= 0 && v <= 100;
let meta = {};
try {
  const parsed = JSON.parse(fs.readFileSync(metaPath, 'utf8'));
  if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) meta = parsed;
} catch {
  meta = {};
}
const raw = Object.hasOwn(meta, name) ? meta[name] : null;
const entry = raw && typeof raw === 'object' && !Array.isArray(raw) ? { ...raw } : {};

if (Object.hasOwn(patch, 'alt')) {
  if (patch.alt === null) delete entry.alt;
  else if (typeof patch.alt === 'string') entry.alt = patch.alt;
  else fail('bad-alt');
}
if (Object.hasOwn(patch, 'focalPoint')) {
  const fp = patch.focalPoint;
  if (fp === null) delete entry.focalPoint;
  else if (fp && typeof fp === 'object' && !Array.isArray(fp) && isPct(fp.x) && isPct(fp.y)) entry.focalPoint = { x: fp.x, y: fp.y };
  else fail('bad-focal-point');
}
if (Object.hasOwn(patch, 'crop')) {
  const c = patch.crop;
  if (c === null) delete entry.crop;
  else if (
    c && typeof c === 'object' && !Array.isArray(c) &&
    isPct(c.x) && isPct(c.y) && isPct(c.width) && isPct(c.height) &&
    c.width > 0 && c.height > 0 && c.x + c.width <= 100 && c.y + c.height <= 100
  ) entry.crop = { x: c.x, y: c.y, width: c.width, height: c.height };
  else fail('bad-crop');
}
if (Object.keys(entry).length) meta[name] = entry;
else delete meta[name];
fs.mkdirSync(dir, { recursive: true });
const tmp = metaPath + '.tmp';
fs.writeFileSync(tmp, JSON.stringify(meta, null, 2));
fs.renameSync(tmp, metaPath);
const st = fs.statSync(path.join(dir, name));
console.log(JSON.stringify({ ok: true, size: st.size, entry: Object.hasOwn(meta, name) ? meta[name] : null }));
`

// imagesDeleteScript removes one image and its metadata entry (the
// cherry-pick of astroadmin's delete): the file unlinks first, the metadata
// follows — a failed unlink leaves both as they were.
const imagesDeleteScript = `import fs from 'node:fs';
import path from 'node:path';

const name = process.argv[2];
const dir = path.join(process.cwd(), 'public', 'images');
const metaPath = path.join(dir, '.metadata.json');
const fail = (reason) => {
  console.log(JSON.stringify({ ok: false, reason }));
  process.exit(1);
};

if (!name || name.includes('/') || name.includes('\\\\') || name.startsWith('.')) fail('bad-name');
if (!fs.existsSync(path.join(dir, name))) fail('not-found');
fs.unlinkSync(path.join(dir, name));
try {
  const parsed = JSON.parse(fs.readFileSync(metaPath, 'utf8'));
  if (parsed && typeof parsed === 'object' && !Array.isArray(parsed) && Object.hasOwn(parsed, name)) {
    delete parsed[name];
    const tmp = metaPath + '.tmp';
    fs.writeFileSync(tmp, JSON.stringify(parsed, null, 2));
    fs.renameSync(tmp, metaPath);
  }
} catch {}
console.log(JSON.stringify({ ok: true }));
`

// imagesContentScript prints one library image's content as base64 — the
// browser has no direct route to the environment's filesystem, so the
// library's thumbnails ride this endpoint (the upload cap bounds the
// payload).
const imagesContentScript = `import fs from 'node:fs';
import path from 'node:path';

const name = process.argv[2];
const dir = path.join(process.cwd(), 'public', 'images');
const fail = (reason) => {
  console.log(JSON.stringify({ ok: false, reason }));
  process.exit(1);
};

if (!name || name.includes('/') || name.includes('\\\\') || name.startsWith('.')) fail('bad-name');
if (!fs.existsSync(path.join(dir, name))) fail('not-found');
const raw = fs.readFileSync(path.join(dir, name));
console.log(JSON.stringify({ ok: true, content: raw.toString('base64') }));
`

// contentScriptFiles maps every script filename to its contents — the
// base64 writer below iterates it, so adding a script is one entry here.
func contentScriptFiles() map[string]string {
	return map[string]string{
		"hook.mjs":           pacaHookScript,
		"shim.mjs":           pacaShimScript,
		"dump.mjs":           pacaDumpScript,
		"read.mjs":           pacaReadScript,
		"save.mjs":           pacaSaveScript,
		"bootstrap.ts":       contentBootstrapConfig,
		"preview-dev.mjs":    previewDevScript,
		"preview-inject.mjs": previewInjectScript,
		"languages.mjs":      languagesScript,
		"images-list.mjs":    imagesListScript,
		"images-write.mjs":   imagesWriteScript,
		"images-meta.mjs":    imagesMetaScript,
		"images-delete.mjs":  imagesDeleteScript,
		"images-content.mjs": imagesContentScript,
	}
}
