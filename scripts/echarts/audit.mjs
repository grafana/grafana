import { readFileSync, readdirSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { inflateSync, gzipSync, brotliCompressSync } from 'node:zlib';

const build = resolve(process.argv[2] ?? 'public/build');
function graph(name) {
  const directory = join(build, '.rsdoctor', name);
  const encoded = readdirSync(directory)
    .sort((a, b) => Number(a) - Number(b))
    .map((file) => readFileSync(join(directory, file), 'utf8'))
    .join('');
  return JSON.parse(inflateSync(Buffer.from(encoded, 'base64')));
}
const modules = graph('moduleGraph').modules.filter((module) =>
  /\/node_modules\/(echarts|zrender|@grafana\/echarts-initializer)\//.test(module.path)
);
const ids = new Set(modules.map((module) => module.id));
const chunks = graph('chunkGraph').chunks.filter((chunk) => chunk.modules.some((id) => ids.has(id)));
const initial = chunks.filter((chunk) => chunk.initial);
const assets = [...new Set(chunks.flatMap((chunk) => chunk.assets).filter((asset) => asset.endsWith('.js')))];
const sizes = assets.map((asset) => {
  const bytes = readFileSync(join(build, asset));
  return { asset, minified: bytes.length, gzip: gzipSync(bytes).length, brotli: brotliCompressSync(bytes).length };
});
console.log(
  JSON.stringify(
    {
      initialChunks: initial.map((chunk) => chunk.id),
      assets: sizes,
      totals: sizes.reduce(
        (sum, item) => ({
          minified: sum.minified + item.minified,
          gzip: sum.gzip + item.gzip,
          brotli: sum.brotli + item.brotli,
        }),
        { minified: 0, gzip: 0, brotli: 0 }
      ),
    },
    null,
    2
  )
);
if (initial.length || assets.length !== 1) {
  throw new Error('Expected one lazy ECharts implementation chunk');
}
