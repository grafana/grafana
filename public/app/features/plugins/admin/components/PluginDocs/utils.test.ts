import { buildDocsUrl, resolveRootRelativeUrl } from './utils';

describe('resolveRootRelativeUrl', () => {
  it('points a root-relative path at grafana.com', () => {
    expect(resolveRootRelativeUrl('/logout')).toBe('https://grafana.com/logout');
  });

  it('leaves absolute, protocol-relative and relative urls alone', () => {
    expect(resolveRootRelativeUrl('https://cdn.example.com/a.png')).toBe('https://cdn.example.com/a.png');
    expect(resolveRootRelativeUrl('//cdn.example.com/a.png')).toBe('//cdn.example.com/a.png');
    expect(resolveRootRelativeUrl('img/a.png')).toBe('img/a.png');
  });
});

describe('buildDocsUrl', () => {
  it('links to the landing page without a doc param', () => {
    expect(buildDocsUrl('/plugins/p')).toBe('/plugins/p?page=documentation');
    expect(buildDocsUrl('/plugins/p', 'index')).toBe('/plugins/p?page=documentation');
  });

  it('encodes each segment of the slug and keeps the slashes', () => {
    expect(buildDocsUrl('/plugins/p', 'a b/c')).toBe('/plugins/p?page=documentation&docPage=a%20b/c');
  });

  it('appends a hash suffix as is and turns a query suffix into extra params', () => {
    expect(buildDocsUrl('/plugins/p', 'setup', '#install')).toBe('/plugins/p?page=documentation&docPage=setup#install');
    expect(buildDocsUrl('/plugins/p', 'setup', '?x=1#y')).toBe('/plugins/p?page=documentation&docPage=setup&x=1#y');
  });
});
