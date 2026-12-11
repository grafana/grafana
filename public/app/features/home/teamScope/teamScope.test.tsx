import { renderHook, waitFor } from '@testing-library/react';
import { getWrapper } from 'test/test-utils';

import { getDataSourceInstanceList } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { contextSrv } from 'app/core/services/context_srv';

import { arrangeKnowledgeGraphStack, knowledgeGraphDatasource } from '../knowledgeGraph/mockKnowledgeGraphApi';

import { TEAM_SCOPE_OFF, TEAM_SCOPE_PENDING, type TeamScope, useResolveTeamScope } from './teamScope';

// The datasource registry is not available under Jest, so the listing and the instance lookup are stubbed.
jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceInstance: jest.fn(),
  getDataSourceInstanceList: jest.fn(),
  getDefaultDataSourceInstanceListItem: jest.fn(),
}));

/** Renders the hook on a homepage at `url`; `seen` holds the scope of every render, first to last. */
function renderTeamScope(url = '/') {
  const seen: TeamScope[] = [];
  const view = renderHook(
    () => {
      const scope = useResolveTeamScope();
      seen.push(scope);
      return scope;
    },
    { wrapper: getWrapper({ renderWithRouter: true, historyOptions: { initialEntries: [url] } }) }
  );
  return { ...view, seen };
}

beforeEach(() => {
  arrangeKnowledgeGraphStack();
  jest.replaceProperty(contextSrv, 'isSignedIn', true);
});

afterEach(() => {
  setTestFlags({});
  jest.restoreAllMocks();
});

describe('useResolveTeamScope', () => {
  it("keeps the homepage to the user's own teams on a stack with a Knowledge Graph, once its data sources are read", async () => {
    const { result, seen } = renderTeamScope();
    expect(seen[0]).toBe(TEAM_SCOPE_PENDING);

    await waitFor(() => expect(result.current.status).toBe('on'));
    expect(result.current).toMatchObject({ owners: { datasource: knowledgeGraphDatasource, team: null } });
  });

  it('keeps the homepage to the team its link names', async () => {
    const { result } = renderTeamScope('/?team=loki-team');

    await waitFor(() => expect(result.current).toMatchObject({ status: 'on', owners: { team: 'loki-team' } }));
  });

  it('knows the scope on the first render of a homepage that mounts after one that read it', async () => {
    const before = renderTeamScope();
    await waitFor(() => expect(before.result.current.status).toBe('on'));
    before.unmount();

    const { seen } = renderTeamScope();

    expect(seen[0].status).toBe('on');
  });

  it('hands out the same scope from one render to the next, so nothing that reads it starts over', async () => {
    const { result, rerender } = renderTeamScope();
    await waitFor(() => expect(result.current.status).toBe('on'));
    const scope = result.current;

    rerender();

    expect(result.current).toBe(scope);
  });

  it.each([
    {
      name: 'the one Grafana Cloud provisions, when the stack has several',
      datasources: [{ ...knowledgeGraphDatasource, uid: 'another-stack-graph' }, knowledgeGraphDatasource],
      uid: 'grafanacloud-knowledgegraph',
    },
    {
      name: 'the only one, whatever its uid',
      datasources: [{ ...knowledgeGraphDatasource, uid: 'self-hosted-graph' }],
      uid: 'self-hosted-graph',
    },
  ])('asks $name', async ({ datasources, uid }) => {
    arrangeKnowledgeGraphStack(datasources);

    const { result } = renderTeamScope();

    await waitFor(() => expect(result.current).toMatchObject({ status: 'on', owners: { datasource: { uid } } }));
  });

  it.each([
    { name: 'has no Knowledge Graph datasource', datasources: [] },
    {
      name: 'has several that Grafana Cloud did not provision: any of them may read another stack',
      datasources: [
        { ...knowledgeGraphDatasource, uid: 'graph-a' },
        { ...knowledgeGraphDatasource, uid: 'graph-b' },
      ],
    },
  ])('shows the whole stack when it $name', async ({ datasources }) => {
    arrangeKnowledgeGraphStack(datasources);

    const { result } = renderTeamScope();

    await waitFor(() => expect(result.current).toBe(TEAM_SCOPE_OFF));
  });

  it('shows the whole stack when its data sources cannot be listed', async () => {
    jest.mocked(getDataSourceInstanceList).mockRejectedValue(new Error('nope'));

    const { result } = renderTeamScope();

    await waitFor(() => expect(result.current).toBe(TEAM_SCOPE_OFF));
  });

  it.each([
    {
      name: 'the homepage is multi-tenant',
      arrange: () => setTestFlags({ [FlagKeys.GrafanaMultiTenantHomepage]: true }),
    },
    { name: 'the viewer is signed out', arrange: () => jest.replaceProperty(contextSrv, 'isSignedIn', false) },
  ])('shows the whole stack at once, without reading the data sources, when $name', async ({ arrange }) => {
    arrange();

    const { seen } = renderTeamScope();

    expect(seen).toEqual([TEAM_SCOPE_OFF]);
    expect(getDataSourceInstanceList).not.toHaveBeenCalled();
  });
});
