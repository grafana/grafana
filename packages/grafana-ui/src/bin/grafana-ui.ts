import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';

import { run } from './minimum';

// The built file is dist/bin/grafana-ui.mjs, so the package root is two directories up, as it is from the source.
const { version } = createRequire(import.meta.url)('../../package.json');

let ownChangelog: string | undefined;
try {
  ownChangelog = readFileSync(new URL('../../CHANGELOG.md', import.meta.url), 'utf8');
} catch {
  ownChangelog = undefined;
}

const output = await run(process.argv.slice(2), {
  ownVersion: version,
  ownChangelog,
  registry: process.env.npm_config_registry,
});
if (output.stdout) {
  process.stdout.write(`${output.stdout}\n`);
}
if (output.stderr) {
  process.stderr.write(`${output.stderr}\n`);
}
process.exitCode = output.exitCode;
