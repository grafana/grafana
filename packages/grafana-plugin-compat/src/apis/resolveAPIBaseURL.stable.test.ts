import { config, resolveAPIBaseURL as stableResolveAPIBaseURL, getBackendSrv } from '@grafana/runtime';

import { resolveAPIBaseURL } from './resolveAPIBaseURL';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  resolveAPIBaseURL: jest.fn(),
  getBackendSrv: jest.fn(),
}));

const mockStableResolveAPIBaseURL = jest.mocked(stableResolveAPIBaseURL);
const originalAppSubUrl = config.appSubUrl;

describe('resolveAPIBaseURL', () => {
  beforeEach(() => {
    jest.resetAllMocks();
    config.appSubUrl = '/grafana';
    mockStableResolveAPIBaseURL.mockResolvedValue('/apis/dashboard.grafana.app/v1beta1');
  });

  afterAll(() => {
    config.appSubUrl = originalAppSubUrl;
  });

  it('should prefer the stable export', async () => {
    const supported = ['v1beta1'];

    await expect(resolveAPIBaseURL('dashboard.grafana.app', supported, { namespaced: false })).resolves.toBe(
      '/apis/dashboard.grafana.app/v1beta1'
    );

    expect(mockStableResolveAPIBaseURL).toHaveBeenCalledWith('dashboard.grafana.app', supported, {
      namespaced: false,
    });
    expect(getBackendSrv).not.toHaveBeenCalled();
  });

  it('should add the sub-path itself, so hosts whose export lacks includeSubPath still get it', async () => {
    await expect(
      resolveAPIBaseURL('dashboard.grafana.app', ['v1beta1'], { includeSubPath: true, namespaced: false })
    ).resolves.toBe('/grafana/apis/dashboard.grafana.app/v1beta1');

    expect(mockStableResolveAPIBaseURL).toHaveBeenCalledWith('dashboard.grafana.app', ['v1beta1'], {
      namespaced: false,
    });
  });

  it('should resolve undefined with includeSubPath when the stable export does', async () => {
    mockStableResolveAPIBaseURL.mockResolvedValue(undefined);

    await expect(
      resolveAPIBaseURL('dashboard.grafana.app', ['v1beta1'], { includeSubPath: true })
    ).resolves.toBeUndefined();
  });
});
