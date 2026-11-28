import { isOwnPluginUrl, isSafeIconName, isSafeResourceRef } from './safe';

describe('isOwnPluginUrl', () => {
  it.each([
    '/a/acme-app',
    '/a/acme-app/settings',
    '/a/acme-app?tab=x',
    '/plugins/acme-app?page=config',
    '/a/acme-app#top',
  ])('accepts %s', (url) => expect(isOwnPluginUrl('acme-app', url)).toBe(true));

  it.each([
    '/a/acme-app/../../admin/users',
    '/a/acme-app/%2e%2e/%2e%2e/admin',
    '/plugins/acme-app/../../admin',
    '/a/acme-app/..;/api/user',
    '/a/acme-app\\evil',
    '/a/acme-app/a\nb',
    '/a/acme-app-evil/settings',
    '/a/other-app/settings',
    'https://example.com/a/acme-app',
    '//example.com/a/acme-app',
    'javascript:alert(1)',
    `/a/acme-app/${'x'.repeat(600)}`,
  ])('refuses %s', (url) => expect(isOwnPluginUrl('acme-app', url)).toBe(false));
});

describe('isSafeIconName', () => {
  it('accepts real icons and refuses names that only a plain-object lookup would accept', () => {
    expect(isSafeIconName('cog')).toBe(true);
    expect(isSafeIconName('ai-sparkle')).toBe(true);
    expect(
      ['__proto__', 'constructor', 'toString', 'hasOwnProperty', 'not-an-icon', 7, undefined].map(isSafeIconName)
    ).toEqual([false, false, false, false, false, false, false]);
  });
});

describe('isSafeResourceRef', () => {
  const ref = { group: 'preferences.grafana.app', version: 'v1', resource: 'preferences', name: 'namespace' };

  it('accepts references in Kubernetes name syntax', () => {
    expect(isSafeResourceRef(ref)).toBe(true);
    expect(isSafeResourceRef({ group: 'acme-app', version: 'v0alpha1', resource: 'app', name: 'instance' })).toBe(true);
  });

  it.each([
    { ...ref, group: 'Preferences.grafana.app' },
    { ...ref, group: 'a..b' },
    { ...ref, version: '1' },
    { ...ref, version: 'v1/../v2' },
    { ...ref, resource: 'preferences/namespace' },
    { ...ref, resource: 'a.b' },
    { ...ref, name: '..' },
    { ...ref, name: 'a%2fb' },
    { ...ref, name: 'a'.repeat(254) },
    { group: 'g', version: 'v1', resource: 'r' },
    'preferences.grafana.app/v1/preferences/namespace',
    null,
    [],
  ])('refuses %j', (value) => expect(isSafeResourceRef(value)).toBe(false));
});
