import { getDefaultView, routerViewFor } from './defaultView';

describe('getDefaultView', () => {
  afterEach(() => {
    document.head.innerHTML = '';
  });

  it('reads the view the server tagged the page with', () => {
    document.head.innerHTML = '<meta name="swagger-default-view" content="status" />';

    expect(getDefaultView(document)).toBe('status');
  });

  it('is null for a page the server did not tag', () => {
    document.head.innerHTML = '<meta name="viewport" content="width=device-width" />';

    expect(getDefaultView(document)).toBeNull();
  });

  it('is null for a tag with no view', () => {
    document.head.innerHTML = '<meta name="swagger-default-view" content="" />';

    expect(getDefaultView(document)).toBeNull();
  });
});

describe('routerViewFor', () => {
  it.each([
    { desc: 'the URL names a view', search: '?router=manifests', defaultView: 'status', want: 'manifests' },
    { desc: 'the URL names the router, with no view', search: '?router=', defaultView: 'status', want: '' },
    { desc: 'the URL has no view and the page has a default', search: '', defaultView: 'status', want: 'status' },
    { desc: 'the URL has other parameters only', search: '?tab=groups', defaultView: 'status', want: 'status' },
    { desc: 'neither names a view', search: '', defaultView: null, want: null },
    {
      desc: 'the URL names a view and the page has no default',
      search: '?router=status',
      defaultView: null,
      want: 'status',
    },
  ])('is $want when $desc', ({ search, defaultView, want }) => {
    expect(routerViewFor(search, defaultView)).toBe(want);
  });
});
