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
//   - The collection config is TypeScript. Node >= 23 strips types on
//     import; older runtimes (the agent-server image ships node 22) fall
//     back to the esbuild binary vite ships. Both paths import the config
//     through the same hook, so a config written for Astro works for the
//     dump unchanged.

// contentScriptsDir is where the scripts land inside the environment.
const contentScriptsDir = "/tmp/paca-site-content"

// contentBootstrapConfig is the collection config written when a starter
// ships none (the plan's minimal-starter risk): a posts collection of
// JSON entries with a small, form-friendly schema. dump.mjs reads it from
// the scripts directory when bootstrapping.
const contentBootstrapConfig = `import { defineCollection, z } from 'astro:content';
import { glob } from 'astro/loaders';

const posts = defineCollection({
  loader: glob({ pattern: '**/*.json', base: './src/content/posts' }),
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
  switch (def.typeName) {
    case 'ZodObject': {
      const shape = typeof def.shape === 'function' ? def.shape() : def.shape;
      const properties = {};
      const required = [];
      for (const key of Object.keys(shape || {})) {
        properties[key] = inspect(shape[key]);
        if (!isOptional(shape[key])) required.push(key);
      }
      return { type: 'object', properties, required };
    }
    case 'ZodString':
      return withDesc({ type: 'string' }, def);
    case 'ZodNumber':
      return withDesc({ type: 'number' }, def);
    case 'ZodBoolean':
      return withDesc({ type: 'boolean' }, def);
    case 'ZodBigInt':
      return withDesc({ type: 'integer' }, def);
    case 'ZodDate':
      return withDesc({ type: 'string', format: 'date' }, def);
    case 'ZodEnum': {
      const values = typeof def.values === 'function' ? def.values() : def.values;
      return withDesc({ type: 'string', enum: values }, def);
    }
    case 'ZodNativeEnum':
      return withDesc({ type: 'string' }, def);
    case 'ZodLiteral':
      return withDesc({ const: def.value }, def);
    case 'ZodArray':
      return withDesc({ type: 'array', items: inspect(def.type) }, def);
    case 'ZodSet':
      return withDesc({ type: 'array', items: inspect(def.valueType) }, def);
    case 'ZodOptional':
    case 'ZodDefault':
    case 'ZodNullable':
    case 'ZodCatch':
    case 'ZodPipe':
      return inspect(def.innerType || def.in || def.out);
    case 'ZodUnion':
    case 'ZodDiscriminatedUnion':
      return withDesc({ anyOf: (def.options || []).map(inspect) }, def);
    case 'ZodRecord':
      return withDesc({ type: 'object', additionalProperties: inspect(def.valueType) }, def);
    case 'ZodTuple':
      return withDesc({ type: 'array', items: { anyOf: (def.items || []).map(inspect) } }, def);
    default:
      break;
  }
  // Zod 4 shape (def.type strings) — defensive fallback for projects on
  // zod v4 where typeName differs.
  if (def.type === 'object') {
    const shape = typeof def.shape === 'function' ? def.shape() : def.shape;
    const properties = {};
    const required = [];
    for (const key of Object.keys(shape || {})) {
      properties[key] = inspect(shape[key]);
      if (!isOptional(shape[key])) required.push(key);
    }
    return withDesc({ type: 'object', properties, required }, def);
  }
  if (def.type === 'string') return withDesc({ type: 'string' }, def);
  if (def.type === 'number') return withDesc({ type: 'number' }, def);
  if (def.type === 'boolean') return withDesc({ type: 'boolean' }, def);
  if (def.type === 'array') return withDesc({ type: 'array', items: inspect(def.itemSchema) }, def);
  return withDesc({}, def);
}

function withDesc(out, def) {
  if (def && def.description) out.description = def.description;
  return out;
}

function isOptional(schema) {
  let cur = schema;
  while (cur && cur._def) {
    const t = cur._def.typeName;
    if (t === 'ZodOptional' || t === 'ZodDefault') return true;
    if (t === 'ZodNullable' || t === 'ZodCatch' || t === 'ZodPipe') {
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
    const major = Number(process.versions.node.split('.')[0]);
    if (major < 23) {
      // Older node: transpile with the esbuild binary vite ships. The
      // outfile sits next to the config so its relative imports resolve.
      const esbuild = path.join(process.cwd(), 'node_modules', '.bin', 'esbuild');
      tmpFile = configPath.slice(0, -3) + '.paca-tmp.mjs';
      execFileSync(esbuild, [configPath, '--format=esm', '--outfile=' + tmpFile], { stdio: 'pipe' });
      importPath = tmpFile;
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

// pacaSaveScript validates incoming data against the collection's real
// Zod schema BEFORE writing, then writes the entry (JSON pretty-printed;
// markdown frontmatter rewritten with the body preserved). A schema
// refusal never touches the workspace (the write comes after validation),
// prints the zod error and exits 2 — the service maps that to
// CONTENT_ENTRY_INVALID.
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
    const major = Number(process.versions.node.split('.')[0]);
    if (major < 23) {
      const esbuild = path.join(process.cwd(), 'node_modules', '.bin', 'esbuild');
      tmpFile = configPath.slice(0, -3) + '.paca-tmp.mjs';
      execFileSync(esbuild, [configPath, '--format=esm', '--outfile=' + tmpFile], { stdio: 'pipe' });
      importPath = tmpFile;
    }
  }
  try {
    const mod = await import(pathToFileURL(importPath).href);
    return (mod && mod.collections) || (mod && mod.default && mod.default.collections) || {};
  } finally {
    if (tmpFile && fs.existsSync(tmpFile)) fs.unlinkSync(tmpFile);
  }
}

function serializeFrontmatter(data) {
  const lines = [];
  for (const key of Object.keys(data)) {
    const value = data[key];
    let out;
    if (value === null || value === undefined) out = '';
    else if (typeof value === 'number' || typeof value === 'boolean') out = String(value);
    else if (Array.isArray(value)) out = '[' + value.join(', ') + ']';
    else {
      const s = String(value);
      out = /[:#\n"\[\]{}&*!|>'"%@]/.test(s) ? JSON.stringify(s) : s;
    }
    lines.push(key + ':' + (out === '' ? '' : ' ' + out));
  }
  return lines.join('\n');
}

const collection = process.argv[2];
const rel = process.argv[3];
const payload = JSON.parse(Buffer.from(process.argv[4], 'base64').toString('utf8'));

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
  fs.writeFileSync(target, JSON.stringify(payload, null, 2) + '\n');
} else if (ext === '.md' || ext === '.mdx') {
  let body = '';
  if (fs.existsSync(target)) {
    const text = fs.readFileSync(target, 'utf8');
    const m = text.match(/^---\r?\n[\s\S]*?\r?\n---\r?\n?/);
    if (m) body = text.slice(m[0].length);
  }
  const fm = '---\n' + serializeFrontmatter(payload) + '\n---\n';
  fs.writeFileSync(target, fm + (body ? '\n' + body : ''));
} else {
  fs.writeFileSync(target, JSON.stringify(payload, null, 2) + '\n');
}
console.log(JSON.stringify({ path: path.relative(process.cwd(), target).split(path.sep).join('/') }));
`

// contentScriptFiles maps every script filename to its contents — the
// base64 writer below iterates it, so adding a script is one entry here.
func contentScriptFiles() map[string]string {
	return map[string]string{
		"hook.mjs":     pacaHookScript,
		"shim.mjs":     pacaShimScript,
		"dump.mjs":     pacaDumpScript,
		"read.mjs":     pacaReadScript,
		"save.mjs":     pacaSaveScript,
		"bootstrap.ts": contentBootstrapConfig,
	}
}
