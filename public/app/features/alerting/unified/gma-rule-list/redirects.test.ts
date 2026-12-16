import { buildListRedirectUrl } from './redirects';

const dsMap = new Map<string, string>([
  ['prometheus', 'prom-uid'],
  ['loki', 'loki-uid'],
]);

describe('buildListRedirectUrl', () => {
  it.each([
    ['', '/alerting/rules/alert'],
    ['?ruleType=recording', '/alerting/rules/recording'],
    ['?search=type%3Arecording', '/alerting/rules/recording'],
    ['?ruleType=recording&search=type%3Aalerting', '/alerting/rules/alert'],
  ])('redirects %j to %s', (search, url) => {
    expect(buildListRedirectUrl(search, dsMap).url).toBe(url);
  });

  it('converts the old params and search into the new search', () => {
    const { url, droppedKeys } = buildListRedirectUrl(
      '?search=namespace%3Ainfra%20cpu&dataSource=prometheus&alertState=pending&queryString=team%3D"a%20b"',
      dsMap
    );
    expect(new URL(url, 'http://x').searchParams.get('search')).toBe(
      'cpu label:"team=a b" folder:infra datasource:prom-uid state:pending'
    );
    expect(droppedKeys).toEqual([]);
  });

  it.each([
    ['?view=list', '/alerting/rules/alert?view=list'],
    ['?view=groups', '/alerting/rules/alert'],
  ])('handles %j', (search, url) => {
    expect(buildListRedirectUrl(search, dsMap).url).toBe(url);
  });

  it('reports the Alert-only filters on the Recording rules page', () => {
    const { url, droppedKeys } = buildListRedirectUrl(
      '?ruleType=recording&alertState=firing&search=dashboard%3Aabc%20contactPoint%3Aoncall%20label%3Ateam%3Dapi',
      dsMap
    );
    expect(url).toBe('/alerting/rules/recording?search=label%3Ateam%3Dapi');
    expect(droppedKeys).toEqual(['state', 'dashboard', 'contactPoint']);
  });

  it.each([
    ['unsupported filters', 'group:my-group source:datasource cpu', 'cpu', ['group', 'source']],
    [
      'a data source that no longer exists',
      'datasource:prometheus datasource:gone',
      'datasource:prom-uid',
      ['datasource'],
    ],
    [
      'values the page refuses',
      'label:team=api label:env=prod* policy:user-defined',
      'label:team=api',
      ['label', 'policy'],
    ],
    ['title wildcards', 'cpu*', 'cpu', ['rule']],
    ['a wildcard-only title', '*', null, ['rule']],
  ])('drops and reports %s, keeping the rest', (_, search, kept, dropped) => {
    const { url, droppedKeys } = buildListRedirectUrl(`?search=${encodeURIComponent(search)}`, dsMap);
    expect(new URL(url, 'http://x').searchParams.get('search')).toBe(kept);
    expect(droppedKeys).toEqual(dropped);
  });
});
