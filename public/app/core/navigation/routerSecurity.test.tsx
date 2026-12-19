import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { createMemoryHistory } from 'history';
import { spawnSync } from 'node:child_process';
import { createRequire } from 'node:module';
// eslint-disable-next-line no-restricted-imports
import { Router } from 'react-router-dom';
import { CompatRouter, Link, useNavigate } from 'react-router-dom-v5-compat';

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

function NavigateButton({ to }: { to: string }) {
  const navigate = useNavigate();
  return <button onClick={() => navigate(to)}>Navigate</button>;
}

describe.each(['link', 'button'] as const)('the v5/v6 bridge with a %s', (control) => {
  it.each([
    ['/\\example.invalid', '/example.invalid', '', ''],
    ['\\/example.invalid', '/example.invalid', '', ''],
    ['\\\\example.invalid', '/example.invalid', '', ''],
    ['/target?tab=details#section', '/target', '?tab=details', '#section'],
    ['../target', '/target', '', ''],
  ])('keeps navigation to %s inside the application', async (to, pathname, search, hash) => {
    const history = createMemoryHistory({ initialEntries: ['/home'] });
    const user = userEvent.setup();
    render(
      <Router history={history}>
        <CompatRouter>{control === 'link' ? <Link to={to}>Navigate</Link> : <NavigateButton to={to} />}</CompatRouter>
      </Router>
    );

    await user.click(screen.getByRole(control, { name: 'Navigate' }));

    expect(history.location).toMatchObject({ pathname, search, hash });
  });
});
