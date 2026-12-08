import { chromium } from '@playwright/test';
import { build } from 'esbuild';
import { createServer } from 'node:http';
import { gzipSync, brotliCompressSync } from 'node:zlib';

const root = new URL('../../../', import.meta.url).pathname;
const runtime = await build({
  absWorkingDir: root,
  entryPoints: ['scripts/echarts/prototype/runtime.js'],
  bundle: true,
  write: false,
  format: 'iife',
  globalName: 'EChartsRuntime',
  platform: 'browser',
  minify: true,
});
const harness = await build({
  absWorkingDir: root,
  entryPoints: ['scripts/echarts/prototype/browser.js'],
  bundle: true,
  write: false,
  format: 'iife',
  platform: 'browser',
});
const bytes = runtime.outputFiles[0].contents;
let requests = 0;
const server = createServer((request, response) => {
  if (request.url === '/runtime.js') {
    requests++;
    response.setHeader('Content-Type', 'text/javascript');
    response.end(bytes);
  } else if (request.url === '/harness.js') {
    response.setHeader('Content-Type', 'text/javascript');
    response.end(harness.outputFiles[0].contents);
  } else {
    response.setHeader('Content-Type', 'text/html');
    response.end('<!doctype html><html><body><script src="/harness.js"></script></body></html>');
  }
});
await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
let browser;
try {
  browser = await chromium.launch({ headless: true });
  const page = await browser.newPage();
  await page.goto(`http://127.0.0.1:${server.address().port}`);
  if (requests !== 0) {
    throw new Error('Runtime fetched before any plugin requested it');
  }
  const results = await page.evaluate(() => window.runPrototype());
  if (requests !== 1) {
    throw new Error(`Expected one runtime fetch, got ${requests}`);
  }
  console.log(
    JSON.stringify(
      {
        results,
        requests,
        bytes: bytes.length,
        gzip: gzipSync(bytes).length,
        brotli: brotliCompressSync(bytes).length,
      },
      null,
      2
    )
  );
} finally {
  await browser?.close();
  server.close();
}
