import { withSubPath } from './subPath';

const page = 'https://grafana.example.com/grafana/swagger?api=openapi2#/datasources/getDataSources';

describe('withSubPath', () => {
  it.each([
    ['https://grafana.example.com/api/datasources', 'https://grafana.example.com/grafana/api/datasources'],
    [
      'https://grafana.example.com/apis/iam.grafana.app/v0alpha1/users?limit=1&continue=a%2Fb',
      'https://grafana.example.com/grafana/apis/iam.grafana.app/v0alpha1/users?limit=1&continue=a%2Fb',
    ],
  ])('adds the sub-path the page is served from to %s', (url, expected) => {
    expect(withSubPath(url, page)).toBe(expected);
  });

  it('does not add the sub-path twice', () => {
    const url = 'https://grafana.example.com/grafana/api/datasources';
    expect(withSubPath(url, page)).toBe(url);
  });

  it('only treats a full path segment as the sub-path', () => {
    expect(withSubPath('https://grafana.example.com/grafana-api/test', page)).toBe(
      'https://grafana.example.com/grafana/grafana-api/test'
    );
  });

  it('adds the sub-path when the spec selects another scheme than the page uses', () => {
    expect(withSubPath('http://grafana.example.com/api/datasources', page)).toBe(
      'http://grafana.example.com/grafana/api/datasources'
    );
  });

  it('leaves requests to other hosts alone', () => {
    const url = 'https://other.example.com/api/datasources';
    expect(withSubPath(url, page)).toBe(url);
  });

  it('changes nothing when Grafana is served from the root', () => {
    const url = 'https://grafana.example.com/api/datasources';
    expect(withSubPath(url, 'https://grafana.example.com/swagger')).toBe(url);
  });
});
