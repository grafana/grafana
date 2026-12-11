import { spawnSync } from 'node:child_process';
import { createRequire } from 'node:module';

// Exercise the package patched by Grafana in a separate process: the unpatched
// matcher blocks the event loop, so a Jest timer cannot enforce the deadline.
const compatRequire = createRequire(require.resolve('react-router-dom-v5-compat'));
const routerPath = compatRequire.resolve('@remix-run/router');

describe('the Router v6 security backport', () => {
  it('matches a long slash-prefixed path without blocking navigation', () => {
    const result = spawnSync(
      process.execPath,
      [
        '-e',
        `const { matchPath } = require(process.argv[1]);
         const match = matchPath('*', '/'.repeat(50000) + 'x');
         process.stdout.write(JSON.stringify({ base: match.pathnameBase, last: match.params['*'].slice(-1) }));`,
        routerPath,
      ],
      { encoding: 'utf8', timeout: 10000 }
    );

    expect(result.error).toBeUndefined();
    expect(result.status).toBe(0);
    expect(result.stdout).toBe('{"base":"/","last":"x"}');
  });
});
