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

  it('maps alertState=alerting to state:firing', () => {
    expect(buildListRedirectUrl('?alertState=alerting', dsMap).url).toBe('/alerting/rules/alert?search=state%3Afiring');
  });

  it('accepts a data source UID where the old list wrote a name, preferring the name on a collision', () => {
    const collision = new Map([
      ['collision', 'dsA-uid'],
      ['dsB-name', 'collision'],
    ]);
    expect(buildListRedirectUrl('?dataSource=loki-uid', dsMap).url).toBe(
      '/alerting/rules/alert?search=datasource%3Aloki-uid'
    );
    expect(buildListRedirectUrl('?dataSource=collision', collision).url).toBe(
      '/alerting/rules/alert?search=datasource%3AdsA-uid'
    );
  });

  it('forwards data source values unchecked when the data source list failed to load', () => {
    const { url, droppedKeys } = buildListRedirectUrl('?dataSource=some-uid', new Map(), {
      preserveUnknownDatasources: true,
    });
    expect(url).toBe('/alerting/rules/alert?search=datasource%3Asome-uid');
    expect(droppedKeys).toEqual([]);
  });

  it.each([
    ['?view=list', '/alerting/rules/alert?view=list'],
    ['?view=groups', '/alerting/rules/alert'],
  ])('handles %j', (search, url) => {
    expect(buildListRedirectUrl(search, dsMap).url).toBe(url);
  });

  it('reports each dropped filter key once, without values', () => {
    const { droppedKeys } = buildListRedirectUrl(
      '?search=group%3Amy-group%20source%3Adatasource%20datasource%3Agone-a%20datasource%3Agone-b',
      dsMap
    );
    expect(droppedKeys).toEqual(['datasource', 'group', 'source']);
  });

  it('reports the Alert-only filters on the Recording rules page', () => {
    const { url, droppedKeys } = buildListRedirectUrl(
      '?ruleType=recording&alertState=firing&search=dashboard%3Aabc%20contactPoint%3Aoncall%20label%3Ateam%3Dapi',
      dsMap
    );
    expect(url).toBe('/alerting/rules/recording?search=label%3Ateam%3Dapi');
    expect(droppedKeys).toEqual(['state', 'dashboard', 'contactPoint']);
  });
});
