import { config } from '../../config';

import { invalidateAPIDiscovery, setAPIDiscoveryForTesting } from './discovery';
import { resolveAPIBaseURL, resolveAPIVersion } from './resolve';

const originalNamespace = config.namespace;
const originalAppSubUrl = config.appSubUrl;

const dashboardGroup = {
  group: 'dashboard.grafana.app',
  versions: ['v1beta1', 'v0alpha1'],
  preferredVersion: 'v1beta1',
};

const folderGroup = {
  group: 'folder.grafana.app',
  versions: ['v1'],
  preferredVersion: 'v1',
};

beforeEach(() => {
  setAPIDiscoveryForTesting([dashboardGroup, folderGroup]);
  config.namespace = 'stacks-12345';
  config.appSubUrl = '';
});

afterAll(() => {
  invalidateAPIDiscovery();
  config.namespace = originalNamespace;
  config.appSubUrl = originalAppSubUrl;
});

describe('resolveAPIVersion', () => {
  it('resolves the version for the requested group', async () => {
    await expect(resolveAPIVersion('dashboard.grafana.app', ['v0alpha1', 'v1beta1'])).resolves.toBe('v1beta1');
    await expect(resolveAPIVersion('folder.grafana.app', ['v1', 'v1beta1'])).resolves.toBe('v1');
  });

  it("returns the caller's version type", async () => {
    const version: 'v1' | 'v1beta1' | undefined = await resolveAPIVersion('folder.grafana.app', ['v1', 'v1beta1']);

    expect(version).toBe('v1');
  });

  it('returns undefined when the group is not served', async () => {
    await expect(resolveAPIVersion('annotation.grafana.app', ['v1beta1'])).resolves.toBeUndefined();
  });

  it('returns undefined when no supported version is served', async () => {
    await expect(resolveAPIVersion('dashboard.grafana.app', ['v2'])).resolves.toBeUndefined();
  });
});

describe('resolveAPIBaseURL', () => {
  it('returns the namespaced base URL by default', async () => {
    await expect(resolveAPIBaseURL('dashboard.grafana.app', ['v1beta1'])).resolves.toBe(
      '/apis/dashboard.grafana.app/v1beta1/namespaces/stacks-12345'
    );
  });

  it('leaves out the sub-path by default', async () => {
    config.appSubUrl = '/grafana';

    await expect(resolveAPIBaseURL('dashboard.grafana.app', ['v1beta1'])).resolves.toBe(
      '/apis/dashboard.grafana.app/v1beta1/namespaces/stacks-12345'
    );
  });

  it('returns the cluster-scoped base URL with namespaced: false', async () => {
    await expect(resolveAPIBaseURL('dashboard.grafana.app', ['v1beta1'], { namespaced: false })).resolves.toBe(
      '/apis/dashboard.grafana.app/v1beta1'
    );
  });

  it('returns undefined when no version resolves', async () => {
    await expect(resolveAPIBaseURL('annotation.grafana.app', ['v1beta1'])).resolves.toBeUndefined();
  });

  describe('with includeSubPath', () => {
    it('returns the URL unchanged when Grafana runs without a sub-path', async () => {
      await expect(resolveAPIBaseURL('dashboard.grafana.app', ['v1beta1'], { includeSubPath: true })).resolves.toBe(
        '/apis/dashboard.grafana.app/v1beta1/namespaces/stacks-12345'
      );
    });

    it('prefixes the URL with the sub-path exactly once', async () => {
      config.appSubUrl = '/grafana';

      await expect(resolveAPIBaseURL('dashboard.grafana.app', ['v1beta1'], { includeSubPath: true })).resolves.toBe(
        '/grafana/apis/dashboard.grafana.app/v1beta1/namespaces/stacks-12345'
      );
    });

    it('prefixes the cluster-scoped URL with the sub-path', async () => {
      config.appSubUrl = '/grafana';

      await expect(
        resolveAPIBaseURL('dashboard.grafana.app', ['v1beta1'], { includeSubPath: true, namespaced: false })
      ).resolves.toBe('/grafana/apis/dashboard.grafana.app/v1beta1');
    });

    it('keeps a sub-path that looks like the API route', async () => {
      config.appSubUrl = '/apis';

      await expect(resolveAPIBaseURL('dashboard.grafana.app', ['v1beta1'], { includeSubPath: true })).resolves.toBe(
        '/apis/apis/dashboard.grafana.app/v1beta1/namespaces/stacks-12345'
      );
    });

    it('returns undefined when no version resolves', async () => {
      config.appSubUrl = '/grafana';

      await expect(
        resolveAPIBaseURL('annotation.grafana.app', ['v1beta1'], { includeSubPath: true })
      ).resolves.toBeUndefined();
    });
  });
});
