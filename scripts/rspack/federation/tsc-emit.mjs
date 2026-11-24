// Compiler for the Module Federation DTS plugin (`compilerInstance: 'node <this file>'`).
// The root `typescript` package is the TypeScript 6 shim and has no `tsc` bin, which the plugin looks for by default.
// tsc also exits 1 on declaration-emit errors (TS2883 and similar, mostly in generated RTK Query clients) although it
// still emits the files, and the plugin then writes neither the zip nor the manifest entry. This wrapper reports the
// diagnostics and exits 0 once tsc has run. Set GF_MF_DTS_LOG to a file path to keep the full diagnostics.
// The declarations are cached by a hash of the tsc inputs (see tsc-cache.ts), so an unchanged graph skips tsc.
// GF_MF_DTS_CACHE=0 turns the cache off and GF_MF_DTS_CACHE_DIR moves it.
import { spawnSync } from 'node:child_process';
import fs from 'node:fs';
import { createRequire } from 'node:module';
import path from 'node:path';

import { computeKey, findLockfiles, restore, store } from './tsc-cache.ts';

const args = process.argv.slice(2);
const require = createRequire(import.meta.url);
const tsc = require.resolve('typescript/lib/tsc.js');
const project = args[args.indexOf('--project') + 1];
const ossRoot = path.resolve(import.meta.dirname, '../../..');

let cache;
if (process.env.GF_MF_DTS_CACHE !== '0' && args.includes('--project') && fs.existsSync(project)) {
  try {
    const started = Date.now();
    const outDir = JSON.parse(fs.readFileSync(project, 'utf8')).compilerOptions?.declarationDir;
    if (outDir) {
      const key = await computeKey({
        tsconfigPath: project,
        tscVersion: require('typescript/package.json').version,
        lockfiles: findLockfiles(ossRoot, process.cwd()),
      });
      const dir = process.env.GF_MF_DTS_CACHE_DIR || path.join(ossRoot, 'node_modules/.cache/mf-types');
      cache = { key, dir, outDir };
      const hit = restore(dir, key, outDir);
      if (hit) {
        console.warn(
          `[mf-dts] cache hit ${key} (${hit.files} files, key in ${Date.now() - started} ms), tsc skipped, ` +
            `diagnostics by code: ${JSON.stringify(hit.codes)}`
        );
        if (process.env.GF_MF_DTS_LOG) {
          fs.writeFileSync(process.env.GF_MF_DTS_LOG, hit.diagnostics);
        }
        process.exit(0);
      }
      console.warn(`[mf-dts] cache miss ${key} (key in ${Date.now() - started} ms)`);
      // Only tsc output may end up in the entry.
      fs.rmSync(outDir, { recursive: true, force: true });
    }
  } catch (error) {
    console.warn(`[mf-dts] cache disabled: ${error}`);
    cache = undefined;
  }
}

const result = spawnSync(process.execPath, [tsc, ...args, '--pretty', 'false'], {
  encoding: 'utf8',
  maxBuffer: 1 << 30,
});

const codes = {};
for (const [, code] of (result.stdout ?? '').matchAll(/error (TS\d+)/g)) {
  codes[code] = (codes[code] ?? 0) + 1;
}
console.warn(`[mf-dts] tsc exit ${result.status}, diagnostics by code: ${JSON.stringify(codes)}`);
if (process.env.GF_MF_DTS_LOG) {
  fs.writeFileSync(process.env.GF_MF_DTS_LOG, result.stdout ?? '');
}
// Exit 0 or a non-zero exit with diagnostics means tsc ran to the end. A crash has a signal, an error, or no diagnostics.
const completed = !result.error && !result.signal && (result.status === 0 || Object.keys(codes).length > 0);
if (cache && completed) {
  try {
    store(cache.dir, cache.key, cache.outDir, { codes, diagnostics: result.stdout ?? '' });
  } catch (error) {
    console.warn(`[mf-dts] cache not stored: ${error}`);
  }
}
process.exit(result.error || result.signal ? 1 : 0);
