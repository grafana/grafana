// Input-hash cache for the declaration output of tsc-emit.mjs. The key covers everything that can change the emitted
// declarations: the tsconfig the plugin wrote (without its output paths), the tsconfigs it extends, the TypeScript
// version, the lockfile (installed packages) and the content of every file the plugin listed in `files`.
import { createHash } from 'node:crypto';
import fs from 'node:fs';
import { createRequire } from 'node:module';
import path from 'node:path';

// Bump when the way the key or the entry layout is built changes.
const KEY_VERSION = 1;
export const MAX_ENTRIES = 3;
const LOCKFILES = ['pnpm-lock.yaml', 'yarn.lock', 'package-lock.json'];
const KEY_PATTERN = /^[0-9a-f]{32}$/;

const sha256 = (data: string | Buffer) => createHash('sha256').update(data);

interface TsConfig {
  extends?: string | string[];
  files?: string[];
  compilerOptions?: Record<string, unknown>;
}

// tsconfig files allow comments and trailing commas.
function parseJsonc(text: string): TsConfig {
  const plain = text
    .replace(/("(?:\\.|[^"\\])*")|\/\/[^\n]*|\/\*[\s\S]*?\*\//g, (_, str) => str ?? '')
    .replace(/,(\s*[}\]])/g, '$1');
  return JSON.parse(plain);
}

function readJsonc(file: string): TsConfig {
  return parseJsonc(fs.readFileSync(file, 'utf8'));
}

function sortKeys(value: unknown): unknown {
  if (Array.isArray(value)) {
    return value.map(sortKeys);
  }
  if (value && typeof value === 'object') {
    return Object.fromEntries(
      Object.entries(value)
        .sort(([a], [b]) => (a < b ? -1 : 1))
        .map(([k, v]) => [k, sortKeys(v)])
    );
  }
  return value;
}

// The tsconfig files reachable through `extends`, nearest first.
export function extendsChain(tsconfigPath: string, seen = new Set<string>()): string[] {
  const file = path.resolve(tsconfigPath);
  if (seen.has(file)) {
    return [];
  }
  seen.add(file);
  const config = readJsonc(file);
  const parents = [config.extends ?? []].flat();
  const found = [file];
  for (const parent of parents) {
    let resolved: string | undefined;
    if (parent.startsWith('.') || path.isAbsolute(parent)) {
      const candidate = path.resolve(path.dirname(file), parent);
      resolved = fs.existsSync(candidate) ? candidate : `${candidate}.json`;
    } else {
      try {
        resolved = createRequire(file).resolve(parent);
      } catch {
        // A package that cannot be resolved is covered by the lockfile hash.
      }
    }
    if (resolved && fs.existsSync(resolved)) {
      found.push(...extendsChain(resolved, seen));
    }
  }
  return found;
}

async function hashFiles(files: string[], root: string): Promise<string> {
  const hashes = new Array<string>(files.length);
  let next = 0;
  const worker = async () => {
    while (next < files.length) {
      const i = next++;
      try {
        hashes[i] = sha256(await fs.promises.readFile(files[i])).digest('hex');
      } catch {
        hashes[i] = 'missing';
      }
    }
  };
  await Promise.all(Array.from({ length: 64 }, worker));
  const total = sha256('');
  files.forEach((file, i) => total.update(`${path.relative(root, file)}\0${hashes[i]}\n`));
  return total.digest('hex');
}

export function findLockfiles(...startDirs: string[]): string[] {
  const found = new Set<string>();
  for (const start of startDirs) {
    for (let dir = path.resolve(start); ; dir = path.dirname(dir)) {
      const lockfile = LOCKFILES.map((name) => path.join(dir, name)).find((candidate) => fs.existsSync(candidate));
      if (lockfile) {
        found.add(lockfile);
        break;
      }
      if (dir === path.dirname(dir)) {
        break;
      }
    }
  }
  return [...found];
}

export interface KeyInput {
  tsconfigPath: string;
  tscVersion: string;
  lockfiles?: string[];
}

export async function computeKey({ tsconfigPath, tscVersion, lockfiles = [] }: KeyInput): Promise<string> {
  const config = readJsonc(tsconfigPath);
  const { files = [], compilerOptions = {}, ...rest } = config;
  // Output locations change between runs and do not affect the content of the declarations.
  const { outDir, declarationDir, tsBuildInfoFile, ...options } = compilerOptions;
  const root = typeof options.rootDir === 'string' ? options.rootDir : path.dirname(tsconfigPath);

  const sources = [...new Set(files.map((file) => path.resolve(path.dirname(tsconfigPath), file)))].sort();
  const configs = extendsChain(tsconfigPath);
  // The first entry is the temporary tsconfig itself, which is hashed through `own` below.
  const [sourceHash, configHash, lockHash] = await Promise.all([
    hashFiles(sources, root),
    hashFiles(configs.slice(1), root),
    hashFiles(lockfiles, root),
  ]);
  const own = JSON.stringify(sortKeys({ ...rest, compilerOptions: options, extends: undefined }));

  return sha256(JSON.stringify([KEY_VERSION, tscVersion, own, sourceHash, configHash, lockHash]))
    .digest('hex')
    .slice(0, 32);
}

export interface CacheMeta {
  files: number;
  bytes: number;
  codes: Record<string, number>;
  diagnostics: string;
}

export function measure(dir: string): { files: number; bytes: number } {
  let files = 0;
  let bytes = 0;
  for (const entry of fs.readdirSync(dir, { recursive: true, withFileTypes: true })) {
    if (entry.isFile()) {
      files++;
      bytes += fs.statSync(path.join(entry.parentPath, entry.name)).size;
    }
  }
  return { files, bytes };
}

const entries = (cacheDir: string) =>
  fs.existsSync(cacheDir) ? fs.readdirSync(cacheDir).filter((name) => KEY_PATTERN.test(name)) : [];

// Copies a cached entry into `outDir`. Returns undefined for a missing, partial, or damaged entry (which is removed).
export function restore(cacheDir: string, key: string, outDir: string): CacheMeta | undefined {
  const entry = path.join(cacheDir, key);
  if (!fs.existsSync(entry)) {
    return undefined;
  }
  try {
    const meta: CacheMeta = JSON.parse(fs.readFileSync(path.join(entry, 'meta.json'), 'utf8'));
    fs.rmSync(outDir, { recursive: true, force: true });
    fs.cpSync(path.join(entry, 'out'), outDir, { recursive: true });
    const copied = measure(outDir);
    if (meta.files <= 0 || copied.files !== meta.files || copied.bytes !== meta.bytes) {
      throw new Error('cache entry does not match its metadata');
    }
    const now = new Date();
    fs.utimesSync(entry, now, now);
    return meta;
  } catch {
    fs.rmSync(entry, { recursive: true, force: true });
    fs.rmSync(outDir, { recursive: true, force: true });
    return undefined;
  }
}

// Stores `outDir` under `key` through a temporary directory and a rename, then keeps the newest MAX_ENTRIES.
export function store(cacheDir: string, key: string, outDir: string, info: Omit<CacheMeta, 'files' | 'bytes'>) {
  fs.mkdirSync(cacheDir, { recursive: true });
  const tmp = path.join(cacheDir, `.tmp-${process.pid}-${key}`);
  try {
    fs.rmSync(tmp, { recursive: true, force: true });
    fs.cpSync(outDir, path.join(tmp, 'out'), { recursive: true });
    const meta: CacheMeta = { ...measure(path.join(tmp, 'out')), ...info };
    if (meta.files === 0) {
      return;
    }
    fs.writeFileSync(path.join(tmp, 'meta.json'), JSON.stringify(meta));
    fs.rmSync(path.join(cacheDir, key), { recursive: true, force: true });
    fs.renameSync(tmp, path.join(cacheDir, key));
  } finally {
    fs.rmSync(tmp, { recursive: true, force: true });
  }
  const byAge = entries(cacheDir)
    .map((name) => ({ name, time: fs.statSync(path.join(cacheDir, name)).mtimeMs }))
    .sort((a, b) => b.time - a.time);
  for (const { name } of byAge.slice(MAX_ENTRIES)) {
    fs.rmSync(path.join(cacheDir, name), { recursive: true, force: true });
  }
}
