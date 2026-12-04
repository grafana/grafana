import { type DataSourceInstanceListItem, type FieldSparkline } from '@grafana/data';
import { contextSrv } from 'app/core/services/context_srv';

import {
  fetchClusterCpuSeries,
  fetchKubernetesHealth,
  fetchKubernetesInventory,
  type KubernetesHealth,
  resolveKubernetesDatasource,
} from './kubernetesData';
import { kubernetesScope } from './kubernetesFilter';
import { kubernetesDetection, kubernetesSolution } from './kubernetesSolution';
import { pluginAvailability, setupGuideEnabled } from './pluginAvailability';
import { accessibleAppPage } from './pluginPages';

jest.mock('./kubernetesData', () => ({
  ...jest.requireActual('./kubernetesData'),
  fetchClusterCpuSeries: jest.fn(),
  fetchKubernetesHealth: jest.fn(),
  fetchKubernetesInventory: jest.fn(),
  resolveKubernetesDatasource: jest.fn(),
}));

jest.mock('./pluginAvailability', () => ({
  pluginAvailability: jest.fn(),
  setupGuideEnabled: jest.fn(),
}));

jest.mock('./pluginPages', () => ({
  ...jest.requireActual('./pluginPages'),
  accessibleAppPage: jest.fn(),
}));

const mockFetchCpu = jest.mocked(fetchClusterCpuSeries);
const mockFetchHealth = jest.mocked(fetchKubernetesHealth);
const mockFetchInventory = jest.mocked(fetchKubernetesInventory);
const mockResolveDatasource = jest.mocked(resolveKubernetesDatasource);
const mockPluginAvailability = jest.mocked(pluginAvailability);
const mockSetupGuideEnabled = jest.mocked(setupGuideEnabled);
const mockAccessibleAppPage = jest.mocked(accessibleAppPage);

const datasource = { uid: 'k8s-uid', name: 'k8s-prom', type: 'prometheus' } as DataSourceInstanceListItem;
const healthy: KubernetesHealth = { alertsFiring: null, unhealthyPods: 0, restarts1h: 0, notReadyNodes: 0 };

const storedFilter = {
  datasourceUid: 'k8s-uid',
  datasourceName: 'k8s-prom',
  cluster: 'prod',
  namespaces: [],
  nodes: [],
};

// The card applying no scope: the whole fleet.
const wholeFleet = async () => null;
// The scope of a filter stored for the resolved datasource.
const storedScope = kubernetesScope(JSON.stringify(storedFilter));

beforeEach(() => {
  mockFetchCpu.mockReset();
  mockFetchCpu.mockResolvedValue(null);
  mockFetchHealth.mockReset();
  mockFetchHealth.mockResolvedValue(healthy);
  mockFetchInventory.mockReset();
  mockFetchInventory.mockResolvedValue({ clusters: 2, pods: 24 });
  mockResolveDatasource.mockReset();
  mockResolveDatasource.mockResolvedValue(datasource);
  mockPluginAvailability.mockReset();
  mockPluginAvailability.mockResolvedValue(new Map([['grafana-k8s-app', { state: 'setup' }]]));
  mockSetupGuideEnabled.mockReset();
  mockSetupGuideEnabled.mockResolvedValue(false);
  mockAccessibleAppPage.mockReset();
  mockAccessibleAppPage.mockImplementation(async (appId, path) => `/a/${appId}${path}`);
  jest.spyOn(contextSrv, 'hasAccessToExplore').mockReturnValue(true);
});

describe('kubernetesSolution', () => {
  it('constructs an inert solution with its identity available synchronously', () => {
    const solution = kubernetesSolution(wholeFleet);

    expect(solution).toMatchObject({ id: 'kubernetes', icon: 'kubernetes', title: 'Kubernetes Monitoring' });
    expect(mockResolveDatasource).not.toHaveBeenCalled();
    expect(mockFetchHealth).not.toHaveBeenCalled();
    expect(mockFetchInventory).not.toHaveBeenCalled();
    expect(mockFetchCpu).not.toHaveBeenCalled();
    expect(mockPluginAvailability).not.toHaveBeenCalled();
  });

  it('shares one active detection between signal and datasource readers', async () => {
    const solution = kubernetesSolution(wholeFleet);

    await expect(solution.signal()).resolves.toBe('active');
    await expect(solution.datasource()).resolves.toBe(datasource);
    await expect(solution.signal()).resolves.toBe('active');
    expect(mockResolveDatasource).toHaveBeenCalledTimes(1);
  });

  it('reports inactive with no datasource after a definitive empty result', async () => {
    mockResolveDatasource.mockResolvedValue(null);
    const solution = kubernetesSolution(wholeFleet);

    await expect(solution.signal()).resolves.toBe('inactive');
    await expect(solution.datasource()).resolves.toBeNull();
  });

  it('degrades a failed detection to unknown without starting detail queries', async () => {
    mockResolveDatasource.mockRejectedValue(new Error('datasource list failed'));
    const solution = kubernetesSolution(wholeFleet);

    await expect(solution.signal()).resolves.toBe('unknown');
    await expect(solution.datasource()).resolves.toBeNull();
    await expect(solution.needsAttention()).resolves.toBe(false);
    await expect(solution.stats()).resolves.toBeNull();
    await expect(solution.alert()).resolves.toBeNull();
    await expect(solution.sparkline()).resolves.toBeNull();
    await expect(solution.cta()).resolves.toBeNull();
    expect(mockResolveDatasource).toHaveBeenCalledTimes(1);
    expect(mockFetchInventory).not.toHaveBeenCalled();
    expect(mockFetchHealth).not.toHaveBeenCalled();
    expect(mockFetchCpu).not.toHaveBeenCalled();
  });

  it('queries each detail once with the datasource that proved Kubernetes usage', async () => {
    const series = { x: { values: [1] }, y: { values: [2] } } as unknown as FieldSparkline;
    mockFetchCpu.mockResolvedValue(series);
    const solution = kubernetesSolution(wholeFleet);

    await Promise.all([
      solution.stats(),
      solution.stats(),
      solution.needsAttention(),
      solution.needsAttention(),
      solution.alert(),
      solution.alert(),
      solution.sparkline(),
    ]);

    expect(mockResolveDatasource).toHaveBeenCalledTimes(1);
    expect(mockFetchInventory).toHaveBeenCalledTimes(1);
    expect(mockFetchInventory).toHaveBeenCalledWith(datasource, null);
    expect(mockFetchHealth).toHaveBeenCalledTimes(1);
    expect(mockFetchHealth).toHaveBeenCalledWith(datasource, null);
    expect(mockFetchCpu).toHaveBeenCalledTimes(1);
    expect(mockFetchCpu).toHaveBeenCalledWith(datasource, null);
  });

  it('scopes every detail to what the card applies on the resolved datasource, looked up once', async () => {
    const scope = { cluster: '', namespaces: ['loki-dev', 'loki-prod'], nodes: [] };
    const scopeOn = jest.fn(async () => scope);
    const solution = kubernetesSolution(scopeOn);

    await Promise.all([solution.stats(), solution.needsAttention(), solution.sparkline()]);

    expect(scopeOn).toHaveBeenCalledTimes(1);
    expect(scopeOn).toHaveBeenCalledWith(datasource);
    expect(mockFetchInventory).toHaveBeenCalledWith(datasource, scope);
    expect(mockFetchHealth).toHaveBeenCalledWith(datasource, scope);
    expect(mockFetchCpu).toHaveBeenCalledWith(datasource, scope);
  });

  it('has no datasource, and queries nothing, when the card is not shown to the viewer', async () => {
    const solution = kubernetesSolution(wholeFleet, undefined, async () => false);

    await expect(solution.datasource()).resolves.toBeNull();
    await expect(solution.stats()).resolves.toBeNull();
    await expect(solution.needsAttention()).resolves.toBe(false);
    // The stack has Kubernetes data all the same: only this viewer's card is left out.
    await expect(solution.signal()).resolves.toBe('active');
    expect(mockFetchInventory).not.toHaveBeenCalled();
    expect(mockFetchHealth).not.toHaveBeenCalled();
  });
});

describe('kubernetesSolution alert', () => {
  it('returns no alert for a healthy cluster without probing the app', async () => {
    const solution = kubernetesSolution(wholeFleet);

    await expect(solution.needsAttention()).resolves.toBe(false);
    await expect(solution.alert()).resolves.toBeNull();
    expect(mockAccessibleAppPage).not.toHaveBeenCalled();
  });

  it('leads with firing alerts', async () => {
    mockFetchHealth.mockResolvedValue({ alertsFiring: 3, unhealthyPods: 1, restarts1h: 0, notReadyNodes: 0 });

    const solution = kubernetesSolution(wholeFleet);
    await expect(solution.needsAttention()).resolves.toBe(true);
    expect(mockAccessibleAppPage).not.toHaveBeenCalled();
    await expect(solution.alert()).resolves.toEqual({
      primary: '3 alerts firing',
      details: ['1 pod pending or failed'],
    });
    expect(mockAccessibleAppPage).not.toHaveBeenCalled();
    expect(mockFetchHealth).toHaveBeenCalledTimes(1);
    expect(mockFetchHealth).toHaveBeenCalledWith(datasource, null);
  });

  it('leads with the first health row when nothing is firing', async () => {
    mockFetchHealth.mockResolvedValue({ alertsFiring: null, unhealthyPods: 2, restarts1h: 5, notReadyNodes: 1 });

    await expect(kubernetesSolution(wholeFleet).alert()).resolves.toMatchObject({
      primary: '2 pods pending or failed',
      details: ['5 restarts in the last hour', '1 node not ready'],
    });
  });
});

describe('kubernetesSolution stats and sparkline', () => {
  it('formats cluster and pod inventory', async () => {
    await expect(kubernetesSolution(wholeFleet).stats()).resolves.toEqual({
      primary: '2 clusters',
      secondary: '24 pods',
    });
    expect(mockFetchInventory).toHaveBeenCalledWith(datasource, null);
  });

  it('omits empty inventory', async () => {
    mockFetchInventory.mockResolvedValue({ clusters: 0, pods: 0 });

    await expect(kubernetesSolution(wholeFleet).stats()).resolves.toBeNull();
  });

  it('scopes facts to a filter saved for the resolved datasource and ignores one saved for another', async () => {
    await kubernetesSolution(storedScope).stats();
    await kubernetesSolution(kubernetesScope(JSON.stringify({ ...storedFilter, datasourceUid: 'other-uid' }))).stats();

    expect(mockFetchInventory.mock.calls).toEqual([
      [datasource, expect.objectContaining({ cluster: 'prod' })],
      [datasource, null],
    ]);
  });

  it('shares a detection between recreated solutions', async () => {
    const detect = kubernetesDetection();

    await kubernetesSolution(wholeFleet, detect).datasource();
    await kubernetesSolution(storedScope, detect).datasource();

    expect(mockResolveDatasource).toHaveBeenCalledTimes(1);
  });

  it('reports no matching data instead of hiding empty scoped inventory', async () => {
    mockFetchInventory.mockResolvedValue({ clusters: 0, pods: 0 });

    await expect(kubernetesSolution(storedScope).stats()).resolves.toEqual({
      primary: 'No matching data',
      secondary: 'Adjust the filters',
    });
  });

  it('returns the CPU trend with its 24-hour caption', async () => {
    const series = { x: { values: [1] }, y: { values: [2] } } as unknown as FieldSparkline;
    mockFetchCpu.mockResolvedValue(series);

    await expect(kubernetesSolution(wholeFleet).sparkline()).resolves.toEqual({
      series,
      caption: 'Cluster CPU · last 24h',
    });
    expect(mockFetchCpu).toHaveBeenCalledWith(datasource, null);
  });

  it('omits the sparkline when the CPU metric is unavailable', async () => {
    await expect(kubernetesSolution(wholeFleet).sparkline()).resolves.toBeNull();
  });
});

describe('kubernetesSolution CTA and offer', () => {
  it('opens the alerts page when the solution needs attention', async () => {
    mockFetchHealth.mockResolvedValue({ alertsFiring: 3, unhealthyPods: 1, restarts1h: 0, notReadyNodes: 0 });

    await expect(kubernetesSolution(wholeFleet).cta()).resolves.toEqual({
      label: 'View alerts in Kubernetes Monitoring',
      href: '/a/grafana-k8s-app/alerts?var-datasource=k8s-prom',
      action: 'view_alerts',
    });
    expect(mockAccessibleAppPage).toHaveBeenCalledWith('grafana-k8s-app', '/alerts');
  });

  it('falls back to the solution page when the alerts page is inaccessible', async () => {
    mockFetchHealth.mockResolvedValue({ alertsFiring: 1, unhealthyPods: 0, restarts1h: 0, notReadyNodes: 0 });
    mockAccessibleAppPage.mockImplementation(async (appId, path) => (path === '/alerts' ? null : `/a/${appId}${path}`));

    await expect(kubernetesSolution(wholeFleet).cta()).resolves.toEqual({
      label: 'Open Kubernetes Monitoring',
      href: '/a/grafana-k8s-app/home?var-datasource=k8s-prom',
      action: 'open_solution',
    });
  });

  it('opens the app with the proving datasource when accessible', async () => {
    await expect(kubernetesSolution(wholeFleet).cta()).resolves.toEqual({
      label: 'Open Kubernetes Monitoring',
      href: '/a/grafana-k8s-app/home?var-datasource=k8s-prom',
      action: 'open_solution',
    });
    expect(mockAccessibleAppPage).toHaveBeenCalledWith('grafana-k8s-app', '/home');
  });

  it('falls back to Explore using the proving datasource when the app is inaccessible', async () => {
    mockAccessibleAppPage.mockResolvedValue(null);

    const cta = await kubernetesSolution(wholeFleet).cta();

    expect(cta?.label).toBe('Open in Explore');
    expect(cta?.href).toMatch(/^\/explore\?left=/);
    expect(cta?.action).toBe('open_solution');
    expect(decodeURIComponent(cta!.href)).toContain('k8s-prom');
  });

  it('omits the CTA when neither the app nor Explore is accessible', async () => {
    mockAccessibleAppPage.mockResolvedValue(null);
    jest.spyOn(contextSrv, 'hasAccessToExplore').mockReturnValue(false);

    await expect(kubernetesSolution(wholeFleet).cta()).resolves.toBeNull();
  });

  it('offers the accessible setup flow after a definitive no-data result', async () => {
    mockResolveDatasource.mockResolvedValue(null);

    await expect(kubernetesSolution(wholeFleet).offer()).resolves.toEqual({
      availability: 'setup',
      description: 'See cluster health, cost, and right-sizing savings in one view.',
      setupHint: '~3 min · Helm/Alloy',
      cta: {
        label: 'Set up',
        href: '/a/grafana-k8s-app/configuration/cluster-config',
        action: 'setup',
      },
    });
    expect(mockAccessibleAppPage).toHaveBeenCalledWith('grafana-k8s-app', '/configuration/cluster-config');
  });

  it('keeps the offer without a CTA when the setup page is inaccessible', async () => {
    mockResolveDatasource.mockResolvedValue(null);
    mockAccessibleAppPage.mockResolvedValue(null);

    await expect(kubernetesSolution(wholeFleet).offer()).resolves.toEqual({
      availability: 'setup',
      description: 'See cluster health, cost, and right-sizing savings in one view.',
      setupHint: '~3 min · Helm/Alloy',
      cta: null,
    });
  });

  it('never loads plugin availability for an active solution', async () => {
    await expect(kubernetesSolution(wholeFleet).offer()).resolves.toBeNull();
    expect(mockPluginAvailability).not.toHaveBeenCalled();
    expect(mockSetupGuideEnabled).not.toHaveBeenCalled();
  });
});
