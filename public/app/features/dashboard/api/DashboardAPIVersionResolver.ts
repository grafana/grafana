import { resolveAPIVersion } from '@grafana/runtime';
import { createDebugLog } from 'app/core/utils/debugLog';

const debugLog = createDebugLog('dashboardAPI', 'Dashboard API');

type DashboardV1Version = 'v1' | 'v1beta1';
export type DashboardV2Version = 'v2' | 'v2beta1';

interface ResolvedDashboardVersions {
  v1: DashboardV1Version;
  v2: DashboardV2Version;
}

export const DASHBOARD_API_GROUP = 'dashboard.grafana.app';
const BETA_V1: DashboardV1Version = 'v1beta1';
const BETA_V2: DashboardV2Version = 'v2beta1';
const V1_VERSIONS: DashboardV1Version[] = ['v1', 'v1beta1'];
const V2_VERSIONS: DashboardV2Version[] = ['v2', 'v2beta1'];

class DashboardAPIVersionResolver {
  // API discovery caches its answers too, but getV1()/getV2() are synchronous, and the clients that
  // getDashboardAPI() builds from them must not change versions underneath their callers.
  private resolved: ResolvedDashboardVersions | null = null;

  /**
   * Resolves the dashboard API versions through API discovery, and keeps them once either family resolves.
   * Otherwise returns the beta versions without keeping them, since discovery can't tell "not served" from "unknown".
   */
  async resolve(): Promise<ResolvedDashboardVersions> {
    if (this.resolved) {
      return this.resolved;
    }

    const [v1, v2] = await Promise.all([
      resolveAPIVersion(DASHBOARD_API_GROUP, V1_VERSIONS),
      resolveAPIVersion(DASHBOARD_API_GROUP, V2_VERSIONS),
    ]);

    if (!v1 && !v2) {
      debugLog('No dashboard API version resolved, falling back to beta versions. Will retry on next call.');
      return { v1: BETA_V1, v2: BETA_V2 };
    }

    const versions: ResolvedDashboardVersions = { v1: v1 ?? BETA_V1, v2: v2 ?? BETA_V2 };
    debugLog(`Version negotiation: v1=${versions.v1}, v2=${versions.v2}`);
    this.resolved = versions;
    return versions;
  }

  /** Whether a dashboard API version has resolved and the versions are kept. */
  get isResolved(): boolean {
    return this.resolved !== null;
  }

  getV1(): DashboardV1Version {
    if (!this.resolved) {
      debugLog('getV1() called before resolve() — falling back to beta version');
    }
    return this.resolved?.v1 ?? BETA_V1;
  }

  getV2(): DashboardV2Version {
    if (!this.resolved) {
      debugLog('getV2() called before resolve() — falling back to beta version');
    }
    return this.resolved?.v2 ?? BETA_V2;
  }

  /** Reset state — for testing only. */
  reset() {
    this.resolved = null;
  }

  /** Set resolved versions directly — for testing only. */
  set(versions: ResolvedDashboardVersions) {
    this.resolved = versions;
  }
}

export const dashboardAPIVersionResolver = new DashboardAPIVersionResolver();
