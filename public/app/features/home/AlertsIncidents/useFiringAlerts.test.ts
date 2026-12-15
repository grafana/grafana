import { http, HttpResponse } from 'msw';
import { act, getWrapper, renderHook, waitFor } from 'test/test-utils';

import { getDataSourceInstance, setBackendSrv } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import server, { setupMockServer } from '@grafana/test-utils/server';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';
import { type AlertmanagerAlert } from 'app/plugins/datasource/alertmanager/types';
import { AccessControlAction } from 'app/types/accessControl';

import {
  CYPHER_PATH,
  knowledgeGraphDatasource,
  knowledgeGraphInstance,
  mockOwnedNamespaces,
  mockOwnership,
} from '../knowledgeGraph/mockKnowledgeGraphApi';
import { ownersFor, resetOwners } from '../teamScope/owners';
import { TEAM_SCOPE_OFF, TEAM_SCOPE_PENDING, type TeamScope } from '../teamScope/teamScope';

import { makeAlert, mockAlerts, mockTeams } from './alertIncidentTabsTestUtils';
import { HOME_CARD_MAX_ITEMS } from './constants';
import { ALL_SCOPE, type FilterSelection } from './filterSelection';
import { useFiringAlerts } from './useFiringAlerts';

// The datasource registry is not available under Jest; the instance lookup is stubbed for the Knowledge Graph lookup.
jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceInstance: jest.fn(),
}));

setBackendSrv(backendSrv);
setupMockServer();

// Wire form of the tolerant pattern's separator gap: quoteWithEscape doubles
// the backslashes when the matcher value is serialized into the filter param.
const WIRE_SEP = '[^\\\\p{L}\\\\p{N}]*';

/**
 * Renders the hook on a homepage of `teamScope`. By default one that shows the whole stack, where
 * the list holds every alert it is asked for.
 */
function renderAlerts(filter: FilterSelection = '', teamScope: TeamScope = TEAM_SCOPE_OFF) {
  return renderHook(() => useFiringAlerts(filter, teamScope), { wrapper: getWrapper({}) });
}

/** The scope of a homepage kept to `team`; to the teams of the signed-in user when it names none. */
function teamScopeOf(team: string | null = null): TeamScope {
  return { status: 'on', owners: ownersFor(knowledgeGraphDatasource, team) };
}

/** Answers the alerts endpoint by the label its matcher names; returns the `filter` query params of each request received. */
function mockAlertsByLabel(alerts: { team: AlertmanagerAlert[]; namespace: AlertmanagerAlert[] }) {
  const requests: string[][] = [];
  server.use(
    http.get('/api/alertmanager/:datasourceUid/api/v2/alerts', ({ request }) => {
      const filters = new URL(request.url).searchParams.getAll('filter');
      requests.push(filters);
      return HttpResponse.json(filters[0]?.startsWith('namespace') ? alerts.namespace : alerts.team);
    })
  );
  return requests;
}

beforeEach(() => {
  jest
    .spyOn(contextSrv, 'hasPermission')
    .mockImplementation((action: string) => action === AccessControlAction.AlertingInstanceRead);
  jest.replaceProperty(contextSrv, 'isSignedIn', true);
  mockTeams([]);
  mockAlerts([]);
});

afterEach(() => {
  jest.restoreAllMocks();
});

describe('enabled', () => {
  afterEach(async () => {
    // setTestFlags fires OpenFeature events that update React state while the hook is still mounted
    // (RTL cleanup runs in a later afterEach).
    await act(async () => {
      setTestFlags({});
    });
  });

  it('is true when the user has AlertingInstanceRead permission', async () => {
    jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);

    const { result } = renderAlerts();

    expect(result.current.enabled).toBe(true);
    await waitFor(() => expect(result.current.loading).toBe(false));
  });

  it('is false when the user lacks AlertingInstanceRead permission', async () => {
    jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(false);

    const { result } = renderAlerts();

    expect(result.current.enabled).toBe(false);
    // The skipped teams lookup still settles useAsync a tick later.
    await act(async () => {});
  });

  it('is false on a multi-tenant homepage even with permission, without requesting teams or alerts', async () => {
    setTestFlags({ [FlagKeys.GrafanaMultiTenantHomepage]: true });
    jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
    const requests: string[] = [];
    server.use(
      http.get('/api/user/teams', ({ request }) => {
        requests.push(request.url);
        return HttpResponse.json([]);
      })
    );
    const alertRequests = mockAlerts([]);

    const { result } = renderAlerts();

    await waitFor(() => expect(result.current.enabled).toBe(false));
    expect(result.current.loading).toBe(false);
    // The skipped teams lookup still settles useAsync a tick later.
    await act(async () => {});
    expect(requests).toEqual([]);
    expect(alertRequests).toEqual([]);
  });
});

describe('useFiringAlerts', () => {
  it('does not request user teams for anonymous users', async () => {
    jest.replaceProperty(contextSrv, 'isSignedIn', false);

    const requests: string[] = [];

    server.use(
      http.get('/api/user/teams', ({ request }) => {
        requests.push(request.url);
        return HttpResponse.json([]);
      })
    );

    const { result } = renderAlerts();

    await waitFor(() => expect(result.current.loading).toBe(false));

    expect(requests).toEqual([]);
  });

  it('asks for no team and no alert while the team scope of the homepage is unknown', async () => {
    const teamRequests: string[] = [];
    server.use(
      http.get('/api/user/teams', ({ request }) => {
        teamRequests.push(request.url);
        return HttpResponse.json([]);
      })
    );
    const alertRequests = mockAlerts([]);

    const { result } = renderAlerts('', TEAM_SCOPE_PENDING);
    // The skipped lookup still settles useAsync a tick later.
    await act(async () => {});

    expect(result.current.loading).toBe(true);
    expect(result.current.listScope).toBeUndefined();
    expect(teamRequests).toEqual([]);
    expect(alertRequests).toEqual([]);
  });

  it('derives counts and severity totals from the fetched alerts', async () => {
    mockAlerts([
      makeAlert({ labels: { alertname: 'CPU Critical', severity: 'critical' } }),
      makeAlert({ labels: { alertname: 'Memory High', severity: 'high' } }),
      makeAlert({ labels: { alertname: 'Disk Warning', severity: 'warning' } }),
    ]);

    const { result } = renderAlerts();

    await waitFor(() => expect(result.current.loading).toBe(false));

    expect(result.current.count).toBe(3);
    expect(result.current.hasAlerts).toBe(true);
    expect(result.current.criticalCount).toBe(1);
    expect(result.current.highCount).toBe(1);
  });

  it('caps the visible alerts while the counts cover every alert', async () => {
    mockAlerts(
      Array.from({ length: HOME_CARD_MAX_ITEMS + 1 }, (_, i) =>
        makeAlert({ labels: { alertname: `Alert ${i}`, severity: 'critical' } })
      )
    );

    const { result } = renderAlerts();

    await waitFor(() => expect(result.current.loading).toBe(false));

    expect(result.current.visibleAlerts).toHaveLength(HOME_CARD_MAX_ITEMS);
    expect(result.current.count).toBe(HOME_CARD_MAX_ITEMS + 1);
    expect(result.current.criticalCount).toBe(HOME_CARD_MAX_ITEMS + 1);
  });

  it('reports no alerts when the query resolves empty', async () => {
    mockAlerts([]);

    const { result } = renderAlerts();

    await waitFor(() => expect(result.current.loading).toBe(false));

    expect(result.current.count).toBe(0);
    expect(result.current.hasAlerts).toBe(false);
  });

  it("holds the alerts of the user's teams by default, with every alert a wider pick, when the user belongs to teams", async () => {
    mockTeams([{ name: 'platform' }]);
    mockAlerts([]);

    const { result } = renderAlerts();

    await waitFor(() => expect(result.current.loading).toBe(false));

    expect(result.current.listScope).toBe('your-teams');
  });

  it.each([
    ['a 500', () => HttpResponse.json({ message: 'nope' }, { status: 500 })],
    [
      'an HTML body',
      () => HttpResponse.text('<!doctype html>', { status: 200, headers: { 'Content-Type': 'text/html' } }),
    ],
  ])('falls back to unfiltered alerts when the teams lookup returns %s', async (_, respond) => {
    server.use(http.get('/api/user/teams', respond));
    const requests = mockAlerts([]);

    const { result } = renderAlerts();

    await waitFor(() => expect(requests).toHaveLength(1));
    expect(requests[0]).toEqual([]);
    await waitFor(() => expect(result.current.loading).toBe(false));
    expect(result.current.listScope).toBe('everything');
  });

  it('counts no alerts of another scope while the picked scope fails to load', async () => {
    mockAlerts([makeAlert({ labels: { alertname: 'One' } }), makeAlert({ labels: { alertname: 'Two' } })]);
    const { result, rerender } = renderHook(({ filter }) => useFiringAlerts(filter, TEAM_SCOPE_OFF), {
      wrapper: getWrapper({}),
      initialProps: { filter: '' },
    });
    await waitFor(() => expect(result.current.count).toBe(2));

    server.use(
      http.get('/api/alertmanager/:datasourceUid/api/v2/alerts', () =>
        HttpResponse.json({ message: 'nope' }, { status: 500 })
      )
    );
    rerender({ filter: 'team:platform' });

    await waitFor(() => expect(result.current.error).toMatchObject({ status: 500 }));
    expect(result.current.count).toBe(0);
  });

  describe('team matchers', () => {
    it('matches own teams tolerantly: case-insensitive, punctuation as separator gaps', async () => {
      mockTeams([{ name: 'Platform Monitoring' }, { name: 'Team (US)' }]);
      const requests = mockAlerts([]);

      const { result } = renderAlerts();
      await waitFor(() => expect(result.current.loading).toBe(false));

      // Leading/trailing gaps let "Team (US)" still match its own literal label.
      const platform = `${WIRE_SEP}Platform${WIRE_SEP}Monitoring${WIRE_SEP}`;
      const teamUs = `${WIRE_SEP}Team${WIRE_SEP}US${WIRE_SEP}`;
      expect(requests).toEqual([[`team=~"(?i)${platform}|${teamUs}"`]]);
    });

    it('skips teams without letters or digits, sending no matcher when none remain', async () => {
      mockTeams([{ name: '@#$' }]);
      const requests = mockAlerts([]);

      const { result } = renderAlerts();
      await waitFor(() => expect(result.current.loading).toBe(false));

      expect(requests).toEqual([[]]);
    });

    it('filters own teams in the browser when their matcher would overflow the request URL', async () => {
      // 50 four-word team names encode to about 10 KB of filter, past what proxies accept in a request line.
      mockTeams(Array.from({ length: 50 }, (_, i) => ({ name: `Team ${i} Platform Ops` })));
      const requests = mockAlerts([
        makeAlert({ labels: { alertname: 'Slugged own team', team: 'team-3-platform-ops' } }),
        makeAlert({ labels: { alertname: 'Upper-cased own team', team: 'TEAM_49_PLATFORM_OPS' } }),
        // Anchored like Alertmanager's regex matchers, so a longer name is another team.
        makeAlert({ labels: { alertname: 'Other team', team: 'team-3-platform-ops-eu' } }),
        makeAlert({ labels: { alertname: 'No team' } }),
      ]);

      const { result } = renderAlerts();
      await waitFor(() => expect(result.current.loading).toBe(false));

      expect(requests).toEqual([[]]);
      expect(result.current.visibleAlerts.map(({ alert }) => alert.labels.alertname).sort()).toEqual([
        'Slugged own team',
        'Upper-cased own team',
      ]);
      expect(result.current.count).toBe(2);
    });

    it('matches a picked label exactly, in place of the own-teams default', async () => {
      mockTeams([{ name: 'Platform Monitoring' }]);
      const requests = mockAlerts([]);

      // Picks are values set on real rules, so '.' is a plain character, not a wildcard.
      const { result } = renderAlerts('team:team.one');
      await waitFor(() => expect(result.current.loading).toBe(false));

      expect(requests).toEqual([['team="team.one"']]);
    });
  });

  describe('on a homepage kept to what the Knowledge Graph says the owners own', () => {
    beforeEach(() => {
      resetOwners();
      jest.mocked(getDataSourceInstance).mockImplementation(knowledgeGraphInstance);
      jest.replaceProperty(contextSrv.user, 'email', 'jo@example.com');
    });

    it('widens the own-teams default with alerts in owned namespaces, listing one that matches both once', async () => {
      mockTeams([{ name: 'platform' }]);
      mockOwnedNamespaces(['loki-dev', 'loki-prod']);
      const both = makeAlert({
        labels: { alertname: 'Own team in owned namespace', team: 'platform', namespace: 'loki-dev' },
      });
      const requests = mockAlertsByLabel({
        team: [makeAlert({ labels: { alertname: 'Own team', team: 'platform' } }), both],
        namespace: [makeAlert({ labels: { alertname: 'Owned namespace', namespace: 'loki-prod' } }), both],
      });

      const { result } = renderAlerts('', teamScopeOf());
      await waitFor(() => expect(result.current.count).toBe(3));

      expect(result.current.visibleAlerts.map(({ alert }) => alert.labels.alertname).sort()).toEqual([
        'Own team',
        'Own team in owned namespace',
        'Owned namespace',
      ]);
      // Alertmanager ANDs the matchers of one request, so the namespaces go in a request of their own.
      expect(requests).toHaveLength(2);
      expect(requests).toEqual(
        expect.arrayContaining([[`team=~"(?i)${WIRE_SEP}platform${WIRE_SEP}"`], ['namespace=~"loki-dev|loki-prod"']])
      );
    });

    it('asks only for the owned namespaces when the user has no team, and has nothing wider to pick', async () => {
      mockOwnedNamespaces(['loki-dev']);
      const requests = mockAlertsByLabel({
        team: [],
        namespace: [makeAlert({ labels: { alertname: 'Owned namespace', namespace: 'loki-dev' } })],
      });

      const { result } = renderAlerts('', teamScopeOf());
      await waitFor(() => expect(result.current.count).toBe(1));

      // No unfiltered request: it would return every alert in the org.
      expect(requests).toEqual([['namespace=~"loki-dev"']]);
      expect(result.current.listScope).toBe('your-teams-only');
    });

    it("narrows the user's own alerts by a picked label, which joins each request for them", async () => {
      mockTeams([{ name: 'platform' }]);
      mockOwnedNamespaces(['loki-dev']);
      const requests = mockAlerts([]);

      const { result } = renderAlerts('severity:critical', teamScopeOf());
      await waitFor(() => expect(result.current.loading).toBe(false));

      expect(requests).toHaveLength(2);
      expect(requests).toEqual(
        expect.arrayContaining([
          [`team=~"(?i)${WIRE_SEP}platform${WIRE_SEP}"`, 'severity="critical"'],
          ['namespace=~"loki-dev"', 'severity="critical"'],
        ])
      );
    });

    it("reads a stored pick of every alert as the user's own: the list reaches no further", async () => {
      mockTeams([{ name: 'platform' }]);
      mockOwnedNamespaces(['loki-dev']);
      const requests = mockAlerts([]);

      const { result } = renderAlerts(ALL_SCOPE, teamScopeOf());
      await waitFor(() => expect(result.current.loading).toBe(false));

      expect(requests).toHaveLength(2);
      expect(requests).toEqual(
        expect.arrayContaining([[`team=~"(?i)${WIRE_SEP}platform${WIRE_SEP}"`], ['namespace=~"loki-dev"']])
      );
      expect(result.current.filterScope).toEqual({ kind: 'default' });
    });

    it("asks for no alert when nothing traces one to the user's teams", async () => {
      mockOwnedNamespaces([]);
      const requests = mockAlerts([makeAlert({ labels: { alertname: 'Another team', team: 'other' } })]);

      const { result } = renderAlerts('', teamScopeOf());
      await waitFor(() => expect(result.current.loading).toBe(false));

      expect(result.current.count).toBe(0);
      expect(result.current.listScope).toBe('nothing-owned');
      expect(requests).toEqual([]);
    });

    it('splits a long namespace list across requests that each fit the request line', async () => {
      const namespaces = Array.from({ length: 300 }, (_, i) => `team-${i}-service-with-a-long-descriptive-namespace`);
      mockOwnedNamespaces(namespaces);
      const requests = mockAlerts([]);

      const { result } = renderAlerts('', teamScopeOf());
      await waitFor(() => expect(result.current.loading).toBe(false));

      expect(requests).toHaveLength(4);
      for (const [filter] of requests) {
        expect(encodeURIComponent(filter).length).toBeLessThanOrEqual(4096);
      }
      // Read back off the wire: every namespace is asked for, each exactly once.
      const asked = requests.flatMap(([filter]) => filter.slice('namespace=~"'.length, -1).split('|'));
      expect(asked.sort()).toEqual([...namespaces].sort());
    });

    it('unions the owned namespaces in the browser when the team matcher is too long for a request', async () => {
      mockTeams(Array.from({ length: 50 }, (_, i) => ({ name: `Team ${i} Platform Ops` })));
      mockOwnedNamespaces(['loki-dev']);
      const requests = mockAlerts([
        makeAlert({ labels: { alertname: 'Own team', team: 'team-3-platform-ops' } }),
        makeAlert({ labels: { alertname: 'Owned namespace', namespace: 'loki-dev' } }),
        makeAlert({ labels: { alertname: 'Neither', team: 'other', namespace: 'mimir-dev' } }),
      ]);

      const { result } = renderAlerts('', teamScopeOf());
      await waitFor(() => expect(result.current.count).toBe(2));

      // The one unfiltered request already holds the alerts in owned namespaces.
      expect(requests).toEqual([[]]);
      expect(result.current.visibleAlerts.map(({ alert }) => alert.labels.alertname).sort()).toEqual([
        'Own team',
        'Owned namespace',
      ]);
    });

    it('reports a failed owned-namespace request and loads its alerts on retry', async () => {
      mockOwnedNamespaces(['loki-dev']);
      server.use(
        http.get('/api/alertmanager/:datasourceUid/api/v2/alerts', () =>
          HttpResponse.json({ message: 'nope' }, { status: 500 })
        )
      );

      const { result } = renderAlerts('', teamScopeOf());
      await waitFor(() => expect(result.current.error).toMatchObject({ status: 500 }));

      mockAlerts([makeAlert({ labels: { alertname: 'Owned namespace', namespace: 'loki-dev' } })]);
      act(() => {
        result.current.refetch();
      });

      await waitFor(() => expect(result.current.count).toBe(1));
      expect(result.current.error).toBeUndefined();
    });

    it.each([
      {
        name: 'the graph cannot say what the teams own',
        fail: () => server.use(http.post(CYPHER_PATH, () => HttpResponse.json({ message: 'nope' }, { status: 500 }))),
        recover: () => mockOwnedNamespaces(['loki-dev']),
      },
      {
        name: "the user's teams cannot be listed",
        fail: () => {
          mockOwnedNamespaces(['loki-dev']);
          server.use(http.get('/api/user/teams', () => HttpResponse.json({ message: 'nope' }, { status: 500 })));
        },
        recover: () => mockTeams([]),
      },
    ])(
      'reports the failure, instead of a list with no alert, when $name, and lists the alerts on retry',
      async ({ fail, recover }) => {
        fail();
        const requests = mockAlerts([makeAlert({ labels: { alertname: 'Owned namespace', namespace: 'loki-dev' } })]);

        const { result } = renderAlerts('', teamScopeOf());
        await waitFor(() => expect(result.current.error).toBeDefined());

        expect(result.current.loading).toBe(false);
        expect(result.current.listScope).toBeUndefined();
        expect(requests).toEqual([]);

        recover();
        act(() => {
          result.current.refetch();
        });

        await waitFor(() => expect(result.current.count).toBe(1));
        expect(result.current.error).toBeUndefined();
        expect(requests).toEqual([['namespace=~"loki-dev"']]);
      }
    );

    it("lists the alerts of a team the homepage is viewed as, without asking for the user's own teams", async () => {
      let askedForOwnTeams = false;
      server.use(
        http.get('/api/user/teams', () => {
          askedForOwnTeams = true;
          return HttpResponse.json([{ name: 'platform' }]);
        })
      );
      mockOwnership({ namespaces: ['mine'], groups: { loki: { namespaces: ['loki-dev'] } } });
      const requests = mockAlertsByLabel({
        team: [makeAlert({ labels: { alertname: 'Their team', team: 'loki' } })],
        namespace: [makeAlert({ labels: { alertname: 'Their namespace', namespace: 'loki-dev' } })],
      });

      const { result } = renderAlerts('', teamScopeOf('loki'));
      await waitFor(() => expect(result.current.count).toBe(2));

      expect(askedForOwnTeams).toBe(false);
      expect(requests).toHaveLength(2);
      expect(requests).toEqual(
        expect.arrayContaining([[`team=~"(?i)${WIRE_SEP}loki${WIRE_SEP}"`], ['namespace=~"loki-dev"']])
      );
    });

    it('loads the alerts of the team the homepage is switched to', async () => {
      mockOwnership({ namespaces: ['mine'], groups: { loki: { namespaces: ['loki-dev'] } } });
      const requests = mockAlertsByLabel({ team: [], namespace: [] });
      const { result, rerender } = renderHook(({ teamScope }) => useFiringAlerts('', teamScope), {
        wrapper: getWrapper({}),
        initialProps: { teamScope: teamScopeOf() },
      });
      await waitFor(() => expect(result.current.loading).toBe(false));
      expect(requests).toEqual([['namespace=~"mine"']]);

      rerender({ teamScope: teamScopeOf('loki') });

      await waitFor(() => expect(requests).toContainEqual(['namespace=~"loki-dev"']));
    });
  });
});
