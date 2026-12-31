import { clearPinnedService, getPinnedService, PINNED_SERVICE_STORAGE_KEY, setPinnedService } from './pinnedService';

describe('pinned service', () => {
  beforeEach(() => {
    window.localStorage.clear();
    // The in-memory fallback of the store outlives a test, so drop it as well.
    clearPinnedService();
  });

  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('has no pinned service before anything is stored', () => {
    expect(getPinnedService()).toBeUndefined();
  });

  it('returns the name, environment, site and namespace that were pinned', () => {
    setPinnedService({ name: 'banking', env: 'production', site: 'us-east', namespace: 'shop' });

    expect(getPinnedService()).toEqual({ name: 'banking', env: 'production', site: 'us-east', namespace: 'shop' });
  });

  it('keeps two pins that differ only in site apart', () => {
    setPinnedService({ name: 'banking', env: 'production', site: 'us-east', namespace: 'shop' });
    expect(getPinnedService()?.site).toBe('us-east');

    setPinnedService({ name: 'banking', env: 'production', site: 'eu-west', namespace: 'shop' });
    expect(getPinnedService()?.site).toBe('eu-west');
  });

  it('reads a pin stored before sites were recorded, with no site', () => {
    window.localStorage.setItem(PINNED_SERVICE_STORAGE_KEY, '{"name":"banking","env":"production","namespace":"shop"}');

    expect(getPinnedService()).toEqual({ name: 'banking', env: 'production', site: undefined, namespace: 'shop' });
  });

  it('returns a service pinned with only a name', () => {
    setPinnedService({ name: 'banking' });

    expect(getPinnedService()).toEqual({ name: 'banking', env: undefined, site: undefined, namespace: undefined });
  });

  it('replaces the earlier pin when another service is pinned', () => {
    setPinnedService({ name: 'banking', env: 'production' });
    setPinnedService({ name: 'checkout', env: 'staging' });

    expect(getPinnedService()).toEqual({ name: 'checkout', env: 'staging', site: undefined, namespace: undefined });
  });

  it('removes the pin when cleared', () => {
    setPinnedService({ name: 'banking' });

    clearPinnedService();

    expect(getPinnedService()).toBeUndefined();
  });

  it.each([
    { desc: 'text that is not JSON', stored: 'not json' },
    { desc: 'a JSON number', stored: '42' },
    { desc: 'JSON null', stored: 'null' },
    { desc: 'an object without a name', stored: '{"env":"prod"}' },
    { desc: 'an empty name', stored: '{"name":""}' },
    { desc: 'a name that is not a string', stored: '{"name":7}' },
  ])('treats $desc in storage as no pin', ({ stored }) => {
    window.localStorage.setItem(PINNED_SERVICE_STORAGE_KEY, stored);

    expect(getPinnedService()).toBeUndefined();
  });

  it('drops an environment, site or namespace that is empty or not a string', () => {
    window.localStorage.setItem(PINNED_SERVICE_STORAGE_KEY, '{"name":"banking","env":5,"site":"","namespace":false}');

    expect(getPinnedService()).toEqual({ name: 'banking', env: undefined, site: undefined, namespace: undefined });
  });

  it('keeps the pin for the page lifetime when localStorage is unavailable', () => {
    jest.spyOn(window, 'localStorage', 'get').mockImplementation(() => {
      throw new DOMException('denied', 'SecurityError');
    });

    setPinnedService({ name: 'banking', env: 'production' });

    expect(getPinnedService()).toEqual({ name: 'banking', env: 'production', site: undefined, namespace: undefined });
  });
});
