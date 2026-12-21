#!/usr/bin/env bash
set -euo pipefail

# Run from the repository root after packing. Other independent packages
# can be released without a UI tarball.
shopt -s nullglob
artifacts=(npm-artifacts/grafana-ui-*.tgz)
if (( ${#artifacts[@]} == 0 )); then
  echo 'No @grafana/ui tarball to validate.'
  exit 0
fi
if (( ${#artifacts[@]} != 1 )); then
  echo 'Expected exactly one @grafana/ui tarball.' >&2
  exit 1
fi

fixture=$(mktemp -d)
trap 'rm -rf -- "$fixture"' EXIT

# Keep the consumer outside the workspace so only published peer packages
# can satisfy its imports. Install scripts are unnecessary for this build.
printf '{"name":"grafana-ui-external-consumer","version":"1.0.0","private":true}\n' > "$fixture/package.json"
npm --prefix "$fixture" install --ignore-scripts --no-audit --no-fund \
  --registry https://registry.npmjs.org/ "$PWD/${artifacts[0]}"

node --input-type=module - "$fixture" <<'JS'
import { readFile, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { build } from 'rolldown';

const fixture = process.argv[2];
const manifest = async (name) =>
  JSON.parse(await readFile(join(fixture, 'node_modules', name, 'package.json'), 'utf8'));
const candidate = await manifest('@grafana/ui');
for (const name of [candidate.name, ...Object.keys(candidate.peerDependencies)]) {
  const { version } = await manifest(name);
  console.log(`Consumer resolved ${name}@${version}`);
}

const entry = join(fixture, 'panel.mjs');
await writeFile(entry, `
import { createElement } from 'react';
import { TableNG } from '@grafana/ui/unstable';
export function Panel(props) {
  return createElement(TableNG, props);
}
`);

await build({
  input: entry,
  platform: 'browser',
  // Validate JavaScript imports. Styles are handled separately by plugin builds.
  moduleTypes: { '.css': 'empty' },
  output: { format: 'esm', dir: join(fixture, 'dist'), minify: true },
  onLog(level, log, handler) {
    handler(log.code === 'UNRESOLVED_IMPORT' ? 'error' : level, log);
  },
});
console.log('External @grafana/ui consumer build passed.');
JS
