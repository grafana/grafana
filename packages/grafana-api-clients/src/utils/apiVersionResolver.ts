import { getBackendSrv } from '@grafana/runtime';

interface K8sAPIGroup {
  versions: Array<{ version: string }>;
  preferredVersion?: { version: string };
}

/**
 * Picks between the stable and the beta version of an API group, from what the server reports
 * at GET /apis/<group>/. The server's preferred version wins when it is one of the two.
 */
export class APIVersionResolver<Version extends string> {
  private readonly group: string;
  private readonly stable: Version;
  private readonly beta: Version;
  private resolved: Version | null = null;
  private resolving: Promise<Version> | null = null;

  constructor(group: string, stable: Version, beta: Version) {
    this.group = group;
    this.stable = stable;
    this.beta = beta;
  }

  /**
   * Resolves the version once and caches it.
   * On failure, returns the beta version without caching so the next call retries discovery.
   */
  async resolve(): Promise<Version> {
    if (this.resolved) {
      return this.resolved;
    }

    if (!this.resolving) {
      this.resolving = this.discover()
        .then((version) => {
          this.resolved = version;
          return version;
        })
        .catch(() => this.beta)
        .finally(() => {
          this.resolving = null;
        });
    }

    return this.resolving;
  }

  private async discover(): Promise<Version> {
    const group = await getBackendSrv().get<K8sAPIGroup>(`/apis/${this.group}/`, undefined, undefined, {
      showErrorAlert: false,
    });
    const preferred = group.preferredVersion?.version;

    if (preferred === this.beta) {
      return this.beta;
    }
    if (preferred === this.stable || group.versions.some(({ version }) => version === this.stable)) {
      return this.stable;
    }
    return this.beta;
  }

  /** @internal Testing only */
  reset(): void {
    this.resolved = null;
    this.resolving = null;
  }

  /** @internal Testing only */
  set(version: Version): void {
    this.resolved = version;
  }
}
