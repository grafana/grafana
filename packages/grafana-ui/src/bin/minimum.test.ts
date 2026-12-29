import { readFileSync } from 'node:fs';
import { join } from 'node:path';

import { run, type RunOptions, USAGE } from './minimum';

const REGISTRY = 'https://registry.example.com/npm/';
const GRAFANA_VERSIONS_URL = 'https://grafana.com/api/grafana/versions';
const CHANGELOG_URL = 'https://cdn.jsdelivr.net/npm/@grafana/ui@';
const GITHUB_RAW_URL = 'https://raw.githubusercontent.com/grafana/grafana/';

type Manifest = { dependencies?: Record<string, unknown>; peerDependencies?: Record<string, unknown> };

interface FakeServices {
  // grafana.com releases: version → whether it is a stable release.
  releases?: Record<string, boolean> | unknown;
  runtime?: Record<string, Manifest>;
  ui?: string[];
  changelogs?: Record<string, string>;
  // Release tag → the @grafana/ui version in packages/grafana-ui/package.json at that tag.
  tags?: Record<string, string>;
}

const dependsOn = (range: unknown): Manifest => ({ dependencies: { '@grafana/ui': range } });

// Out of order on purpose.
const releases: Record<string, boolean> = {
  '14.1.0': true,
  '13.4.5': true,
  '14.3.0': false,
  '13.3.0': true,
  '14.2.0-49682211801': false,
  '14.2.0': true,
  '13.0.1+security-01': true,
  '14.0.0': true,
  '13.4.0': true,
};

const runtime: Record<string, Manifest> = {
  '14.2.0': { peerDependencies: { '@grafana/ui': '^100.2.1' } },
  '14.1.0': dependsOn('^100.2.0'),
  '14.0.0': dependsOn('^100.0.0'),
  // A patch on the older line receives @grafana/ui 100.2.0 before 14.0.0 does.
  '13.4.5': dependsOn('^100.2.0'),
  '14.3.0': dependsOn('^100.3.0'),
  '13.4.0': dependsOn('13.4.0'),
};

const ui = ['100.0.0', '100.2.0', '100.3.0', '100.4.0'];

const changelogs: Record<string, string> = {
  '100.3.0': '## 100.3.0 (2027-03-02)\n\n### 🚀 Features\n\n## 100.2.0 (2027-01-20)\n',
};

function json(body: unknown) {
  return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } });
}

function createFetch(services: FakeServices = {}) {
  const fake = { releases, runtime, ui, changelogs, tags: {} as Record<string, string>, ...services };
  return jest.fn(async (input: string | URL | Request, _init?: RequestInit) => {
    const url = String(input);
    if (url === GRAFANA_VERSIONS_URL) {
      const items = Object.entries(fake.releases as Record<string, boolean>).map(([version, stable]) => ({
        version,
        channels: { stable, preview: !stable, beta: false, nightly: false },
      }));
      return json(Array.isArray(fake.releases) ? fake.releases : { items });
    }
    const runtimeVersion = url.startsWith(`${REGISTRY}@grafana%2fruntime/`) && url.split('/').pop()!;
    if (runtimeVersion && runtimeVersion in fake.runtime) {
      return json(fake.runtime[runtimeVersion]);
    }
    const uiVersion = url.startsWith(`${REGISTRY}@grafana%2fui/`) && url.split('/').pop()!;
    if (uiVersion && fake.ui.includes(uiVersion)) {
      return json({ name: '@grafana/ui', version: uiVersion });
    }
    const changelogVersion = url.startsWith(CHANGELOG_URL) && url.slice(CHANGELOG_URL.length).split('/')[0];
    if (changelogVersion && changelogVersion in fake.changelogs) {
      return new Response(fake.changelogs[changelogVersion], { status: 200 });
    }
    const tag = url.startsWith(GITHUB_RAW_URL) && url.slice(GITHUB_RAW_URL.length).split('/')[0];
    if (tag && tag in fake.tags) {
      return new Response(JSON.stringify({ name: '@grafana/ui', version: fake.tags[tag] }), { status: 200 });
    }
    return new Response('', { status: 404 });
  });
}

function runMinimum(args: string[], fetchImpl: typeof fetch = createFetch(), options: Partial<RunOptions> = {}) {
  return run(args, { ownVersion: '100.2.0', registry: REGISTRY, fetch: fetchImpl, ...options });
}

describe('grafana-ui minimum', () => {
  it('returns the release from which every later release includes the version, skipping an earlier patch', async () => {
    const output = await runMinimum(['minimum', '100.2.0']);

    expect(output).toEqual({
      exitCode: 0,
      stdout:
        'Grafana 14.1.0 and every later release include @grafana/ui 100.2.0 or newer.\n' +
        'Set "grafanaDependency": ">=14.1.0-0" in your plugin\'s plugin.json.\n' +
        'The -0 also allows Grafana Cloud builds of 14.1.0, some of which may predate @grafana/ui 100.2.0, ' +
        'so check for newer @grafana/ui features at runtime.',
      stderr: '',
    });
  });

  it('checks the version of the package itself when no version is given', async () => {
    const output = await runMinimum(['minimum', '--json']);

    expect(JSON.parse(output.stdout)).toEqual({
      uiVersion: '100.2.0',
      minimumGrafanaVersion: '14.1.0',
      grafanaDependency: '>=14.1.0-0',
      cloudOnly: false,
      includedIn: [],
      publishedAt: null,
      registry: REGISTRY,
    });
  });

  it('reads @grafana/runtime only for stable releases after 13.4.0, with a timeout on every request', async () => {
    const fetchImpl = createFetch();

    await runMinimum(['minimum', '100.2.0'], fetchImpl);

    const urls = fetchImpl.mock.calls.map(([url]) => String(url));
    expect(urls.filter((url) => url.includes('@grafana%2fruntime')).sort()).toEqual([
      `${REGISTRY}@grafana%2fruntime/13.4.5`,
      `${REGISTRY}@grafana%2fruntime/14.0.0`,
      `${REGISTRY}@grafana%2fruntime/14.1.0`,
      `${REGISTRY}@grafana%2fruntime/14.2.0`,
    ]);
    expect(urls.filter((url) => !url.includes('@grafana%2fruntime'))).toEqual([
      `${REGISTRY}@grafana%2fui/100.2.0`,
      GRAFANA_VERSIONS_URL,
    ]);
    expect(fetchImpl.mock.calls.every(([, init]) => init?.signal instanceof AbortSignal)).toBe(true);
  });

  it('continues the walk past a batch of releases', async () => {
    const manyReleases = Object.fromEntries([...Array(10).keys()].map((minor) => [`14.${minor}.0`, true]));
    const manyRuntimes = Object.fromEntries(
      Object.keys(manyReleases).map((version) => [version, dependsOn('^100.2.0')])
    );

    const output = await runMinimum(
      ['minimum', '100.2.0', '--json'],
      createFetch({
        releases: { ...manyReleases, '13.4.5': true },
        runtime: { ...manyRuntimes, '13.4.5': dependsOn('^100.0.0') },
      })
    );

    expect(JSON.parse(output.stdout).minimumGrafanaVersion).toBe('14.0.0');
  });

  it('stops at the first older release even when a release in a later batch has the version', async () => {
    const manyReleases = Object.fromEntries([...Array(10).keys()].map((minor) => [`14.${minor}.0`, true]));
    const manyRuntimes = Object.fromEntries(
      Object.keys(manyReleases).map((version) => [version, dependsOn('^100.2.0')])
    );

    const output = await runMinimum(
      ['minimum', '100.2.0', '--json'],
      createFetch({
        releases: { ...manyReleases, '13.4.5': true },
        runtime: { ...manyRuntimes, '14.7.0': dependsOn('^100.0.0'), '13.4.5': dependsOn('^100.2.0') },
      })
    );

    expect(JSON.parse(output.stdout).minimumGrafanaVersion).toBe('14.8.0');
  });

  it('reports the releases that include the version, and exits 3, when a newer release lacks it', async () => {
    const fetchImpl = createFetch({
      releases: { '14.0.0': true, '13.4.5': true, '13.4.6': true },
      runtime: { '14.0.0': dependsOn('^100.0.0'), '13.4.6': dependsOn('^100.2.0'), '13.4.5': dependsOn('^100.2.0') },
    });

    const output = await runMinimum(['minimum', '100.2.0'], fetchImpl);
    const json = await runMinimum(['minimum', '100.2.0', '--json'], fetchImpl);

    expect(output).toEqual({
      exitCode: 3,
      stdout:
        "Grafana 13.4.6, 13.4.5 include @grafana/ui 100.2.0 or newer, but a later release doesn't.\n" +
        'No "grafanaDependency": ">=" range is safe for this version yet.',
      stderr: '',
    });
    expect(JSON.parse(json.stdout)).toMatchObject({
      minimumGrafanaVersion: null,
      grafanaDependency: null,
      cloudOnly: false,
      includedIn: ['13.4.6', '13.4.5'],
    });
    expect(json.exitCode).toBe(3);
  });

  it('ignores a release it cannot read when the walk stops before reaching it', async () => {
    const fetchImpl = createFetch({ runtime: { ...runtime, '13.4.5': dependsOn('workspace:^') } });

    const output = await runMinimum(['minimum', '100.2.0', '--json'], fetchImpl);

    expect(JSON.parse(output.stdout).minimumGrafanaVersion).toBe('14.1.0');
  });

  it('reads the @grafana/ui version from the release tag when @grafana/runtime was not published', async () => {
    const { '14.2.0': _, ...withoutLatest } = runtime;
    const fetchImpl = createFetch({ runtime: withoutLatest, tags: { 'v14.2.0': '100.2.1' } });

    const output = await runMinimum(['minimum', '100.2.0', '--json'], fetchImpl);

    expect(JSON.parse(output.stdout).minimumGrafanaVersion).toBe('14.1.0');
    expect(fetchImpl).toHaveBeenCalledWith(
      `${GITHUB_RAW_URL}v14.2.0/packages/grafana-ui/package.json`,
      expect.anything()
    );
  });

  it.each(['13.4.0', 'v13.3.0', '9.5.0'])(
    'returns the same Grafana version for %s, from before independent releases, without network requests',
    async (version) => {
      const fetchImpl = createFetch();

      const output = await runMinimum(['minimum', version, '--json'], fetchImpl);

      const plainVersion = version.replace(/^v/, '');
      expect(JSON.parse(output.stdout)).toMatchObject({
        minimumGrafanaVersion: plainVersion,
        grafanaDependency: `>=${plainVersion}-0`,
      });
      expect(output.exitCode).toBe(0);
      expect(fetchImpl).not.toHaveBeenCalled();
    }
  );

  it('reports Grafana Cloud only with the CHANGELOG date and exits 2 when only a preview release includes the version', async () => {
    const output = await runMinimum(['minimum', '100.3.0']);

    expect(output).toEqual({
      exitCode: 2,
      stdout:
        'Grafana Cloud only: there is no Grafana version yet from which every later release includes @grafana/ui 100.3.0. ' +
        'Its changelog is dated 2027-03-02; Grafana Cloud builds made after it was published include it.',
      stderr: '',
    });
  });

  it.each([
    { name: 'a minor version', version: '100.4.0', changelog: '## 100.4.0 (2027-04-01)\n\n## 100.3.0 (2027-03-02)\n' },
    { name: 'a major version', version: '101.0.0', changelog: '# 101.0.0 (2027-05-04)\n\n## 100.4.0 (2027-04-01)\n' },
  ])(
    'reads the date of its own version, $name, from its own CHANGELOG without downloading one',
    async ({ version, changelog }) => {
      const fetchImpl = createFetch({ ui: [...ui, '101.0.0'] });

      const output = await runMinimum(['minimum', '--json'], fetchImpl, {
        ownVersion: version,
        ownChangelog: changelog,
      });

      expect(JSON.parse(output.stdout)).toMatchObject({
        uiVersion: version,
        grafanaDependency: null,
        cloudOnly: true,
        publishedAt: changelog.slice(changelog.indexOf('(') + 1, changelog.indexOf(')')),
      });
      expect(fetchImpl.mock.calls.map(([url]) => String(url)).some((url) => url.startsWith(CHANGELOG_URL))).toBe(false);
    }
  );

  it('leaves out the date when the CHANGELOG cannot be found', async () => {
    const output = await runMinimum(['minimum', '100.4.0']);

    expect(output).toEqual({
      exitCode: 2,
      stdout:
        'Grafana Cloud only: there is no Grafana version yet from which every later release includes @grafana/ui 100.4.0.',
      stderr: '',
    });
  });

  it.each([
    { name: '--registry <url>', args: ['minimum', '100.2.0', '--registry', 'https://registry.example.com/npm'] },
    { name: '--registry=<url>', args: ['minimum', '100.2.0', `--registry=${REGISTRY}`] },
  ])('uses the registry from $name over the npm configuration', async ({ args }) => {
    const output = await runMinimum(args, createFetch(), { registry: 'https://configured.example.com/' });

    expect(output.exitCode).toBe(0);
    expect(output.stdout).toContain('Grafana 14.1.0 and every later release');
  });

  it.each([
    { name: 'has no @grafana/ui dependency', manifest: {} },
    { name: 'depends on a range that cannot be read', manifest: dependsOn('workspace:^') },
    { name: 'has a dependency that is not a string', manifest: dependsOn(100) },
  ])('exits 1 instead of guessing when a newer release $name', async ({ manifest }) => {
    const fetchImpl = createFetch({ runtime: { ...runtime, '14.2.0': manifest } });

    const output = await runMinimum(['minimum', '100.2.0'], fetchImpl);

    expect(output).toEqual({
      exitCode: 1,
      stdout: '',
      stderr: `Could not tell which @grafana/ui version Grafana 14.2.0 includes from ${REGISTRY}`,
    });
  });

  it('exits 1 when neither the registry nor the release tag has the @grafana/ui version of a release', async () => {
    const { '14.2.0': _, ...withoutLatest } = runtime;

    const output = await runMinimum(['minimum', '100.2.0'], createFetch({ runtime: withoutLatest }));

    expect(output.stderr).toBe(
      'Could not tell which @grafana/ui version Grafana 14.2.0 includes: @grafana/runtime 14.2.0 is not on ' +
        `${REGISTRY}, and the v14.2.0 tag on GitHub has no @grafana/ui version`
    );
    expect(output.exitCode).toBe(1);
  });

  it('exits 1 when grafana.com does not return a list of releases', async () => {
    const output = await runMinimum(['minimum', '100.2.0'], createFetch({ releases: [] }));

    expect(output.stderr).toBe(`Could not read ${GRAFANA_VERSIONS_URL}: it has no list of Grafana releases`);
    expect(output.exitCode).toBe(1);
  });

  it('exits 1 when the version is not published', async () => {
    const output = await runMinimum(['minimum', '100.9.0']);

    expect(output).toEqual({ exitCode: 1, stdout: '', stderr: `@grafana/ui 100.9.0 is not published on ${REGISTRY}` });
  });

  it('prints errors as JSON on stdout with --json', async () => {
    const output = await runMinimum(['minimum', '100.9.0', '--json']);

    expect(JSON.parse(output.stdout)).toEqual({ error: `@grafana/ui 100.9.0 is not published on ${REGISTRY}` });
    expect(output).toMatchObject({ exitCode: 1, stderr: '' });
  });

  it.each([
    { name: 'a prerelease', version: '100.3.0-12345' },
    { name: 'a version with a leading zero', version: '012.4.17' },
  ])('exits 1 without network requests for $name', async ({ version }) => {
    const fetchImpl = createFetch();

    const output = await runMinimum(['minimum', version], fetchImpl);

    expect(output.stderr).toBe(`"${version}" is not a stable @grafana/ui version. Use a version such as 100.0.0.`);
    expect(output.exitCode).toBe(1);
    expect(fetchImpl).not.toHaveBeenCalled();
  });

  it('names the URL and the cause when a service cannot be reached', async () => {
    const fetchImpl = jest
      .fn()
      .mockRejectedValue(
        new TypeError('fetch failed', { cause: new Error('getaddrinfo ENOTFOUND registry.example.com') })
      );

    const output = await runMinimum(['minimum', '100.2.0'], fetchImpl);

    expect(output.stderr).toBe(
      `Could not read ${REGISTRY}@grafana%2fui/100.2.0: getaddrinfo ENOTFOUND registry.example.com`
    );
    expect(output.exitCode).toBe(1);
  });

  it.each([
    { name: 'an HTTP error', response: () => new Response('', { status: 503 }), problem: 'HTTP 503' },
    {
      name: 'a page that is not JSON',
      response: () => new Response('<html>Sign in</html>', { status: 200 }),
      problem: 'the response is not JSON',
    },
  ])('names the URL when a service returns $name', async ({ response, problem }) => {
    const output = await runMinimum(
      ['minimum', '100.2.0'],
      jest.fn(async (_input: string | URL | Request) => response())
    );

    expect(output.stderr).toBe(`Could not read ${REGISTRY}@grafana%2fui/100.2.0: ${problem}`);
    expect(output.exitCode).toBe(1);
  });

  it('names the URL when a request gets no response within 15 seconds', async () => {
    jest.useFakeTimers();
    const fetchImpl = jest.fn(
      (_input: string | URL | Request, init?: RequestInit) =>
        new Promise<Response>((_, reject) =>
          init?.signal?.addEventListener('abort', () => reject(new Error('aborted')))
        )
    );

    const pending = runMinimum(['minimum', '100.2.0'], fetchImpl);
    await jest.advanceTimersByTimeAsync(15_000);
    const output = await pending;
    jest.useRealTimers();

    expect(output.stderr).toBe(`Could not read ${REGISTRY}@grafana%2fui/100.2.0: no response within 15 seconds`);
  });

  it('exits 1 with a clear message when Node.js has no fetch', async () => {
    const originalFetch = globalThis.fetch;
    Object.defineProperty(globalThis, 'fetch', { value: undefined, configurable: true, writable: true });

    const output = await run(['minimum', '100.2.0'], { ownVersion: '100.2.0' }).finally(() => {
      Object.defineProperty(globalThis, 'fetch', { value: originalFetch, configurable: true, writable: true });
    });

    expect(output).toEqual({ exitCode: 1, stdout: '', stderr: 'This command needs Node.js 18 or later.' });
  });

  it('does not take a following option as the --registry URL', async () => {
    const output = await runMinimum(['minimum', '--registry', '--json']);

    expect(JSON.parse(output.stdout)).toEqual({ error: 'The --registry option needs a URL' });
    expect(output.exitCode).toBe(1);
  });

  it('prints a usage problem as JSON on stdout with --json', async () => {
    const output = await runMinimum(['minimum', '--yaml', '--json']);

    expect(output).toEqual({
      exitCode: 1,
      stdout: JSON.stringify({ error: 'Unknown option: --yaml' }, null, 2),
      stderr: '',
    });
  });

  it('accepts -- before the command', async () => {
    const output = await runMinimum(['--', 'minimum', '100.2.0']);

    expect(output.exitCode).toBe(0);
  });

  it.each([['-h'], ['--help']])('prints the usage and exits 0 for %s', async (flag) => {
    expect(await runMinimum([flag])).toEqual({ exitCode: 0, stdout: USAGE, stderr: '' });
  });

  it.each([
    { name: 'an unknown command', args: ['maximum'], problem: 'Unknown command: maximum' },
    { name: 'an unknown option', args: ['minimum', '--yaml'], problem: 'Unknown option: --yaml' },
    {
      name: 'a second version',
      args: ['minimum', '100.2.0', '100.3.0'],
      problem: 'Unknown command: minimum 100.2.0 100.3.0',
    },
    { name: '--registry without a URL', args: ['minimum', '--registry'], problem: 'The --registry option needs a URL' },
    {
      name: '--registry followed by another option',
      args: ['minimum', '--registry', '--yaml'],
      problem: 'The --registry option needs a URL',
    },
  ])('prints the usage and exits 1 for $name', async ({ args, problem }) => {
    expect(await runMinimum(args)).toEqual({ exitCode: 1, stdout: '', stderr: `${problem}\n\n${USAGE}` });
  });
});

// minimum reads the @grafana/ui version a Grafana release ships from @grafana/runtime's dependency on it.
describe('@grafana/runtime', () => {
  it('depends on the @grafana/ui of the same commit, which pnpm publishes as a caret range from that version', () => {
    const runtimePackage = JSON.parse(readFileSync(join(__dirname, '../../../grafana-runtime/package.json'), 'utf8'));

    expect(runtimePackage.dependencies['@grafana/ui']).toBe('workspace:^');
  });
});
