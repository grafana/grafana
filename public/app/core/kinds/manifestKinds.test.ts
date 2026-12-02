import { type AppPluginConfig } from '@grafana/data';
import { addResourceBundle, changeLanguage, getI18nInstance } from '@grafana/i18n/internal';
import { type AppManifest, type AppManifestKind } from '@grafana/runtime';
import { setAPIDiscoveryForTesting, setAppManifestsForTesting, setAppPluginMetas } from '@grafana/runtime/internal';
import { contextSrv } from 'app/core/services/context_srv';

import { findKind } from './coreKinds';
import { kindsFromManifests, loadManifestKinds } from './manifestKinds';

const group = 'myapp.ext.grafana.app';
const installed = new Set(['my-app']);
const preferred = new Map([[group, 'v1']]);

function manifest(kinds: AppManifestKind[], spec: Partial<AppManifest['spec']> = {}): AppManifest {
  return { spec: { appName: 'my-app', group, versions: [{ name: 'v1', kinds }], ...spec } };
}

const widget: AppManifestKind = {
  kind: 'Widget',
  plural: 'Widgets',
  resource: 'widgets',
  scope: 'Namespaced',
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

describe('kindsFromManifests', () => {
  it('builds a kind from the UI fields of a plugin manifest', () => {
    const [kind] = kindsFromManifests([manifest([widget])], installed, preferred);

    expect(kind).toMatchObject({
      group,
      kind: 'Widget',
      resource: 'widgets',
      folderScoped: true,
      icon: 'apps',
    });
    expect(kind.getLabel()).toBe('Widget');
    expect(kind.getPluralLabel({ upperFirst: false })).toBe('widgets');
    expect(kind.getRoute?.('a b/c')).toBe('/a/my-app/widgets/a%20b%2Fc');
  });

  it('falls back to the kind, its plural and a default icon without UI fields', () => {
    const [kind] = kindsFromManifests(
      [manifest([{ kind: 'Gadget', plural: 'Gadgets', resource: 'gadgets', scope: 'Cluster' }])],
      installed,
      preferred
    );

    expect(kind.getLabel({ upperFirst: false })).toBe('Gadget');
    expect(kind.getPluralLabel({ upperFirst: false })).toBe('Gadgets');
    expect(kind.icon).toBe('cube');
    expect(kind.folderScoped).toBe(false);
    expect(kind.getRoute).toBeUndefined();
  });

  it.each<[AppManifestKind['scope'], boolean | undefined, boolean]>([
    ['Namespaced', undefined, true],
    ['Namespaced', false, false],
    ['Cluster', true, false],
  ])('gives a %s kind with folderScoped %s a folderScoped of %s', (scope, folderScoped, expected) => {
    const [kind] = kindsFromManifests([manifest([{ ...widget, scope, folderScoped }])], installed, preferred);

    expect(kind.folderScoped).toBe(expected);
  });

  it('reads the version that discovery prefers, and skips a group that discovery does not serve', () => {
    const versions = [
      { name: 'v1', kinds: [{ ...widget, kind: 'Old' }] },
      { name: 'v2', kinds: [widget] },
    ];

    const [kind] = kindsFromManifests([manifest([], { versions })], installed, preferred);

    expect(kind.kind).toBe('Old');
    expect(kindsFromManifests([manifest([widget])], installed, new Map())).toEqual([]);
  });

  it('skips a kind without a resource, which the server does not serve', () => {
    const gadget: AppManifestKind = { kind: 'Gadget', plural: 'Gadgets', scope: 'Namespaced' };

    expect(kindsFromManifests([manifest([widget, gadget])], installed, preferred).map(({ kind }) => kind)).toEqual([
      'Widget',
    ]);
  });

  it('skips core groups and plugins this instance has not installed', () => {
    const core = manifest([widget], { group: 'dashboard.grafana.app' });
    const notInstalled = manifest([widget], { appName: 'other-app', group: 'otherapp.ext.grafana.app' });

    expect(kindsFromManifests([core, notInstalled], installed, preferred)).toEqual([]);
  });

  it('finds the installed plugin by the name of its group', () => {
    const [kind] = kindsFromManifests([manifest([widget], { appName: 'other-name' })], new Set(['myapp']), preferred);

    expect(kind.getRoute).toBeUndefined();
    expect(kind.resource).toBe('widgets');
  });

  it('translates the labels in the namespace of the installed plugin', async () => {
    addResourceBundle('fr-FR', 'myapp', { [`${group}/Widget_one`]: 'gadget', [`${group}/Widget_other`]: 'gadgets' });
    await changeLanguage('fr-FR');
    const [kind] = kindsFromManifests([manifest([widget], { appName: 'other-name' })], new Set(['myapp']), preferred);
    const labels = [kind.getLabel(), kind.getPluralLabel()];
    getI18nInstance().removeResourceBundle('fr-FR', 'myapp');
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
    const [kind] = kindsFromManifests([manifest([{ ...widget, extensions: { ui: { route } } }])], installed, preferred);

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
    return kindsFromManifests([manifest([kind])], installed, preferred)[0].getCreateRoute;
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

  it('checks the action in the given folder for a kind in folders, and ignores the folder otherwise', () => {
    const inFolder = jest.spyOn(contextSrv, 'hasPermissionInMetadata').mockReturnValue(true);
    jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(false);

    expect(createRoute()?.({ folderAccess })).toBe('/a/my-app/widgets/new');
    expect(inFolder).toHaveBeenCalledWith(action, folderAccess);
    expect(createRoute({ ...widget, folderScoped: false })?.({ folderAccess })).toBeUndefined();
  });

  it('ignores a create route outside the app', () => {
    const outside = { ...widget, extensions: { ui: { createRoute: '/a/my-app/%2e%2e/admin/new' } } };

    expect(createRoute(outside)).toBeUndefined();
  });
});

describe('loadManifestKinds', () => {
  it('adds the kinds from the app manifests to the registry', async () => {
    setAPIDiscoveryForTesting([{ group, versions: ['v1'], preferredVersion: 'v1' }]);
    setAppManifestsForTesting([manifest([widget])]);
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    setAppPluginMetas({ 'my-app': { id: 'my-app' } as AppPluginConfig });

    await loadManifestKinds();

    expect(findKind(group, 'Widget')?.resource).toBe('widgets');
  });
});
