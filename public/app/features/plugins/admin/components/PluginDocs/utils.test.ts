import { buildDocsUrl } from './utils';

describe('buildDocsUrl', () => {
  it('links to the landing page without a doc param', () => {
    expect(buildDocsUrl('/plugins/p')).toBe('/plugins/p?page=documentation');
    expect(buildDocsUrl('/plugins/p', 'index')).toBe('/plugins/p?page=documentation');
  });

  it('encodes each segment of the slug and keeps the slashes', () => {
    expect(buildDocsUrl('/plugins/p', 'a b/c')).toBe('/plugins/p?page=documentation&doc=a%20b/c');
  });

  it('appends a hash suffix as is and turns a query suffix into extra params', () => {
    expect(buildDocsUrl('/plugins/p', 'setup', '#install')).toBe('/plugins/p?page=documentation&doc=setup#install');
    expect(buildDocsUrl('/plugins/p', 'setup', '?x=1#y')).toBe('/plugins/p?page=documentation&doc=setup&x=1#y');
  });
});
