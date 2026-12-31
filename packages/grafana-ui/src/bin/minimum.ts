const DEFAULT_REGISTRY = 'https://registry.npmjs.org/';
const GRAFANA_VERSIONS_URL = 'https://grafana.com/api/grafana/versions';
const CHANGELOG_CDN_URL = 'https://cdn.jsdelivr.net/npm/@grafana/ui@';
const GITHUB_RAW_URL = 'https://raw.githubusercontent.com/grafana/grafana/';
const REQUEST_TIMEOUT_MS = 15_000;
const CONCURRENT_RELEASES = 8;

// The last Grafana release before @grafana/ui was released independently. Up to it, every @grafana/ui version
// shipped in the Grafana release with the same version, so those answers need no lookup.
const LAST_SHARED_VERSION: Version = [13, 4, 0];

type Version = [number, number, number];

interface PackageVersion {
  dependencies?: Record<string, unknown>;
  peerDependencies?: Record<string, unknown>;
}

interface MinimumResult {
  uiVersion: string;
  minimumGrafanaVersion: string | null;
  cloudOnly: boolean;
  // Stable releases that include the version when no `>=` range is safe, newest first.
  includedIn: string[];
  publishedAt: string | null;
  registry: string;
}

interface Report extends MinimumResult {
  grafanaDependency: string | null;
}

export interface CommandOutput {
  exitCode: number;
  stdout: string;
  stderr: string;
}

export interface RunOptions {
  ownVersion: string;
  // The contents of this package's CHANGELOG.md, which has the publish date of its own version.
  ownChangelog?: string;
  registry?: string;
  fetch?: typeof fetch;
}

interface ParsedArgs {
  help: boolean;
  json: boolean;
  registry?: string;
  positional: string[];
  problem?: string;
}

const STABLE_VERSION = /^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$/;

function parseStableVersion(version: string): Version | undefined {
  const match = STABLE_VERSION.exec(version);
  if (!match) {
    return undefined;
  }
  return [Number(match[1]), Number(match[2]), Number(match[3])];
}

function compareVersions(a: Version, b: Version): number {
  return a[0] - b[0] || a[1] - b[1] || a[2] - b[2];
}

function getLowestVersion(range: unknown): Version | undefined {
  if (typeof range !== 'string') {
    return undefined;
  }
  // Published @grafana/runtime releases depend on @grafana/ui with an exact version or a caret range
  // (pnpm rewrites `workspace:^` on publish). Any other form is treated as unreadable.
  const match = /^(?:\^|~|>=)?\s*(\d+\.\d+\.\d+)$/.exec(range.trim());
  return match ? parseStableVersion(match[1]) : undefined;
}

function getPackageUrl(registry: string, name: string, version: string): string {
  return `${registry}${name.replace('/', '%2f')}/${version}`;
}

async function fetchResponse(fetchImpl: typeof fetch, url: string): Promise<Response | undefined> {
  const controller = new AbortController();
  // The timer also covers reading the body. It is unreferenced so that it doesn't keep the process running.
  setTimeout(() => controller.abort(), REQUEST_TIMEOUT_MS).unref?.();
  const { signal } = controller;
  let response: Response;
  try {
    response = await fetchImpl(url, { signal });
  } catch (error) {
    if (signal.aborted) {
      throw new Error(`Could not read ${url}: no response within ${REQUEST_TIMEOUT_MS / 1000} seconds`);
    }
    const cause = error instanceof Error && error.cause instanceof Error ? error.cause : error;
    throw new Error(`Could not read ${url}: ${cause instanceof Error ? cause.message : String(cause)}`);
  }
  if (response.status === 404) {
    return undefined;
  }
  if (!response.ok) {
    throw new Error(`Could not read ${url}: HTTP ${response.status}`);
  }
  return response;
}

async function fetchJson(fetchImpl: typeof fetch, url: string): Promise<unknown> {
  const response = await fetchResponse(fetchImpl, url);
  if (!response) {
    return undefined;
  }
  try {
    return await response.json();
  } catch {
    throw new Error(`Could not read ${url}: the response is not JSON`);
  }
}

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

async function getReleasesAfterSharedVersions(fetchImpl: typeof fetch): Promise<string[]> {
  // Security builds such as 13.0.1+security-01 are left out, because they have no @grafana/runtime release of
  // their own and version ranges treat them as the release they patch.
  const body = await fetchJson(fetchImpl, GRAFANA_VERSIONS_URL);
  const items = isObject(body) && Array.isArray(body.items) ? body.items : undefined;
  if (!items) {
    throw new Error(`Could not read ${GRAFANA_VERSIONS_URL}: it has no list of Grafana releases`);
  }
  return items
    .flatMap((item) => {
      if (!isObject(item) || typeof item.version !== 'string' || !isObject(item.channels) || !item.channels.stable) {
        return [];
      }
      const version = parseStableVersion(item.version);
      return version && compareVersions(version, LAST_SHARED_VERSION) > 0 ? [{ name: item.version, version }] : [];
    })
    .sort((a, b) => compareVersions(b.version, a.version))
    .map(({ name }) => name);
}

async function getBundledUIVersion(fetchImpl: typeof fetch, registry: string, grafanaVersion: string) {
  const manifest = await fetchJson(fetchImpl, getPackageUrl(registry, '@grafana/runtime', grafanaVersion));
  if (manifest === undefined) {
    // Some Grafana releases were never published to npm. Their release tag still has the @grafana/ui version.
    const uiPackage = await fetchJson(
      fetchImpl,
      `${GITHUB_RAW_URL}v${grafanaVersion}/packages/grafana-ui/package.json`
    );
    const tagVersion = isObject(uiPackage) && typeof uiPackage.version === 'string' ? uiPackage.version : '';
    const parsedTagVersion = parseStableVersion(tagVersion);
    if (!parsedTagVersion) {
      throw new Error(
        `Could not tell which @grafana/ui version Grafana ${grafanaVersion} includes: @grafana/runtime ` +
          `${grafanaVersion} is not on ${registry}, and the v${grafanaVersion} tag on GitHub has no @grafana/ui version`
      );
    }
    return parsedTagVersion;
  }
  // Each @grafana/runtime release depends on the @grafana/ui release that ships in the same Grafana release.
  const { dependencies, peerDependencies }: PackageVersion = isObject(manifest) ? manifest : {};
  const uiVersion = getLowestVersion(dependencies?.['@grafana/ui'] ?? peerDependencies?.['@grafana/ui']);
  if (!uiVersion) {
    throw new Error(`Could not tell which @grafana/ui version Grafana ${grafanaVersion} includes from ${registry}`);
  }
  return uiVersion;
}

async function getPublishDate(uiVersion: string, options: RunOptions, fetchImpl: typeof fetch) {
  // Nx release titles major versions with `#` and other versions with `##`.
  const header = new RegExp(`^##? ${uiVersion.replace(/\./g, '\\.')} \\((\\d{4}-\\d{2}-\\d{2})\\)`, 'm');
  if (uiVersion === options.ownVersion && options.ownChangelog) {
    return header.exec(options.ownChangelog)?.[1] ?? null;
  }
  try {
    const response = await fetchResponse(fetchImpl, `${CHANGELOG_CDN_URL}${uiVersion}/CHANGELOG.md`);
    return response ? (header.exec(await response.text())?.[1] ?? null) : null;
  } catch {
    // The date is extra detail, so the answer is still printed without it.
    return null;
  }
}

async function getMinimum(
  uiVersion: string,
  target: Version,
  registry: string,
  options: RunOptions,
  fetchImpl: typeof fetch
): Promise<MinimumResult> {
  if (compareVersions(target, LAST_SHARED_VERSION) <= 0) {
    return {
      uiVersion,
      minimumGrafanaVersion: uiVersion,
      cloudOnly: false,
      includedIn: [],
      publishedAt: null,
      registry,
    };
  }

  const [uiManifest, releases] = await Promise.all([
    fetchJson(fetchImpl, getPackageUrl(registry, '@grafana/ui', uiVersion)),
    getReleasesAfterSharedVersions(fetchImpl),
  ]);
  if (uiManifest === undefined) {
    throw new Error(`@grafana/ui ${uiVersion} is not published on ${registry}`);
  }

  // Walk down from the newest release and stop at the first one with an older @grafana/ui, so the result is safe to
  // use as `grafanaDependency: ">=<version>"` even when an older release line received the version in a patch.
  // Every release up to LAST_SHARED_VERSION ships an older @grafana/ui, so the walk never needs them.
  // When even the newest release lacks the version, every release is read, because an older release line may have
  // received it in a patch, and then it is not Grafana Cloud only.
  let minimumGrafanaVersion: string | null = null;
  const includedIn: string[] = [];
  let isNewestRun = true;
  for await (const { grafanaVersion, bundledUIVersion } of readBundledUIVersions(fetchImpl, registry, releases)) {
    const includesVersion = compareVersions(bundledUIVersion, target) >= 0;
    if (isNewestRun && includesVersion) {
      minimumGrafanaVersion = grafanaVersion;
    } else if (isNewestRun) {
      isNewestRun = false;
      if (minimumGrafanaVersion) {
        break;
      }
    } else if (includesVersion) {
      includedIn.push(grafanaVersion);
    }
  }

  if (minimumGrafanaVersion) {
    return { uiVersion, minimumGrafanaVersion, cloudOnly: false, includedIn: [], publishedAt: null, registry };
  }
  if (includedIn.length > 0) {
    return { uiVersion, minimumGrafanaVersion: null, cloudOnly: false, includedIn, publishedAt: null, registry };
  }
  const publishedAt = await getPublishDate(uiVersion, options, fetchImpl);
  return { uiVersion, minimumGrafanaVersion: null, cloudOnly: true, includedIn: [], publishedAt, registry };
}

async function* readBundledUIVersions(fetchImpl: typeof fetch, registry: string, releases: string[]) {
  // Releases are fetched a batch at a time; a failure only counts if the walk reaches that release.
  for (let start = 0; start < releases.length; start += CONCURRENT_RELEASES) {
    const batch = releases.slice(start, start + CONCURRENT_RELEASES);
    const results = await Promise.allSettled(batch.map((release) => getBundledUIVersion(fetchImpl, registry, release)));
    for (const [index, result] of results.entries()) {
      if (result.status === 'rejected') {
        throw result.reason;
      }
      yield { grafanaVersion: batch[index], bundledUIVersion: result.value };
    }
  }
}

function toReport(result: MinimumResult): Report {
  const { uiVersion, minimumGrafanaVersion, ...rest } = result;
  // Without `-0`, grafana.com treats prerelease builds such as Grafana Cloud's `14.1.0-<build>` as older than 14.1.0,
  // so the plugin could not be installed on them.
  const grafanaDependency = minimumGrafanaVersion ? `>=${minimumGrafanaVersion}-0` : null;
  return { uiVersion, minimumGrafanaVersion, grafanaDependency, ...rest };
}

function formatResult(result: Report): string {
  if (result.minimumGrafanaVersion) {
    return [
      `Grafana ${result.minimumGrafanaVersion} and every later release include @grafana/ui ${result.uiVersion} or newer.`,
      `Set "grafanaDependency": "${result.grafanaDependency}" in your plugin's plugin.json.`,
      `The -0 also allows Grafana Cloud builds of ${result.minimumGrafanaVersion}, some of which may predate ` +
        `@grafana/ui ${result.uiVersion}, so check for newer @grafana/ui features at runtime.`,
    ].join('\n');
  }
  if (result.includedIn.length > 0) {
    const releases = result.includedIn.join(', ');
    return [
      `Grafana ${releases} ${result.includedIn.length === 1 ? 'includes' : 'include'} @grafana/ui ${result.uiVersion} or newer, but a later release doesn't.`,
      'No "grafanaDependency": ">=" range is safe for this version yet.',
    ].join('\n');
  }

  // The changelog is dated when the release is prepared, which can be days before it is published.
  const published = result.publishedAt
    ? ` Its changelog is dated ${result.publishedAt}; Grafana Cloud builds made after it was published include it.`
    : '';
  return `Grafana Cloud only: there is no Grafana version yet from which every later release includes @grafana/ui ${result.uiVersion}.${published}`;
}

export const USAGE = `Usage: grafana-ui minimum [version] [--json] [--registry <url>]

Prints the lowest Grafana version that, with every later release, includes a version of @grafana/ui.
Without a version, it checks the version of this package.

Options:
  --json            Print the result as JSON
  --registry <url>  Read package information from this npm registry
  -h, --help        Print this help

Exit codes: 0 when a Grafana release and every later one include the version, 2 when only Grafana Cloud does,
3 when some releases include it but no later-release range is safe, 1 on errors.`;

function parseArgs(args: string[]): ParsedArgs {
  const parsed: ParsedArgs = { help: false, json: false, positional: [] };
  for (let i = 0; i < args.length; i++) {
    const arg = args[i];
    if (arg === '--') {
      continue;
    }
    if (arg === '-h' || arg === '--help') {
      parsed.help = true;
    } else if (arg === '--json') {
      parsed.json = true;
    } else if (arg === '--registry' || arg.startsWith('--registry=')) {
      const next = args[i + 1];
      const value =
        arg === '--registry'
          ? next && !next.startsWith('-')
            ? args[++i]
            : undefined
          : arg.slice('--registry='.length);
      if (!value) {
        parsed.problem ??= 'The --registry option needs a URL';
      }
      parsed.registry = value;
    } else if (arg.startsWith('-')) {
      parsed.problem ??= `Unknown option: ${arg}`;
    } else {
      parsed.positional.push(arg);
    }
  }
  return parsed;
}

export async function run(args: string[], options: RunOptions): Promise<CommandOutput> {
  const parsed = parseArgs(args);
  if (parsed.help) {
    return { exitCode: 0, stdout: USAGE, stderr: '' };
  }

  // JSON consumers read stdout, so errors go there too when --json is set.
  const fail = (message: string): CommandOutput =>
    parsed.json
      ? { exitCode: 1, stdout: JSON.stringify({ error: message }, null, 2), stderr: '' }
      : { exitCode: 1, stdout: '', stderr: message };

  const [command, requestedVersion, ...extra] = parsed.positional;
  if (command !== 'minimum' || parsed.problem || extra.length > 0) {
    const problem = parsed.problem ?? (command ? `Unknown command: ${parsed.positional.join(' ')}` : '');
    if (parsed.json && problem) {
      return fail(problem);
    }
    return { exitCode: 1, stdout: '', stderr: [problem, USAGE].filter(Boolean).join('\n\n') };
  }

  const uiVersion = (requestedVersion ?? options.ownVersion).replace(/^v/, '');
  const target = parseStableVersion(uiVersion);
  if (!target) {
    return fail(`"${uiVersion}" is not a stable @grafana/ui version. Use a version such as 100.0.0.`);
  }

  const registryOption = parsed.registry || options.registry || DEFAULT_REGISTRY;
  const registry = registryOption.endsWith('/') ? registryOption : `${registryOption}/`;
  const fetchImpl = options.fetch ?? globalThis.fetch;
  if (!fetchImpl) {
    return fail('This command needs Node.js 18 or later.');
  }
  try {
    const result = toReport(await getMinimum(uiVersion, target, registry, options, fetchImpl));
    return {
      exitCode: result.minimumGrafanaVersion ? 0 : result.cloudOnly ? 2 : 3,
      stdout: parsed.json ? JSON.stringify(result, null, 2) : formatResult(result),
      stderr: '',
    };
  } catch (error) {
    return fail(error instanceof Error ? error.message : String(error));
  }
}
