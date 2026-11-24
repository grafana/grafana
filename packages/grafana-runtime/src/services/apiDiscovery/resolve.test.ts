import { config } from '../../config';

import { invalidateAPIDiscovery, setAPIDiscoveryForTesting } from './discovery';
import { resolveAPIBaseURL, resolveAPIBaseURLOutcome, resolveAPIVersion } from './resolve';

const originalNamespace = config.namespace;
const originalUser = config.bootData.user;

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
});

afterAll(() => {
  invalidateAPIDiscovery();
  config.namespace = originalNamespace;
  config.bootData.user = originalUser;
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

  it('returns the cluster-scoped base URL with namespaced: false', async () => {
    await expect(resolveAPIBaseURL('dashboard.grafana.app', ['v1beta1'], { namespaced: false })).resolves.toBe(
      '/apis/dashboard.grafana.app/v1beta1'
    );
  });

  it('returns undefined when no version resolves', async () => {
    await expect(resolveAPIBaseURL('annotation.grafana.app', ['v1beta1'])).resolves.toBeUndefined();
  });
});

describe('resolveAPIBaseURLOutcome', () => {
  it('returns the base URL of a served group', async () => {
    await expect(resolveAPIBaseURLOutcome('dashboard.grafana.app', ['v0alpha1', 'v1beta1'])).resolves.toEqual({
      kind: 'known',
      value: '/apis/dashboard.grafana.app/v1beta1/namespaces/stacks-12345',
    });
  });

  it.each([
    ['is not served', 'annotation.grafana.app'],
    ['is served in no supported version', 'dashboard.grafana.app'],
  ])('is known with no URL when the group %s', async (_, group) => {
    await expect(resolveAPIBaseURLOutcome(group, ['v2'])).resolves.toEqual({ kind: 'known', value: undefined });
  });

  it('is unknown when discovery cannot answer', async () => {
    // Without a session discovery can't ask the server.
    invalidateAPIDiscovery();
    config.bootData.user = undefined as unknown as typeof config.bootData.user;

    await expect(resolveAPIBaseURLOutcome('dashboard.grafana.app', ['v1beta1'])).resolves.toEqual({ kind: 'unknown' });
  });

  it('returns the cluster-scoped base URL with namespaced: false', async () => {
    await expect(
      resolveAPIBaseURLOutcome('dashboard.grafana.app', ['v1beta1'], { namespaced: false })
    ).resolves.toEqual({ kind: 'known', value: '/apis/dashboard.grafana.app/v1beta1' });
  });
});
