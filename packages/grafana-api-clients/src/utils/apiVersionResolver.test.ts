import { getBackendSrv } from '@grafana/runtime';

import { APIVersionResolver } from './apiVersionResolver';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: jest.fn(),
}));

const GROUP = 'example.grafana.app';

function discovery(versions: string[], preferred?: string) {
  return {
    name: GROUP,
    versions: versions.map((version) => ({ groupVersion: `${GROUP}/${version}`, version })),
    preferredVersion: preferred ? { groupVersion: `${GROUP}/${preferred}`, version: preferred } : undefined,
  };
}

describe('APIVersionResolver', () => {
  const get = jest.fn();
  let resolver: APIVersionResolver<'v1' | 'v1beta1'>;

  beforeEach(() => {
    get.mockReset();
    jest.mocked(getBackendSrv).mockReturnValue({ ...getBackendSrv(), get });
    resolver = new APIVersionResolver<'v1' | 'v1beta1'>(GROUP, 'v1', 'v1beta1');
  });

  it.each([
    {
      desc: 'the stable version when the server prefers it',
      versions: ['v1', 'v1beta1'],
      preferred: 'v1',
      expected: 'v1',
    },
    {
      desc: 'the beta version when the server prefers it, even though stable is served',
      versions: ['v1', 'v1beta1'],
      preferred: 'v1beta1',
      expected: 'v1beta1',
    },
    {
      desc: 'the stable version when it is served and the server prefers neither',
      versions: ['v2', 'v1', 'v1beta1'],
      preferred: 'v2',
      expected: 'v1',
    },
    {
      desc: 'the stable version when it is served and the server names no preference',
      versions: ['v1', 'v1beta1'],
      preferred: undefined,
      expected: 'v1',
    },
    {
      desc: 'the beta version when stable is not served',
      versions: ['v2', 'v1beta1'],
      preferred: 'v2',
      expected: 'v1beta1',
    },
  ])('resolves to $desc', async ({ versions, preferred, expected }) => {
    get.mockResolvedValue(discovery(versions, preferred));

    await expect(resolver.resolve()).resolves.toBe(expected);
  });

  it('asks the group discovery endpoint, without an error alert', async () => {
    get.mockResolvedValue(discovery(['v1beta1']));

    await resolver.resolve();

    expect(get).toHaveBeenCalledWith('/apis/example.grafana.app/', undefined, undefined, { showErrorAlert: false });
  });

  it('caches the resolved version so discovery runs once', async () => {
    get.mockResolvedValue(discovery(['v1', 'v1beta1']));

    await resolver.resolve();
    await resolver.resolve();

    expect(get).toHaveBeenCalledTimes(1);
  });

  it('shares one discovery request between concurrent callers', async () => {
    get.mockResolvedValue(discovery(['v1', 'v1beta1']));

    const results = await Promise.all([resolver.resolve(), resolver.resolve()]);

    expect(results).toEqual(['v1', 'v1']);
    expect(get).toHaveBeenCalledTimes(1);
  });

  it('does not cache a failed discovery, so the next call retries', async () => {
    get.mockRejectedValueOnce(new Error('network'));

    await expect(resolver.resolve()).resolves.toBe('v1beta1');

    get.mockResolvedValue(discovery(['v1', 'v1beta1']));

    await expect(resolver.resolve()).resolves.toBe('v1');
    expect(get).toHaveBeenCalledTimes(2);
  });
});
