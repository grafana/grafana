import { act, getWrapper, renderHook, waitFor } from 'test/test-utils';

import { logError } from '../../Analytics';
import { alertRuleApi } from '../../api/alertRuleApi';
import { type Folder } from '../../types/rule-form';
import { useGetNameSpacesByDatasourceName, useGetRulerRules } from '../rule-editor/useAlertRuleSuggestions';

import { useNamespaceGroupOptions, useRulesToImport } from './hooks';

jest.mock('../../Analytics', () => ({
  ...jest.requireActual('../../Analytics'),
  logError: jest.fn(),
}));

jest.mock('../rule-editor/useAlertRuleSuggestions', () => ({
  useGetRulerRules: jest.fn(),
  useGetNameSpacesByDatasourceName: jest.fn(),
}));

const mockSearch = jest.fn().mockResolvedValue({ view: { toArray: () => [] } });
jest.mock('app/features/search/service/searcher', () => ({
  getGrafanaSearcher: () => ({ search: mockSearch }),
}));

const wrapper = getWrapper({ renderWithRouter: true });

const alertRule = (alert: string, labels?: Record<string, string>) => ({ alert, expr: 'up == 0', labels });
const rulerRules = {
  'ns-a': [
    { name: 'group-a', rules: [alertRule('Kept'), alertRule('FromPlugin', { __grafana_origin: 'plugin/app' })] },
    { name: 'group-b', rules: [alertRule('OtherGroup')] },
  ],
  'ns-b': [{ name: 'group-c', rules: [alertRule('OtherNamespace')] }],
};

const rulesYaml = () =>
  new File(
    ['groups:\n  - name: yaml-group\n    rules:\n      - alert: FromYaml\n        expr: up == 0\n'],
    'rules.yaml'
  );

const baseArgs = {
  rulesSource: 'datasource' as const,
  rulesDatasourceName: 'Prometheus' as string | null,
  rulesYamlFile: null as File | null,
  namespace: undefined as string | undefined,
  ruleGroup: undefined as string | undefined,
  targetFolder: undefined,
};

// The rules file is read asynchronously even when there is none; let that settle inside act.
const settle = () => act(() => Promise.resolve());

beforeEach(() => {
  mockSearch.mockClear();
  jest.mocked(useGetRulerRules).mockReturnValue({ rulerRules, isLoading: false });
});

describe('useRulesToImport', () => {
  it('fetches the rules of the chosen data source and drops the ones an import cannot take', async () => {
    const { result } = renderHook(() => useRulesToImport(baseArgs), { wrapper });
    await settle();

    expect(useGetRulerRules).toHaveBeenCalledWith('Prometheus');
    expect(Object.keys(result.current.rulesToBeImported)).toEqual(['ns-a', 'ns-b']);
    expect(result.current.rulesToBeImported['ns-a'].flatMap((group) => group.rules)).toHaveLength(2);
    expect(result.current.someRulesAreSkipped).toBe(true);
  });

  it('narrows the rules to the chosen namespace and group', async () => {
    const { result } = renderHook(() => useRulesToImport({ ...baseArgs, namespace: 'ns-a', ruleGroup: 'group-a' }), {
      wrapper,
    });
    await settle();

    expect(Object.keys(result.current.rulesToBeImported)).toEqual(['ns-a']);
    expect(result.current.rulesToBeImported['ns-a'].map((group) => group.name)).toEqual(['group-a']);
  });

  it('reads a rules file instead, without fetching a data source', async () => {
    const rulesYamlFile = rulesYaml();
    const { result } = renderHook(() => useRulesToImport({ ...baseArgs, rulesSource: 'yaml', rulesYamlFile }), {
      wrapper,
    });

    await waitFor(() => expect(Object.keys(result.current.rulesToBeImported)).not.toHaveLength(0));
    expect(Object.values(result.current.rulesToBeImported)[0][0].name).toBe('yaml-group');
    expect(result.current.someRulesAreSkipped).toBe(false);
    expect(useGetRulerRules).toHaveBeenCalledWith(undefined);
  });

  it('imports nothing, and does not throw, for a rules file that cannot be read', async () => {
    const broken = new File(['groups: [not: valid'], 'broken.yaml');
    const { result } = renderHook(() => useRulesToImport({ ...baseArgs, rulesSource: 'yaml', rulesYamlFile: broken }), {
      wrapper,
    });

    await waitFor(() => expect(result.current.rulesError).toBeDefined());
    expect(result.current.rulesToBeImported).toEqual({});
    expect(result.current.isLoadingRules).toBe(false);
  });

  it('clears the parse error once a readable file replaces the broken one', async () => {
    const broken = new File(['groups: [not: valid'], 'broken.yaml');
    const { result, rerender } = renderHook(
      ({ file }) => useRulesToImport({ ...baseArgs, rulesSource: 'yaml', rulesYamlFile: file }),
      { wrapper, initialProps: { file: broken } }
    );
    await waitFor(() => expect(result.current.rulesError).toBeDefined());

    rerender({ file: rulesYaml() });

    await waitFor(() => expect(Object.keys(result.current.rulesToBeImported)).not.toHaveLength(0));
    expect(result.current.rulesError).toBeUndefined();
  });

  it('ignores a leftover rules file while the source is a data source', async () => {
    const rulesYamlFile = rulesYaml();
    const { result } = renderHook(() => useRulesToImport({ ...baseArgs, rulesYamlFile }), { wrapper });
    await settle();

    expect(Object.keys(result.current.rulesToBeImported)).toEqual(['ns-a', 'ns-b']);
  });

  it('does not look for rules to overwrite until a target folder is chosen', async () => {
    const { result } = renderHook(() => useRulesToImport(baseArgs), { wrapper });
    await settle();

    expect(result.current.rulesThatMightBeOverwritten).toEqual({});
    expect(mockSearch).not.toHaveBeenCalled();
  });
});

describe('rules that might be overwritten', () => {
  const targetA: Folder = { title: 'Target A', uid: 'target-a' };
  const targetB: Folder = { title: 'Target B', uid: 'target-b' };

  function deferred<T>() {
    let resolve!: (value: T) => void;
    let reject!: (reason: Error) => void;
    const promise = new Promise<T>((res, rej) => {
      resolve = res;
      reject = rej;
    });
    return { promise, resolve, reject };
  }

  // A nested folder holding the rules of the namespace with the same name.
  const nestedFolder = (name: string) => ({ name, uid: `nested-${name}` });
  const searchResult = (...folders: Array<ReturnType<typeof nestedFolder>>) => ({
    view: { toArray: () => folders },
  });
  const rulesOf = (name: string, group = 'existing-group') => ({ data: { [name]: [{ name: group, rules: [] }] } });

  // The ruler request is a lazy RTK Query trigger; replacing it lets a test decide when each response arrives.
  let lazyQuerySpy: jest.SpyInstance | undefined;
  function mockRulerNamespaceTrigger(trigger: jest.Mock) {
    type UseLazyQuery = typeof alertRuleApi.endpoints.rulerNamespace.useLazyQuery;
    lazyQuerySpy = jest
      .spyOn(alertRuleApi.endpoints.rulerNamespace, 'useLazyQuery')
      .mockReturnValue([trigger] as unknown as ReturnType<UseLazyQuery>);
  }

  const respondImmediately = ({ namespace }: { namespace: string }) =>
    Promise.resolve(rulesOf(namespace.replace('nested-', '')));

  afterEach(() => {
    lazyQuerySpy?.mockRestore();
    jest.mocked(logError).mockClear();
    mockSearch.mockReset();
    mockSearch.mockResolvedValue({ view: { toArray: () => [] } });
  });

  it('keeps the rules of the latest target folder when an earlier search finishes last', async () => {
    const searchA = deferred<ReturnType<typeof searchResult>>();
    const searchB = deferred<ReturnType<typeof searchResult>>();
    mockSearch.mockImplementation(({ location }) => (location === targetA.uid ? searchA : searchB).promise);
    mockRulerNamespaceTrigger(jest.fn(respondImmediately));
    const { result, rerender } = renderHook(({ targetFolder }) => useRulesToImport({ ...baseArgs, targetFolder }), {
      wrapper,
      initialProps: { targetFolder: targetA },
    });
    rerender({ targetFolder: targetB });

    await act(async () => searchB.resolve(searchResult(nestedFolder('ns-b'))));
    expect(Object.keys(result.current.rulesThatMightBeOverwritten)).toEqual(['ns-b']);

    await act(async () => searchA.resolve(searchResult(nestedFolder('ns-a'))));
    expect(Object.keys(result.current.rulesThatMightBeOverwritten)).toEqual(['ns-b']);
  });

  it('drops the rules of the previous target folder as soon as another one is selected', async () => {
    const searchB = deferred<ReturnType<typeof searchResult>>();
    mockSearch.mockImplementation(({ location }) =>
      location === targetA.uid ? Promise.resolve(searchResult(nestedFolder('ns-a'))) : searchB.promise
    );
    const rulesOfA = deferred<ReturnType<typeof rulesOf>>();
    mockRulerNamespaceTrigger(jest.fn(() => rulesOfA.promise));
    const { result, rerender } = renderHook(({ targetFolder }) => useRulesToImport({ ...baseArgs, targetFolder }), {
      wrapper,
      initialProps: { targetFolder: targetA },
    });
    await settle();

    rerender({ targetFolder: targetB });
    await act(async () => rulesOfA.resolve(rulesOf('ns-a')));

    expect(result.current.rulesThatMightBeOverwritten).toEqual({});
  });

  it('ignores an earlier search that fails after the latest one succeeded', async () => {
    const searchA = deferred<ReturnType<typeof searchResult>>();
    const searchB = deferred<ReturnType<typeof searchResult>>();
    mockSearch.mockImplementation(({ location }) => (location === targetA.uid ? searchA : searchB).promise);
    mockRulerNamespaceTrigger(jest.fn(respondImmediately));
    const { result, rerender } = renderHook(({ targetFolder }) => useRulesToImport({ ...baseArgs, targetFolder }), {
      wrapper,
      initialProps: { targetFolder: targetA },
    });
    rerender({ targetFolder: targetB });
    await act(async () => searchB.resolve(searchResult(nestedFolder('ns-b'))));

    await act(async () => searchA.reject(new Error('late failure')));
    expect(Object.keys(result.current.rulesThatMightBeOverwritten)).toEqual(['ns-b']);
  });

  it('logs a failed folder search and finds nothing to overwrite', async () => {
    mockSearch.mockRejectedValue(new Error('search failed'));
    mockRulerNamespaceTrigger(jest.fn(respondImmediately));
    const { result } = renderHook(() => useRulesToImport({ ...baseArgs, targetFolder: targetA }), { wrapper });
    await settle();

    expect(logError).toHaveBeenCalledWith(
      expect.objectContaining({ message: expect.stringContaining('search failed') })
    );
    expect(result.current.rulesThatMightBeOverwritten).toEqual({});
    expect(result.current.overwriteCheckFailed).toBe(true);
  });

  it('does not report a failed check when the searches and lookups succeed', async () => {
    mockSearch.mockResolvedValue(searchResult(nestedFolder('ns-a')));
    mockRulerNamespaceTrigger(jest.fn(respondImmediately));
    const { result } = renderHook(() => useRulesToImport({ ...baseArgs, targetFolder: targetA }), { wrapper });
    await settle();

    expect(Object.keys(result.current.rulesThatMightBeOverwritten)).toEqual(['ns-a']);
    expect(result.current.overwriteCheckFailed).toBe(false);
  });

  it('reports a failed check when the rules of a nested folder cannot be fetched', async () => {
    mockSearch.mockResolvedValue(searchResult(nestedFolder('ns-a'), nestedFolder('ns-b')));
    mockRulerNamespaceTrigger(
      jest.fn(({ namespace }: { namespace: string }) =>
        Promise.resolve(namespace === 'nested-ns-b' ? { error: new Error('forbidden') } : rulesOf('ns-a'))
      )
    );
    const { result } = renderHook(() => useRulesToImport({ ...baseArgs, targetFolder: targetA }), { wrapper });
    await settle();

    expect(Object.keys(result.current.rulesThatMightBeOverwritten)).toEqual(['ns-a']);
    expect(result.current.overwriteCheckFailed).toBe(true);
  });

  it('checks again when asked to retry a failed check', async () => {
    mockSearch.mockRejectedValueOnce(new Error('search failed'));
    mockSearch.mockResolvedValue(searchResult(nestedFolder('ns-a')));
    mockRulerNamespaceTrigger(jest.fn(respondImmediately));
    const { result } = renderHook(() => useRulesToImport({ ...baseArgs, targetFolder: targetA }), { wrapper });
    await settle();
    expect(result.current.overwriteCheckFailed).toBe(true);

    await act(async () => result.current.retryOverwriteCheck());
    await settle();

    expect(result.current.overwriteCheckFailed).toBe(false);
    expect(Object.keys(result.current.rulesThatMightBeOverwritten)).toEqual(['ns-a']);
  });

  it('fetches the rules again when asked to retry, even if the folder search found the same folders', async () => {
    mockSearch.mockResolvedValue(searchResult(nestedFolder('ns-a')));
    const trigger = jest
      .fn(respondImmediately)
      .mockImplementationOnce(() => Promise.resolve({ error: new Error('unavailable') }) as never);
    mockRulerNamespaceTrigger(trigger);
    const { result } = renderHook(() => useRulesToImport({ ...baseArgs, targetFolder: targetA }), { wrapper });
    await settle();
    expect(result.current.overwriteCheckFailed).toBe(true);

    await act(async () => result.current.retryOverwriteCheck());
    await settle();

    expect(result.current.overwriteCheckFailed).toBe(false);
    expect(Object.keys(result.current.rulesThatMightBeOverwritten)).toEqual(['ns-a']);
  });

  it('does not carry a failed check over to the next target folder', async () => {
    const searchB = deferred<ReturnType<typeof searchResult>>();
    mockSearch.mockImplementation(({ location }) =>
      location === targetA.uid ? Promise.reject(new Error('search failed')) : searchB.promise
    );
    mockRulerNamespaceTrigger(jest.fn(respondImmediately));
    const { result, rerender } = renderHook(({ targetFolder }) => useRulesToImport({ ...baseArgs, targetFolder }), {
      wrapper,
      initialProps: { targetFolder: targetA },
    });
    await settle();
    expect(result.current.overwriteCheckFailed).toBe(true);

    rerender({ targetFolder: targetB });

    expect(result.current.overwriteCheckFailed).toBe(false);
  });

  it('keeps the rules of the latest import when an earlier request finishes last', async () => {
    mockSearch.mockResolvedValue(searchResult(nestedFolder('ns-a'), nestedFolder('ns-b')));
    const requests: Array<{ namespace: string; respond: (response: ReturnType<typeof rulesOf>) => void }> = [];
    mockRulerNamespaceTrigger(
      jest.fn(
        ({ namespace }: { namespace: string }) =>
          new Promise((respond) => requests.push({ namespace: namespace.replace('nested-', ''), respond }))
      )
    );
    const { result, rerender } = renderHook(
      ({ namespace }) => useRulesToImport({ ...baseArgs, namespace, targetFolder: targetA }),
      {
        wrapper,
        initialProps: { namespace: undefined as string | undefined },
      }
    );
    await waitFor(() => expect(requests.map((request) => request.namespace)).toEqual(['ns-a', 'ns-b']));

    // Narrowing the import to one namespace starts a second, shorter run.
    rerender({ namespace: 'ns-b' });
    await waitFor(() => expect(requests).toHaveLength(3));

    await act(async () => requests[2].respond(rulesOf('ns-b', 'latest-group')));
    await act(async () => {
      requests[0].respond(rulesOf('ns-a', 'stale-group'));
      requests[1].respond(rulesOf('ns-b', 'stale-group'));
    });

    expect(result.current.rulesThatMightBeOverwritten).toEqual({ 'ns-b': [{ name: 'latest-group', rules: [] }] });
  });
});

describe('useNamespaceGroupOptions', () => {
  beforeEach(() => {
    jest.mocked(useGetNameSpacesByDatasourceName).mockReturnValue({
      namespaceGroups: new Map([
        ['ns-a', ['group-a', 'group-b']],
        ['ns-b', ['group-c']],
      ]),
      promNamespaces: [],
      isLoading: false,
    });
  });

  it('offers every namespace of a data source, and no groups until one is chosen', () => {
    const { result } = renderHook(() => useNamespaceGroupOptions('datasource', 'Prometheus', undefined));

    expect(result.current.namespaceOptions).toEqual([
      { label: 'ns-a', value: 'ns-a' },
      { label: 'ns-b', value: 'ns-b' },
    ]);
    expect(result.current.groupOptions).toEqual([]);
  });

  it('offers the groups of the chosen namespace', () => {
    const { result } = renderHook(() => useNamespaceGroupOptions('datasource', 'Prometheus', 'ns-a'));

    expect(result.current.groupOptions).toEqual([
      { label: 'group-a', value: 'group-a' },
      { label: 'group-b', value: 'group-b' },
    ]);
  });

  it('offers no groups for a namespace the data source does not have', () => {
    const { result } = renderHook(() => useNamespaceGroupOptions('datasource', 'Prometheus', 'gone'));

    expect(result.current.groupOptions).toEqual([]);
  });

  it('only asks for namespaces while the source is a data source', () => {
    renderHook(() => useNamespaceGroupOptions('yaml', 'Prometheus', undefined));

    expect(useGetNameSpacesByDatasourceName).toHaveBeenCalledWith(undefined);
  });

  it('passes the loading state through', () => {
    jest
      .mocked(useGetNameSpacesByDatasourceName)
      .mockReturnValue({ namespaceGroups: new Map(), promNamespaces: [], isLoading: true });
    const { result } = renderHook(() => useNamespaceGroupOptions('datasource', 'Prometheus', undefined));

    expect(result.current.isLoadingNamespaces).toBe(true);
  });
});
