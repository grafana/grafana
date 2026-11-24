import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';

import { MAX_ENTRIES, computeKey, extendsChain, restore, store } from './tsc-cache.ts';

let dir: string;

beforeEach(() => {
  dir = fs.mkdtempSync(path.join(os.tmpdir(), 'tsc-cache-'));
});

afterEach(() => {
  fs.rmSync(dir, { recursive: true, force: true });
});

const write = (file: string, content: string) => {
  fs.mkdirSync(path.dirname(path.join(dir, file)), { recursive: true });
  fs.writeFileSync(path.join(dir, file), content);
};

// The shape of the tsconfig that the Module Federation plugin writes.
function setup(outDir = path.join(dir, 'out1')) {
  if (!fs.existsSync(path.join(dir, 'src'))) {
    seed();
  }
  write(
    'tmp/tsconfig.json',
    JSON.stringify({
      extends: path.join(dir, 'base.json'),
      compilerOptions: { rootDir: dir, outDir, declarationDir: outDir, tsBuildInfoFile: path.join(dir, 'info') },
      files: [path.join(dir, 'src/a.ts'), path.join(dir, 'src/b.ts')],
    })
  );
  return path.join(dir, 'tmp/tsconfig.json');
}

function seed() {
  write('src/a.ts', 'export const a = 1;');
  write('src/b.ts', 'export const b = 2;');
  write('unrelated.ts', 'export const x = 0;');
  write('lock.yaml', 'lock');
  write('base.json', '{ // comment\n "compilerOptions": { "strict": true, }, }');
}

const key = (tsconfigPath: string, tscVersion = '6.0.2') =>
  computeKey({ tsconfigPath, tscVersion, lockfiles: [path.join(dir, 'lock.yaml')] });

describe('computeKey', () => {
  it('is stable and ignores output locations and unrelated files', async () => {
    const first = await key(setup());
    write('unrelated.ts', 'export const x = 1;');
    expect(await key(setup(path.join(dir, 'other-out')))).toBe(first);
  });

  it('changes with the content of a listed source file', async () => {
    const first = await key(setup());
    write('src/b.ts', 'export const b = 3;');
    expect(await key(setup())).not.toBe(first);
  });

  it('changes with the tsconfig, an extended tsconfig, the TypeScript version, and the lockfile', async () => {
    const tsconfig = setup();
    const first = await key(tsconfig);
    expect(await key(tsconfig, '6.0.3')).not.toBe(first);

    write('lock.yaml', 'new lock');
    expect(await key(tsconfig)).not.toBe(first);

    write('lock.yaml', 'lock');
    write('base.json', '{ "compilerOptions": { "strict": false } }');
    expect(await key(tsconfig)).not.toBe(first);

    const changed = JSON.parse(fs.readFileSync(tsconfig, 'utf8'));
    changed.compilerOptions.jsx = 'react-jsx';
    fs.writeFileSync(tsconfig, JSON.stringify(changed));
    expect(await key(tsconfig)).not.toBe(first);
  });

  it('changes when a listed file disappears', async () => {
    const first = await key(setup());
    fs.rmSync(path.join(dir, 'src/b.ts'));
    expect(await key(setup())).not.toBe(first);
  });

  it('follows the extends chain through comments', () => {
    write('mid.json', '{ "extends": "./base.json" }');
    write('base.json', '{ // comment\n "compilerOptions": { "strict": true, }, }');
    write('top.json', JSON.stringify({ extends: './mid' }));
    expect(extendsChain(path.join(dir, 'top.json')).map((f) => path.basename(f))).toEqual([
      'top.json',
      'mid.json',
      'base.json',
    ]);
  });
});

describe('cache store and restore', () => {
  const k = 'a'.repeat(32);
  const info = { codes: { TS2883: 2 }, diagnostics: 'error TS2883' };

  function declarations() {
    write('emit/x/a.d.ts', 'export declare const a = 1;');
    write('emit/b.d.ts', 'export declare const b = 2;');
    return path.join(dir, 'emit');
  }

  it('restores what was stored into a clean output directory', () => {
    const cacheDir = path.join(dir, 'cache');
    store(cacheDir, k, declarations(), info);
    write('target/stale.d.ts', 'stale');

    const meta = restore(cacheDir, k, path.join(dir, 'target'));

    expect(meta).toMatchObject({ files: 2, codes: { TS2883: 2 } });
    expect(fs.readFileSync(path.join(dir, 'target/x/a.d.ts'), 'utf8')).toBe('export declare const a = 1;');
    expect(fs.existsSync(path.join(dir, 'target/stale.d.ts'))).toBe(false);
    expect(fs.readdirSync(cacheDir)).toEqual([k]);
  });

  it('misses for an unknown key', () => {
    expect(restore(path.join(dir, 'cache'), k, path.join(dir, 'target'))).toBeUndefined();
  });

  it('does not store an empty output', () => {
    fs.mkdirSync(path.join(dir, 'empty'));
    store(path.join(dir, 'cache'), k, path.join(dir, 'empty'), info);
    expect(fs.readdirSync(path.join(dir, 'cache'))).toEqual([]);
  });

  it.each([
    ['a truncated file', (entry: string) => fs.writeFileSync(path.join(entry, 'out/b.d.ts'), 'x')],
    ['a missing file', (entry: string) => fs.rmSync(path.join(entry, 'out/b.d.ts'))],
    ['broken metadata', (entry: string) => fs.writeFileSync(path.join(entry, 'meta.json'), '{ "files": ')],
    ['missing metadata', (entry: string) => fs.rmSync(path.join(entry, 'meta.json'))],
    ['a missing output folder', (entry: string) => fs.rmSync(path.join(entry, 'out'), { recursive: true })],
  ])('ignores and removes an entry with %s', (_name, damage) => {
    const cacheDir = path.join(dir, 'cache');
    store(cacheDir, k, declarations(), info);
    damage(path.join(cacheDir, k));

    expect(restore(cacheDir, k, path.join(dir, 'target'))).toBeUndefined();
    expect(fs.existsSync(path.join(cacheDir, k))).toBe(false);
    expect(fs.existsSync(path.join(dir, 'target'))).toBe(false);
  });

  it('keeps the newest entries and leaves other files in the cache directory alone', () => {
    const cacheDir = path.join(dir, 'cache');
    write('cache/.tsbuildinfo', 'info');
    const keys = ['1', '2', '3', '4'].map((c) => c.repeat(32));
    keys.forEach((name, i) => {
      store(cacheDir, name, declarations(), info);
      const time = new Date(Date.now() - (keys.length - i) * 10000);
      fs.utimesSync(path.join(cacheDir, name), time, time);
    });
    store(cacheDir, 'f'.repeat(32), declarations(), info);

    const left = fs.readdirSync(cacheDir).sort();
    expect(left.filter((name) => name !== '.tsbuildinfo')).toHaveLength(MAX_ENTRIES);
    expect(left).toContain('.tsbuildinfo');
    expect(left).toContain('f'.repeat(32));
    expect(left).not.toContain(keys[0]);
  });
});
