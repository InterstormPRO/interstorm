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
// not answering it makes sure the project has its dependencies and then
// launches `astro dev` detached (PACA_PREVIEW=1 marks the run so the injected
// integration knows it serves the preview), polling until the server responds.
// Prints {"ready":true} when it came up, {"ready":false,"installing":true}
// while a dependency install it started is still running, and
// {"ready":false,"log":"<tail>"} when the server did not come up — the service
// maps the last one to ErrPreviewFailed.
//
// The dependency step is what makes a freshly provisioned site previewable at
// all: `npm create astro --install` logs a failed install as a warning and
// still exits 0, so the workspace can reach "ready" without node_modules, and
// an astro that npx fetches for itself cannot resolve the project's own
// imports — the dev server dies mid-boot and the studio shows an empty frame.
const previewDevScript = `import net from 'node:net';
import fs from 'node:fs';
import path from 'node:path';

const LOG = '/tmp/paca-preview.log';
const MARKER = '/tmp/paca-preview.pid';
const INSTALL_LOG = '/tmp/paca-preview-install.log';
const INSTALL_PID = '/tmp/paca-preview-install.pid';
const ASTRO_BIN = path.join(process.cwd(), 'node_modules', '.bin', 'astro');
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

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

// isRunning reports whether the process the pid file names is still alive. A
// helper spawned by an earlier call outlives this one, and the caller is meant
// to call again — so this is how a second install is refused. EPERM means the
// pid exists but belongs to someone else, which is still "running".
function isRunning(pidFile) {
  let pid = 0;
  try { pid = Number(fs.readFileSync(pidFile, 'utf8').trim()); } catch { return false; }
  if (!pid) return false;
  try { process.kill(pid, 0); return true; } catch (e) { return e.code === 'EPERM'; }
}

function tail(file, n) {
  try { return fs.readFileSync(file, 'utf8').slice(-n); } catch { return ''; }
}

if (!(await probe())) {
  const { spawn } = await import('node:child_process');

  if (!fs.existsSync(ASTRO_BIN) && !isRunning(INSTALL_PID)) {
    const installing = spawn('setsid', ['nohup', 'npm', 'install', '--no-fund', '--no-audit'], {
      cwd: process.cwd(),
      detached: true,
      stdio: ['ignore', fs.openSync(INSTALL_LOG, 'a'), fs.openSync(INSTALL_LOG, 'a')],
    });
    installing.unref();
    fs.writeFileSync(INSTALL_PID, String(installing.pid));
  }

  const installDeadline = Date.now() + 30000;
  while (!fs.existsSync(ASTRO_BIN) && Date.now() < installDeadline) await sleep(2000);
  if (!fs.existsSync(ASTRO_BIN)) {
    console.log(JSON.stringify({
      ready: false,
      installing: isRunning(INSTALL_PID),
      log: tail(INSTALL_LOG, 1200),
    }));
    process.exit(0);
  }

  // npm links the binaries before it finishes writing the tree, and a dev
  // server launched inside that window reads a half-installed node_modules.
  const installEnd = Date.now() + 10000;
  while (isRunning(INSTALL_PID) && Date.now() < installEnd) await sleep(1000);

  fs.rmSync(MARKER, { force: true });
  const child = spawn('setsid', ['nohup', ASTRO_BIN, 'dev', '--host', '0.0.0.0', '--port', '4321'], {
    cwd: process.cwd(),
    detached: true,
    stdio: ['ignore', fs.openSync(LOG, 'a'), fs.openSync(LOG, 'a')],
    env: { ...process.env, PACA_PREVIEW: '1' },
  });
  child.unref();
  fs.writeFileSync(MARKER, String(child.pid));
}

const deadline = Date.now() + 60000;
while (Date.now() < deadline) {
  if (await probe()) {
    console.log(JSON.stringify({ ready: true }));
    process.exit(0);
  }
  await sleep(2000);
}
console.log(JSON.stringify({ ready: false, log: tail(LOG, 2000) }));
`

// previewInjectScript writes the click-to-edit runtime into the project and
// wires it into the Astro config — idempotently and defensively (ported from
// astroadmin's integration, decision 7: no second UI, Paca's editor drives
// it). The runtime only acts inside the preview iframe (PACA_PREVIEW=1): a
// click on a data-paca-field node posts fieldFocus with the field's kind, its
// current value and its box, the box is reported again as the page scrolls, a
// click on anything else posts fieldBlur, and an unmarked link still simply
// navigates. A config it cannot patch safely stays untouched — the preview
// still runs, only the click-to-edit runtime is missing. Prints one JSON
// object on stdout.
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
  '',
  "  // The kit's empty picture slots are preview-only: a visitor sees a page",
  '  // without the box, the studio sees a target to drop an image into.',
  '  document.documentElement.classList.add("paca-preview");',
  '',
  '  var currentHighlight = null;',
  '  var highlightTimer = null;',
  '  var activeEl = null;',
  '  var affordance = document.createElement("style");',
  '  affordance.textContent = "[data-paca-field]{cursor:pointer}" +',
  '    "[data-paca-field]:hover{outline:2px dashed rgba(59,130,246,.7);outline-offset:3px}" +',
  "  // A form is one object to the studio, not its inputs: the outline says the",
  '  // block answers to a click, and the click handler stops the page from typing',
  '  // into it or sending a real lead out of the preview.',
  '    "[data-paca-form]{cursor:pointer}" +',
  '    "[data-paca-form]:hover{outline:2px dashed rgba(168,85,247,.7);outline-offset:3px}" +',
  '    ".paca-highlight{outline:2px solid #3b82f6;outline-offset:3px}";',
  '  document.head.appendChild(affordance);',
  '',
  '  function post(message) {',
  '    message.source = "paca-preview";',
  '    message.page = window.location.pathname;',
  '    try { window.parent.postMessage(message, "*"); } catch (e) {}',
  '  }',
  '',
  '  function rectOf(el) {',
  '    try {',
  '      var r = el.getBoundingClientRect();',
  '      return { x: r.left, y: r.top, width: r.width, height: r.height };',
  '    } catch (e) {',
  '      return null;',
  '    }',
  '  }',
  '',
  '  // The value the editor opens with. A picture carries its url in src, and an',
  '  // empty slot carries none - which is what tells the editor to offer one.',
  '  function valueOf(el) {',
  '    var kind = el.getAttribute("data-paca-kind") || "text";',
  '    if (kind === "image") return el.getAttribute("src") || "";',
  '    return (el.textContent || "").trim();',
  '  }',
  '',
  '  post({ type: "pageNavigation", pathname: window.location.pathname });',
  '',
  '  var NAVIGATING_LINK = "a[href], area[href]";',
  '  document.addEventListener("click", function (event) {',
  '    var target = event.target;',
  '    if (!target || typeof target.closest !== "function") return;',
  "    // A marked node is the studio's, even when it is a link: the brand and the",
  '    // menu items are content, and clicking one opens its editor instead of',
  '    // leaving the page the owner is working on.',
  "    // A form is checked first and wins: its inputs carry no field markers, and",
  '    // stopping the click keeps a click inside the preview from typing into a',
  '    // real form or sending a real lead somewhere.',
  '    var form = target.closest("[data-paca-form]");',
  '    if (form) {',
  '      event.preventDefault();',
  '      activeEl = form;',
  '      post({',
  '        type: "formFocus",',
  '        form: form.getAttribute("data-paca-form"),',
  '        rect: rectOf(form)',
  '      });',
  '      return;',
  '    }',
  '    var el = target.closest("[data-paca-field]");',
  '    if (el) {',
  '      event.preventDefault();',
  '      activeEl = el;',
  '      post({',
  '        type: "fieldFocus",',
  '        field: el.getAttribute("data-paca-field"),',
  '        kind: el.getAttribute("data-paca-kind") || "text",',
  '        value: valueOf(el),',
  '        rect: rectOf(el)',
  '      });',
  '      return;',
  '    }',
  '    if (target.closest(NAVIGATING_LINK)) return;',
  '    if (activeEl) {',
  '      activeEl = null;',
  '      post({ type: "fieldBlur" });',
  '    }',
  '  });',
  '',
  "  // The popover lives in the parent, pinned to the field's box. Scrolling the",
  '  // page - or the frame being resized - moves that box, so the runtime keeps',
  '  // reporting it, throttled to what the eye can follow.',
  '  var rectTimer = null;',
  '  function reportRect() {',
  '    if (!activeEl || !document.body || !document.body.contains(activeEl)) return;',
  '    var form = activeEl.getAttribute("data-paca-form");',
  '    if (form !== null) {',
  '      post({ type: "formRect", form: form, rect: rectOf(activeEl) });',
  '      return;',
  '    }',
  '    post({',
  '      type: "fieldRect",',
  '      field: activeEl.getAttribute("data-paca-field"),',
  '      rect: rectOf(activeEl)',
  '    });',
  '  }',
  '  function onFrameMoved() {',
  '    if (rectTimer) return;',
  '    rectTimer = window.setTimeout(function () {',
  '      rectTimer = null;',
  '      reportRect();',
  '    }, 80);',
  '  }',
  '  window.addEventListener("scroll", onFrameMoved, true);',
  '  window.addEventListener("resize", onFrameMoved);',
  '',
  '  function highlightEl(el) {',
  '    if (currentHighlight) currentHighlight.classList.remove("paca-highlight");',
  '    if (highlightTimer) clearTimeout(highlightTimer);',
  '    el.scrollIntoView({ behavior: "smooth", block: "center" });',
  '    el.classList.add("paca-highlight");',
  '    currentHighlight = el;',
  '    activeEl = el;',
  '    highlightTimer = setTimeout(function () {',
  '      el.classList.remove("paca-highlight");',
  '      if (currentHighlight === el) currentHighlight = null;',
  '      highlightTimer = null;',
  '    }, 1500);',
  '  }',
  '',
  '  function findField(name) {',
  '    var els = document.querySelectorAll("[data-paca-field]");',
  '    for (var i = 0; i < els.length; i++) {',
  '      if (els[i].getAttribute("data-paca-field") === name) return els[i];',
  '    }',
  '    return null;',
  '  }',
  '',
  '  window.addEventListener("message", function (event) {',
  '    var data = event.data || {};',
  '    if (data.type === "restoreScroll") { window.scrollTo(0, data.scrollY); return; }',
  '    // The studio reloads the frame after an agent turn or a publish instead of',
  '    // throwing the page state away: a bare location.reload() would lose the',
  "    // scroll and the route the user was looking at, and reassigning the iframe's",
  '    // src from the parent always lands back on "/".',
  '    if (data.type === "paca:reload") { window.location.reload(); return; }',
  '    if (data.type === "highlightField") {',
  '      var field = data.field;',
  '      if (typeof field !== "string" || field === "") return;',
  '      var el = findField(field);',
  '      if (el) highlightEl(el);',
  '      return;',
  '    }',
  '    if (data.type === "clearField") {',
  '      activeEl = null;',
  '      if (currentHighlight) {',
  '        currentHighlight.classList.remove("paca-highlight");',
  '        currentHighlight = null;',
  '      }',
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
// Image library (slice J) — the site's public/images directory and its
// per-page folders under public/images/pages
// -------------------------------------------------------------------------

// imagesListScript reports the library: the files of public/images plus the files
// of every page folder under public/images/pages, each with its size and the
// details stored in the .metadata.json beside it (the cherry-pick of astroadmin's
// metadata file, keyed by filename inside its own folder).
//
// One optional argument narrows the walk: an empty page lists the library's root
// alone, a slug lists that page's folder alone, and no argument at all lists
// everything. The service always asks for everything — one walk costs the same
// whatever the answer is filtered to, so its cache holds the whole library and a
// page's view is a filter over it.
const imagesListScript = `import fs from 'node:fs';
import path from 'node:path';

const root = path.join(process.cwd(), 'public', 'images');
const pagesRoot = path.join(root, 'pages');
const PAGE = /^[a-z0-9][a-z0-9-]{0,79}$/;

// Asked for a folder the naming rules refuse, the walk answers as the empty
// library rather than reaching outside public/images: a page filter is a
// convenience, never a path.
const wanted = process.argv.length > 2 ? String(process.argv[2] || '') : null;
if (wanted !== '' && wanted !== null && !PAGE.test(wanted)) {
  console.log(JSON.stringify({ images: [] }));
  process.exit(0);
}

const readMeta = (dir) => {
  try {
    const parsed = JSON.parse(fs.readFileSync(path.join(dir, '.metadata.json'), 'utf8'));
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) return parsed;
  } catch {}
  return {};
};

const listDir = (dir, page) => {
  const meta = readMeta(dir);
  const out = [];
  if (!fs.existsSync(dir)) return out;
  for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
    if (!ent.isFile() || ent.name.startsWith('.')) continue;
    const st = fs.statSync(path.join(dir, ent.name));
    const raw = Object.hasOwn(meta, ent.name) ? meta[ent.name] : null;
    const entry = raw && typeof raw === 'object' && !Array.isArray(raw) ? raw : {};
    out.push({
      name: ent.name,
      page,
      url: page ? '/images/pages/' + page + '/' + ent.name : '/images/' + ent.name,
      size: st.size,
      alt: typeof entry.alt === 'string' ? entry.alt : undefined,
      focalPoint: entry.focalPoint && typeof entry.focalPoint === 'object' ? entry.focalPoint : undefined,
      crop: entry.crop && typeof entry.crop === 'object' ? entry.crop : undefined,
    });
  }
  return out;
};

let out = [];
if (wanted === null || wanted === '') out = out.concat(listDir(root, ''));
if (wanted === null) {
  if (fs.existsSync(pagesRoot)) {
    for (const ent of fs.readdirSync(pagesRoot, { withFileTypes: true })) {
      // A folder the naming rules would refuse is skipped rather than listed: the
      // API can never answer for its files, so offering them would promise a
      // delete that always fails.
      if (!ent.isDirectory() || !PAGE.test(ent.name)) continue;
      out = out.concat(listDir(path.join(pagesRoot, ent.name), ent.name));
    }
  }
} else if (wanted !== '') {
  out = listDir(path.join(pagesRoot, wanted), wanted);
}
out.sort((a, b) => (a.page + '/' + a.name).localeCompare(b.page + '/' + b.name));
console.log(JSON.stringify({ images: out }));
`

// imagesWriteScript lands one uploaded image: the service appended its base64
// content to a staging file in chunks (argv cannot carry megabytes — the kernel
// caps one argument at 128KB), this script decodes, caps and writes the file into
// the library folder the second argument names — public/images when it is empty.
const imagesWriteScript = `import fs from 'node:fs';
import path from 'node:path';

const name = process.argv[2];
const page = String(process.argv[3] || '');
const staging = '/tmp/paca-image-upload.b64';
const PAGE = /^[a-z0-9][a-z0-9-]{0,79}$/;
const MAX = 10 * 1024 * 1024;

const fail = (reason) => {
  console.log(JSON.stringify({ ok: false, reason }));
  process.exit(1);
};

if (!name || name.includes('/') || name.includes('\\\\') || name.startsWith('.')) fail('bad-name');
if (page && !PAGE.test(page)) fail('bad-page');
let raw;
try {
  raw = Buffer.from(fs.readFileSync(staging, 'utf8'), 'base64');
} catch {
  fail('staging-missing');
}
if (!raw.length) fail('empty');
if (raw.length > MAX) fail('too-large');
const dir = page
  ? path.join(process.cwd(), 'public', 'images', 'pages', page)
  : path.join(process.cwd(), 'public', 'images');
fs.mkdirSync(dir, { recursive: true });
fs.writeFileSync(path.join(dir, name), raw);
try { fs.unlinkSync(staging); } catch {}
console.log(JSON.stringify({ ok: true, name, page, size: raw.length }));
`

// imagesMetaScript updates one image's details in the .metadata.json of the folder
// the second argument names (empty is public/images): only the keys the patch
// carries change, a null value clears one. Shapes mirror astroadmin's: alt text;
// focalPoint {x, y} as 0..100 percentages; crop {x, y, width, height} as
// percentages inside the image.
const imagesMetaScript = `import fs from 'node:fs';
import path from 'node:path';

const name = process.argv[2];
const page = String(process.argv[3] || '');
const patch = JSON.parse(Buffer.from(process.argv[4], 'base64').toString('utf8'));
const PAGE = /^[a-z0-9][a-z0-9-]{0,79}$/;
const dir = page
  ? path.join(process.cwd(), 'public', 'images', 'pages', page)
  : path.join(process.cwd(), 'public', 'images');
const metaPath = path.join(dir, '.metadata.json');
const fail = (reason) => {
  console.log(JSON.stringify({ ok: false, reason }));
  process.exit(1);
};

if (!name || name.includes('/') || name.includes('\\\\') || name.startsWith('.')) fail('bad-name');
if (page && !PAGE.test(page)) fail('bad-page');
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
console.log(JSON.stringify({ ok: true, page, size: st.size, entry: Object.hasOwn(meta, name) ? meta[name] : null }));
`

// imagesDeleteScript removes one image and its metadata entry (the
// cherry-pick of astroadmin's delete): the file unlinks first, the metadata
// follows — a failed unlink leaves both as they were. The second argument
// names the folder the picture lives in; empty is the library's root.
const imagesDeleteScript = `import fs from 'node:fs';
import path from 'node:path';

const name = process.argv[2];
const page = String(process.argv[3] || '');
const PAGE = /^[a-z0-9][a-z0-9-]{0,79}$/;
const dir = page
  ? path.join(process.cwd(), 'public', 'images', 'pages', page)
  : path.join(process.cwd(), 'public', 'images');
const metaPath = path.join(dir, '.metadata.json');
const fail = (reason) => {
  console.log(JSON.stringify({ ok: false, reason }));
  process.exit(1);
};

if (!name || name.includes('/') || name.includes('\\\\') || name.startsWith('.')) fail('bad-name');
if (page && !PAGE.test(page)) fail('bad-page');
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
// payload). The second argument names the folder the picture lives in;
// empty is the library's root.
const imagesContentScript = `import fs from 'node:fs';
import path from 'node:path';

const name = process.argv[2];
const page = String(process.argv[3] || '');
const PAGE = /^[a-z0-9][a-z0-9-]{0,79}$/;
const dir = page
  ? path.join(process.cwd(), 'public', 'images', 'pages', page)
  : path.join(process.cwd(), 'public', 'images');
const fail = (reason) => {
  console.log(JSON.stringify({ ok: false, reason }));
  process.exit(1);
};

if (!name || name.includes('/') || name.includes('\\\\') || name.startsWith('.')) fail('bad-name');
if (page && !PAGE.test(page)) fail('bad-page');
if (!fs.existsSync(path.join(dir, name))) fail('not-found');
const raw = fs.readFileSync(path.join(dir, name));
console.log(JSON.stringify({ ok: true, content: raw.toString('base64') }));
`

// -------------------------------------------------------------------------
// Branding (migration 000144) — public/paca-brand.css, public/paca-theme.js,
// the favicon copy and the head injection across src/**/*.astro and
// src/**/*.html. The whole set travels as one base64 JSON argv; the favicon's
// bytes ride the /tmp staging file (the service uploads them), never an exec
// argument. Idempotent by construction: every write replaces what it owns,
// the head block is marker-guarded.
// -------------------------------------------------------------------------

const brandScript = `import fs from 'node:fs';
import path from 'node:path';

const FAIL = (reason) => {
  console.log(JSON.stringify({ ok: false, reason }));
  process.exit(1);
};

const dir = process.cwd();
const publicDir = path.join(dir, 'public');
const staging = '/tmp/paca-favicon.b64';
const HEX = /^#[0-9a-fA-F]{6}$/;
const EXT = /^[.][a-z0-9]+$/;
const KEYS = ['background', 'surface', 'text', 'brand', 'brand_secondary'];
const BEGIN = '<!-- paca:head begin -->';
const END = '<!-- paca:head end -->';

let input;
try {
  input = JSON.parse(Buffer.from(process.argv[2] || '', 'base64').toString('utf8'));
} catch {
  FAIL('bad-input');
}
if (!input || typeof input !== 'object') FAIL('bad-input');

const branding = input.branding && typeof input.branding === 'object' ? input.branding : {};
const themes = input.themes === true;
const faviconExt = typeof input.favicon === 'string' && EXT.test(input.favicon) ? input.favicon.toLowerCase() : null;
const locale = typeof input.defaultLocale === 'string' ? input.defaultLocale.toLowerCase() : '';

// The font plan (see branding.go's buildFontsPlan): slot values are already
// resolved CSS — a built-in stack verbatim or a quoted family with a generic
// fallback — and faces list the staged files to land under public/fonts/.
// Every field is re-checked here: the script is the last gate before bytes
// reach the workspace.
const FONT_FILE = /^[a-z][a-z0-9._-]{1,95}$/;
const FONT_FAMILY = /^[A-Za-z0-9][A-Za-z0-9 _.-]{0,63}$/;
const FONT_VALUE = /^[A-Za-z0-9 ,"\-+.()]{1,400}$/;
const FONT_RANGES = /^[U0-9a-fA-F+, \-.?]{1,800}$/;
const FONT_STAGED = /^[a-z0-9.\-]{1,64}$/;
const FONTS_DIR = 'fonts';
const FONT_FORMAT = { '.woff2': 'woff2', '.woff': 'woff', '.ttf': 'truetype', '.otf': 'opentype' };
function fontFormat(name) {
  const i = name.lastIndexOf('.');
  return i > 0 ? FONT_FORMAT[name.slice(i).toLowerCase()] || '' : '';
}
function fontValue(v) {
  return typeof v === 'string' && FONT_VALUE.test(v) ? v : '';
}
const fontsPlan = input.fonts && typeof input.fonts === 'object' ? input.fonts : null;
const fontBody = fontsPlan ? fontValue(fontsPlan.body) : '';
const fontHead = fontsPlan ? fontValue(fontsPlan.headings) : '';
const fontMono = fontsPlan ? fontValue(fontsPlan.mono) : '';
const faces = fontsPlan && Array.isArray(fontsPlan.faces) ? fontsPlan.faces.filter(function (f) {
  if (!f || typeof f !== 'object') return false;
  if (typeof f.family !== 'string' || !FONT_FAMILY.test(f.family)) return false;
  if (typeof f.file !== 'string' || !FONT_FILE.test(f.file) || f.file.indexOf('..') >= 0) return false;
  if (!fontFormat(f.file)) return false;
  if (typeof f.staged !== 'string' || !FONT_STAGED.test(f.staged) || f.staged.indexOf('..') >= 0) return false;
  const w = Number(f.weight);
  if (!Number.isInteger(w) || w < 100 || w > 950) return false;
  if (f.style !== 'normal' && f.style !== 'italic') return false;
  if (typeof f.ranges === 'string' && f.ranges && !FONT_RANGES.test(f.ranges)) return false;
  return true;
}) : [];
const hasFonts = !!(fontBody || fontHead || fontMono || faces.length);

function color(v) {
  return typeof v === 'string' && HEX.test(v) ? v.toLowerCase() : '';
}

// The curated neutral palettes: what a site gets when themes are on and no
// color was chosen — the dark theme works out of the box.
const LIGHT_DEFAULTS = { background: '#ffffff', surface: '#f5f5f7', text: '#18181b', brand: '#2563eb', brand_secondary: '#7c3aed' };
const DARK_DEFAULTS = { background: '#0f0f11', surface: '#1c1c20', text: '#e4e4e7', brand: '#60a5fa', brand_secondary: '#a78bfa' };

function hexToRgb(hex) {
  return { r: parseInt(hex.slice(1, 3), 16), g: parseInt(hex.slice(3, 5), 16), b: parseInt(hex.slice(5, 7), 16) };
}
function rgbToHex(r, g, b) {
  const c = (v) => Math.max(0, Math.min(255, Math.round(v))).toString(16).padStart(2, '0');
  return '#' + c(r) + c(g) + c(b);
}
function rgbToHsl(r, g, b) {
  r /= 255; g /= 255; b /= 255;
  const max = Math.max(r, g, b);
  const min = Math.min(r, g, b);
  const l = (max + min) / 2;
  if (max === min) return { h: 0, s: 0, l: l * 100 };
  const d = max - min;
  const s = l > 0.5 ? d / (2 - max - min) : d / (max + min);
  let h;
  if (max === r) h = (g - b) / d + (g < b ? 6 : 0);
  else if (max === g) h = (b - r) / d + 2;
  else h = (r - g) / d + 4;
  return { h: h * 60, s: s * 100, l: l * 100 };
}
function hslToRgb(h, s, l) {
  h = ((h % 360) + 360) % 360; s /= 100; l /= 100;
  const c = (1 - Math.abs(2 * l - 1)) * s;
  const x = c * (1 - Math.abs(((h / 60) % 2) - 1));
  const m = l - c / 2;
  let r = 0, g = 0, b = 0;
  if (h < 60) { r = c; g = x; }
  else if (h < 120) { r = x; g = c; }
  else if (h < 180) { g = c; b = x; }
  else if (h < 240) { g = x; b = c; }
  else if (h < 300) { r = x; b = c; }
  else { r = c; b = x; }
  return { r: (r + m) * 255, g: (g + m) * 255, b: (b + m) * 255 };
}
function toHsl(hex) {
  const { r, g, b } = hexToRgb(hex);
  return rgbToHsl(r, g, b);
}
function fromHsl(h, s, l) {
  const { r, g, b } = hslToRgb(h, s, l);
  return rgbToHex(r, g, b);
}

// The dark palette derived from the light one: the background and the text
// trade lightness, the surface darkens below the background's, and the brand
// colors are lifted until they read on the dark ground.
function deriveDark(light) {
  const bg = toHsl(light.background);
  const tx = toHsl(light.text);
  const br = toHsl(light.brand);
  const br2 = toHsl(light.brand_secondary);
  return {
    background: fromHsl(bg.h, bg.s * 0.6, 10),
    surface: fromHsl(bg.h, bg.s * 0.5, 16),
    text: fromHsl(tx.h, Math.min(tx.s, 25), 90),
    brand: fromHsl(br.h, br.s, Math.max(br.l, 55)),
    brand_secondary: fromHsl(br2.h, br2.s, Math.max(br2.l, 60)),
  };
}

const userLight = {};
let hasColors = false;
for (const k of KEYS) {
  const v = color(branding[k]);
  if (v) { userLight[k] = v; hasColors = true; }
}
const light = Object.assign({}, LIGHT_DEFAULTS, userLight);
const dark = themes ? (hasColors ? deriveDark(light) : DARK_DEFAULTS) : null;

function tokenBlock(p) {
  return '  --paca-bg: ' + p.background + ';\n' +
    '  --paca-surface: ' + p.surface + ';\n' +
    '  --paca-text: ' + p.text + ';\n' +
    '  --paca-brand: ' + p.brand + ';\n' +
    '  --paca-brand-2: ' + p.brand_secondary + ';\n';
}

function fontFaceBlock() {
  let css = '';
  for (const f of faces) {
    css += '@font-face {\n' +
      '  font-family: "' + f.family + '";\n' +
      '  src: url("/fonts/' + f.file + '") format("' + fontFormat(f.file) + '");\n' +
      '  font-weight: ' + Number(f.weight) + ';\n' +
      '  font-style: ' + f.style + ';\n';
    if (typeof f.ranges === 'string' && f.ranges) css += '  unicode-range: ' + f.ranges + ';\n';
    css += '  font-display: swap;\n}\n';
  }
  return css;
}

function fontTokenBlock() {
  let t = '';
  if (fontBody) t += '  --paca-font-body: ' + fontBody + ';\n';
  if (fontHead) t += '  --paca-font-headings: ' + fontHead + ';\n';
  if (fontMono) t += '  --paca-font-mono: ' + fontMono + ';\n';
  return t;
}

function buildCss(themed) {
  let css = '/* paca:brand - generated by brand.mjs, do not edit by hand */\n';
  css += fontFaceBlock();
  // Colors and fonts share the file but not the decision: with only fonts
  // chosen the stylesheet carries the font section and the starter's own
  // palette stays untouched.
  const colorsOn = hasColors || themed;
  css += ':root {\n' + (colorsOn ? tokenBlock(light) : '') + fontTokenBlock() + '}\n';
  if (colorsOn) {
    css += 'body { background-color: var(--paca-bg); color: var(--paca-text); }\n';
    css += 'a { color: var(--paca-brand); }\n';
    css += 'button, [type="submit"], .btn { background-color: var(--paca-brand); color: var(--paca-bg); }\n';
  }
  if (fontBody) css += 'body { font-family: var(--paca-font-body); }\n';
  if (fontHead) css += 'h1, h2, h3, h4, h5, h6 { font-family: var(--paca-font-headings); }\n';
  if (fontMono) css += 'code, kbd, pre, samp { font-family: var(--paca-font-mono); }\n';
  if (themed) {
    css += '[data-paca-theme="light"] {\n' + tokenBlock(light) + fontTokenBlock() + '}\n';
    css += '[data-paca-theme="dark"] {\n' + tokenBlock(dark) + fontTokenBlock() + '}\n';
    css += '@media (prefers-color-scheme: dark) {\n  :root:not([data-paca-theme]) {\n' + tokenBlock(dark) + fontTokenBlock() + '  }\n}\n';
  }
  return css;
}

// --- 1. the stylesheet ---
let cssState = 'off';
const cssPath = path.join(publicDir, 'paca-brand.css');
if (hasColors || themes || hasFonts) {
  fs.mkdirSync(publicDir, { recursive: true });
  fs.writeFileSync(cssPath, buildCss(themes));
  cssState = 'written';
} else if (fs.existsSync(cssPath)) {
  fs.unlinkSync(cssPath);
  cssState = 'removed';
}

// --- 2. the theme switch ---
function buildThemeJs() {
  const labels = locale.indexOf('ru') === 0
    ? { auto: 'Тема: как у системы', light: 'Светлая', dark: 'Тёмная' }
    : { auto: 'Theme: system', light: 'Light', dark: 'Dark' };
  const lines = [
    '/* paca:theme - generated by brand.mjs */',
    '(function () {',
    '  var KEY = "paca-theme";',
    '  var LABELS = ' + JSON.stringify(labels) + ';',
    '  function apply(mode) {',
    '    var root = document.documentElement;',
    '    if (mode === "light" || mode === "dark") root.setAttribute("data-paca-theme", mode);',
    '    else root.removeAttribute("data-paca-theme");',
    '  }',
    '  function current() {',
    '    try { return localStorage.getItem(KEY) || "auto"; } catch (e) { return "auto"; }',
    '  }',
    '  function render() {',
    '    var mode = current();',
    '    apply(mode);',
    '    var btn = document.getElementById("paca-theme-toggle");',
    '    if (btn) btn.textContent = LABELS[mode] || LABELS.auto;',
    '  }',
    '  function cycle() {',
    '    var mode = current();',
    '    var next = mode === "auto" ? "light" : mode === "light" ? "dark" : "auto";',
    '    try { localStorage.setItem(KEY, next); } catch (e) {}',
    '    render();',
    '  }',
    '  function mount() {',
    '    if (document.getElementById("paca-theme-toggle")) { render(); return; }',
    '    var btn = document.createElement("button");',
    '    btn.id = "paca-theme-toggle";',
    '    btn.type = "button";',
    '    btn.setAttribute("aria-label", "Toggle theme");',
    '    btn.style.cssText = "position:fixed;right:16px;bottom:16px;z-index:99999;padding:8px 14px;border-radius:999px;border:1px solid rgba(128,128,128,.4);background:var(--paca-surface,#fff);color:var(--paca-text,#111);font:500 13px/1.2 system-ui,sans-serif;cursor:pointer;box-shadow:0 2px 10px rgba(0,0,0,.15);";',
    '    btn.addEventListener("click", cycle);',
    '    document.body.appendChild(btn);',
    '    render();',
    '  }',
    '  window.addEventListener("storage", function (e) { if (!e.key || e.key === KEY) render(); });',
    '  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", mount);',
    '  else mount();',
    '})();',
  ];
  return lines.join('\n');
}

let themeState = 'off';
const themePath = path.join(publicDir, 'paca-theme.js');
if (themes) {
  fs.mkdirSync(publicDir, { recursive: true });
  fs.writeFileSync(themePath, buildThemeJs());
  themeState = 'written';
} else if (fs.existsSync(themePath)) {
  fs.unlinkSync(themePath);
  themeState = 'removed';
}

// --- 3. the favicon copy ---
let faviconState = 'none';
if (fs.existsSync(publicDir)) {
  const keep = faviconExt ? 'paca-favicon' + faviconExt : '';
  for (const ent of fs.readdirSync(publicDir)) {
    if (ent.indexOf('paca-favicon.') === 0 && ent !== keep) {
      try { fs.unlinkSync(path.join(publicDir, ent)); } catch {}
    }
  }
}
if (faviconExt) {
  let raw = null;
  try { raw = Buffer.from(fs.readFileSync(staging, 'utf8'), 'base64'); } catch {}
  if (raw && raw.length) {
    fs.mkdirSync(publicDir, { recursive: true });
    fs.writeFileSync(path.join(publicDir, 'paca-favicon' + faviconExt), raw);
    faviconState = 'written';
    try { fs.unlinkSync(staging); } catch {}
  } else {
    faviconState = 'missing';
  }
} else {
  faviconState = 'removed';
}

// --- 4. the font files ---
let fontState = 'none';
const fontsDir = path.join(publicDir, FONTS_DIR);
if (fs.existsSync(fontsDir)) {
  const keep = new Set(faces.map((f) => f.file));
  for (const ent of fs.readdirSync(fontsDir)) {
    // Only the product's own files (the 'paca-' marker is the ownership
    // flag) — a workspace's handwritten fonts/ entries are never touched.
    if (ent.indexOf('paca-') === 0 && !keep.has(ent)) {
      try { fs.unlinkSync(path.join(fontsDir, ent)); } catch {}
    }
  }
  try { if (fs.readdirSync(fontsDir).length === 0) fs.rmdirSync(fontsDir); } catch {}
}
if (faces.length) {
  fs.mkdirSync(fontsDir, { recursive: true });
  let wrote = 0;
  for (const f of faces) {
    let raw = null;
    try { raw = Buffer.from(fs.readFileSync('/tmp/' + f.staged, 'utf8'), 'base64'); } catch {}
    if (raw && raw.length) {
      try {
        fs.writeFileSync(path.join(fontsDir, f.file), raw);
        wrote++;
      } catch {}
      try { fs.unlinkSync('/tmp/' + f.staged); } catch {}
    }
  }
  fontState = wrote ? 'written' : 'missing';
} else if (fontsPlan) {
  fontState = 'removed';
}

// --- 5. the head injection across src/**/*.astro and src/**/*.html ---
const inject = faviconState === 'written' || hasColors || themes || hasFonts;
const faviconHref = faviconState === 'written' ? '/paca-favicon' + faviconExt : '';
const blockLines = [BEGIN];
if (faviconState === 'written') blockLines.push('  <link rel="icon" href="/paca-favicon' + faviconExt + '" />');
if (hasColors || themes || hasFonts) blockLines.push('  <link rel="stylesheet" href="/paca-brand.css" />');
if (themes) blockLines.push('  <script src="/paca-theme.js" defer></script>');
blockLines.push(END);
const block = blockLines.join('\n');

const LINK_RE = /<link\b[^>]*>/gi;
const REL_RE = /(?:^|\s)rel\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))/i;
const HREF_RE = /(\s)href\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))/i;
const ORIG_READ_RE = /(?:^|\s)data-paca-orig\s*=\s*(?:"([^"]*)"|'([^']*)')/i;
const ORIG_WRITE_RE = /(\s)data-paca-orig\s*=\s*(?:"[^"]*"|'[^']*')/i;
const ORIG_STRIP_RE = /\s+data-paca-orig\s*=\s*(?:"[^"]*"|'[^']*')/i;

function pickMatch(m, first) {
  if (!m) return null;
  for (let i = first; i <= first + 2; i++) {
    if (m[i] !== undefined) return m[i];
  }
  return null;
}

function quotedAttr(v) {
  return v.indexOf('"') < 0 ? '"' + v + '"' : "'" + v + "'";
}

// Existing icon links in the owner's or starter's markup point at files the
// upload never replaces — the browser would keep drawing the old icon. Rewrite
// them to the uploaded copy while remembering the original href in
// data-paca-orig, and put it back when the favicon is removed. Idempotent: a
// remembered href is never overwritten by the rewrite itself.
function rewriteIcons(text) {
  return text.replace(LINK_RE, function (tag) {
    const rel = pickMatch(tag.match(REL_RE), 1);
    if (!rel || rel.toLowerCase().indexOf('icon') < 0) return tag;
    const orig = pickMatch(tag.match(ORIG_READ_RE), 1);
    const currentHref = pickMatch(tag.match(HREF_RE), 2);
    if (faviconHref) {
      const original = orig !== null ? orig : currentHref;
      if (original === null) return tag;
      let next = tag;
      if (currentHref !== null) {
        next = next.replace(HREF_RE, function (_, ws) { return ws + 'href=' + quotedAttr(faviconHref); });
      } else {
        next = next.replace(/\s*\/?>$/, function (end) { return ' href=' + quotedAttr(faviconHref) + end; });
      }
      if (orig !== null) {
        next = next.replace(ORIG_WRITE_RE, function (_, ws) { return ws + 'data-paca-orig=' + quotedAttr(original); });
      } else {
        next = next.replace(/\s*\/?>$/, function (end) { return ' data-paca-orig=' + quotedAttr(original) + end; });
      }
      return next;
    }
    if (orig === null) return tag;
    let next = tag;
    if (currentHref !== null) {
      next = next.replace(HREF_RE, function (_, ws) { return ws + 'href=' + quotedAttr(orig); });
    } else {
      next = next.replace(/\s*\/?>$/, function (end) { return ' href=' + quotedAttr(orig) + end; });
    }
    return next.replace(ORIG_STRIP_RE, '');
  });
}

function walkFiles(root, out) {
  if (!fs.existsSync(root)) return out;
  for (const ent of fs.readdirSync(root, { withFileTypes: true })) {
    const full = path.join(root, ent.name);
    if (ent.isDirectory()) {
      // The kit's components dress their own head (SiteHead reads public/ at
      // build time), so injecting here would duplicate the links and be wiped
      // by the next kit re-apply.
      if (path.relative(dir, full) === path.join('src', 'paca-kit')) continue;
      walkFiles(full, out);
    } else if (ent.isFile() && (ent.name.endsWith('.astro') || ent.name.endsWith('.html'))) out.push(full);
  }
  return out;
}

let patched = 0;
let skipped = 0;
for (const file of walkFiles(path.join(dir, 'src'), [])) {
  const text = fs.readFileSync(file, 'utf8');
  const b = text.indexOf(BEGIN);
  const e = text.indexOf(END);
  let next;
  if (b >= 0 && e > b) {
    // Replace the block the product owns, markers included — and rewrite the
    // owner's own icon links around it (the block is regenerated whole).
    const eol = text.indexOf('\n', e);
    const cut = eol < 0 ? e + END.length : eol;
    const before = rewriteIcons(text.slice(0, b));
    const after = rewriteIcons(text.slice(cut));
    next = inject ? before + block + after : before + after;
  } else {
    const rewritten = rewriteIcons(text);
    if (!inject) {
      if (rewritten !== text) {
        fs.writeFileSync(file, rewritten);
        patched++;
      }
      continue;
    }
    const close = rewritten.lastIndexOf('</head>');
    if (close < 0) {
      // A page without a head is a page the product cannot dress — counted,
      // never guessed at.
      if (rewritten !== text) {
        fs.writeFileSync(file, rewritten);
        patched++;
      }
      skipped++;
      continue;
    }
    next = rewritten.slice(0, close) + '  ' + block + '\n' + rewritten.slice(close);
  }
  if (next !== text) {
    fs.writeFileSync(file, next);
    patched++;
  }
}

console.log(JSON.stringify({ ok: true, css: cssState, theme: themeState, favicon: faviconState, fonts: fontState, patched, skipped }));
`

// -------------------------------------------------------------------------
// The site kit — the chrome every site shares, so a site built by hand, by the
// import pass or by the agent reads as one product instead of a bazaar:
// src/paca-kit/ holds the layout, head, header, footer, button and lead-form
// components, the `site` collection that feeds them (menu, CTA, contacts,
// socials, legal line) and the generated forms.json the lead form reads at
// build time. The script owns every file it writes, so a re-apply updates the
// components and leaves the owner alone: src/content/site/site.json, the
// content entries and the site's own pages are never rewritten.
//
// The wiring is the delicate half. The collection has to reach the site's own
// content config — a file the starter, the owner or an agent wrote — so the
// import travels in a marker block exactly like the i18n line does, and the
// spread into `export const collections` is guarded by the spread itself: a
// config that already carries it is left byte for byte alone. A site with no
// config at all gets the bootstrap template the dump would have written
// (passed in by the service, so the kit never costs a site its posts
// collection), and the whole pass degrades to a report rather than a failure —
// a site whose config the script cannot read still gets its components.
// -------------------------------------------------------------------------

const kitScript = `import fs from 'node:fs';
import path from 'node:path';

const FAIL = (reason) => {
  console.log(JSON.stringify({ ok: false, reason }));
  process.exit(1);
};

const dir = process.cwd();
const MARK = 'paca:site-kit';
const KIT = 'src/paca-kit';
const SITE_BASE = 'src/content/site';
const PAGES_BASE = 'src/content/pages';
const SPREAD = '...pacaCollections';
const BEGIN = '/* ' + MARK + ' begin */';
const END = '/* ' + MARK + ' end */';
const CONFIG_CANDIDATES = [
  'src/content.config.ts',
  'src/content.config.mjs',
  'src/content.config.js',
  'content.config.ts',
  'content.config.mjs',
  'content.config.js',
  'src/content/config.ts',
  'src/content/config.js',
];

let input;
try {
  input = JSON.parse(Buffer.from(process.argv[2] || '', 'base64').toString('utf8'));
} catch {
  FAIL('bad-input');
}
if (!input || typeof input !== 'object') FAIL('bad-input');

function text(v, fallback) {
  return typeof v === 'string' && v.trim() ? v.trim() : fallback;
}

const siteName = text(input.siteName, 'Site');
const locale = typeof input.defaultLocale === 'string' ? input.defaultLocale.toLowerCase() : '';
const apiOrigin = typeof input.apiOrigin === 'string' ? input.apiOrigin.replace(/\/+$/, '') : '';
const bootstrap = typeof input.bootstrapConfig === 'string' ? input.bootstrapConfig : '';

// The chrome's own words. They only ever show where the owner left the setting
// empty — a form carries its submit label and success text of its own.
const L = locale.indexOf('ru') === 0
  ? { skip: 'Перейти к содержимому', home: 'Главная', send: 'Отправить', sending: 'Отправляем…',
      success: 'Спасибо! Мы свяжемся с вами.', error: 'Не получилось отправить. Попробуйте ещё раз.' }
  : { skip: 'Skip to content', home: 'Home', send: 'Send', sending: 'Sending…',
      success: 'Thank you! We will get back to you.', error: 'Could not send that. Please try again.' };

// --- the form definitions <LeadForm> renders ---
// Every shape is re-checked here: forms.json lands in the site build, and a
// malformed entry would surface as an Astro error the owner cannot read.
const FIELD_TYPES = { text: 1, email: 1, tel: 1, url: 1, number: 1, date: 1, textarea: 1, select: 1, checkbox: 1 };
const KEY_RE = /^[a-zA-Z][a-zA-Z0-9_-]{0,40}$/;
const SLUG_RE = /^[a-z0-9][a-z0-9_-]{0,63}$/;

function cleanField(f) {
  if (!f || typeof f !== 'object' || typeof f.key !== 'string' || !KEY_RE.test(f.key)) return null;
  const type = FIELD_TYPES[f.type] ? f.type : 'text';
  const out = { key: f.key, label: text(f.label, f.key), type: type, required: f.required === true };
  const ph = text(f.placeholder, '');
  if (ph) out.placeholder = ph;
  if (type === 'select') {
    const opts = (Array.isArray(f.options) ? f.options : [])
      .filter(function (o) { return typeof o === 'string' && o.trim(); })
      .map(function (o) { return o.trim(); });
    if (opts.length) out.options = opts;
  }
  return out;
}

function cleanForm(f) {
  if (!f || typeof f !== 'object') return null;
  if (typeof f.slug !== 'string' || !SLUG_RE.test(f.slug)) return null;
  let webhook = text(f.webhook, '');
  if (!webhook) return null;
  if (webhook.charAt(0) === '/') {
    // A relative path is the same-origin shape (the site behind the instance
    // gateway). The API origin turns it absolute for a site served from its own
    // server, where the page origin is not the API origin.
    if (apiOrigin) webhook = apiOrigin + webhook;
  } else if (!/^https?:\/\//.test(webhook)) {
    return null;
  }
  const fields = (Array.isArray(f.fields) ? f.fields : []).map(cleanField).filter(Boolean);
  if (!fields.length) return null;
  return {
    slug: f.slug,
    name: text(f.name, f.slug),
    webhook: webhook,
    token: text(f.token, ''),
    submitLabel: text(f.submitLabel, ''),
    successText: text(f.successText, ''),
    fields: fields,
  };
}
const forms = (Array.isArray(input.forms) ? input.forms : []).map(cleanForm).filter(Boolean);

// --- 1. the components, the collection and the stylesheet ---
const GEN = '// ' + MARK + ' - generated by Interstorm PRO, do not edit by hand.';
const GEN_CSS = '/* ' + MARK + ' - generated by Interstorm PRO, do not edit by hand. */';

// What a product-owned file starts with — one of the two generated lines,
// behind the frontmatter fence where the file is a component. Reading them
// back is how the kit knows the chrome is already in this tree: a component
// the owner or the agent rewrote by hand is not counted as installed, while a
// re-apply that changed no byte still answers that the kit is in place.
const OWNED = [GEN, GEN_CSS, '---\n' + GEN];
const isOwned = (text) => OWNED.some((head) => text.startsWith(head));

const collectionsMjs = [
  GEN,
  '// The site settings the chrome reads live in src/content/site/site.json,',
  '// which the CMS edits and the owner owns; this file only describes them.',
  "import { defineCollection, z } from 'astro:content';",
  "import { glob } from 'astro/loaders';",
  '',
  'const menuItem = z.object({',
  "  label: z.string().describe('Menu item text'),",
  "  href: z.string().describe('Relative path, e.g. /pricing'),",
  '});',
  '',
  'const siteCollection = defineCollection({',
  "  loader: glob({ pattern: '**/*.json', base: './src/content/site' }),",
  '  schema: z.object({',
  "    name: z.string().describe('Site name: the header brand and the title suffix'),",
  "    description: z.string().optional().describe('Default meta description'),",
  "    logo: z.string().optional().describe('Logo image url, e.g. /images/logo.svg'),",
  "    home: z.string().optional().describe('Where the brand link points (default /)'),",
  "    menu: z.array(menuItem).optional().describe('Header navigation items, in order'),",
  '    cta: z.object({',
  "      label: z.string().describe('Button text'),",
  "      href: z.string().optional().describe('Link target'),",
  "      form: z.string().optional().describe('Lead form slug the button scrolls to'),",
  "    }).optional().describe('Header call-to-action button'),",
  '    contacts: z.object({',
  "      email: z.string().optional().describe('Email shown in the footer'),",
  "      phone: z.string().optional().describe('Phone shown in the footer'),",
  "      address: z.string().optional().describe('Postal address shown in the footer'),",
  "    }).optional().describe('Footer contacts'),",
  '    socials: z.array(z.object({',
  "      label: z.string().describe('Network name, e.g. Telegram'),",
  "      href: z.string().describe('Profile url'),",
  "    })).optional().describe('Footer social links'),",
  "    legal: z.string().optional().describe('Legal line: company name, VAT id, terms'),",
  "    ogImage: z.string().optional().describe('Default Open Graph image url'),",
  "    hideHeader: z.boolean().optional().describe('Hide the header on every page'),",
  "    hideFooter: z.boolean().optional().describe('Hide the footer on every page'),",
  '  }),',
  '});',
  '',
  'const featureItem = z.object({',
  "  title: z.string().optional().describe('Feature title'),",
  "  text: z.string().optional().describe('Feature description'),",
  "  image: z.string().optional().describe('Feature picture url, e.g. /images/one.png'),",
  '});',
  '',
  'const faqItem = z.object({',
  "  q: z.string().describe('Question'),",
  "  a: z.string().describe('Answer'),",
  '});',
  '',
  "// One page block. The discriminator is what lets the studio tell a",
  "// paragraph from a gallery, and every text node the kit renders for a block",
  "// carries a data-paca-field marker - that is what inline editing writes back.",
  "const section = z.discriminatedUnion('type', [",
  "  z.object({ type: z.literal('text'), heading: z.string().optional().describe('Section heading'), body: z.string().optional().describe('Paragraph') }),",
  "  z.object({ type: z.literal('features'), heading: z.string().optional().describe('Section heading'), items: z.array(featureItem).default([]).describe('Feature cards') }),",
  "  z.object({ type: z.literal('imageText'), heading: z.string().optional().describe('Section heading'), body: z.string().optional().describe('Paragraph'), image: z.string().optional().describe('Picture url'), reverse: z.boolean().optional().describe('Picture on the right') }),",
  "  z.object({ type: z.literal('cta'), heading: z.string().optional().describe('Call to action heading'), body: z.string().optional().describe('Call to action text'), label: z.string().optional().describe('Button text'), href: z.string().optional().describe('Button link'), form: z.string().optional().describe('Lead form slug the button opens') }),",
  "  z.object({ type: z.literal('faq'), heading: z.string().optional().describe('Section heading'), items: z.array(faqItem).default([]).describe('Questions and answers') }),",
  "  z.object({ type: z.literal('form'), heading: z.string().optional().describe('Section heading'), body: z.string().optional().describe('Line above the form'), form: z.string().describe('Which named form to render') }),",
  ']);',
  '',
  'const hero = z.object({',
  "  eyebrow: z.string().optional().describe('Small line above the headline'),",
  "  title: z.string().optional().describe('Headline'),",
  "  text: z.string().optional().describe('Paragraph under the headline'),",
  "  image: z.string().optional().describe('Hero picture url, e.g. /images/hero.png'),",
  '  cta: z.object({',
  "    label: z.string().optional().describe('Button text'),",
  "    href: z.string().optional().describe('Button link'),",
  "    form: z.string().optional().describe('Lead form slug the button opens'),",
  "  }).optional().describe('Hero button'),",
  '});',
  '',
  "// The pages collection is what the studio edits without touching code: one",
  "// JSON per route, home.json answering the site root, rendered by the kit's",
  "// SitePage component and routed by its [...route].astro. A page the owner",
  "// wrote by hand in src/pages stays a plain file and is simply not editable",
  "// this way.",
  'const pagesCollection = defineCollection({',
  "  loader: glob({ pattern: '**/*.json', base: './src/content/pages' }),",
  '  schema: z.object({',
  "    title: z.string().describe('Page title: the heading and the tab title'),",
  "    description: z.string().optional().describe('Meta description'),",
  "    hero: hero.optional().describe('Opening block'),",
  "    sections: z.array(section).optional().describe('Page blocks, in order'),",
  '    seo: z.object({',
  "      title: z.string().optional().describe('Title tag override'),",
  "      description: z.string().optional().describe('Meta description override'),",
  "      ogImage: z.string().optional().describe('Social card image url'),",
  "    }).optional().describe('Search and social metadata'),",
  "    hideHeader: z.boolean().optional().describe('Hide the header on this page'),",
  "    hideFooter: z.boolean().optional().describe('Hide the footer on this page'),",
  '  }),',
  '});',
  '',
  'export const pacaCollections = { site: siteCollection, pages: pagesCollection };',
  '',
].join('\n');

// The kit module is plain JS; this declaration is what lets a TypeScript
// content config import it without astro check hunting for types that are not
// there.
const collectionsDts = [
  GEN,
  'export declare const pacaCollections: Record<string, unknown>;',
  '',
].join('\n');

// Every rule reads the brand tokens the Branding panel writes into
// public/paca-brand.css; nothing here hardcodes a color or a font, and the
// fallbacks only matter on a site with no branding saved yet.
const kitCss = [
  GEN_CSS,
  ':root { --paca-kit-w: 1120px; --paca-kit-line: rgba(128, 128, 128, 0.22); }',
  'body.paca-shell {',
  '  margin: 0; min-height: 100vh; display: flex; flex-direction: column;',
  '  background: var(--paca-bg, #ffffff); color: var(--paca-text, #18181b);',
  "  font-family: var(--paca-font-body, system-ui, -apple-system, 'Segoe UI', sans-serif);",
  '  line-height: 1.6; -webkit-text-size-adjust: 100%;',
  '}',
  'body.paca-shell h1, body.paca-shell h2, body.paca-shell h3, body.paca-shell h4, body.paca-shell h5 {',
  '  font-family: var(--paca-font-headings, inherit); line-height: 1.2; margin: 0 0 0.5em;',
  '}',
  'body.paca-shell a { color: var(--paca-brand, #2563eb); }',
  'body.paca-shell code, body.paca-shell pre { font-family: var(--paca-font-mono, monospace); }',
  '.paca-skip {',
  '  position: absolute; left: -9999px; top: 0; z-index: 20;',
  '  padding: 10px 14px; border-radius: 8px; text-decoration: none;',
  '  background: var(--paca-surface, #f5f5f7); color: var(--paca-text, #18181b);',
  '}',
  '.paca-skip:focus { left: 12px; top: 12px; }',
  '.paca-header { border-bottom: 1px solid var(--paca-kit-line); background: var(--paca-bg, #ffffff); }',
  '.paca-header__inner, .paca-footer__inner, .paca-main {',
  '  width: 100%; max-width: var(--paca-kit-w); margin: 0 auto; padding: 0 20px; box-sizing: border-box;',
  '}',
  '.paca-header__inner { display: flex; align-items: center; gap: 20px; flex-wrap: wrap; min-height: 68px; }',
  '.paca-brand { display: inline-flex; align-items: center; gap: 10px; font-weight: 650; color: inherit; text-decoration: none; }',
  '.paca-brand__logo { width: 34px; height: 34px; object-fit: contain; }',
  '.paca-nav { display: flex; align-items: center; gap: 18px; flex-wrap: wrap; margin-left: auto; }',
  '.paca-nav a { color: inherit; text-decoration: none; font-size: 15px; padding: 6px 0; border-bottom: 2px solid transparent; }',
  '.paca-nav a:hover { border-bottom-color: var(--paca-brand, #2563eb); }',
  '.paca-main { flex: 1 0 auto; padding: 40px 20px 72px; }',
  '.paca-footer { border-top: 1px solid var(--paca-kit-line); background: var(--paca-surface, #f5f5f7); padding: 32px 0; margin-top: 48px; }',
  '.paca-footer__inner { display: flex; flex-wrap: wrap; gap: 24px; align-items: flex-start; justify-content: space-between; }',
  '.paca-footer__contacts { display: flex; flex-direction: column; gap: 6px; font-size: 15px; }',
  '.paca-footer__contacts a { color: inherit; text-decoration: none; }',
  '.paca-footer__contacts a:hover { text-decoration: underline; }',
  '.paca-footer__socials { display: flex; flex-wrap: wrap; gap: 14px; font-size: 15px; }',
  '.paca-footer__socials a { color: inherit; text-decoration: none; }',
  '.paca-footer__socials a:hover { text-decoration: underline; }',
  '.paca-footer__legal { width: 100%; font-size: 13px; opacity: 0.72; }',
  '.paca-btn {',
  '  display: inline-flex; align-items: center; justify-content: center; gap: 8px;',
  '  border-radius: 10px; border: 1px solid transparent; cursor: pointer;',
  '  font-weight: 600; font-size: 15px; line-height: 1.2; padding: 11px 18px;',
  '  text-decoration: none; font-family: inherit;',
  '  transition: transform 150ms ease, background-color 150ms ease, border-color 150ms ease, opacity 150ms ease;',
  '}',
  '.paca-btn--sm { padding: 8px 13px; font-size: 14px; border-radius: 8px; }',
  '.paca-btn--lg { padding: 14px 24px; font-size: 16px; border-radius: 12px; }',
  '.paca-btn--primary { background: var(--paca-brand, #2563eb); color: var(--paca-bg, #ffffff); }',
  '.paca-btn--secondary { background: transparent; color: var(--paca-brand, #2563eb); border-color: var(--paca-brand, #2563eb); }',
  '.paca-btn--ghost { background: transparent; color: var(--paca-text, #18181b); }',
  '.paca-btn:hover { transform: translateY(-1px); }',
  '.paca-btn:disabled { opacity: 0.6; cursor: progress; transform: none; }',
  '.paca-btn:focus-visible, .paca-nav a:focus-visible, .paca-form input:focus-visible,',
  '.paca-form select:focus-visible, .paca-form textarea:focus-visible {',
  '  outline: 2px solid var(--paca-brand, #2563eb); outline-offset: 2px;',
  '}',
  '.paca-form__title { margin: 0 0 14px; }',
  '.paca-form { display: grid; gap: 14px; max-width: 560px; }',
  '.paca-field { display: flex; flex-direction: column; gap: 6px; }',
  '.paca-field > label { font-size: 14px; font-weight: 600; }',
  '.paca-req { color: var(--paca-brand, #2563eb); }',
  '.paca-field input, .paca-field select, .paca-field textarea {',
  '  font: inherit; color: inherit; padding: 11px 13px; border-radius: 10px;',
  '  border: 1px solid var(--paca-kit-line); background: var(--paca-bg, #ffffff);',
  '  width: 100%; box-sizing: border-box;',
  '}',
  '.paca-check { display: inline-flex; align-items: flex-start; gap: 9px; font-size: 15px; }',
  '.paca-check input { width: auto; margin: 4px 0 0; padding: 0; }',
  '.paca-hp { position: absolute; left: -9999px; width: 1px; height: 1px; overflow: hidden; }',
  '.paca-form__actions { display: flex; align-items: center; gap: 12px; }',
  '.paca-form__status { margin: 0; font-size: 15px; }',
  '.paca-page { display: grid; gap: 56px; }',
  '.paca-page__title { margin: 0; font-size: clamp(30px, 4.4vw, 44px); line-height: 1.15; }',
  '.paca-hero { display: grid; grid-template-columns: 1.15fr .85fr; gap: 40px; align-items: center; }',
  '.paca-hero__eyebrow { margin: 0 0 10px; font-size: 13px; letter-spacing: .08em;',
  '  text-transform: uppercase; color: var(--paca-brand, #2563eb); font-weight: 600; }',
  '.paca-hero__title { margin: 0 0 14px; font-size: clamp(32px, 5vw, 52px); line-height: 1.1; }',
  '.paca-hero__text { margin: 0; font-size: 18px; }',
  '.paca-hero__actions { margin: 22px 0 0; display: flex; gap: 12px; flex-wrap: wrap; }',
  '.paca-hero__image, .paca-split__image { width: 100%; height: auto; border-radius: 16px;',
  '  display: block; object-fit: cover; background: var(--paca-surface, #f4f4f5); }',
  '.paca-section { display: grid; gap: 20px; }',
  '.paca-section__heading { margin: 0; font-size: clamp(24px, 3.4vw, 34px); line-height: 1.2; }',
  '.paca-section__body { margin: 0; white-space: pre-line; }',
  '.paca-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(240px, 1fr)); gap: 20px; }',
  '.paca-card { background: var(--paca-surface, #f4f4f5); border: 1px solid var(--paca-kit-line);',
  '  border-radius: 16px; padding: 20px; display: grid; gap: 10px; align-content: start; }',
  '.paca-card__image { width: 100%; height: auto; border-radius: 12px; display: block; object-fit: cover; }',
  '.paca-card__title { margin: 0; font-size: 19px; }',
  '.paca-card__text { margin: 0; }',
  '.paca-split { grid-template-columns: 1fr 1fr; align-items: center; }',
  '.paca-split--reverse .paca-split__image { order: -1; }',
  '.paca-cta { text-align: center; gap: 14px; }',
  '.paca-cta__actions { margin: 6px 0 0; display: flex; gap: 12px; justify-content: center; flex-wrap: wrap; }',
  '.paca-faq { gap: 14px; }',
  '.paca-faq__item { border: 1px solid var(--paca-kit-line); border-radius: 14px; padding: 16px 18px; }',
  '.paca-faq__q { margin: 0 0 8px; font-weight: 600; }',
  '.paca-faq__a { margin: 0; }',
  // An empty picture field is only a target inside the preview: a visitor sees
  // nothing where the studio offers a slot to drop an image.
  '.paca-slot { display: none; }',
  '.paca-header .paca-slot, .paca-footer .paca-slot { min-height: 30px; }',
  '.paca-preview .paca-slot {',
  '  display: flex; align-items: center; justify-content: center; min-height: 160px;',
  '  border: 1px dashed var(--paca-kit-line); border-radius: 16px;',
  '  background: var(--paca-surface, #f4f4f5); color: var(--paca-text, #18181b); opacity: .7;',
  '}',
  '@media (max-width: 640px) {',
  '  .paca-header__inner { padding: 12px 16px; }',
  '  .paca-hero, .paca-split { grid-template-columns: 1fr; }',
  '  .paca-nav { margin-left: 0; width: 100%; gap: 14px; }',
  '  .paca-main { padding: 24px 16px 56px; }',
  '}',
  '',
].join('\n');

// The meta half of the head. The brand stylesheet, the theme script and the
// favicon are injected by the branding pass into the same head (the paca:head
// block), so this component never repeats them.
const headAstro = [
  '---',
  GEN,
  '// The branding pass writes these three into the site public directory.',
  '// Reading them at build time is what lets a page built on SiteLayout carry',
  '// the site identity on its own: no dependence on a head injection the next',
  '// kit re-apply would wipe, and no link left pointing at a removed file.',
  "import { existsSync, readdirSync } from 'node:fs';",
  '',
  "const PUBLIC = process.cwd() + '/public';",
  "function publicFile(prefix) {",
  "  try {",
  "    const hit = readdirSync(PUBLIC).find(function (n) { return n.indexOf(prefix) === 0; });",
  "    return hit ? '/' + hit : '';",
  "  } catch (e) { return ''; }",
  "}",
  '',
  "const brandCss = existsSync(PUBLIC + '/paca-brand.css') ? '/paca-brand.css' : '';",
  "const themeJs = existsSync(PUBLIC + '/paca-theme.js') ? '/paca-theme.js' : '';",
  "// The uploaded icon wins; a starter that ships its own public/favicon.*",
  "// keeps it until one is uploaded, instead of rendering no icon at all.",
  "const iconHref = publicFile('paca-favicon') || publicFile('favicon.');",
  "const iconDot = iconHref.lastIndexOf('.');",
  "const iconExt = iconDot >= 0 ? iconHref.slice(iconDot).toLowerCase() : '';",
  "const iconType = iconExt === '.png' ? 'image/png' : iconExt === '.svg' ? 'image/svg+xml' : iconExt === '.ico' ? 'image/x-icon' : iconExt === '.webp' ? 'image/webp' : '';",
  '',
  "const { title = '', description = '', ogImage = '', siteName = '', canonical = '' } = Astro.props;",
  "const full = title ? (siteName && title !== siteName ? title + ' — ' + siteName : title) : siteName;",
  "const pageUrl = canonical || (Astro.url ? Astro.url.href : '');",
  '---',
  '<title>{full}</title>',
  '{description && <meta name="description" content={description} />}',
  '{pageUrl && <link rel="canonical" href={pageUrl} />}',
  '<meta property="og:title" content={full} />',
  '{description && <meta property="og:description" content={description} />}',
  '{pageUrl && <meta property="og:url" content={pageUrl} />}',
  '<meta property="og:type" content="website" />',
  '{ogImage && <meta property="og:image" content={ogImage} />}',
  '<meta name="twitter:card" content="summary_large_image" />',
  '{ogImage && <meta name="twitter:image" content={ogImage} />}',
  '{iconHref && (iconType ? <link rel="icon" href={iconHref} type={iconType} /> : <link rel="icon" href={iconHref} />)}',
  '{brandCss && <link rel="stylesheet" href={brandCss} />}',
  '{themeJs && <script src={themeJs} defer></script>}',
  '',
].join('\n');

const layoutAstro = [
  '---',
  GEN,
  '// The shared chrome: <Layout title="..."> renders the header, the page and',
  '// the footer from the site settings collection, and the head carries the',
  '// brand tokens the Branding panel writes. New pages start here; existing',
  '// pages keep their own layout.',
  "import { getCollection } from 'astro:content';",
  "import SiteHead from './SiteHead.astro';",
  "import SiteHeader from './SiteHeader.astro';",
  "import SiteFooter from './SiteFooter.astro';",
  "import './site-kit.css';",
  '',
  "// Written with the site's default language known; a page rendered in",
  '// another locale still passes lang={...}.',
  'const DEFAULT_LOCALE = ' + JSON.stringify(locale || 'en') + ';',
  '',
  "// The settings collection belongs to the kit, but a site whose content",
  '// config predates the wiring has none — read it defensively and let the',
  '// defaults carry the page.',
  'let site = {};',
  'try {',
  "  const entries = await getCollection('site');",
  '  if (entries && entries.length) site = entries[0].data || {};',
  '} catch {}',
  '',
  'const {',
  "  title = '',",
  '  description = site.description ?? "",',
  '  ogImage = site.ogImage ?? "",',
  '  canonical = "",',
  '  lang = DEFAULT_LOCALE,',
  "  bodyClass = '',",
  '  hideHeader = false,',
  '  hideFooter = false,',
  '} = Astro.props;',
  "const shellClass = ('paca-shell ' + bodyClass).trim();",
  "const skipText = " + JSON.stringify(L.skip) + ';',
  '// A page can hide the chrome for itself, and the site settings can hide it',
  '// everywhere: either one is enough to leave the header or the footer out.',
  'const showHeader = !(hideHeader === true || site.hideHeader === true);',
  'const showFooter = !(hideFooter === true || site.hideFooter === true);',
  '---',
  '<!doctype html>',
  '<html lang={lang}>',
  '  <head>',
  '    <meta charset="utf-8" />',
  '    <meta name="viewport" content="width=device-width, initial-scale=1" />',
  '    <SiteHead title={title} description={description} ogImage={ogImage} canonical={canonical} siteName={site.name ?? ""} />',
  '  </head>',
  '  <body class={shellClass}>',
  '    <a class="paca-skip" href="#paca-main">{skipText}</a>',
  '    {showHeader && <SiteHeader site={site} />}',
  '    <main id="paca-main" class="paca-main">',
  '      <slot />',
  '    </main>',
  '    {showFooter && <SiteFooter site={site} />}',
  '  </body>',
  '</html>',
  '',
].join('\n');

const headerAstro = [
  '---',
  GEN,
  '// Brand, navigation and the call to action — all from the site settings.',
  "import Button from './Button.astro';",
  '',
  'const { site = {} } = Astro.props;',
  'const menu = Array.isArray(site.menu) ? site.menu : [];',
  'const cta = site.cta && site.cta.label ? site.cta : null;',
  "const brand = site.name || '';",
  "// The settings collection holds one entry, always named site, so every",
  "// marker here is site/site/<path> - the address the studio writes back to.",
  "const field = (name) => 'site/site/' + name;",
  '---',
  '<header class="paca-header">',
  '  <div class="paca-header__inner">',
  '    <a class="paca-brand" href={site.home || "/"}>',
  '      {site.logo ? (',
  '        <img class="paca-brand__logo" src={site.logo} alt={brand}',
  '          data-paca-field={field("logo")} data-paca-kind="image" />',
  '      ) : (',
  '        <span class="paca-slot" data-paca-field={field("logo")} data-paca-kind="image"></span>',
  '      )}',
  '      {brand ? (',
  '        <span data-paca-field={field("name")} data-paca-kind="text">{brand}</span>',
  '      ) : (',
  '        <span class="paca-slot" data-paca-field={field("name")} data-paca-kind="text"></span>',
  '      )}',
  '    </a>',
  '    {menu.length ? (',
  '      <nav class="paca-nav" aria-label="Main">',
  '        {menu.map((item, i) => (',
  '          <a href={item.href} data-paca-field={field("menu." + i + ".label")} data-paca-kind="text">{item.label}</a>',
  '        ))}',
  '      </nav>',
  '    ) : null}',
  '    {cta ? (',
  '      <Button href={cta.form ? "" : (cta.href || "")} form={cta.form || ""}',
  '        attrs={{ "data-paca-field": field("cta.label"), "data-paca-kind": "text" }}>{cta.label}</Button>',
  '    ) : null}',
  '  </div>',
  '</header>',
  '',
].join('\n');

const footerAstro = [
  '---',
  GEN,
  '// Contacts, social links and the legal line, from the site settings.',
  'const { site = {} } = Astro.props;',
  'const socials = Array.isArray(site.socials) ? site.socials : [];',
  'const contacts = site.contacts || {};',
  'const year = new Date().getFullYear();',
  "const legal = site.legal || (site.name ? site.name + ' © ' + year : '');",
  "const field = (name) => 'site/site/' + name;",
  '---',
  '<footer class="paca-footer">',
  '  <div class="paca-footer__inner">',
  // An empty contact line still gets a node: a visitor sees nothing where the
  // studio offers a slot to fill. The ternaries are spelled out here rather than
  // factored into a helper because Astro's frontmatter fence is plain TypeScript
  // and does not parse JSX — a helper returning an element there breaks the build.
  '    <div class="paca-footer__contacts">',
  '      {contacts.email ? (',
  '        <a href={"mailto:" + contacts.email} data-paca-field={field("contacts.email")} data-paca-kind="text">{contacts.email}</a>',
  '      ) : (',
  '        <span class="paca-slot" data-paca-field={field("contacts.email")} data-paca-kind="text"></span>',
  '      )}',
  '      {contacts.phone ? (',
  '        <a href={"tel:" + contacts.phone} data-paca-field={field("contacts.phone")} data-paca-kind="text">{contacts.phone}</a>',
  '      ) : (',
  '        <span class="paca-slot" data-paca-field={field("contacts.phone")} data-paca-kind="text"></span>',
  '      )}',
  '      {contacts.address ? (',
  '        <span data-paca-field={field("contacts.address")} data-paca-kind="multiline">{contacts.address}</span>',
  '      ) : (',
  '        <span class="paca-slot" data-paca-field={field("contacts.address")} data-paca-kind="multiline"></span>',
  '      )}',
  '    </div>',
  '    {socials.length ? (',
  '      <nav class="paca-footer__socials" aria-label="Social links">',
  '        {socials.map((item, i) => (',
  '          <a href={item.href} rel="noopener noreferrer" target="_blank"',
  '            data-paca-field={field("socials." + i + ".label")} data-paca-kind="text">{item.label}</a>',
  '        ))}',
  '      </nav>',
  '    ) : null}',
  '    {legal ? (',
  '      <div class="paca-footer__legal" data-paca-field={field("legal")} data-paca-kind="multiline">{legal}</div>',
  '    ) : (',
  '      <div class="paca-footer__legal paca-slot" data-paca-field={field("legal")} data-paca-kind="multiline"></div>',
  '    )}',
  '  </div>',
  '</footer>',
  '',
].join('\n');

// One button, three variants, two behaviours: a link when href is set, a
// button otherwise. form="slug" turns it into a jump to that named lead form.
const buttonAstro = [
  '---',
  GEN,
  "const {",
  "  variant = 'primary',",
  "  size = 'md',",
  "  href = '',",
  "  form = '',",
  "  type = 'button',",
  "  className = '',",
  "  attrs = {},",
  '} = Astro.props;',
  "const classes = ['paca-btn', 'paca-btn--' + variant, 'paca-btn--' + size, className].filter(Boolean).join(' ').trim();",
  'const openForm = form || undefined;',
  '---',
  '{href ? (',
  '  <a class={classes} href={href} data-open-form={openForm} {...attrs}><slot /></a>',
  ') : (',
  '  <button class={classes} type={type === "submit" ? "submit" : "button"} data-open-form={openForm} {...attrs}><slot /></button>',
  ')}',
  '<script>',
  GEN,
  '(function () {',
  '  function onClick(ev) {',
  '    var node = ev.target && ev.target.closest ? ev.target.closest("[data-open-form]") : null;',
  '    if (!node) return;',
  "    var slug = node.getAttribute('data-open-form');",
  "    var target = slug ? document.getElementById('paca-form-' + slug) : null;",
  '    if (!target) return;',
  '    ev.preventDefault();',
  "    target.scrollIntoView({ behavior: 'smooth', block: 'start' });",
  "    var first = target.querySelector('input:not([type=hidden]):not(.paca-hp), select, textarea');",
  '    if (first) window.setTimeout(function () {',
  '      try { first.focus({ preventScroll: true }); } catch (e) { first.focus(); }',
  '    }, 450);',
  '  }',
  "  document.addEventListener('click', onClick);",
  '})();',
  '</script>',
  '',
].join('\n');

// The form is rendered from forms.json, which the Sites section writes: the
// webhook url and its token live there and nowhere in a page, so an agent or a
// owner placing <LeadForm form="main" /> never handles a credential.
const leadFormAstro = [
  '---',
  GEN,
  "import formData from './forms.json';",
  '',
  "const { form = '',",
  "  title = '',",
  "  id = '',",
  '} = Astro.props;',
  'const LABELS = ' + JSON.stringify({ send: L.send, success: L.success, error: L.error }) + ';',
  'const def = (formData.forms || []).find(function (item) { return item.slug === form; });',
  "if (!def) console.warn('[paca-kit] no lead form named: ' + form);",
  "const anchor = id || (def ? 'paca-form-' + def.slug : '');",
  'function autocompleteFor(key) {',
  "  if (key === 'email') return 'email';",
  "  if (key === 'name') return 'name';",
  "  if (key === 'phone' || key === 'tel') return 'tel';",
  '  return undefined;',
  '}',
  '---',
  '{def ? (',
  '  <section class="paca-form-wrap" id={anchor}>',
  '    {title ? <h2 class="paca-form__title">{title}</h2> : null}',
  // data-paca-lead-form is what the submit handler binds to; data-paca-form is the
  // studio's marker (stage 4) - two names because one is page behaviour and the
  // other is an address the preview reports on a click.
  '    <form class="paca-form" data-paca-lead-form={def.slug} data-paca-form={def.slug}',
  '      data-webhook={def.webhook} data-token={def.token}',
  '      data-success={def.successText || LABELS.success} novalidate>',
  '      {def.fields.map(function (field) {',
  "        const fid = 'paca-' + def.slug + '-' + field.key;",
  "        if (field.type === 'checkbox') {",
  '          return (',
  '            <div class="paca-field">',
  '              <label class="paca-check">',
  '                <input id={fid} name={field.key} type="checkbox" required={field.required || undefined} />',
  '                <span>{field.label}</span>',
  '              </label>',
  '            </div>',
  '          );',
  '        }',
  '        return (',
  '          <div class="paca-field">',
  '            <label for={fid}>{field.label}{field.required ? <span class="paca-req" aria-hidden="true"> *</span> : null}</label>',
  "            {field.type === 'textarea' ? (",
  '              <textarea id={fid} name={field.key} rows="4" placeholder={field.placeholder || undefined}',
  '                required={field.required || undefined}></textarea>',
  "              ) : field.type === 'select' ? (",
  '              <select id={fid} name={field.key} required={field.required || undefined}>',
  '                {(field.options || []).map(function (option) { return <option value={option}>{option}</option>; })}',
  '              </select>',
  '            ) : (',
  '              <input id={fid} name={field.key} type={field.type} placeholder={field.placeholder || undefined}',
  '                required={field.required || undefined} autocomplete={autocompleteFor(field.key)} />',
  '            )}',
  '          </div>',
  '        );',
  '      })}',
  '      <input type="text" name="honeypot" class="paca-hp" tabindex="-1" autocomplete="off" aria-hidden="true" />',
  '      <div class="paca-form__actions">',
  '        <button class="paca-btn paca-btn--primary" type="submit">{def.submitLabel || LABELS.send}</button>',
  '      </div>',
  '      <p class="paca-form__status" role="status" aria-live="polite" hidden></p>',
  '    </form>',
  '  </section>',
  ') : null}',
  '<script>',
  GEN,
  'var PACA_LEAD_LABELS = ' + JSON.stringify({ sending: L.sending, success: L.success, error: L.error }) + ';',
  'function pacaBindLeadForm(form) {',
  '  var started = Date.now();',
  "  var status = form.querySelector('.paca-form__status');",
  "  var button = form.querySelector('button[type=submit]');",
  "  var originalLabel = button ? button.textContent : '';",
  "  form.addEventListener('submit', function (ev) {",
  '    ev.preventDefault();',
  '    if (typeof form.reportValidity === \'function\' && !form.reportValidity()) return;',
  '    var payload = {};',
  '    new FormData(form).forEach(function (value, key) {',
  "      payload[key] = typeof value === 'string' ? value : String(value);",
  '    });',
  '    // The intake graph reads these two: an empty honeypot and a real fill time.',
  '    payload.lead_seconds = String(Math.max(0, Math.round((Date.now() - started) / 1000)));',
  '    if (button) { button.disabled = true; button.textContent = PACA_LEAD_LABELS.sending; }',
  '    if (status) status.hidden = true;',
  "    fetch(form.getAttribute('data-webhook'), {",
  '      method: \'POST\',',
  '      headers: {',
  "        'Content-Type': 'application/json',",
  "        'X-Webhook-Token': form.getAttribute('data-token') || '',",
  '      },',
  '      body: JSON.stringify(payload),',
  '    }).then(function () {',
  '      form.reset();',
  "      if (status) { status.textContent = form.getAttribute('data-success') || PACA_LEAD_LABELS.success; status.hidden = false; }",
  '    }).catch(function () {',
  "      if (status) { status.textContent = PACA_LEAD_LABELS.error; status.hidden = false; }",
  '    }).then(function () {',
  "      if (button) { button.disabled = false; button.textContent = originalLabel; }",
  '    });',
  '  });',
  '}',
  "  document.querySelectorAll('form[data-paca-lead-form]').forEach(pacaBindLeadForm);",
  '</script>',
  '',
].join('\n');

const kitDir = path.join(dir, KIT);
fs.mkdirSync(kitDir, { recursive: true });
// Entries are the owner's and the CMS's, never the kit's, so an empty folder
// is the whole seed - and a glob loader with no base directory is a build
// warning the owner cannot read.
fs.mkdirSync(path.join(dir, PAGES_BASE), { recursive: true });
// The template page and its two parts. A page in the collection is data;
// these three files are the product's own shape for it, and every node they
// render carries the marker the studio's inline editor writes back to.
const pageHeroAstro = [
  "---",
  GEN,
  "import Button from './Button.astro';",
  '',
  "// The opening block of a template page. Every text and picture node carries a",
  "// data-paca-field marker: it is the address the studio writes back to, so a",
  "// restyle may change classes and markup but must never drop one.",
  "const { hero = {}, pageId = '' } = Astro.props;",
  "const field = (name) => 'pages/' + pageId + '/' + name;",
  "const cta = hero.cta || null;",
  "const label = cta ? (cta.label || '') : '';",
  "---",
  "{(hero.eyebrow || hero.title || hero.text || hero.image || (cta && label)) ? (",
  "  <section class=\"paca-hero\">",
  "    <div class=\"paca-hero__body\">",
  "      {hero.eyebrow ? (",
  "        <p class=\"paca-hero__eyebrow\" data-paca-field={field('hero.eyebrow')} data-paca-kind=\"text\">{hero.eyebrow}</p>",
  "      ) : null}",
  "      {hero.title ? (",
  "        <h1 class=\"paca-hero__title\" data-paca-field={field('hero.title')} data-paca-kind=\"text\">{hero.title}</h1>",
  "      ) : null}",
  "      {hero.text ? (",
  "        <p class=\"paca-hero__text\" data-paca-field={field('hero.text')} data-paca-kind=\"multiline\">{hero.text}</p>",
  "      ) : null}",
  "      {cta && label ? (",
  "        <p class=\"paca-hero__actions\">",
  "          <Button href={cta.form ? '' : (cta.href || '')} form={cta.form || ''}",
  "            attrs={{ 'data-paca-field': field('hero.cta.label'), 'data-paca-kind': 'text' }}>{label}</Button>",
  "        </p>",
  "      ) : null}",
  "    </div>",
  "    {hero.image ? (",
  "      <img class=\"paca-hero__image\" src={hero.image} alt=\"\"",
  "        data-paca-field={field('hero.image')} data-paca-kind=\"image\" />",
  "    ) : (",
  "      <span class=\"paca-slot\" data-paca-field={field('hero.image')} data-paca-kind=\"image\"></span>",
  "    )}",
  "  </section>",
  ") : null}",
  '',
].join('\n');
const pageSectionAstro = [
  "---",
  GEN,
  "// One block of a template page. Its shape comes from the discriminated union",
  "// in collections.mjs, so the branch a block takes is known here and a type the",
  "// kit does not know renders nothing instead of guessing.",
  "import Button from './Button.astro';",
  "import LeadForm from './LeadForm.astro';",
  '',
  "const { section = {}, pageId = '', index = 0 } = Astro.props;",
  "const at = 'sections.' + index;",
  "const field = (name) => 'pages/' + pageId + '/' + at + '.' + name;",
  "const items = Array.isArray(section.items) ? section.items : [];",
  "---",
  "{section.type === 'text' ? (",
  "  <section class=\"paca-section\">",
  "    {section.heading ? <h2 class=\"paca-section__heading\" data-paca-field={field('heading')} data-paca-kind=\"text\">{section.heading}</h2> : null}",
  "    {section.body ? <p class=\"paca-section__body\" data-paca-field={field('body')} data-paca-kind=\"multiline\">{section.body}</p> : null}",
  "  </section>",
  ") : section.type === 'features' ? (",
  "  <section class=\"paca-section\">",
  "    {section.heading ? <h2 class=\"paca-section__heading\" data-paca-field={field('heading')} data-paca-kind=\"text\">{section.heading}</h2> : null}",
  "    {items.length ? (",
  "      <div class=\"paca-grid\">",
  "        {items.map(function (item, i) {",
  "          return (",
  "            <div class=\"paca-card\">",
  "              {item.image ? <img class=\"paca-card__image\" src={item.image} alt=\"\" data-paca-field={field('items.' + i + '.image')} data-paca-kind=\"image\" /> : null}",
  "              {item.title ? <h3 class=\"paca-card__title\" data-paca-field={field('items.' + i + '.title')} data-paca-kind=\"text\">{item.title}</h3> : null}",
  "              {item.text ? <p class=\"paca-card__text\" data-paca-field={field('items.' + i + '.text')} data-paca-kind=\"multiline\">{item.text}</p> : null}",
  "            </div>",
  "          );",
  "        })}",
  "      </div>",
  "    ) : null}",
  "  </section>",
  ") : section.type === 'imageText' ? (",
  "  <section class={\"paca-section paca-split\" + (section.reverse ? ' paca-split--reverse' : '')}>",
  "    <div class=\"paca-split__body\">",
  "      {section.heading ? <h2 class=\"paca-section__heading\" data-paca-field={field('heading')} data-paca-kind=\"text\">{section.heading}</h2> : null}",
  "      {section.body ? <p class=\"paca-section__body\" data-paca-field={field('body')} data-paca-kind=\"multiline\">{section.body}</p> : null}",
  "    </div>",
  "    {section.image ? (",
  "      <img class=\"paca-split__image\" src={section.image} alt=\"\" data-paca-field={field('image')} data-paca-kind=\"image\" />",
  "    ) : (",
  "      <span class=\"paca-slot paca-split__image\" data-paca-field={field('image')} data-paca-kind=\"image\"></span>",
  "    )}",
  "  </section>",
  ") : section.type === 'cta' ? (",
  "  <section class=\"paca-section paca-cta\">",
  "    {section.heading ? <h2 class=\"paca-section__heading\" data-paca-field={field('heading')} data-paca-kind=\"text\">{section.heading}</h2> : null}",
  "    {section.body ? <p class=\"paca-section__body\" data-paca-field={field('body')} data-paca-kind=\"multiline\">{section.body}</p> : null}",
  "    {section.label ? (",
  "      <p class=\"paca-cta__actions\">",
  "        <Button href={section.form ? '' : (section.href || '')} form={section.form || ''} size=\"lg\"",
  "          attrs={{ 'data-paca-field': field('label'), 'data-paca-kind': 'text' }}>{section.label}</Button>",
  "      </p>",
  "    ) : null}",
  "  </section>",
  ") : section.type === 'faq' ? (",
  "  <section class=\"paca-section paca-faq\">",
  "    {section.heading ? <h2 class=\"paca-section__heading\" data-paca-field={field('heading')} data-paca-kind=\"text\">{section.heading}</h2> : null}",
  "    {items.map(function (item, i) {",
  "      return (",
  "        <div class=\"paca-faq__item\">",
  "          <p class=\"paca-faq__q\" data-paca-field={field('items.' + i + '.q')} data-paca-kind=\"text\">{item.q}</p>",
  "          <p class=\"paca-faq__a\" data-paca-field={field('items.' + i + '.a')} data-paca-kind=\"multiline\">{item.a}</p>",
  "        </div>",
  "      );",
  "    })}",
  "  </section>",
  ") : section.type === 'form' ? (",
  "  <section class=\"paca-section\">",
  "    {section.heading ? <h2 class=\"paca-section__heading\" data-paca-field={field('heading')} data-paca-kind=\"text\">{section.heading}</h2> : null}",
  "    {section.body ? <p class=\"paca-section__body\" data-paca-field={field('body')} data-paca-kind=\"multiline\">{section.body}</p> : null}",
  "    {section.form ? <LeadForm form={section.form} /> : null}",
  "  </section>",
  ") : null}",
  '',
].join('\n');
const sitePageAstro = [
  "---",
  GEN,
  "// The template every page in src/content/pages is rendered with. The studio",
  "// edits the JSON, the markers below are what an edit travels back to, and the",
  "// route file src/pages/[...route].astro hands the entry in. Editing this file",
  "// by hand is allowed - keeping the markers is the only rule.",
  "import SiteLayout from './SiteLayout.astro';",
  "import PageHero from './PageHero.astro';",
  "import PageSection from './PageSection.astro';",
  '',
  "const { entry } = Astro.props;",
  "const data = entry && entry.data ? entry.data : {};",
  "const pageId = entry && entry.id ? entry.id : '';",
  "const field = (name) => 'pages/' + pageId + '/' + name;",
  "const sections = Array.isArray(data.sections) ? data.sections : [];",
  "const seo = data.seo || {};",
  "const hero = data.hero || {};",
  "const heading = data.title || '';",
  "const title = seo.title || heading;",
  "const description = seo.description || data.description || '';",
  "---",
  "<SiteLayout title={title} description={description} ogImage={seo.ogImage || undefined} hideHeader={data.hideHeader === true} hideFooter={data.hideFooter === true}>",
  "  <article class=\"paca-page\">",
  "    {hero.title ? null : (",
  "      <h1 class=\"paca-page__title\" data-paca-field={field('title')} data-paca-kind=\"text\">{heading}</h1>",
  "    )}",
  "    <PageHero hero={hero} pageId={pageId} />",
  "    {sections.map(function (section, i) {",
  "      return <PageSection section={section} pageId={pageId} index={i} />;",
  "    })}",
  "  </article>",
  "</SiteLayout>",
  '',
].join('\n');

// The route the kit owns. The shadowed set is baked in here, read off the
// tree as it stands, so the catch-all never competes with an owner's page.
function routeAstroFor(shadowed) {
const lines = [
  "---",
  GEN,
  "// The route the kit owns: one page per entry of the pages collection. Do not",
  "// edit it by hand - re-applying the kit rewrites it, and the studio's inline",
  "// editor is what changes the pages themselves.",
  "import SitePage from '../paca-kit/SitePage.astro';",
  "import { getCollection } from 'astro:content';",
  '',
  "// Everything the route collection needs is declared inside the function: Astro",
  "// hoists an export out of the frontmatter into the module scope, so a const",
  "// written next to it lives in the render body and reads as undefined here.",
  "export async function getStaticPaths() {",
  "  // Routes the site's own files in src/pages already answer. The catch-all stays",
  "  // out of their way: two files claiming one route is a build error the owner",
  "  // cannot read, and the owner's page always wins.",
  "  const SHADOWED = new Set(" + JSON.stringify(shadowed) + ");",
  "  const routeOf = (id) => {",
  "    const segs = String(id).split('/').filter(function (s) { return s !== '' && s !== 'index'; });",
  "    return '/' + segs.join('/');",
  "  };",
  "  let entries = [];",
  "  try {",
  "    entries = await getCollection('pages');",
  "  } catch (e) {",
  "    entries = [];",
  "  }",
  "  return entries",
  "    .filter(function (entry) {",
  "      if (!entry || entry.id === 'home' || entry.id === 'index') return false;",
  "      return !SHADOWED.has(routeOf(entry.id));",
  "    })",
  "    .map(function (entry) {",
  "      return { params: { route: entry.id }, props: { entry } };",
  "    });",
  "}",
  '',
  "const { entry } = Astro.props;",
  "---",
  "<SitePage entry={entry} />",
  '',
].join('\n');
return lines;
}
const indexAstro = [
  "---",
  GEN,
  "// The kit's copy of the site root: written only where the site had no index",
  "// page of its own, and only once the pages collection carries home.json.",
  "import SitePage from '../paca-kit/SitePage.astro';",
  "import { getEntry } from 'astro:content';",
  '',
  "let entry = null;",
  "try {",
  "  entry = await getEntry('pages', 'home');",
  "} catch (e) {",
  "  entry = null;",
  "}",
  "---",
  "{entry ? <SitePage entry={entry} /> : null}",
  '',
].join('\n');

// The studio's field catalogue and the rules an agent works by. Both belong
// to the kit, not to the site, so a re-apply owns them outright.
// The studio's inline editor reads this file: every marker the kit
// renders names a path here, and the path carries the label and the kind
// the editor needs to present it. A field an owner page draws by hand is
// simply not listed, and the studio leaves it alone.
const MANIFEST = {
  version: 1,
  fields: {
    'pages/title': { kind: 'text', label: { ru: 'Заголовок страницы', en: 'Page title' }, required: true },
    'pages/description': { kind: 'multiline', label: { ru: 'Краткое описание', en: 'Meta description' } },
    'pages/hero.eyebrow': { kind: 'text', label: { ru: 'Надзаголовок', en: 'Eyebrow line' } },
    'pages/hero.title': { kind: 'text', label: { ru: 'Главный заголовок', en: 'Headline' } },
    'pages/hero.text': { kind: 'multiline', label: { ru: 'Текст под заголовком', en: 'Text under the headline' } },
    'pages/hero.image': { kind: 'image', label: { ru: 'Картинка обложки', en: 'Hero picture' } },
    'pages/hero.cta.label': { kind: 'text', label: { ru: 'Текст кнопки', en: 'Button label' } },
    'pages/hero.cta.href': { kind: 'text', label: { ru: 'Ссылка кнопки', en: 'Button link' } },
    'pages/sections': { kind: 'list', label: { ru: 'Блоки страницы', en: 'Page blocks' } },
    'pages/sections.*.heading': { kind: 'text', label: { ru: 'Заголовок блока', en: 'Section heading' } },
    'pages/sections.*.body': { kind: 'multiline', label: { ru: 'Текст блока', en: 'Section text' } },
    'pages/sections.*.image': { kind: 'image', label: { ru: 'Картинка блока', en: 'Section picture' } },
    'pages/sections.*.label': { kind: 'text', label: { ru: 'Текст кнопки', en: 'Button label' } },
    'pages/sections.*.href': { kind: 'text', label: { ru: 'Ссылка кнопки', en: 'Button link' } },
    'pages/sections.*.items': { kind: 'list', label: { ru: 'Элементы блока', en: 'Block items' } },
    'pages/sections.*.items.*.title': { kind: 'text', label: { ru: 'Заголовок', en: 'Title' } },
    'pages/sections.*.items.*.text': { kind: 'multiline', label: { ru: 'Текст', en: 'Text' } },
    'pages/sections.*.items.*.image': { kind: 'image', label: { ru: 'Картинка', en: 'Picture' } },
    'pages/sections.*.items.*.q': { kind: 'text', label: { ru: 'Вопрос', en: 'Question' } },
    'pages/sections.*.items.*.a': { kind: 'multiline', label: { ru: 'Ответ', en: 'Answer' } },
    'pages/seo.title': { kind: 'text', label: { ru: 'Title для поиска', en: 'Search title' } },
    'pages/seo.description': { kind: 'multiline', label: { ru: 'Описание для поиска', en: 'Search description' } },
    'pages/seo.ogImage': { kind: 'image', label: { ru: 'Картинка для соцсетей', en: 'Social card image' } },
    'site/name': { kind: 'text', label: { ru: 'Название сайта', en: 'Site name' }, required: true },
    'site/description': { kind: 'multiline', label: { ru: 'Описание сайта', en: 'Site description' } },
    'site/logo': { kind: 'image', label: { ru: 'Логотип', en: 'Logo' } },
    'site/home': { kind: 'text', label: { ru: 'Ссылка логотипа', en: 'Brand link' } },
    'site/menu': { kind: 'list', label: { ru: 'Пункты меню', en: 'Menu items' } },
    'site/menu.*.label': { kind: 'text', label: { ru: 'Пункт меню', en: 'Menu label' } },
    'site/menu.*.href': { kind: 'text', label: { ru: 'Адрес пункта', en: 'Menu address' } },
    'site/cta.label': { kind: 'text', label: { ru: 'Текст кнопки в шапке', en: 'Header button label' } },
    'site/cta.href': { kind: 'text', label: { ru: 'Ссылка кнопки в шапке', en: 'Header button link' } },
    'site/contacts.email': { kind: 'text', label: { ru: 'Эл. почта', en: 'Email' } },
    'site/contacts.phone': { kind: 'text', label: { ru: 'Телефон', en: 'Phone' } },
    'site/contacts.address': { kind: 'multiline', label: { ru: 'Адрес', en: 'Address' } },
    'site/socials': { kind: 'list', label: { ru: 'Соцсети', en: 'Social links' } },
    'site/socials.*.label': { kind: 'text', label: { ru: 'Сеть', en: 'Network' } },
    'site/socials.*.href': { kind: 'text', label: { ru: 'Профиль', en: 'Profile url' } },
    'site/legal': { kind: 'multiline', label: { ru: 'Юридическая строка', en: 'Legal line' } },
    'site/ogImage': { kind: 'image', label: { ru: 'Картинка по умолчанию', en: 'Default social image' } },
  },
};

const readmeMd = [
  "# Site kit",
  "",
  "This folder belongs to Interstorm PRO. Re-applying the kit from the site's",
  "«For developer» tab rewrites every file here, so a hand edit inside it is lost;",
  "the site's own pages, entries and styles live outside it and are never touched.",
  "",
  "## Editing a page without code",
  "",
  "The pages a visitor reaches are described by JSON in 'src/content/pages' - one",
  "file per route, 'home.json' answering the site root. 'src/pages/[...route].astro'",
  "renders them through 'SitePage.astro'. The site menu, contacts and the brand",
  "line live in 'src/content/site/site.json'.",
  "",
  "Both files are what the studio edits inline, and 'kit.manifest.json' is the list",
  "of fields it knows: a path, its kind (text, multiline, image, list) and a label",
  "in Russian and English.",
  "",
  "## The markers are the contract",
  "",
  "Every text and picture node the kit renders carries",
  "",
  "    data-paca-field=\"<collection>/<entry>/<path>\"",
  "    data-paca-kind=\"text|multiline|image\"",
  "",
  "The studio finds a field by the first attribute and writes the edit to the path",
  "in the second. Restyle the kit freely - change classes, wrap a node in another",
  "element, reorder blocks - but keep both attributes on the node that shows the",
  "text, or the field stops being editable and nothing else will tell you.",
  "",
  "## What an agent should do",
  "",
  "- Put new copy into a collection entry, never into a page file, so the owner can",
  "  edit it in the studio afterwards.",
  "- Build a new page as 'src/content/pages/<route>.json'; add it to the header in",
  "  'src/content/site/site.json' under 'menu' when it should be reachable.",
  "- Reach for a plain 'src/pages/<route>.astro' only when the page needs markup",
  "  the section blocks cannot express. Such a page is the owner's: the studio lists",
  "  it as custom and edits it through chat instead.",
  "- A route an owner file already answers is skipped by the generated catch-all.",
  "  Deleting that file is what lets the collection take the route over - and it is",
  "  the owner's call, not a cleanup.",
  "- Keep 'kit.manifest.json' and this file in step with the components: a field the",
  "  kit renders but the manifest does not list has no label in the studio.",
  "- Images go to 'public/images' and are addressed as '/images/<name>'. One page's",
  "  own pictures live in 'public/images/pages/<route-slug>/' (home for '/') and are",
  "  addressed as '/images/pages/<route-slug>/<name>'. The studio writes the url into",
  "  the field, it does not upload into a page.",  '',
  '',
].join('\n');
const kitFiles = {
  'collections.mjs': collectionsMjs,
  'PageHero.astro': pageHeroAstro,
  'PageSection.astro': pageSectionAstro,
  'SitePage.astro': sitePageAstro,
  'collections.d.mts': collectionsDts,
  'site-kit.css': kitCss,
  'SiteHead.astro': headAstro,
  'SiteLayout.astro': layoutAstro,
  'SiteHeader.astro': headerAstro,
  'SiteFooter.astro': footerAstro,
  'Button.astro': buttonAstro,
  'LeadForm.astro': leadFormAstro,
};
// 'written' counts what this pass actually changed, so an idempotent
// re-apply answers 0 and leaves the tree byte-identical — which is
// also what keeps the auto-commit from making an empty one. 'installed'
// is read off the files before they go out: it answers whether the chrome
// was already in this tree, which is what an agent needs to know before it
// decides to restyle anything.
let written = 0;
let installed = true;
for (const name of Object.keys(kitFiles)) {
  const full = path.join(kitDir, name);
  const want = kitFiles[name];
  const have = fs.existsSync(full) ? fs.readFileSync(full, 'utf8') : null;
  if (have === null || !isOwned(have)) {
    installed = false;
  }
  if (have !== want) {
    fs.writeFileSync(full, want);
    written++;
  }
}
// Same rule for the forms: rewriting identical bytes would only make the
// workspace look dirty.
const formsBody = JSON.stringify({ forms: forms }, null, 2) + '\n';
const formsPath = path.join(kitDir, 'forms.json');
if (!fs.existsSync(formsPath) || fs.readFileSync(formsPath, 'utf8') !== formsBody) {
  fs.writeFileSync(formsPath, formsBody);
}

// --- 1b. the manifest, the agent README and the generated route ---
// Both files describe the kit rather than the site, so they are rewritten when
// they drift and never read back: the owner has no reason to edit either.
const manifestBody = JSON.stringify(MANIFEST, null, 2) + '\n';
const manifestPath = path.join(kitDir, 'kit.manifest.json');
if (!fs.existsSync(manifestPath) || fs.readFileSync(manifestPath, 'utf8') !== manifestBody) {
  fs.writeFileSync(manifestPath, manifestBody);
}
const readmePath = path.join(kitDir, 'README.md');
if (!fs.existsSync(readmePath) || fs.readFileSync(readmePath, 'utf8') !== readmeMd) {
  fs.writeFileSync(readmePath, readmeMd);
}

// Which routes the site's own files already answer. A page the kit would render
// under one of them is invisible on the site, so the catch-all skips it - and
// the inventory below skips it the same way, which is what keeps the two lists
// telling one story.
function ownerRouteList() {
  const root = path.join(dir, 'src', 'pages');
  const out = [];
  (function walk(current) {
    let items;
    try {
      items = fs.readdirSync(current, { withFileTypes: true });
    } catch (e) {
      return;
    }
    for (const item of items) {
      if (item.name.charAt(0) === '.') continue;
      const full = path.join(current, item.name);
      if (item.isDirectory()) {
        walk(full);
        continue;
      }
      const ext = path.extname(item.name).toLowerCase();
      if (['.astro', '.md', '.mdx', '.html'].indexOf(ext) < 0) continue;
      const rel = path.relative(root, full).split(path.sep).join('/');
      if (rel.indexOf('[') >= 0) continue;
      let body = '';
      try {
        body = fs.readFileSync(full, 'utf8');
      } catch (e) {
        continue;
      }
      if (isOwned(body)) continue;
      const noExt = rel.slice(0, rel.length - path.extname(rel).length);
      const segs = noExt.split('/').filter(function (s) { return s !== '' && s !== 'index'; });
      out.push('/' + segs.join('/'));
    }
  })(root);
  return out;
}

const shadowed = ownerRouteList().filter(function (r) { return r !== '/'; });
const routeBody = routeAstroFor(shadowed);
const pagesDir = path.join(dir, 'src', 'pages');
fs.mkdirSync(pagesDir, { recursive: true });
const routeFile = path.join(pagesDir, '[...route].astro');
let routeState = 'kept';
if (!fs.existsSync(routeFile) || fs.readFileSync(routeFile, 'utf8') !== routeBody) {
  fs.writeFileSync(routeFile, routeBody);
  routeState = 'written';
}

// The site root: the kit only ever writes it where the site has no index page
// of its own and the collection carries home.json, so a starter's page or an
// owner's page is never displaced by a route nobody asked for.
const hasHomeEntry = fs.existsSync(path.join(dir, PAGES_BASE, 'home.json'));
const indexFile = path.join(pagesDir, 'index.astro');
let indexOwned = false;
try {
  indexOwned = fs.existsSync(indexFile) && isOwned(fs.readFileSync(indexFile, 'utf8'));
} catch (e) {
  indexOwned = false;
}
let indexState = 'skipped';
if (hasHomeEntry && !fs.existsSync(indexFile)) {
  fs.writeFileSync(indexFile, indexAstro);
  indexState = 'written';
} else if (hasHomeEntry && indexOwned && fs.readFileSync(indexFile, 'utf8') !== indexAstro) {
  fs.writeFileSync(indexFile, indexAstro);
  indexState = 'written';
} else if (indexOwned) {
  indexState = 'stale';
} else if (hasHomeEntry && input.claimIndex === true) {
  // The import pass wrote home.json into a site whose root is still a starter's
  // demo page: without this the collection's home entry would be shadowed by
  // the file. Only '/' on the import pass asks for it, so an owner's home page
  // is never displaced by a plain re-apply.
  fs.writeFileSync(indexFile, indexAstro);
  indexState = 'written';
}

// --- 2. the settings entry: created once, then the owner owns it ---
let siteJsonState = 'kept';
const siteEntry = path.join(dir, SITE_BASE, 'site.json');
if (!fs.existsSync(siteEntry)) {
  fs.mkdirSync(path.dirname(siteEntry), { recursive: true });
  const seed = {
    name: siteName,
    menu: [{ label: L.home, href: '/' }],
    contacts: {},
    socials: [],
  };
  fs.writeFileSync(siteEntry, JSON.stringify(seed, null, 2) + '\n');
  siteJsonState = 'seeded';
}

// --- 3. wiring the collection into the site's own content config ---
function findConfig() {
  for (const rel of CONFIG_CANDIDATES) {
    if (fs.existsSync(path.join(dir, rel))) return rel;
  }
  return null;
}

// The import specifier is relative to the config file, which sits either in the
// project root, in src/ or (on the older starters) in src/content/.
function kitImportSpec(configRel) {
  let rel = path.relative(path.dirname(configRel), KIT).split(path.sep).join('/');
  if (rel.charAt(0) !== '.') rel = './' + rel;
  return rel + '/collections.mjs';
}

let configRel = findConfig();
if (!configRel && bootstrap) {
  fs.mkdirSync(path.join(dir, 'src'), { recursive: true });
  fs.writeFileSync(path.join(dir, 'src/content.config.ts'), bootstrap);
  configRel = 'src/content.config.ts';
}

let wired = 'skipped:no-config';
if (configRel) {
  const full = path.join(dir, configRel);
  const original = fs.readFileSync(full, 'utf8');
  const block = BEGIN + " import { pacaCollections } from '" + kitImportSpec(configRel) + "'; " + END;
  let next = original;
  const b = next.indexOf(BEGIN);
  const e = next.indexOf(END);
  if (b >= 0 && e > b) {
    next = next.slice(0, b) + block + next.slice(e + END.length);
  } else {
    next = block + '\n' + next;
  }
  if (next.indexOf(SPREAD) < 0) {
    const m = next.match(/export\s+const\s+collections\s*[:=][^\n{]*\{/);
    if (m) {
      const at = m.index + m[0].length;
      next = next.slice(0, at) + '\n  ' + SPREAD + ',' + next.slice(at);
    }
  }
  if (next !== original) fs.writeFileSync(full, next);
  if (next.indexOf(SPREAD) < 0) wired = 'skipped:no-export';
  else wired = next === original ? 'already' : 'wired';
}

console.log(JSON.stringify({
  ok: true,
  installed,
  files: written,
  forms: forms.length,
  siteJson: siteJsonState,
  siteCollection: wired,
  routeFile: routeState,
  indexFile: indexState,
  shadowed,
  config: configRel || '',
}));
`

// -------------------------------------------------------------------------
// The renderer (block 3 of the branding plan) — headless Chromium inside the
// site's environment: 'dom <url>' returns the rendered page for a JS source
// the static fetch cannot read, 'probe <url>' reads the page's own identity
// (colors, favicon candidates) for the branding proposal. Playwright ships in
// the agent-server image; the module is reached through createRequire because
// a global npm install is not on ESM's resolution path.
// -------------------------------------------------------------------------

const renderScript = `import { createRequire } from 'node:module';

const FAIL = (reason) => {
  console.log(JSON.stringify({ ok: false, reason }));
  process.exit(1);
};

const mode = process.argv[2];
const rawUrl = process.argv[3];
if (!rawUrl) FAIL('no-url');

function loadChromium() {
  const bases = ['/usr/local/lib/node_modules/', process.cwd() + '/'];
  for (const b of bases) {
    try {
      const pw = createRequire(b)('playwright');
      if (pw && pw.chromium) return pw.chromium;
    } catch {}
  }
  return null;
}

const LAUNCH = { headless: true, args: ['--no-sandbox', '--disable-dev-shm-usage'] };

async function renderDom(url) {
  const chromium = loadChromium();
  if (!chromium) FAIL('no-playwright');
  let browser;
  try {
    browser = await chromium.launch(LAUNCH);
    const page = await browser.newPage();
    const resp = await page.goto(url, { waitUntil: 'domcontentloaded', timeout: 20000 });
    try { await page.waitForLoadState('networkidle', { timeout: 4000 }); } catch {}
    // Lazy content answers to scrolling: one pass to the bottom, a beat to
    // let the observers fire, then the DOM is read.
    try {
      await page.evaluate(async () => {
        window.scrollTo(0, document.body ? document.body.scrollHeight : 0);
        await new Promise((r) => setTimeout(r, 400));
      });
    } catch {}
    const html = await page.content();
    const finalUrl = page.url();
    const title = await page.title();
    const status = resp ? resp.status() : 0;
    let origin = '';
    try { origin = new URL(finalUrl).origin; } catch {}
    const links = await page.$$eval('a[href]', (anchors, o) => {
      const out = [];
      for (const a of anchors) {
        try {
          const u = new URL(a.getAttribute('href'), document.baseURI);
          if ((u.protocol === 'http:' || u.protocol === 'https:') && u.origin === o) out.push(u.toString());
        } catch {}
      }
      return out;
    }, origin);
    const uniq = Array.from(new Set(links));
    const MAX = 3 * 1024 * 1024;
    let body = html;
    let truncated = false;
    if (body.length > MAX) { body = body.slice(0, MAX); truncated = true; }
    console.log(JSON.stringify({ ok: true, html: body, finalUrl, title, status, links: uniq, truncated }));
  } finally {
    if (browser) await browser.close().catch(() => {});
  }
}

async function probePage(url) {
  const chromium = loadChromium();
  if (!chromium) FAIL('no-playwright');
  let browser;
  try {
    browser = await chromium.launch(LAUNCH);
    const page = await browser.newPage();
    await page.goto(url, { waitUntil: 'domcontentloaded', timeout: 20000 });
    try { await page.waitForLoadState('networkidle', { timeout: 4000 }); } catch {}
    const result = await page.evaluate(() => {
      function rgbToHex(v) {
        const m = String(v || '').match(/rgba?\((\d+),\s*(\d+),\s*(\d+)/);
        if (!m) return '';
        const c = (n) => parseInt(n, 10).toString(16).padStart(2, '0');
        return '#' + c(m[1]) + c(m[2]) + c(m[3]);
      }
      function computed(el, prop) {
        try { return getComputedStyle(el)[prop]; } catch { return ''; }
      }
      function tally(selector, prop) {
        const counts = new Map();
        let els = [];
        try { els = Array.from(document.querySelectorAll(selector)).slice(0, 400); } catch {}
        for (const el of els) {
          const v = rgbToHex(computed(el, prop));
          if (!v) continue;
          counts.set(v, (counts.get(v) || 0) + 1);
        }
        let best = '';
        let bestN = 0;
        for (const [v, n] of counts) {
          if (n > bestN) { best = v; bestN = n; }
        }
        return best;
      }
      const body = document.body;
      const background = body ? rgbToHex(computed(body, 'backgroundColor')) : '';
      const text = body ? rgbToHex(computed(body, 'color')) : '';
      const brand = tally('a', 'color');
      const brandSecondary = tally('button, [type="submit"], .btn, .button', 'backgroundColor');
      let surface = tally('header, nav, section, article, .card, [class*="card"]', 'backgroundColor');
      if (surface && surface === background) surface = '';
      const metaTheme = document.querySelector('meta[name="theme-color"]');
      const faviconUrls = [];
      for (const link of document.querySelectorAll('link[rel*="icon"]')) {
        try { faviconUrls.push(new URL(link.getAttribute('href'), document.baseURI).toString()); } catch {}
      }
      try { faviconUrls.push(new URL('/favicon.ico', document.baseURI).toString()); } catch {}
      return {
        colors: { background, surface, text, brand, brand_secondary: brandSecondary },
        metaTheme: metaTheme && metaTheme.content ? String(metaTheme.content) : '',
        faviconUrls: Array.from(new Set(faviconUrls)),
      };
    });
    // The web app manifest's own colors, when the page declares one.
    const manifest = await page.evaluate(async () => {
      try {
        const link = document.querySelector('link[rel="manifest"]');
        if (!link) return {};
        const resp = await fetch(new URL(link.getAttribute('href'), document.baseURI).toString());
        if (!resp.ok) return {};
        const data = await resp.json();
        return { theme: data.theme_color || '', background: data.background_color || '' };
      } catch { return {}; }
    });
    const hexOk = (v) => /^#[0-9a-fA-F]{6}$/.test(v || '');
    const colors = Object.assign({}, result.colors);
    if (hexOk(result.metaTheme) && !colors.background) colors.background = result.metaTheme.toLowerCase();
    if (hexOk(manifest.background) && !colors.background) colors.background = manifest.background.toLowerCase();
    if (hexOk(manifest.theme) && !colors.brand) colors.brand = manifest.theme.toLowerCase();
    console.log(JSON.stringify({ ok: true, colors, faviconUrls: result.faviconUrls }));
  } finally {
    if (browser) await browser.close().catch(() => {});
  }
}

// capturePage is the import's read (slice D, decision D1): the same navigation
// as 'dom', plus everything the browser learned while it ran — the network
// manifest of resources the page really fetched, the errors its console
// reported and the visual tokens its styles ended up with. The import reads a
// page's content, its assets and its diagnosis out of one render.
const MAX_MANIFEST = 200;
const MAX_ERRORS = 50;

function resourceKind(type) {
  switch (type) {
    case 'script': return 'script';
    case 'stylesheet': return 'stylesheet';
    case 'font': return 'font';
    case 'image': return 'image';
    case 'fetch': return 'fetch';
    case 'xhr': return 'xhr';
    default: return 'other';
  }
}

async function capturePage(url) {
  const chromium = loadChromium();
  if (!chromium) FAIL('no-playwright');
  let browser;
  try {
    browser = await chromium.launch(LAUNCH);
    const page = await browser.newPage();
    const resources = [];
    const seenResource = new Set();
    const seenFailure = new Set();
    const errors = [];
    const pushError = (type, text, where) => {
      if (errors.length >= MAX_ERRORS) return;
      const t = String(text || '').replace(/\s+/g, ' ').trim().slice(0, 240);
      if (!t) return;
      errors.push({ type: type, text: t, url: String(where || '').slice(0, 300) });
    };
    page.on('console', (msg) => {
      const kind = msg.type();
      if (kind === 'error' || kind === 'warning') pushError(kind, msg.text(), '');
    });
    page.on('pageerror', (e) => pushError('pageerror', e && e.message ? e.message : String(e), ''));
    page.on('requestfailed', (req) => {
      const u = req.url();
      if (seenFailure.has(u)) return;
      seenFailure.add(u);
      const f = req.failure();
      pushError('requestfailed', (f && f.errorText) || 'request failed', u);
    });
    page.on('response', (resp) => {
      const u = resp.url();
      if (seenResource.has(u) || resources.length >= MAX_MANIFEST) return;
      seenResource.add(u);
      let kind = 'other';
      try { kind = resourceKind(resp.request().resourceType()); } catch {}
      let status = 0;
      try { status = resp.status(); } catch {}
      resources.push({ url: u, kind: kind, status: status, sameOrigin: false, dynamic: false });
    });

    const resp = await page.goto(url, { waitUntil: 'domcontentloaded', timeout: 20000 });
    // What the served markup already references: anything the manifest carries
    // beyond this list was pulled in by JavaScript, which is exactly what the
    // mirror has to localize and the report has to name.
    let staticRefs = new Set();
    try {
      staticRefs = new Set(await page.evaluate(() => {
        const out = [];
        for (const el of document.querySelectorAll('script[src], link[href], img[src]')) {
          try {
            const ref = el.getAttribute('src') || el.getAttribute('href');
            if (ref) out.push(new URL(ref, document.baseURI).toString());
          } catch {}
        }
        return out;
      }));
    } catch {}
    try { await page.waitForLoadState('networkidle', { timeout: 5000 }); } catch {}
    // Lazy content answers to scrolling: one pass to the bottom, a beat to
    // let the observers fire, then the page is read.
    try {
      await page.evaluate(async () => {
        window.scrollTo(0, document.body ? document.body.scrollHeight : 0);
        await new Promise((r) => setTimeout(r, 400));
      });
    } catch {}

    const html = await page.content();
    const finalUrl = page.url();
    const title = await page.title();
    const status = resp ? resp.status() : 0;
    let origin = '';
    try { origin = new URL(finalUrl).origin; } catch {}
    const origins = [];
    const apiOrigins = [];
    for (const r of resources) {
      let o = '';
      try { o = new URL(r.url).origin; } catch {}
      r.sameOrigin = !!origin && o === origin;
      r.dynamic = !staticRefs.has(r.url);
      if (!o || r.sameOrigin) continue;
      if (origins.indexOf(o) < 0) origins.push(o);
      if ((r.kind === 'fetch' || r.kind === 'xhr') && apiOrigins.indexOf(o) < 0) apiOrigins.push(o);
    }
    const links = await page.$$eval('a[href]', (anchors, o) => {
      const out = [];
      for (const a of anchors) {
        try {
          const u = new URL(a.getAttribute('href'), document.baseURI);
          if ((u.protocol === 'http:' || u.protocol === 'https:') && u.origin === o) out.push(u.toString());
        } catch {}
      }
      return out;
    }, origin);
    const tokens = await page.evaluate(() => {
      const hex = (v) => {
        const m = String(v || '').match(/rgba?\((\d+),\s*(\d+),\s*(\d+)/);
        if (!m) return '';
        const c = (n) => parseInt(n, 10).toString(16).padStart(2, '0');
        return '#' + c(m[1]) + c(m[2]) + c(m[3]);
      };
      const styleOf = (el, prop) => { try { return getComputedStyle(el)[prop]; } catch { return ''; } };
      const tally = (selector, prop) => {
        const counts = new Map();
        let els = [];
        try { els = Array.from(document.querySelectorAll(selector)).slice(0, 300); } catch {}
        for (const el of els) {
          const v = hex(styleOf(el, prop));
          if (!v) continue;
          counts.set(v, (counts.get(v) || 0) + 1);
        }
        const ranked = Array.from(counts.entries()).sort((a, b) => b[1] - a[1]);
        return ranked.slice(0, 6).map((e) => e[0]);
      };
      const body = document.body;
      const colors = {
        background: body ? hex(styleOf(body, 'backgroundColor')) : '',
        text: body ? hex(styleOf(body, 'color')) : '',
      };
      colors.brand = tally('a', 'color')[0] || '';
      colors.accent = tally('button, [type="submit"], .btn, .button', 'backgroundColor')[0] || '';
      colors.palette = Array.from(new Set([].concat(
        tally('section, article, header, [class*="card"], button', 'backgroundColor'),
        tally('a, h1, h2, h3', 'color')
      ))).filter(Boolean).slice(0, 12);
      const fonts = [];
      try {
        for (const el of Array.from(document.querySelectorAll('body, h1, h2, p, a, button')).slice(0, 60)) {
          const fam = String(styleOf(el, 'fontFamily') || '').split(',')[0].replace(/["']/g, '').trim();
          if (fam && fonts.indexOf(fam) < 0) fonts.push(fam);
          if (fonts.length >= 8) break;
        }
      } catch {}
      const cssVars = {};
      try {
        for (const sheet of Array.from(document.styleSheets)) {
          let rules = [];
          try { rules = sheet.cssRules ? Array.from(sheet.cssRules) : []; } catch { continue; }
          for (const rule of rules) {
            if (!rule.selectorText || !/:root|^html$/i.test(rule.selectorText) || !rule.style) continue;
            for (let i = 0; i < rule.style.length; i++) {
              const name = rule.style.item(i);
              if (!name || name.indexOf('--') !== 0) continue;
              const value = String(rule.style.getPropertyValue(name) || '').trim();
              if (!value || value.length > 64 || name in cssVars) continue;
              if (Object.keys(cssVars).length >= 60) break;
              cssVars[name] = value;
            }
          }
        }
      } catch {}
      const rootEl = document.documentElement;
      const layout = {
        scrollHeight: rootEl ? rootEl.scrollHeight : 0,
        scrollWidth: rootEl ? rootEl.scrollWidth : 0,
        viewportWidth: window.innerWidth || 0,
        viewportHeight: window.innerHeight || 0,
        headings: document.querySelectorAll('h1, h2, h3').length,
        images: document.querySelectorAll('img').length,
        blocks: document.querySelectorAll('section, article, header, footer, main').length
      };
      return { colors: colors, fonts: fonts, cssVars: cssVars, layout: layout };
    });

    const MAX = 3 * 1024 * 1024;
    let body = html;
    let truncated = false;
    if (body.length > MAX) { body = body.slice(0, MAX); truncated = true; }
    console.log(JSON.stringify({
      ok: true,
      html: body,
      finalUrl: finalUrl,
      title: title,
      status: status,
      links: Array.from(new Set(links)),
      truncated: truncated,
      resources: resources,
      origins: origins,
      apiOrigins: apiOrigins,
      errors: errors,
      tokens: tokens,
    }));
  } finally {
    if (browser) await browser.close().catch(() => {});
  }
}

if (mode === 'dom') {
  renderDom(rawUrl).catch((e) => FAIL('render: ' + (e && e.message ? e.message : String(e))));
} else if (mode === 'capture') {
  capturePage(rawUrl).catch((e) => FAIL('capture: ' + (e && e.message ? e.message : String(e))));
} else if (mode === 'probe') {
  probePage(rawUrl).catch((e) => FAIL('probe: ' + (e && e.message ? e.message : String(e))));
} else {
  FAIL('bad-mode');
}
`

// -------------------------------------------------------------------------
// The HTML import (block 4) — lands one mirrored page and its localized assets
// into the workspace: the service stages the whole payload as base64 JSON in
// /tmp/paca-import-html.b64 (one upload, never an exec argument), this script
// decodes, validates every path against the workspace and writes.
// -------------------------------------------------------------------------

const importHtmlScript = `import fs from 'node:fs';
import path from 'node:path';

const FAIL = (reason) => {
  console.log(JSON.stringify({ ok: false, reason }));
  process.exit(1);
};

const dir = process.cwd();
const staging = '/tmp/paca-import-html.b64';
const PAGES_ROOT = 'src/pages/';
const ASSET_ROOT = 'paca-imported/';

let payload;
try {
  payload = JSON.parse(Buffer.from(fs.readFileSync(staging, 'utf8'), 'base64').toString('utf8'));
} catch {
  FAIL('bad-staging');
}
if (!payload || typeof payload !== 'object') FAIL('bad-staging');

const htmlPath = typeof payload.htmlPath === 'string' ? payload.htmlPath : '';
if (!htmlPath.startsWith(PAGES_ROOT) || htmlPath.includes('..')) FAIL('bad-path');
const pageHtml = typeof payload.pageHtml === 'string' ? payload.pageHtml : '';
if (!pageHtml) FAIL('empty-page');

// --- the page ---
const pageFull = path.join(dir, htmlPath);
fs.mkdirSync(path.dirname(pageFull), { recursive: true });
fs.writeFileSync(pageFull, pageHtml);

// --- the assets, under public/paca-imported/ or at their own public/ path ---
const assets = Array.isArray(payload.assets) ? payload.assets : [];
let written = 0;
fs.mkdirSync(path.join(dir, 'public', ASSET_ROOT.replace(/\/$/, '')), { recursive: true });
for (const a of assets) {
  if (!a || typeof a.path !== 'string' || a.path.includes('..') || path.isAbsolute(a.path)) continue;
  // Two shapes travel: the mirror of a resource the markup named, and — for a
  // rendered page — a resource only its JavaScript asks for, which has to keep
  // the exact path the running page will request again. Both are written under
  // public/, and neither may climb out of it.
  if (!a.path.startsWith(ASSET_ROOT) && a.mirror !== true) continue;
  let buf;
  try { buf = Buffer.from(a.b64 || '', 'base64'); } catch { continue; }
  if (!buf.length) continue;
  const full = path.join(dir, 'public', a.path);
  fs.mkdirSync(path.dirname(full), { recursive: true });
  fs.writeFileSync(full, buf);
  written++;
}

// --- the starter routes the mirrored pages replace ---
const remove = Array.isArray(payload.remove) ? payload.remove : [];
let replaced = 0;
for (const rel of remove) {
  if (typeof rel !== 'string' || !rel || rel.includes('..') || path.isAbsolute(rel)) continue;
  const full = path.resolve(dir, rel);
  if (!full.startsWith(dir + path.sep)) continue;
  if (!fs.existsSync(full)) continue;
  try {
    fs.unlinkSync(full);
    replaced++;
  } catch {}
}

try { fs.unlinkSync(staging); } catch {}
console.log(JSON.stringify({ ok: true, htmlPath, assets: written, replaced }));
`

// -------------------------------------------------------------------------
// Pages (slice 3) — the route inventory and one new page's write. Both take
// their input as base64 JSON argv, the shape kit.mjs already carries.
// -------------------------------------------------------------------------

// pagesScript inventories the site's routes in two halves. The pages collection
// under src/content/pages is the first: an entry there is data the kit renders,
// so the row is a template page, it names its entry and the studio can edit it
// inline. The site's own files under src/pages are the second: an owner's page,
// listed with the title it declares and never editable that way. A route the two
// halves would fight over belongs to the owner's file, which is why the entry
// behind it is left out rather than listed as a page no visitor ever reaches.
// Read-only, like images-list: nothing here writes, and a workspace with neither
// directory answers with an empty list.
const pagesScript = `import fs from 'node:fs';
import path from 'node:path';

const FAIL = (reason) => {
  console.log(JSON.stringify({ ok: false, reason }));
  process.exit(1);
};

let input = {};
try {
  input = JSON.parse(Buffer.from(process.argv[2] || '', 'base64').toString('utf8')) || {};
} catch {}
if (!input || typeof input !== 'object') input = {};
const locales = (Array.isArray(input.locales) ? input.locales : [])
  .filter((l) => typeof l === 'string' && l.trim())
  .map((l) => l.trim().toLowerCase());

const dir = process.cwd();
const PAGES = path.join(dir, 'src', 'pages');
const COLL = path.join(dir, 'src', 'content', 'pages');
const SETTINGS = path.join(dir, 'src', 'content', 'site', 'site.json');
const MARK = 'paca:site-kit';
const EXTS = ['.astro', '.md', '.mdx', '.html'];

// A page file the kit wrote is chrome rather than content: the entry behind it
// is what the studio lists and what an inline edit writes back to, so the file
// itself never shows up as a second row for the same route.
function isKitFile(text) {
  return text.slice(0, 400).indexOf(MARK) >= 0;
}

function walkFiles(current, out) {
  let found;
  try {
    found = fs.readdirSync(current, { withFileTypes: true });
  } catch {
    return;
  }
  for (const ent of found) {
    if (ent.name.startsWith('.')) continue;
    const full = path.join(current, ent.name);
    if (ent.isDirectory()) {
      walkFiles(full, out);
    } else if (EXTS.includes(path.extname(ent.name).toLowerCase())) {
      out.push(full);
    }
  }
}

function walkEntries(current, base, out) {
  let found;
  try {
    found = fs.readdirSync(current, { withFileTypes: true });
  } catch {
    return;
  }
  for (const ent of found) {
    if (ent.name.startsWith('.')) continue;
    const full = path.join(current, ent.name);
    if (ent.isDirectory()) {
      walkEntries(full, base, out);
    } else if (ent.name.endsWith('.json')) {
      const rel = path.relative(base, full).split(path.sep).join('/');
      out.push({ id: rel.slice(0, rel.length - 5), full });
    }
  }
}

function routeOf(relNoExt) {
  if (!relNoExt) return '/';
  let segs = relNoExt.split('/');
  if (segs[segs.length - 1] === 'index') segs.pop();
  const mapped = segs
    .filter((s) => s !== '')
    .map((s) => {
      if (/^\[\.\.\..+\]$/.test(s)) return '*';
      if (/^\[.+\]$/.test(s)) return ':' + s.slice(1, -1);
      return s;
    });
  return '/' + mapped.join('/');
}

// A collection entry addresses itself by file name: home.json is the site root,
// a folder nests, index.json collapses into its folder.
function routeOfEntry(id) {
  if (id === 'home') return '/';
  const segs = String(id).split('/').filter(function (s) { return s !== '' && s !== 'index'; });
  return '/' + segs.join('/');
}

function localeOf(relNoExt) {
  const first = (relNoExt.split('/')[0] || '').toLowerCase();
  return locales.includes(first) ? first : '';
}

function stripQuotes(v) {
  const t = v.trim();
  if (t.length > 1 && ((t.charAt(0) === '"' && t.charAt(t.length - 1) === '"') || (t.charAt(0) === "'" && t.charAt(t.length - 1) === "'"))) {
    return t.slice(1, -1);
  }
  return t;
}

// The title and the description of an owner's file, in the order a site is most
// likely to declare them: the frontmatter first, then a literal tag. A template
// page carries both as data instead and needs none of this.
function metaFromBody(body) {
  let title = '';
  let description = '';
  const fmMatch = body.match(/^---\r?\n([\s\S]*?)\r?\n---/);
  const fm = fmMatch ? fmMatch[1] : '';
  if (fm) {
    let m = fm.match(/(?:export\s+)?const\s+title\s*=\s*(["'])([\s\S]*?)\1/);
    if (m) title = m[2].trim();
    m = fm.match(/(?:export\s+)?const\s+description\s*=\s*(["'])([\s\S]*?)\1/);
    if (m) description = m[2].trim();
    if (!title) {
      m = fm.match(/^title:\s*(.+)$/m);
      if (m) title = stripQuotes(m[1]);
    }
    if (!description) {
      m = fm.match(/^description:\s*(.+)$/m);
      if (m) description = stripQuotes(m[1]);
    }
  }
  if (!title) {
    const t = body.match(/<title[^>]*>([\s\S]*?)<\/title>/i);
    if (t) title = t[1].trim();
  }
  if (!title) {
    const a = body.match(/[\s<]title\s*=\s*"([^"]*)"/);
    if (a) title = a[1].trim();
  }
  if (!description) {
    const tag = body.match(/<meta[^>]*name\s*=\s*["']description["'][^>]*>/i);
    if (tag) {
      const c = tag[0].match(/content\s*=\s*["']([^"']*)["']/);
      if (c) description = c[1].trim();
    }
  }
  return { title, description };
}

// The header's menu decides which routes a visitor can actually reach, so the
// studio marks it on the row rather than making the owner open the settings.
const menuHrefs = {};
try {
  const settings = JSON.parse(fs.readFileSync(SETTINGS, 'utf8'));
  for (const item of (Array.isArray(settings.menu) ? settings.menu : [])) {
    if (item && typeof item.href === 'string') menuHrefs[item.href] = true;
  }
} catch {}

// --- the routes the site's own files answer ---
const discovered = [];
walkFiles(PAGES, discovered);
const owners = [];
for (const full of discovered) {
  const rel = path.relative(PAGES, full).split(path.sep).join('/');
  let body = '';
  try {
    body = fs.readFileSync(full, 'utf8');
  } catch {}
  if (isKitFile(body)) continue;
  const ext = path.extname(rel).toLowerCase();
  owners.push({ rel, route: routeOf(rel.slice(0, rel.length - ext.length)), body });
}
const ownerRoutes = {};
for (const owner of owners) ownerRoutes[owner.route] = owner.rel;

const pages = [];

// --- 1. the collection: the pages the studio edits inline ---
const entries = [];
walkEntries(COLL, COLL, entries);
for (const ent of entries) {
  const route = routeOfEntry(ent.id);
  // Hidden behind an owner's file: the entry is real content, but it is not
  // what a visitor of this route sees, so listing it would promise an edit that
  // changes nothing.
  if (ownerRoutes[route]) continue;
  let raw = '';
  let st = null;
  try {
    raw = fs.readFileSync(ent.full, 'utf8');
    st = fs.statSync(ent.full);
  } catch {
    continue;
  }
  let data = {};
  try {
    data = JSON.parse(raw) || {};
  } catch {
    continue;
  }
  if (!data || typeof data !== 'object') continue;
  const seo = data.seo && typeof data.seo === 'object' ? data.seo : {};
  const first = (ent.id.split('/')[0] || '').toLowerCase();
  pages.push({
    route,
    file: 'src/content/pages/' + ent.id + '.json',
    kind: 'template',
    entry: ent.id,
    editable: true,
    inMenu: menuHrefs[route] === true,
    locale: locales.includes(first) ? first : '',
    title: String(seo.title || data.title || ''),
    description: String(seo.description || data.description || ''),
    hideHeader: data.hideHeader === true,
    hideFooter: data.hideFooter === true,
    toggleable: true,
    updatedAt: st.mtime.toISOString(),
    size: st.size,
  });
}

// --- 2. the owner's files: listed, never edited inline ---
for (const owner of owners) {
  let st = null;
  try {
    st = fs.statSync(path.join(PAGES, owner.rel));
  } catch {}
  const meta = metaFromBody(owner.body);
  const ext = path.extname(owner.rel).toLowerCase();
  pages.push({
    route: owner.route,
    file: 'src/pages/' + owner.rel,
    kind: 'custom',
    entry: '',
    editable: false,
    inMenu: menuHrefs[owner.route] === true,
    locale: localeOf(owner.rel.slice(0, owner.rel.length - ext.length)),
    title: meta.title,
    description: meta.description,
    hideHeader: false,
    hideFooter: false,
    toggleable: false,
    updatedAt: st ? st.mtime.toISOString() : '',
    size: st ? st.size : 0,
  });
}

pages.sort((a, b) => a.route.localeCompare(b.route) || a.file.localeCompare(b.file));
console.log(JSON.stringify({ ok: true, pages }));

`

// pagesWriteScript lands one new page: by default as a pages-collection entry
// (the route is the file name, the template decides which blocks it starts
// with, and both are data the studio edits afterwards), or — when the payload
// carries staged markup — as a custom page file under src/pages, so an
// existing source file can become a page verbatim. It refuses a file that is
// already there ('exists') and a route an owner's page already answers
// ('hidden') - writing an entry nobody can reach would look like a page and
// behave like nothing. The menu entry travels to src/content/site/site.json,
// deduplicated by href, and the report says whether the kit's route file is in
// place to serve the new page.
const pagesWriteScript = `import fs from 'node:fs';
import path from 'node:path';

const FAIL = (reason) => {
  console.log(JSON.stringify({ ok: false, reason }));
  process.exit(1);
};

let input;
try {
  input = JSON.parse(Buffer.from(process.argv[2] || '', 'base64').toString('utf8'));
} catch {
  FAIL('bad-input');
}
if (!input || typeof input !== 'object') FAIL('bad-input');

const title = typeof input.title === 'string' ? input.title.trim() : '';
const description = typeof input.description === 'string' ? input.description.trim() : '';
const template = input.template === 'landing' || input.template === 'contacts' ? input.template : 'page';
const addToMenu = input.addToMenu === true;
const locale = typeof input.locale === 'string' ? input.locale.toLowerCase() : '';
if (!title) FAIL('bad-title');

const SEG_RE = /^[a-z0-9][a-z0-9_-]*$/;
let route = typeof input.route === 'string' ? input.route.trim() : '';
if (route.startsWith('/')) route = route.slice(1);
route = route.replace(/\/+$/, '');
if (!route || route.includes('..') || route.includes('//')) FAIL('bad-route');
const segs = route.split('/');
for (const s of segs) {
  if (!SEG_RE.test(s)) FAIL('bad-route');
}

const dir = process.cwd();
const want = route === 'home' || route === 'index' ? '/' : '/' + route;

// --- the custom-source half: an existing page's markup becomes a page file ---
// The body arrives base64-staged into /tmp (one tar upload), decoded here and
// written verbatim under src/pages. A file claiming to be kit output is
// refused ('kit'): the kit re-applies its own files, so a page born from it
// would silently disappear from the inventory.
if (input.sourceStaged === true) {
  const SOURCE_EXTS = ['astro', 'html', 'md', 'mdx'];
  const sourceExt = typeof input.sourceExt === 'string' && input.sourceExt
    ? input.sourceExt.toLowerCase().replace(/^\.+/, '')
    : 'astro';
  if (SOURCE_EXTS.indexOf(sourceExt) < 0) FAIL('bad-source');
  const staging = '/tmp/paca-page-source.b64';
  let body = '';
  try {
    body = Buffer.from(fs.readFileSync(staging, 'utf8').trim(), 'base64').toString('utf8');
    try { fs.unlinkSync(staging); } catch {}
  } catch {
    FAIL('staging-missing');
  }
  if (!body.trim()) FAIL('bad-source');
  if (Buffer.byteLength(body, 'utf8') > 256 * 1024) FAIL('too-large');
  if (body.slice(0, 400).indexOf('paca:site-kit') >= 0) FAIL('kit');
  const baseRel = route === 'home' || route === 'index' ? 'index' : route;
  const fileRel = 'src/pages/' + baseRel + '.' + sourceExt;
  const fileFull = path.join(dir, fileRel);
  if (fs.existsSync(fileFull)) FAIL('exists');
  const entryRel = route === 'home' || route === 'index'
    ? 'src/content/pages/home.json'
    : 'src/content/pages/' + route + '.json';
  if (fs.existsSync(path.join(dir, entryRel))) FAIL('hidden');
  const shadow = ownerAnswers(want);
  if (shadow) FAIL('hidden');
  fs.mkdirSync(path.dirname(fileFull), { recursive: true });
  if (!body.endsWith('\n')) body += '\n';
  fs.writeFileSync(fileFull, body);
  const st = fs.statSync(fileFull);
  console.log(JSON.stringify({
    ok: true,
    kind: 'custom',
    file: fileRel,
    entry: '',
    route: want,
    size: st.size,
    updatedAt: st.mtime.toISOString(),
    menu: addMenu(want),
    routeFile: 'ok',
  }));
  process.exit(0);
}

const entryRel = 'src/content/pages/' + route + '.json';
const entryFull = path.join(dir, entryRel);
if (fs.existsSync(entryFull)) FAIL('exists');

// A new page is data, not markup: it lands in the pages collection and the kit's
// SitePage renders it, which is what lets the studio edit every word of it after
// the fact. The templates below are starting points in the same shape, so a page
// born from one is never a wall of markup an owner has to read to change.
const RU = locale.indexOf('ru') === 0;
const W = RU
  ? {
      getStarted: 'Оставить заявку',
      features: 'Что вы получаете',
      featureOne: 'Быстрый старт',
      featureOneText: 'Страница готова к правкам: кликните по тексту на превью и напишите свой.',
      featureTwo: 'Свои слова',
      featureTwoText: 'Заголовки, абзацы и картинки меняются в студии, без разработчика.',
      featureThree: 'Общий стиль',
      featureThreeText: 'Шапка, подвал и кнопки следуют настройкам сайта, а не одной странице.',
      story: 'Расскажите о главном',
      storyText: 'Здесь уместно абзац о том, чем вы занимаетесь. Кликните по тексту на превью, чтобы заменить его.',
      form: 'Оставьте заявку',
      formText: 'Мы ответим на почту или в мессенджер.',
      contact: 'Как с нами связаться',
      contactText: 'Заполните контакты в настройках сайта — они появятся в подвале и здесь.',
      plainText: 'Напишите здесь то, что должен узнать посетитель. Клик по тексту на превью открывает редактор.',
    }
  : {
      getStarted: 'Get in touch',
      features: 'What you get',
      featureOne: 'Ready to edit',
      featureOneText: 'Click any text on the preview and write your own.',
      featureTwo: 'Your own words',
      featureTwoText: 'Headlines, paragraphs and pictures change in the studio, without a developer.',
      featureThree: 'One shared style',
      featureThreeText: 'The header, the footer and the buttons follow the site settings, not one page.',
      story: 'Say what matters',
      storyText: 'A paragraph about what you do belongs here. Click the text on the preview to replace it.',
      form: 'Leave a request',
      formText: 'We will answer by email or in your messenger.',
      contact: 'How to reach us',
      contactText: 'Fill in the contacts in the site settings and they appear here and in the footer.',
      plainText: 'Write here what a visitor should know. A click on the preview opens the editor.',
    };

let hasMainForm = false;
try {
  const parsed = JSON.parse(fs.readFileSync(path.join(dir, 'src', 'paca-kit', 'forms.json'), 'utf8'));
  hasMainForm = (parsed.forms || []).some(function (f) { return f && f.slug === 'main'; });
} catch {}

// The catch-all route the kit owns. Without it a collection entry is a file no
// URL answers, which is worth reporting rather than hiding: the studio can then
// say "apply the kit" instead of shipping an invisible page.
let routeFile = 'missing';
try {
  if (fs.existsSync(path.join(dir, 'src', 'pages', '[...route].astro'))) routeFile = 'ok';
} catch {}

function hero(cta) {
  const out = { title: title };
  if (description) out.text = description;
  if (cta) out.cta = cta;
  return out;
}

let doc;
if (template === 'landing') {
  doc = {
    title: title,
    description: description,
    hero: hero(hasMainForm ? { label: W.getStarted, form: 'main' } : { label: W.getStarted, href: '/' }),
    sections: [
      {
        type: 'features',
        heading: W.features,
        items: [
          { title: W.featureOne, text: W.featureOneText },
          { title: W.featureTwo, text: W.featureTwoText },
          { title: W.featureThree, text: W.featureThreeText },
        ],
      },
      { type: 'imageText', heading: W.story, body: W.storyText, image: '' },
      hasMainForm
        ? { type: 'form', heading: W.form, body: W.formText, form: 'main' }
        : { type: 'cta', heading: W.form, body: W.formText, label: W.getStarted, href: '/' },
    ],
  };
} else if (template === 'contacts') {
  doc = {
    title: title,
    description: description,
    sections: [
      { type: 'text', heading: W.contact, body: W.contactText },
    ],
  };
  if (hasMainForm) {
    doc.sections.push({ type: 'form', heading: W.form, body: W.formText, form: 'main' });
  }
} else {
  doc = {
    title: title,
    description: description,
    sections: [
      { type: 'text', heading: title, body: W.plainText },
    ],
  };
}

// An owner's file already answering this route would hide the new entry: the
// page is written, the URL shows the other one, and nothing explains it. So the
// route is refused here the way an existing entry is refused above.
function ownerAnswers(want) {
  const root = path.join(dir, 'src', 'pages');
  const EXTS = ['.astro', '.md', '.mdx', '.html'];
  let hit = '';
  (function walk(current) {
    if (hit) return;
    let items;
    try {
      items = fs.readdirSync(current, { withFileTypes: true });
    } catch (e) {
      return;
    }
    for (const item of items) {
      if (hit) return;
      if (item.name.charAt(0) === '.') continue;
      const full = path.join(current, item.name);
      if (item.isDirectory()) {
        walk(full);
        continue;
      }
      if (EXTS.indexOf(path.extname(item.name).toLowerCase()) < 0) continue;
      const rel = path.relative(root, full).split(path.sep).join('/');
      if (rel.indexOf('[') >= 0) continue;
      let body = '';
      try {
        body = fs.readFileSync(full, 'utf8');
      } catch (e) {
        continue;
      }
      if (body.slice(0, 400).indexOf('paca:site-kit') >= 0) continue;
      const noExt = rel.slice(0, rel.length - path.extname(rel).length);
      const parts = noExt.split('/').filter(function (s) { return s !== '' && s !== 'index'; });
      if ('/' + parts.join('/') === want) {
        hit = 'src/pages/' + rel;
        return;
      }
    }
  })(root);
  return hit;
}

const shadow = ownerAnswers(want);
if (shadow) FAIL('hidden');

fs.mkdirSync(path.dirname(entryFull), { recursive: true });
fs.writeFileSync(entryFull, JSON.stringify(doc, null, 2) + '\n');

// The menu lives in the site settings, never in a hardcoded header: adding the
// page is one entry in site.json, and an href already there is left be.
function addMenu(href) {
  if (!addToMenu) return 'off';
  const siteEntry = path.join(dir, 'src', 'content', 'site', 'site.json');
  if (!fs.existsSync(siteEntry)) return 'skipped:no-settings';
  try {
    const settings = JSON.parse(fs.readFileSync(siteEntry, 'utf8'));
    const items = Array.isArray(settings.menu) ? settings.menu : [];
    if (items.some((item) => item && item.href === href)) return 'skipped:exists';
    items.push({ label: title, href: href });
    settings.menu = items;
    fs.writeFileSync(siteEntry, JSON.stringify(settings, null, 2) + '\n');
    return 'added';
  } catch {
    return 'skipped:broken-settings';
  }
}

const st = fs.statSync(entryFull);
console.log(JSON.stringify({
  ok: true,
  kind: 'template',
  file: entryRel,
  entry: route,
  route: want,
  size: st.size,
  updatedAt: st.mtime.toISOString(),
  menu: addMenu(want),
  routeFile,
}));

`

// pagesChromeScript toggles the header and the footer of one pages-collection
// entry: the flags live in the page's own JSON, so a single page can drop the
// chrome the rest of the site keeps. A false flag is removed rather than
// stored, leaving the entry with the keys it had before. An entry that is not
// there answers 'missing' so the studio can refresh its inventory instead of
// writing an orphan file.
const pagesChromeScript = `import fs from 'node:fs';
import path from 'node:path';

const FAIL = (reason) => {
  console.log(JSON.stringify({ ok: false, reason }));
  process.exit(1);
};

let input;
try {
  input = JSON.parse(Buffer.from(process.argv[2] || '', 'base64').toString('utf8'));
} catch {
  FAIL('bad-input');
}
if (!input || typeof input !== 'object') FAIL('bad-input');

const SEG_RE = /^[a-z0-9][a-z0-9_-]*$/;
let entry = typeof input.entry === 'string' ? input.entry.trim() : '';
if (entry.startsWith('/')) entry = entry.slice(1);
entry = entry.replace(/\/+$/, '');
if (!entry || entry.includes('..') || entry.includes('//')) FAIL('bad-route');
for (const s of entry.split('/')) {
  if (!SEG_RE.test(s)) FAIL('bad-route');
}

const dir = process.cwd();
const full = path.join(dir, 'src', 'content', 'pages', entry + '.json');
if (!fs.existsSync(full)) FAIL('missing');
let data;
try {
  data = JSON.parse(fs.readFileSync(full, 'utf8'));
} catch {
  FAIL('bad-entry');
}
if (!data || typeof data !== 'object' || Array.isArray(data)) FAIL('bad-entry');

if (input.hideHeader === true) data.hideHeader = true;
else delete data.hideHeader;
if (input.hideFooter === true) data.hideFooter = true;
else delete data.hideFooter;

fs.writeFileSync(full, JSON.stringify(data, null, 2) + '\n');

const segs = entry.split('/').filter(function (s) { return s !== '' && s !== 'index'; });
const route = entry === 'home' ? '/' : '/' + segs.join('/');
const seo = data.seo && typeof data.seo === 'object' ? data.seo : {};
const st = fs.statSync(full);
console.log(JSON.stringify({
  ok: true,
  file: 'src/content/pages/' + entry + '.json',
  entry,
  route,
  title: String(seo.title || data.title || ''),
  description: String(seo.description || data.description || ''),
  hideHeader: data.hideHeader === true,
  hideFooter: data.hideFooter === true,
  size: st.size,
  updatedAt: st.mtime.toISOString(),
}));

`

// pagesDeleteScript removes one page's own file: a 'pages' collection entry or a
// custom file under src/pages. It re-checks the path exactly the way
// page-source.mjs does, because the script is the last gate before the workspace
// loses a file — and it adds the two refusals the studio's danger zone leans on:
// the page answering the site's root ('home') and the kit's own generated markup
// ('kit'), which the kit would write back on the next apply anyway. Nothing else
// is cleaned up on purpose: the header menu, the footer links and the page's
// picture folder outlive the file, and the owner is told so rather than having
// their settings edited behind the write.
const pagesDeleteScript = `import fs from 'node:fs';
import path from 'node:path';

const FAIL = (reason) => {
  console.log(JSON.stringify({ ok: false, reason }));
  process.exit(1);
};

let input;
try {
  input = JSON.parse(Buffer.from(process.argv[2] || '', 'base64').toString('utf8'));
} catch {
  FAIL('bad-input');
}
if (!input || typeof input !== 'object') FAIL('bad-input');

const KIT_MARK = 'paca:site-kit';
const PAGE_EXTS = ['.astro', '.md', '.mdx', '.html'];

const file = typeof input.file === 'string' ? input.file.trim() : '';
if (!file || file.length > 240 || file.startsWith('/') || file.indexOf('\\') >= 0) FAIL('bad-file');
for (let i = 0; i < file.length; i++) {
  const c = file.charCodeAt(i);
  if (c < 32 || c === 127) FAIL('bad-file');
}
const segs = file.split('/');
for (const s of segs) {
  if (!s || s === '.' || s === '..' || s.charAt(0) === '.') FAIL('bad-file');
}
const last = segs[segs.length - 1];
const dot = last.lastIndexOf('.');
if (dot <= 0) FAIL('bad-file');
const ext = last.slice(dot).toLowerCase();
const ENTRY_DIR = 'src/content/pages/';
const OWNER_DIR = 'src/pages/';
const isEntry = file.indexOf(ENTRY_DIR) === 0;
if (isEntry) {
  if (ext !== '.json') FAIL('bad-file');
} else if (file.indexOf(OWNER_DIR) === 0) {
  if (PAGE_EXTS.indexOf(ext) < 0) FAIL('bad-file');
} else {
  FAIL('bad-file');
}

const root = path.resolve(process.cwd());
const full = path.resolve(root, file);
if (full.indexOf(root + path.sep) !== 0) FAIL('bad-file');

const entryId = isEntry ? file.slice(ENTRY_DIR.length, file.length - 5) : '';
const ownerRel = isEntry ? '' : file.slice(OWNER_DIR.length);

// The root route is answered by the kit's home entry (or the index a hand-made
// workspace uses) and by a top-level index file — and by nothing else: a nested
// index belongs to its own folder and stays deletable.
const isHome = isEntry
  ? (entryId === 'home' || entryId === 'index')
  : (ownerRel.indexOf('/') < 0 && ownerRel.slice(0, ownerRel.length - ext.length).toLowerCase() === 'index');
if (isHome) FAIL('home');

if (!fs.existsSync(full) || fs.statSync(full).isDirectory()) FAIL('missing');

if (!isEntry) {
  let head = '';
  try {
    head = fs.readFileSync(full, 'utf8').slice(0, 400);
  } catch {
    FAIL('missing');
  }
  if (head.indexOf(KIT_MARK) >= 0) FAIL('kit');
}

fs.unlinkSync(full);

// The route the workspace stopped answering, spelled the way pages.mjs reports
// it: an index segment collapses into its folder, a dynamic one keeps the studio's
// own notation.
function routeFrom(parts) {
  const mapped = parts
    .filter((s) => s !== '' && s !== 'index')
    .map((s) => {
      if (/^\[\.\.\..+\]$/.test(s)) return '*';
      if (/^\[.+\]$/.test(s)) return ':' + s.slice(1, -1);
      return s;
    });
  return '/' + mapped.join('/');
}
const kind = isEntry ? 'template' : 'custom';
let route = isEntry ? routeFrom(entryId.split('/')) : routeFrom(ownerRel.slice(0, ownerRel.length - ext.length).split('/'));
if (route !== '/' && route.endsWith('/')) route = route.slice(0, -1);
console.log(JSON.stringify({ ok: true, file, kind, route }));

`

// pageSourceScript reads and writes one page's own file text for the studio's
// code view: a template page's 'pages' collection entry (a JSON document) or a
// custom page's markup under src/pages. The path arrives as the inventory
// reported it and is re-validated here — project-relative, forward slashes, no
// traversal or dotfiles, only the two known shapes and their extensions. The
// kit's own generated files answer 'kit' rather than being handed out or
// overwritten: the kit re-applies them from its templates. A write decodes the
// new text from the staging file one tar upload landed, refuses an empty body,
// a byte count past the cap and a broken entry document ('bad-json'), and
// reports the file's fresh size and timestamp.
const pageSourceScript = `import fs from 'node:fs';
import path from 'node:path';

const FAIL = (reason) => {
  console.log(JSON.stringify({ ok: false, reason }));
  process.exit(1);
};

let input;
try {
  input = JSON.parse(Buffer.from(process.argv[2] || '', 'base64').toString('utf8'));
} catch {
  FAIL('bad-input');
}
if (!input || typeof input !== 'object') FAIL('bad-input');

const KIT_MARK = 'paca:site-kit';
const PAGE_EXTS = ['.astro', '.md', '.mdx', '.html'];
const MAX_BYTES = 256 * 1024;

const file = typeof input.file === 'string' ? input.file.trim() : '';
if (!file || file.length > 240 || file.startsWith('/') || file.indexOf('\\') >= 0) FAIL('bad-file');
for (let i = 0; i < file.length; i++) {
  const c = file.charCodeAt(i);
  if (c < 32 || c === 127) FAIL('bad-file');
}
const segs = file.split('/');
for (const s of segs) {
  if (!s || s === '.' || s === '..' || s.charAt(0) === '.') FAIL('bad-file');
}
const last = segs[segs.length - 1];
const dot = last.lastIndexOf('.');
if (dot <= 0) FAIL('bad-file');
const ext = last.slice(dot).toLowerCase();
const isEntry = file.indexOf('src/content/pages/') === 0;
if (isEntry) {
  if (ext !== '.json') FAIL('bad-file');
} else if (file.indexOf('src/pages/') === 0) {
  if (PAGE_EXTS.indexOf(ext) < 0) FAIL('bad-file');
} else {
  FAIL('bad-file');
}

const root = path.resolve(process.cwd());
const full = path.resolve(root, file);
if (full.indexOf(root + path.sep) !== 0) FAIL('bad-file');
const kind = isEntry ? 'template' : 'custom';
const op = input.op === 'write' ? 'write' : 'read';

if (!fs.existsSync(full) || fs.statSync(full).isDirectory()) FAIL('missing');

if (op === 'read') {
  let text = '';
  try {
    text = fs.readFileSync(full, 'utf8');
  } catch {
    FAIL('missing');
  }
  if (!isEntry && text.slice(0, 400).indexOf(KIT_MARK) >= 0) FAIL('kit');
  if (Buffer.byteLength(text, 'utf8') > MAX_BYTES) FAIL('too-large');
  const st = fs.statSync(full);
  console.log(JSON.stringify({
    ok: true,
    op: 'read',
    file,
    content: text,
    kind,
    size: st.size,
    updatedAt: st.mtime.toISOString(),
  }));
  process.exit(0);
}

let old = '';
try {
  old = fs.readFileSync(full, 'utf8');
} catch {
  FAIL('missing');
}
if (!isEntry && old.slice(0, 400).indexOf(KIT_MARK) >= 0) FAIL('kit');

const staging = '/tmp/paca-page-source.b64';
let raw = '';
try {
  raw = Buffer.from(fs.readFileSync(staging, 'utf8').trim(), 'base64').toString('utf8');
  try { fs.unlinkSync(staging); } catch {}
} catch {
  FAIL('staging-missing');
}
if (!raw.trim()) FAIL('bad-source');
if (Buffer.byteLength(raw, 'utf8') > MAX_BYTES) FAIL('too-large');
if (isEntry) {
  let parsed = null;
  try {
    parsed = JSON.parse(raw);
  } catch {
    FAIL('bad-json');
  }
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) FAIL('bad-json');
} else if (raw.slice(0, 400).indexOf(KIT_MARK) >= 0) {
  FAIL('kit');
}

fs.writeFileSync(full, raw);
const st = fs.statSync(full);
console.log(JSON.stringify({
  ok: true,
  op: 'write',
  file,
  kind,
  size: st.size,
  updatedAt: st.mtime.toISOString(),
}));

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
		"brand.mjs":          brandScript,
		"kit.mjs":            kitScript,
		"render.mjs":         renderScript,
		"import-html.mjs":    importHtmlScript,
		"images-list.mjs":    imagesListScript,
		"images-write.mjs":   imagesWriteScript,
		"images-meta.mjs":    imagesMetaScript,
		"images-delete.mjs":  imagesDeleteScript,
		"images-content.mjs": imagesContentScript,
		"pages.mjs":          pagesScript,
		"pages-write.mjs":    pagesWriteScript,
		"pages-chrome.mjs":   pagesChromeScript,
		"pages-delete.mjs":   pagesDeleteScript,
		"page-source.mjs":    pageSourceScript,
	}
}
