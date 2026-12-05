import { act, render, screen, userEvent, waitFor, within } from 'test/test-utils';

import { type DataSourceInstanceListItem, store } from '@grafana/data';
import { config } from '@grafana/runtime';
import { APP_OBSERVABILITY_APP_ID, HOSTED_TRACES_APP_ID } from 'app/core/appPluginIds';
import { interceptLinkClicks } from 'app/core/navigation/patch/interceptLinkClicks';
import { contextSrv } from 'app/core/services/context_srv';
import { SupportedPlugin } from 'app/features/alerting/unified/types/pluginBridges';
import { type LocalPlugin } from 'app/features/plugins/admin/types';
import { AccessControlAction } from 'app/types/accessControl';

import { ctaClicked, recommendationsShown } from '../analytics/main';
import { KUBERNETES_APP_ID } from '../solutions/kubernetesData';
import { type SignalStatus, type SolutionState } from '../solutions/solutionState';
import { deferred, stubDatasource, stubSolution } from '../solutions/test-utils';
import { type Solution, type SolutionId } from '../solutions/types';
import { TEAM_SCOPE_OFF, TEAM_SCOPE_PENDING, TeamScopeProvider } from '../teamScope/teamScope';
import { stubTeamScope } from '../teamScope/test-utils';
import { type HomepageSolutions } from '../useHomepageSolutions';

import { Recommendations } from './Recommendations';
import { resetInstalledPlugins } from './pluginRecommendations';

const mockGet = jest.fn();
const originalNamespace = config.namespace;
jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: () => ({ get: mockGet }),
}));
jest.mock('../analytics/main', () => ({ ctaClicked: jest.fn(), recommendationsShown: jest.fn() }));

const DEFAULT_STATE: SolutionState = {
  metrics: 'active',
  logs: 'active',
  traces: 'inactive',
  kubernetes: 'inactive',
  spanMetrics: 'inactive',
  synthetics: 'inactive',
  irm: 'inactive',
};

// Kubernetes gives IRM its use case; the Synthetic Monitoring card it also selects stays out of the inventory.
const KUBERNETES_STATE: SolutionState = { ...DEFAULT_STATE, kubernetes: 'active' };

// Everything active: a conclusive verdict with nothing left to recommend.
const SATURATED_STATE: SolutionState = {
  metrics: 'active',
  logs: 'active',
  traces: 'active',
  kubernetes: 'active',
  spanMetrics: 'active',
  synthetics: 'active',
  irm: 'active',
};

function plugin(id: string, enabled = false, canWrite = true, canAccess = true): LocalPlugin {
  return {
    id,
    enabled,
    accessControl: {
      [AccessControlAction.PluginsWrite]: canWrite,
      [AccessControlAction.PluginsAppAccess]: canAccess,
    },
  } as unknown as LocalPlugin;
}

function solution(
  id: SolutionId,
  status: SignalStatus,
  data: DataSourceInstanceListItem | null,
  overrides: Partial<Solution> = {}
): Solution {
  return stubSolution(id, { signal: async () => status, datasource: async () => data, ...overrides });
}

function homepageSolutions(
  state: SolutionState = DEFAULT_STATE,
  solutions: Solution[] = [],
  signals: HomepageSolutions['signals'] = jest.fn(async () => state)
): HomepageSolutions {
  return { solutions, overview: solutions, signals };
}

const carouselRegion = () => screen.findByRole('region', { name: 'Recommended apps' });

function visibleRecommendationTitle(region: HTMLElement): string {
  return (
    within(region)
      .getAllByRole('heading', { level: 3, hidden: true })
      .find((heading) => heading.closest('div[aria-hidden="false"]'))
      ?.textContent?.trim() ?? ''
  );
}

beforeEach(() => {
  resetInstalledPlugins();
  window.localStorage.clear();
  mockGet.mockReset().mockResolvedValue([plugin(HOSTED_TRACES_APP_ID), plugin(KUBERNETES_APP_ID)]);
  config.namespace = 'stacks-123';
  jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
  jest.spyOn(contextSrv, 'hasPermissionInMetadata').mockImplementation((action, metadata) => {
    return Boolean(metadata.accessControl?.[action]);
  });
  jest.mocked(ctaClicked).mockClear();
  jest.mocked(recommendationsShown).mockClear();
  document.addEventListener('click', interceptLinkClicks);
});

afterEach(() => {
  document.removeEventListener('click', interceptLinkClicks);
  config.namespace = originalNamespace;
  jest.restoreAllMocks();
});

describe('Recommendations', () => {
  it('uses the supplied aggregate signal getter and plugin inventory', async () => {
    const signals = jest.fn(async () => DEFAULT_STATE);
    render(<Recommendations solutions={homepageSolutions(DEFAULT_STATE, [], signals)} />);

    await carouselRegion();

    expect(signals).toHaveBeenCalledTimes(1);
    expect(mockGet).toHaveBeenCalledTimes(1);
  });

  it('renders nothing and starts no recommendation work without management permissions', () => {
    jest.mocked(contextSrv.hasPermission).mockReturnValue(false);
    const signals = jest.fn(async () => DEFAULT_STATE);
    const { container } = render(<Recommendations solutions={homepageSolutions(DEFAULT_STATE, [], signals)} />);

    expect(container).toBeEmptyDOMElement();
    expect(signals).not.toHaveBeenCalled();
    expect(mockGet).not.toHaveBeenCalled();
  });

  it('renders nothing and starts no recommendation work on self-managed instances', () => {
    config.namespace = 'default';
    const signals = jest.fn(async () => DEFAULT_STATE);
    const { container } = render(<Recommendations solutions={homepageSolutions(DEFAULT_STATE, [], signals)} />);

    expect(container).toBeEmptyDOMElement();
    expect(signals).not.toHaveBeenCalled();
    expect(mockGet).not.toHaveBeenCalled();
  });

  it('holds the region skeleton until every selection input settles', async () => {
    const state = deferred<SolutionState>();
    const signals = jest.fn(() => state.promise);
    render(<Recommendations solutions={homepageSolutions(DEFAULT_STATE, [], signals)} />);

    expect(await screen.findByTestId('recommendations-skeleton')).toBeInTheDocument();
    expect(screen.queryByText('Recommendations for your stack')).not.toBeInTheDocument();

    await act(async () => state.resolve(DEFAULT_STATE));

    expect(await screen.findByText('Recommendations for your stack')).toBeInTheDocument();
  });

  it('remembers an empty verdict and reserves no space on the next visit until a verdict says otherwise', async () => {
    const first = render(<Recommendations solutions={homepageSolutions(SATURATED_STATE)} />);
    await waitFor(() => expect(first.container).toBeEmptyDOMElement());
    expect(window.localStorage.getItem('grafana.home.recommendations.empty')).toBe('true');
    first.unmount();

    // Next visit: the selection runs again, but nothing is reserved for it.
    const state = deferred<SolutionState>();
    const signals = jest.fn(() => state.promise);
    const { container } = render(<Recommendations solutions={homepageSolutions(DEFAULT_STATE, [], signals)} />);
    expect(signals).toHaveBeenCalledTimes(1);
    expect(container).toBeEmptyDOMElement();
    expect(screen.queryByTestId('recommendations-skeleton')).not.toBeInTheDocument();

    // A verdict with recommendations mounts the region and forgets the empty verdict.
    await act(async () => state.resolve(DEFAULT_STATE));

    expect(await carouselRegion()).toBeInTheDocument();
    expect(window.localStorage.getItem('grafana.home.recommendations.empty')).toBe('false');
  });

  it('does not remember an inconclusive verdict, so the next visit still reserves the region', async () => {
    const unknown: SolutionState = { ...DEFAULT_STATE, logs: 'unknown' };
    const first = render(<Recommendations solutions={homepageSolutions(unknown)} />);
    await waitFor(() => expect(first.container).toBeEmptyDOMElement());
    expect(window.localStorage.getItem('grafana.home.recommendations.empty')).toBeNull();
    first.unmount();

    const state = deferred<SolutionState>();
    render(
      <Recommendations
        solutions={homepageSolutions(
          DEFAULT_STATE,
          [],
          jest.fn(() => state.promise)
        )}
      />
    );
    expect(await screen.findByTestId('recommendations-skeleton')).toBeInTheDocument();
  });

  it('does not remember an empty verdict built on an unknown gated probe, which the matrix hides without marking the row', async () => {
    // Everything active and App Observability undecided: the only card the row could offer is withheld, not ruled out.
    const undecided: SolutionState = { ...SATURATED_STATE, spanMetrics: 'unknown' };
    const { container } = render(<Recommendations solutions={homepageSolutions(undecided)} />);
    await waitFor(() => expect(container).toBeEmptyDOMElement());
    expect(window.localStorage.getItem('grafana.home.recommendations.empty')).toBeNull();
  });

  it('keeps this visit’s reservation when another tab stores an empty verdict mid-selection', async () => {
    const state = deferred<SolutionState>();
    render(
      <Recommendations
        solutions={homepageSolutions(
          DEFAULT_STATE,
          [],
          jest.fn(() => state.promise)
        )}
      />
    );
    expect(await screen.findByTestId('recommendations-skeleton')).toBeInTheDocument();

    await act(async () => {
      store.set('grafana.home.recommendations.empty', true);
    });

    expect(screen.getByTestId('recommendations-skeleton')).toBeInTheDocument();
    await act(async () => state.resolve(DEFAULT_STATE));
    expect(await carouselRegion()).toBeInTheDocument();
  });

  it('renders the matrix-selected cards in matrix order', async () => {
    render(<Recommendations solutions={homepageSolutions()} />);

    const region = await carouselRegion();
    expect(
      within(region)
        .getAllByRole('heading', { level: 3, hidden: true })
        .map((heading) => heading.textContent?.trim())
    ).toEqual(['Trace requests across services', 'Monitor your Kubernetes fleet']);
  });

  it('tracks shown recommendations with the matrix starting state', async () => {
    render(<Recommendations solutions={homepageSolutions()} />);

    await carouselRegion();

    await waitFor(() =>
      expect(jest.mocked(recommendationsShown)).toHaveBeenCalledWith({
        recommendation_ids: ['hosted-traces', 'kubernetes-monitoring'],
        starting_state: 'ml_no_traces',
        solution: undefined,
      })
    );
  });

  it('does not reselect or re-report when the solution set is recreated with the same signals', async () => {
    const signals = jest.fn(async () => DEFAULT_STATE);
    const metrics = solution('metrics', 'active', stubDatasource, { title: 'Metrics & infrastructure' });
    const { rerender } = render(<Recommendations solutions={homepageSolutions(DEFAULT_STATE, [metrics], signals)} />);

    await carouselRegion();

    // A filter change recreates one solution and with it the set; the signal snapshot is unchanged.
    const recreated = [solution('metrics', 'active', stubDatasource)];
    rerender(<Recommendations solutions={homepageSolutions(DEFAULT_STATE, recreated, signals)} />);
    await act(async () => {});

    expect(signals).toHaveBeenCalledTimes(1);
    expect(jest.mocked(recommendationsShown)).toHaveBeenCalledTimes(1);
  });

  it('follows the selected solution order and resets the carousel when the solution changes', async () => {
    const metrics = solution('metrics', 'active', stubDatasource, { title: 'Metrics & infrastructure' });
    const logs = solution(
      'logs',
      'active',
      { ...stubDatasource, uid: 'loki', name: 'Loki', type: 'loki' },
      { title: 'Logs' }
    );
    const { user } = render(<Recommendations solutions={homepageSolutions(DEFAULT_STATE, [metrics, logs])} />);

    const region = await carouselRegion();
    expect(await screen.findByRole('heading', { name: metrics.title })).toBeInTheDocument();
    expect(visibleRecommendationTitle(region)).toBe('Monitor your Kubernetes fleet');

    await user.click(screen.getByRole('button', { name: 'Next' }));
    expect(visibleRecommendationTitle(region)).toBe('Trace requests across services');

    await user.click(screen.getByRole('button', { name: /switch solution/i }));
    await user.click(screen.getByRole('menuitem', { name: logs.title }));

    expect(await screen.findByRole('heading', { name: logs.title })).toBeInTheDocument();
    expect(visibleRecommendationTitle(region)).toBe('Trace requests across services');
  });

  it('does not let inactive datasource details delay the recommendation order', async () => {
    const logsDatasource = jest.fn(() => new Promise<DataSourceInstanceListItem | null>(() => {}));
    const metrics = solution('metrics', 'active', stubDatasource, { title: 'Metrics & infrastructure' });
    const logs = solution('logs', 'inactive', null, {
      title: 'Logs',
      datasource: logsDatasource,
    });
    render(<Recommendations solutions={homepageSolutions(DEFAULT_STATE, [metrics, logs])} />);

    expect(await screen.findByRole('heading', { name: metrics.title })).toBeInTheDocument();
    expect(await carouselRegion()).toBeInTheDocument();
    expect(screen.queryByTestId('recommended-card-skeleton')).not.toBeInTheDocument();
    expect(logsDatasource).not.toHaveBeenCalled();
  });

  it("shows the recommendations on their own when the homepage is kept to the viewer's teams and none of the stack's data is theirs", async () => {
    // The stack has Kubernetes data, so its signals still pick the card; the viewer's teams own none of it.
    const kubernetes = solution('kubernetes', 'active', null, { title: 'Kubernetes Monitoring' });

    render(
      <TeamScopeProvider value={stubTeamScope()}>
        <Recommendations solutions={homepageSolutions(KUBERNETES_STATE, [kubernetes])} />
      </TeamScopeProvider>
    );

    expect(visibleRecommendationTitle(await carouselRegion())).toBe('Trace requests across services');
    expect(screen.queryByRole('heading', { name: 'Kubernetes Monitoring' })).not.toBeInTheDocument();
    expect(screen.queryByText("We couldn't confirm your data")).not.toBeInTheDocument();
  });

  it('asks no solution what it holds until the team scope of the homepage is known', async () => {
    const signal = jest.fn(async () => 'active' as const);
    const metrics = solution('metrics', 'active', stubDatasource, { title: 'Metrics', signal });
    const solutions = homepageSolutions(DEFAULT_STATE, [metrics]);
    const { rerender } = render(
      <TeamScopeProvider value={TEAM_SCOPE_PENDING}>
        <Recommendations solutions={solutions} />
      </TeamScopeProvider>
    );

    // The recommendations follow from the stack's signals, whoever looks; the solution beside them waits.
    expect(await screen.findByRole('button', { name: 'Hide' })).toBeInTheDocument();
    expect(screen.getByTestId('recommendation-existing-skeleton')).toBeInTheDocument();
    expect(signal).not.toHaveBeenCalled();

    rerender(
      <TeamScopeProvider value={TEAM_SCOPE_OFF}>
        <Recommendations solutions={solutions} />
      </TeamScopeProvider>
    );

    expect(await screen.findByRole('heading', { name: 'Metrics' })).toBeInTheDocument();
  });

  it('does not start selection while initially collapsed, then starts it on expansion', async () => {
    window.localStorage.setItem('grafana.home.recommendations.collapsed', 'true');
    const signals = jest.fn(async () => DEFAULT_STATE);
    const { user } = render(<Recommendations solutions={homepageSolutions(DEFAULT_STATE, [], signals)} />);

    expect(await screen.findByRole('button', { name: 'Show' })).toBeInTheDocument();
    expect(signals).not.toHaveBeenCalled();
    expect(mockGet).not.toHaveBeenCalled();

    await user.click(screen.getByRole('button', { name: 'Show' }));

    expect(await screen.findByRole('link', { name: /Enable Hosted Traces/ })).toBeInTheDocument();
    expect(signals).toHaveBeenCalledTimes(1);
    expect(mockGet).toHaveBeenCalledTimes(1);
  });

  it('keeps the mounted solution facts when collapsed and expanded again', async () => {
    const getDatasource = jest.fn(async () => stubDatasource);
    const metrics = solution('metrics', 'active', stubDatasource, {
      title: 'Metrics & infrastructure',
      datasource: getDatasource,
    });
    const { user } = render(<Recommendations solutions={homepageSolutions(DEFAULT_STATE, [metrics])} />);

    expect(await screen.findByRole('heading', { name: metrics.title })).toBeInTheDocument();
    const reads = getDatasource.mock.calls.length;
    await user.click(screen.getByRole('button', { name: 'Hide' }));
    await user.click(screen.getByRole('button', { name: 'Show' }));

    expect(screen.getByRole('heading', { name: metrics.title })).toBeInTheDocument();
    expect(getDatasource).toHaveBeenCalledTimes(reads);
  });

  it('hides the region when detection is inconclusive', async () => {
    const unknown: SolutionState = { ...DEFAULT_STATE, logs: 'unknown' };
    const { container } = render(<Recommendations solutions={homepageSolutions(unknown)} />);

    await waitFor(() => expect(container).toBeEmptyDOMElement());
  });

  it('keeps connection recommendations when the plugin inventory is unavailable', async () => {
    const metricsOnly: SolutionState = { ...DEFAULT_STATE, logs: 'inactive' };
    mockGet.mockRejectedValue(new Error('plugin inventory unavailable'));
    render(<Recommendations solutions={homepageSolutions(metricsOnly)} />);

    expect(await screen.findByRole('link', { name: 'Learn more' })).toBeInTheDocument();
  });

  it('hides plugin-only recommendations when the plugin inventory is unavailable', async () => {
    mockGet.mockRejectedValue(new Error('plugin inventory unavailable'));
    const { container } = render(<Recommendations solutions={homepageSolutions()} />);

    await waitFor(() => expect(container).toBeEmptyDOMElement());
  });

  it('filters disabled plugin actions by scoped write permission', async () => {
    mockGet.mockResolvedValue([plugin(HOSTED_TRACES_APP_ID, false, false), plugin(KUBERNETES_APP_ID, false, true)]);
    render(<Recommendations solutions={homepageSolutions()} />);

    expect(await screen.findByRole('link', { name: /Enable Kubernetes Monitoring/ })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: /Enable Hosted Traces/ })).not.toBeInTheDocument();
  });

  it('shows connection guidance to a datasource-creation-only user', async () => {
    jest
      .mocked(contextSrv.hasPermission)
      .mockImplementation((action) => action === AccessControlAction.DataSourcesCreate);
    const metricsOnly: SolutionState = { ...DEFAULT_STATE, logs: 'inactive' };

    render(<Recommendations solutions={homepageSolutions(metricsOnly)} />);

    expect(await screen.findByRole('link', { name: 'Learn more' })).toBeInTheDocument();
  });

  it('does not show connection guidance to a plugin-management-only user', async () => {
    jest.mocked(contextSrv.hasPermission).mockImplementation((action) => action === AccessControlAction.PluginsWrite);
    const metricsOnly: SolutionState = { ...DEFAULT_STATE, logs: 'inactive' };
    const { container } = render(<Recommendations solutions={homepageSolutions(metricsOnly)} />);

    await waitFor(() => expect(container).toBeEmptyDOMElement());
  });

  it('uses the Kubernetes-specific logging guidance when cluster metrics are active', async () => {
    const kubernetesWithoutLogs: SolutionState = {
      ...DEFAULT_STATE,
      logs: 'inactive',
      kubernetes: 'active',
    };
    render(<Recommendations solutions={homepageSolutions(kubernetesWithoutLogs)} />);

    const link = await screen.findByRole('link', { name: 'Learn more' });
    expect(link).toHaveAttribute(
      'href',
      'https://grafana.com/docs/grafana-cloud/monitor-infrastructure/kubernetes-monitoring/configuration/'
    );
  });

  it('uses external telemetry guidance even without access to the enabled app page', async () => {
    mockGet.mockResolvedValue([plugin(HOSTED_TRACES_APP_ID, true, true, false), plugin(KUBERNETES_APP_ID, false)]);
    const { user } = render(<Recommendations solutions={homepageSolutions()} />);

    const link = await screen.findByRole('link', { name: 'Learn more' });
    expect(link).toHaveAttribute('target', '_blank');
    await user.click(link);

    expect(jest.mocked(ctaClicked)).toHaveBeenCalledWith({
      surface: 'recommendations',
      action: 'learn_more',
      placement: 'card',
      recommendation_id: 'hosted-traces',
      starting_state: 'ml_no_traces',
    });
  });

  it('still requires app-page access for a non-telemetry setup action', async () => {
    const mlt: SolutionState = { ...DEFAULT_STATE, traces: 'active' };
    mockGet.mockResolvedValue([plugin(APP_OBSERVABILITY_APP_ID, true, true, false), plugin(KUBERNETES_APP_ID, false)]);

    render(<Recommendations solutions={homepageSolutions(mlt)} />);
    await carouselRegion();

    expect(screen.queryByRole('heading', { name: 'Explore your service map', hidden: true })).not.toBeInTheDocument();
  });

  it('renders and tracks an accessible in-app setup action', async () => {
    mockGet.mockResolvedValue([plugin(HOSTED_TRACES_APP_ID), plugin(KUBERNETES_APP_ID, true)]);
    const { user } = render(<Recommendations solutions={homepageSolutions()} />);

    await user.click(await screen.findByRole('button', { name: 'Next' }));
    await user.click(await screen.findByRole('link', { name: 'Set up Kubernetes Monitoring' }));

    expect(jest.mocked(ctaClicked)).toHaveBeenCalledWith({
      surface: 'recommendations',
      action: 'setup',
      placement: 'card',
      recommendation_id: 'kubernetes-monitoring',
      starting_state: 'ml_no_traces',
    });
  });

  it('offers to enable a disabled IRM plugin on a Kubernetes stack', async () => {
    mockGet.mockResolvedValue([plugin(SupportedPlugin.Irm)]);
    render(<Recommendations solutions={homepageSolutions(KUBERNETES_STATE)} />);

    const link = await screen.findByRole('link', { name: /Enable IRM/ });
    expect(link).toHaveAttribute('href', '/plugins/grafana-irm-app/');
    expect(screen.getByRole('heading', { name: 'Get paged when it matters' })).toBeInTheDocument();
  });

  it('sends an enabled but unconnected IRM to its home page', async () => {
    mockGet.mockResolvedValue([plugin(SupportedPlugin.Irm, true)]);
    render(<Recommendations solutions={homepageSolutions(KUBERNETES_STATE)} />);

    const link = await screen.findByRole('link', { name: 'Set up IRM' });
    expect(link).toHaveAttribute('href', '/a/grafana-irm-app');
  });

  it('does not invent install actions for plugins missing from the inventory', async () => {
    mockGet.mockResolvedValue([plugin('grafana-core-app', true)]);
    const { container } = render(<Recommendations solutions={homepageSolutions()} />);

    await waitFor(() => expect(container).toBeEmptyDOMElement());
  });

  it('collapses and expands an already-resolved recommendation set', async () => {
    const { user } = render(<Recommendations solutions={homepageSolutions()} />);

    expect(await screen.findByRole('button', { name: 'Hide' })).toHaveAttribute('aria-expanded', 'true');
    await user.click(screen.getByRole('button', { name: 'Hide' }));
    expect(screen.getByRole('button', { name: 'Show' })).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByRole('button', { name: 'Next' })).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Show' }));
    expect(screen.getByRole('button', { name: 'Hide' })).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByRole('button', { name: 'Next' })).toBeInTheDocument();
  });

  it('navigates with arrows and dots and exposes the carousel semantics', async () => {
    const { user } = render(<Recommendations solutions={homepageSolutions()} />);
    const region = await carouselRegion();

    expect(region).toHaveAttribute('aria-roledescription', 'carousel');
    expect(visibleRecommendationTitle(region)).toBe('Trace requests across services');

    await user.click(screen.getByRole('button', { name: 'Next' }));
    expect(visibleRecommendationTitle(region)).toBe('Monitor your Kubernetes fleet');
    expect(screen.getByRole('button', { name: 'Go to recommendation 1' })).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Previous' }));
    expect(visibleRecommendationTitle(region)).toBe('Trace requests across services');

    await user.click(screen.getByRole('button', { name: 'Go to recommendation 2' }));
    expect(visibleRecommendationTitle(region)).toBe('Monitor your Kubernetes fleet');
  });

  it('does not render or schedule carousel controls for a single recommendation', async () => {
    const metricsOnly: SolutionState = { ...DEFAULT_STATE, logs: 'inactive' };
    render(<Recommendations solutions={homepageSolutions(metricsOnly)} />);

    expect(await carouselRegion()).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Previous' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Next' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Pause' })).not.toBeInTheDocument();
  });

  it('starts paused when reduced motion is preferred', async () => {
    jest.spyOn(window, 'matchMedia').mockImplementation(
      () =>
        ({
          addEventListener: jest.fn(),
          removeEventListener: jest.fn(),
          matches: true,
        }) as unknown as MediaQueryList
    );

    render(<Recommendations solutions={homepageSolutions()} />);

    expect(await screen.findByRole('button', { name: 'Resume' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Pause' })).not.toBeInTheDocument();
  });

  it('auto-advances only while the carousel is running', async () => {
    jest.useFakeTimers();

    try {
      render(<Recommendations solutions={homepageSolutions()} />);
      const user = userEvent.setup({ advanceTimers: jest.advanceTimersByTime });
      const region = await carouselRegion();

      await user.click(screen.getByRole('button', { name: 'Pause' }));
      act(() => jest.advanceTimersByTime(6000));
      expect(visibleRecommendationTitle(region)).toBe('Trace requests across services');

      await user.click(screen.getByRole('button', { name: 'Resume' }));
      act(() => jest.advanceTimersByTime(6000));
      expect(visibleRecommendationTitle(region)).toBe('Monitor your Kubernetes fleet');
    } finally {
      jest.useRealTimers();
    }
  });

  it('tracks an enable action with the matrix state', async () => {
    const { user } = render(<Recommendations solutions={homepageSolutions()} />);

    await user.click(await screen.findByRole('link', { name: /Enable Hosted Traces/ }));

    expect(jest.mocked(ctaClicked)).toHaveBeenCalledWith({
      surface: 'recommendations',
      action: 'enable',
      placement: 'card',
      recommendation_id: 'hosted-traces',
      starting_state: 'ml_no_traces',
    });
  });

  it('tracks an enable action from the collapsed pill', async () => {
    const { user } = render(<Recommendations solutions={homepageSolutions()} />);

    await screen.findByRole('link', { name: /Enable Hosted Traces/ });
    await user.click(screen.getByRole('button', { name: 'Hide' }));
    await user.click(screen.getByRole('link', { name: /Enable Hosted Traces/ }));

    expect(jest.mocked(ctaClicked)).toHaveBeenCalledWith({
      surface: 'recommendations',
      action: 'enable',
      placement: 'pill',
      recommendation_id: 'hosted-traces',
      starting_state: 'ml_no_traces',
    });
  });

  it('tracks external guidance from the collapsed pill', async () => {
    const metricsOnly: SolutionState = { ...DEFAULT_STATE, logs: 'inactive' };
    const { user } = render(<Recommendations solutions={homepageSolutions(metricsOnly)} />);

    await screen.findByRole('link', { name: 'Learn more' });
    await user.click(screen.getByRole('button', { name: 'Hide' }));
    const pill = screen.getByRole('link', { name: 'Add logs' });
    expect(pill).toHaveAttribute('target', '_blank');
    expect(pill).toHaveAttribute('rel', 'noopener noreferrer');
    await user.click(pill);

    expect(jest.mocked(ctaClicked)).toHaveBeenCalledWith({
      surface: 'recommendations',
      action: 'learn_more',
      placement: 'pill',
      recommendation_id: 'enable-logs',
      starting_state: 'metrics_only',
    });
  });
});
