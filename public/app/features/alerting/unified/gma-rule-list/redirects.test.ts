jest.mock('../utils/datasource', () => ({
  getDataSourceByName: (name: string) => (name === 'prometheus' ? { uid: 'prom-uid' } : undefined),
}));

import { buildListRedirectUrl } from './redirects';

function params(url: string): URLSearchParams {
  return new URLSearchParams(url.split('?')[1] ?? '');
}

describe('buildListRedirectUrl', () => {
  it('redirects to alert rules when no ruleType param', () => {
    expect(buildListRedirectUrl('')).toBe('/alerting/rules/alert');
  });

  it('redirects to recording rules when ruleType=recording', () => {
    expect(buildListRedirectUrl('?ruleType=recording').startsWith('/alerting/rules/recording')).toBe(true);
  });

  it('forwards existing search param as-is', () => {
    const url = buildListRedirectUrl('?search=state%3Afiring');
    expect(params(url).get('search')).toBe('state:firing');
  });

  it('converts dataSource name to datasource:{uid} token', () => {
    const url = buildListRedirectUrl('?dataSource=prometheus');
    expect(params(url).get('search')).toBe('datasource:prom-uid');
  });

  it('drops dataSource when name does not resolve to a UID', () => {
    expect(buildListRedirectUrl('?dataSource=unknown-ds')).toBe('/alerting/rules/alert');
  });

  it('converts alertState to state:{value} token', () => {
    const url = buildListRedirectUrl('?alertState=firing');
    expect(params(url).get('search')).toBe('state:firing');
  });

  it('converts queryString label matchers to label: tokens', () => {
    const url = buildListRedirectUrl('?queryString={env%3D"prod"}');
    expect(params(url).get('search')).toContain('label:env=prod');
  });

  it('drops the view param', () => {
    const url = buildListRedirectUrl('?view=groups');
    expect(url).not.toContain('view');
    expect(url).toBe('/alerting/rules/alert');
  });

  it('combines multiple legacy params into one search string', () => {
    const url = buildListRedirectUrl('?dataSource=prometheus&alertState=firing');
    const q = params(url).get('search') ?? '';
    expect(q).toContain('datasource:prom-uid');
    expect(q).toContain('state:firing');
  });

  it('appends legacy tokens after existing search query', () => {
    const url = buildListRedirectUrl('?search=health%3Aerror&alertState=firing');
    const q = params(url).get('search') ?? '';
    expect(q.startsWith('health:error')).toBe(true);
    expect(q).toContain('state:firing');
  });

  it('handles regex-not-equal matcher in queryString', () => {
    const url = buildListRedirectUrl('?queryString={env!~"prod.*"}');
    const q = params(url).get('search') ?? '';
    expect(q).toContain('label:env!~prod.*');
  });
});
