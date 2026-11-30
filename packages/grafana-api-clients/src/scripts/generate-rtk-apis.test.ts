import config, { withoutPerResourceSearch, type OperationDefinition } from './generate-rtk-apis';

const operation = (path: string, verb: OperationDefinition['verb'] = 'post') => ({ path, verb }) as OperationDefinition;

describe('withoutPerResourceSearch', () => {
  const filter = withoutPerResourceSearch();
  const include = (path: string, verb?: OperationDefinition['verb']) =>
    typeof filter === 'function' ? filter('anyName', operation(path, verb)) : false;

  it('drops the per-resource search and trash endpoints', () => {
    expect(include('/dashboards/search')).toBe(false);
    expect(include('/users/trash')).toBe(false);
  });

  it('keeps the searches it is given, but no other per-resource search', () => {
    const withSearches = withoutPerResourceSearch(undefined, ['/folders/search', '/dashboards/trash']);
    if (typeof withSearches !== 'function') {
      throw new Error('expected a function');
    }

    expect(withSearches('anyName', operation('/folders/search'))).toBe(true);
    expect(withSearches('anyName', operation('/dashboards/trash'))).toBe(true);
    expect(withSearches('anyName', operation('/folders/search/hybrid'))).toBe(false);
    expect(withSearches('anyName', operation('/folders/trash'))).toBe(false);
  });

  // The dashboard search at the group root is a different, older endpoint that the
  // frontend does call.
  it('keeps the group-root search', () => {
    expect(include('/search')).toBe(true);
    expect(include('/search/sortable')).toBe(true);
  });

  it('keeps the legacy hybrid GET while excluding per-resource hybrid search', () => {
    expect(include('/search/hybrid', 'get')).toBe(true);
    expect(include('/dashboards/search/hybrid')).toBe(false);
    expect(include('/folders/search/hybrid')).toBe(false);
  });

  it('keeps everything else', () => {
    expect(include('/dashboards')).toBe(true);
    expect(include('/dashboards/{name}')).toBe(true);
    expect(include('/dashboards/trash/hybrid')).toBe(true);
    expect(include('/dashboards/search/hybrid/other')).toBe(true);
    expect(include('/namespaces/{namespace}/dashboards/search/other')).toBe(true);
  });

  it('leaves a whitelist alone, since it already excludes what it does not name', () => {
    expect(withoutPerResourceSearch(['getSession'])).toEqual(['getSession']);
  });

  it('keeps a caller-supplied filter as well as its own', () => {
    const onlyDashboards = withoutPerResourceSearch((_name, op) => op.path.startsWith('/dashboards'));
    if (typeof onlyDashboards !== 'function') {
      throw new Error('expected a function');
    }

    expect(onlyDashboards('anyName', operation('/dashboards'))).toBe(true);
    expect(onlyDashboards('anyName', operation('/folders'))).toBe(false);
    expect(onlyDashboards('anyName', operation('/dashboards/search'))).toBe(false);
    expect(onlyDashboards('anyName', operation('/dashboards/search/hybrid'))).toBe(false);
  });
});

describe('search routes in the generated clients', () => {
  if (!('outputFiles' in config)) {
    throw new Error('expected output files');
  }
  const { outputFiles } = config;

  const outcome = (client: string, verb: OperationDefinition['verb'], path: string) => {
    const { filterEndpoints, endpointOverrides = [] } = outputFiles[`../clients/rtkq/${client}/endpoints.gen.ts`];
    if (typeof filterEndpoints !== 'function') {
      throw new Error('expected an endpoint filter');
    }
    const route = operation(path, verb);
    if (!filterEndpoints('anyName', route)) {
      return 'left out';
    }
    const isQuery = endpointOverrides.some(
      ({ pattern, type }) => type === 'query' && typeof pattern === 'function' && pattern('anyName', route)
    );
    return isQuery ? 'a query' : 'untouched';
  };

  it.each([
    ['dashboard/v0alpha1', 'post', '/dashboards/search', 'a query'],
    ['dashboard/v0alpha1', 'post', '/dashboards/search/hybrid', 'a query'],
    ['dashboard/v0alpha1', 'post', '/dashboards/trash', 'a query'],
    ['dashboard/v0alpha1', 'post', '/dashboards', 'untouched'],
    ['dashboard/v0alpha1', 'get', '/search/hybrid', 'untouched'],
    ['dashboard/v1beta1', 'post', '/dashboards/trash', 'a query'],
    ['dashboard/v1beta1', 'get', '/dashboards/trash', 'untouched'],
    ['dashboard/v1beta1', 'post', '/dashboards/search', 'left out'],
    ['dashboard/v1beta1', 'post', '/dashboards', 'untouched'],
    ['dashboard/v2', 'post', '/dashboards/trash', 'a query'],
    ['dashboard/v2', 'get', '/dashboards/trash', 'untouched'],
    ['dashboard/v2', 'post', '/dashboards/search', 'left out'],
    ['dashboard/v2', 'post', '/dashboards', 'untouched'],
    // Its spec has the route too, but it does not opt in.
    ['dashboard/v2beta1', 'post', '/dashboards/trash', 'left out'],
    ['folder/v1beta1', 'post', '/folders/search', 'a query'],
    ['folder/v1beta1', 'get', '/folders/search', 'untouched'],
    ['folder/v1beta1', 'post', '/folders/search/hybrid', 'left out'],
    ['folder/v1beta1', 'post', '/folders', 'untouched'],
    ['rules.alerting/v0alpha1', 'post', '/rulesequences/search', 'a query'],
    ['rules.alerting/v0alpha1', 'post', '/searchAlertRules', 'a query'],
    ['rules.alerting/v0alpha1', 'post', '/searchRecordingRules', 'a query'],
    ['rules.alerting/v0alpha1', 'post', '/alertrules/search', 'left out'],
    ['rules.alerting/v0alpha1', 'post', '/alertrules', 'untouched'],
    ['rules.alerting/v1beta1', 'post', '/rulesequences/search', 'a query'],
    ['rules.alerting/v1beta1', 'post', '/alertrules/search', 'left out'],
    ['rules.alerting/v1beta1', 'post', '/rulesequences', 'untouched'],
  ] as const)('%s: %s %s is %s', (client, verb, path, expected) => {
    expect(outcome(client, verb, path)).toBe(expected);
  });
});
