import { type AppPluginConfig } from '@grafana/data';
import { addResourceBundle, changeLanguage, getI18nInstance } from '@grafana/i18n/internal';
import { type AppManifest, type AppManifestKind, AppManifestKindScope } from '@grafana/runtime';
import { setAPIDiscoveryForTesting, setAppManifestsForTesting, setAppPluginMetas } from '@grafana/runtime/internal';
import { contextSrv } from 'app/core/services/context_srv';

import { findKind } from './coreKinds';
import { kindsFromManifest, loadManifestKinds } from './manifestKinds';

const group = 'myapp.ext.grafana.app';

function kindsOf(kinds: AppManifestKind[]) {
  return kindsFromManifest(manifest(kinds).spec, 'v1');
}

function manifest(kinds: AppManifestKind[], spec: Partial<AppManifest['spec']> = {}): AppManifest {
  return { spec: { appName: 'my-app', group, versions: [{ name: 'v1', kinds }], ...spec } };
}

const widget: AppManifestKind = {
  kind: 'Widget',
  plural: 'Widgets',
  resource: 'widgets',
  scope: AppManifestKindScope.Namespaced,
  extensions: {
    ui: {
      icon: 'apps',
      route: '/a/my-app/widgets/{name}',
      createRoute: '/a/my-app/widgets/new',
      label: 'widget',
      labelPlural: 'widgets',
    },
  },
};

describe('kindsFromManifest', () => {
  it('builds a kind from the UI fields of a plugin manifest', () => {
    const [kind] = kindsOf([widget]);

    expect(kind).toMatchObject({
      group,
      kind: 'Widget',
      resource: 'widgets',
      folderScoped: true,
      icon: 'apps',
    });
    expect(kind.getLabel({ upperFirst: false })).toBe('widget');
    expect(kind.getPluralLabel({ upperFirst: false })).toBe('widgets');
    expect(kind.getRoute?.('a b/c')).toBe('/a/my-app/widgets/a%20b%2Fc');
  });

  it('falls back to the kind, its plural and a default icon without UI fields', () => {
    const [kind] = kindsOf([
      { kind: 'Gadget', plural: 'Gadgets', resource: 'gadgets', scope: AppManifestKindScope.Cluster },
    ]);

    expect(kind.getLabel({ upperFirst: false })).toBe('Gadget');
    expect(kind.getPluralLabel({ upperFirst: false })).toBe('Gadgets');
    expect(kind.icon).toBe('cube');
    expect(kind.folderScoped).toBe(false);
    expect(kind.getRoute).toBeUndefined();
  });

  it('falls back to the kind with an s without a plural', () => {
    const [kind] = kindsOf([{ kind: 'Gadget', resource: 'gadgets', scope: AppManifestKindScope.Cluster }]);

    expect(kind.getPluralLabel({ upperFirst: false })).toBe('Gadgets');
  });

  it.each<[AppManifestKindScope, boolean | undefined, boolean]>([
    [AppManifestKindScope.Namespaced, undefined, true],
    [AppManifestKindScope.Namespaced, false, false],
    [AppManifestKindScope.Cluster, true, false],
  ])('gives a %s kind with folderScoped %s a folderScoped of %s', (scope, folderScoped, expected) => {
    const [kind] = kindsOf([{ ...widget, scope, folderScoped }]);

    expect(kind.folderScoped).toBe(expected);
  });

  it('reads the version it is given, and no kinds without one', () => {
    const versions = [
      { name: 'v1', kinds: [{ ...widget, kind: 'Old' }] },
      { name: 'v2', kinds: [widget] },
    ];

    const { spec } = manifest([], { versions });

    expect(kindsFromManifest(spec, 'v1').map(({ kind }) => kind)).toEqual(['Old']);
    expect(kindsFromManifest(spec, undefined)).toEqual([]);
  });

  it('skips a kind without a resource, which the server does not serve', () => {
    const gadget: AppManifestKind = { kind: 'Gadget', plural: 'Gadgets', scope: AppManifestKindScope.Namespaced };

    expect(kindsOf([widget, gadget]).map(({ kind }) => kind)).toEqual(['Widget']);
  });

  it('translates the labels in the namespace of the plugin', async () => {
    addResourceBundle('fr-FR', 'my-app', { [`${group}/Widget_one`]: 'gadget', [`${group}/Widget_other`]: 'gadgets' });
    await changeLanguage('fr-FR');
    const [kind] = kindsOf([widget]);
    const labels = [kind.getLabel(), kind.getPluralLabel()];
    getI18nInstance().removeResourceBundle('fr-FR', 'my-app');
    await changeLanguage('en-US');

    expect(labels).toEqual(['Gadget', 'Gadgets']);
  });

  it.each([
    ['another app', '/a/other-app/widgets/{name}'],
    ['a path that leaves the app', '/a/my-app/../admin/{name}'],
    ['an encoded path that leaves the app', '/a/my-app/%2e%2e/admin/{name}'],
    ['a backslash path that leaves the app', '/a/my-app/..\\admin/{name}'],
    ['a route without the name', '/a/my-app/widgets'],
  ])('ignores a route to %s', (_, route) => {
    const [kind] = kindsOf([{ ...widget, extensions: { ui: { route } } }]);

    expect(kind.getRoute).toBeUndefined();
  });
});

describe('getCreateRoute', () => {
  const action = `${group}/widgets:create`;
  const folderAccess = { accessControl: { [action]: true } };

  afterEach(() => {
    jest.restoreAllMocks();
  });

  function createRoute(kind: AppManifestKind = widget) {
    return kindsOf([kind])[0].getCreateRoute;
  }

  it('gives the create page to a user with the create action of the kind', () => {
    const hasPermission = jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);

    expect(createRoute()?.()).toBe('/a/my-app/widgets/new');
    expect(hasPermission).toHaveBeenCalledWith(action);
  });

  it('gives no create page to a user without the action', () => {
    jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(false);

    expect(createRoute()?.()).toBeUndefined();
  });

  it('ignores the folder, because the create page takes none', () => {
    jest.spyOn(contextSrv, 'hasPermissionInMetadata').mockReturnValue(false);
    jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);

    expect(createRoute()?.({ folderUid: 'f1', folderAccess })).toBe('/a/my-app/widgets/new');
  });

  it('ignores a create route outside the app', () => {
    const outside = { ...widget, extensions: { ui: { createRoute: '/a/my-app/%2e%2e/admin/new' } } };

    expect(createRoute(outside)).toBeUndefined();
  });
});

describe('loadManifestKinds', () => {
  function load(manifests: AppManifest[], preferredVersion = 'v1') {
    setAPIDiscoveryForTesting(
      manifests.map(({ spec }) => ({ group: spec.group, versions: ['v1', 'v2'], preferredVersion }))
    );
    setAppManifestsForTesting(manifests);
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    setAppPluginMetas({ 'my-app': { id: 'my-app' } as AppPluginConfig });
    return loadManifestKinds();
  }

  it('adds the kinds from the app manifests to the registry', async () => {
    await load([manifest([widget])]);

    expect(findKind(group, 'Widget')?.resource).toBe('widgets');
  });

  it('reads the version that discovery prefers', async () => {
    const versions = [
      { name: 'v1', kinds: [{ ...widget, kind: 'Older' }] },
      { name: 'v2', kinds: [{ ...widget, kind: 'Newer' }] },
    ];

    await load([manifest([], { versions })], 'v2');

    expect(findKind(group, 'Newer')).toBeDefined();
    expect(findKind(group, 'Older')).toBeUndefined();
  });

  it('skips the manifests of core apps and of plugins this instance has not installed', async () => {
    await load([
      manifest([{ ...widget, kind: 'Core' }], { appName: 'dashboard', group: 'dashboard.grafana.app' }),
      manifest([{ ...widget, kind: 'Other' }], { appName: 'other-app', group: 'otherapp.ext.grafana.app' }),
    ]);

    expect(findKind('dashboard.grafana.app', 'Core')).toBeUndefined();
    expect(findKind('otherapp.ext.grafana.app', 'Other')).toBeUndefined();
  });
});
