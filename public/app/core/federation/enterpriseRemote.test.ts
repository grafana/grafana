import { loadRemote, registerRemotes } from '@module-federation/enhanced/runtime';

import { type LanguageDefinition } from '../internationalization/constants';

import { ENTERPRISE_REMOTE_NAME, loadEnterpriseRemote } from './enterpriseRemote';
import { getEnterpriseRemoteEntry } from './remoteEntry';

jest.mock('@module-federation/enhanced/runtime', () => ({
  loadRemote: jest.fn(),
  registerRemotes: jest.fn(),
}));

const loadRemoteMock = jest.mocked(loadRemote);
const registerRemotesMock = jest.mocked(registerRemotes);

const ENTRY = 'http://localhost:5400/remoteEntry.js';
const enterpriseLoader = jest.fn();

function setup() {
  const languages = [
    { code: 'en-US', name: 'English', loader: { grafana: jest.fn() } },
    { code: 'de-DE', name: 'Deutsch', loader: { grafana: jest.fn() } },
  ] as unknown as LanguageDefinition[];
  const namespaces = ['grafana'];
  return { languages, namespaces };
}

function remoteModules(overrides: { init?: unknown; locales?: unknown } = {}) {
  const init = overrides.init ?? { addExtensionReducers: jest.fn(), init: jest.fn() };
  const locales = overrides.locales ?? {
    ENTERPRISE_I18N_NAMESPACE: 'grafana-enterprise',
    LOCALE_EXTENSIONS: { 'de-DE': enterpriseLoader },
  };
  loadRemoteMock.mockImplementation(async (id: string) => (id.endsWith('/init') ? init : locales) as never);
  return { init: init as { addExtensionReducers: jest.Mock; init: jest.Mock } };
}

describe('loadEnterpriseRemote', () => {
  let warn: jest.SpyInstance;

  beforeEach(() => {
    jest.clearAllMocks();
    warn = jest.spyOn(console, 'warn').mockImplementation(() => {});
  });

  afterEach(() => {
    warn.mockRestore();
    jest.useRealTimers();
  });

  it('registers the remote, adds its locales and namespace, and returns working init functions', async () => {
    const { languages, namespaces } = setup();
    const { init } = remoteModules();

    const remote = await loadEnterpriseRemote({ entry: ENTRY, languages, namespaces });

    expect(registerRemotesMock).toHaveBeenCalledWith([{ name: ENTERPRISE_REMOTE_NAME, entry: ENTRY, type: 'module' }]);
    expect(loadRemoteMock).toHaveBeenCalledWith('grafanaEnterprise/locales');
    expect(loadRemoteMock).toHaveBeenCalledWith('grafanaEnterprise/init');
    expect(namespaces).toEqual(['grafana', 'grafana-enterprise']);
    expect(languages[1].loader['grafana-enterprise']).toBe(enterpriseLoader);
    // Languages without an Enterprise translation get no loader for the namespace.
    expect(languages[0].loader['grafana-enterprise']).toBeUndefined();

    remote?.addExtensionReducers();
    await remote?.init();
    expect(init.addExtensionReducers).toHaveBeenCalledTimes(1);
    expect(init.init).toHaveBeenCalledTimes(1);
    expect(warn).not.toHaveBeenCalled();
  });

  it('warns and returns undefined when the remote is unreachable, leaving languages untouched', async () => {
    const { languages, namespaces } = setup();
    loadRemoteMock.mockRejectedValue(new Error('Failed to fetch dynamically imported module'));

    await expect(loadEnterpriseRemote({ entry: ENTRY, languages, namespaces })).resolves.toBeUndefined();

    expect(warn).toHaveBeenCalledWith(
      expect.stringContaining('Continuing without the Enterprise frontend'),
      expect.any(Error)
    );
    expect(namespaces).toEqual(['grafana']);
    expect(languages[1].loader['grafana-enterprise']).toBeUndefined();
  });

  it('does not apply locales when only the init module fails to load', async () => {
    const { languages, namespaces } = setup();
    loadRemoteMock.mockImplementation(async (id: string) => {
      if (id.endsWith('/init')) {
        throw new Error('boom');
      }
      return { ENTERPRISE_I18N_NAMESPACE: 'grafana-enterprise', LOCALE_EXTENSIONS: {} } as never;
    });

    await expect(loadEnterpriseRemote({ entry: ENTRY, languages, namespaces })).resolves.toBeUndefined();
    expect(namespaces).toEqual(['grafana']);
  });

  it('warns and returns undefined when registering the remote throws', async () => {
    const { languages, namespaces } = setup();
    registerRemotesMock.mockImplementationOnce(() => {
      throw new Error('bad entry');
    });

    await expect(loadEnterpriseRemote({ entry: ENTRY, languages, namespaces })).resolves.toBeUndefined();
    expect(warn).toHaveBeenCalled();
  });

  it('returns undefined after the timeout when the remote never answers, and ignores a late answer', async () => {
    jest.useFakeTimers();
    const { languages, namespaces } = setup();
    let release: (value: never) => void = () => {};
    loadRemoteMock.mockImplementation(() => new Promise((resolve) => (release = resolve)));

    const result = loadEnterpriseRemote({ entry: ENTRY, languages, namespaces, timeoutMs: 500 });
    await jest.advanceTimersByTimeAsync(499);
    expect(warn).not.toHaveBeenCalled();
    await jest.advanceTimersByTimeAsync(2);

    await expect(result).resolves.toBeUndefined();
    expect(warn).toHaveBeenCalledWith(expect.stringContaining('timed out after 500 ms'), expect.any(Error));

    release({ ENTERPRISE_I18N_NAMESPACE: 'late', LOCALE_EXTENSIONS: { 'de-DE': enterpriseLoader } } as never);
    await jest.advanceTimersByTimeAsync(0);
    expect(namespaces).toEqual(['grafana']);
  });

  it.each([
    ['init without functions', { init: {} }],
    ['locales without a namespace', { locales: { LOCALE_EXTENSIONS: {} } }],
    ['no init module', { init: undefined, locales: undefined }],
  ])('returns undefined when the remote has the wrong shape: %s', async (_name, modules) => {
    const { languages, namespaces } = setup();
    loadRemoteMock.mockImplementation(async (id: string) => {
      const m = modules as { init?: unknown; locales?: unknown };
      return (
        id.endsWith('/init') ? m.init : (m.locales ?? { ENTERPRISE_I18N_NAMESPACE: 'x', LOCALE_EXTENSIONS: {} })
      ) as never;
    });

    await expect(loadEnterpriseRemote({ entry: ENTRY, languages, namespaces })).resolves.toBeUndefined();
    expect(namespaces).toEqual(['grafana']);
  });

  it('skips init when addExtensionReducers threw, because init depends on those reducers', async () => {
    const { languages, namespaces } = setup();
    const { init } = remoteModules({
      init: {
        addExtensionReducers: jest.fn(() => {
          throw new Error('reducers');
        }),
        init: jest.fn(),
      },
    });

    const remote = await loadEnterpriseRemote({ entry: ENTRY, languages, namespaces });
    expect(() => remote?.addExtensionReducers()).not.toThrow();
    await expect(remote?.init()).resolves.toBeUndefined();
    expect(init.init).not.toHaveBeenCalled();
    expect(warn).toHaveBeenCalledWith(expect.stringContaining('Skipping the Enterprise init'), '');
  });

  it('waits for asynchronous reducers before init runs', async () => {
    const { languages, namespaces } = setup();
    let finish: () => void = () => {};
    const { init } = remoteModules({
      init: {
        addExtensionReducers: jest.fn(() => new Promise<void>((resolve) => (finish = resolve))),
        init: jest.fn(),
      },
    });

    const remote = await loadEnterpriseRemote({ entry: ENTRY, languages, namespaces });
    const reducers = remote?.addExtensionReducers();
    const ready = remote?.init();
    await Promise.resolve();
    expect(init.init).not.toHaveBeenCalled();

    finish();
    await reducers;
    await ready;
    expect(init.init).toHaveBeenCalledTimes(1);
  });

  it('skips init when asynchronous reducers reject', async () => {
    const { languages, namespaces } = setup();
    const { init } = remoteModules({
      init: { addExtensionReducers: jest.fn(() => Promise.reject(new Error('reducers'))), init: jest.fn() },
    });

    const remote = await loadEnterpriseRemote({ entry: ENTRY, languages, namespaces });
    await expect(remote?.addExtensionReducers()).resolves.toBeUndefined();
    await expect(remote?.init()).resolves.toBeUndefined();
    expect(init.init).not.toHaveBeenCalled();
  });

  it('does not throw when init throws', async () => {
    const { languages, namespaces } = setup();
    const { init } = remoteModules({
      init: {
        addExtensionReducers: jest.fn(),
        init: jest.fn(() => {
          throw new Error('init');
        }),
      },
    });

    const remote = await loadEnterpriseRemote({ entry: ENTRY, languages, namespaces });
    expect(() => remote?.addExtensionReducers()).not.toThrow();
    await expect(remote?.init()).resolves.toBeUndefined();
    expect(init.init).toHaveBeenCalled();
    expect(warn).toHaveBeenCalledWith(expect.stringContaining('threw in init'), expect.any(Error));
  });

  describe('deferred init', () => {
    it('resolves only after the promise returned by the remote init has settled', async () => {
      const { languages, namespaces } = setup();
      let finish: () => void = () => {};
      const done = jest.fn();
      const { init } = remoteModules({
        init: {
          addExtensionReducers: jest.fn(),
          init: jest.fn(() => new Promise<void>((resolve) => (finish = resolve))),
        },
      });

      const remote = await loadEnterpriseRemote({ entry: ENTRY, languages, namespaces });
      await remote?.addExtensionReducers();
      const ready = remote?.init().then(done);
      await Promise.resolve();
      await Promise.resolve();
      expect(init.init).toHaveBeenCalledTimes(1);
      expect(done).not.toHaveBeenCalled();

      finish();
      await ready;
      expect(done).toHaveBeenCalledTimes(1);
      expect(warn).not.toHaveBeenCalled();
    });

    it('warns and resolves when the deferred part rejects, so boot continues', async () => {
      const { languages, namespaces } = setup();
      remoteModules({
        init: {
          addExtensionReducers: jest.fn(),
          init: jest.fn().mockRejectedValue(new Error('Failed to fetch dynamically imported module')),
        },
      });

      const remote = await loadEnterpriseRemote({ entry: ENTRY, languages, namespaces });
      remote?.addExtensionReducers();
      await expect(remote?.init()).resolves.toBeUndefined();

      expect(warn).toHaveBeenCalledWith(
        expect.stringContaining('Continuing with the Enterprise registrations that completed before the failure'),
        expect.objectContaining({ message: 'Failed to fetch dynamically imported module' })
      );
      // The locales and reducers step are not undone by a deferred failure.
      expect(namespaces).toEqual(['grafana', 'grafana-enterprise']);
    });

    it('resolves with a warning when the deferred part never settles', async () => {
      jest.useFakeTimers();
      const { languages, namespaces } = setup();
      remoteModules({
        init: { addExtensionReducers: jest.fn(), init: jest.fn(() => new Promise<void>(() => {})) },
      });

      const remote = await loadEnterpriseRemote({ entry: ENTRY, languages, namespaces, timeoutMs: 500 });
      remote?.addExtensionReducers();
      const ready = remote?.init();
      await jest.advanceTimersByTimeAsync(501);

      await expect(ready).resolves.toBeUndefined();
      expect(warn).toHaveBeenCalledWith(expect.stringContaining('timed out after 500 ms'), expect.any(Error));
    });

    it('accepts a remote whose init returns nothing', async () => {
      const { languages, namespaces } = setup();
      remoteModules({ init: { addExtensionReducers: jest.fn(), init: jest.fn() } });

      const remote = await loadEnterpriseRemote({ entry: ENTRY, languages, namespaces });
      remote?.addExtensionReducers();
      await expect(remote?.init()).resolves.toBeUndefined();
      expect(warn).not.toHaveBeenCalled();
    });
  });
});

describe('getEnterpriseRemoteEntry', () => {
  const globals = globalThis as { __GF_MF_REMOTE_ENTRY__?: unknown };

  afterEach(() => {
    delete globals.__GF_MF_REMOTE_ENTRY__;
    delete window.__grafana_enterprise_remote;
  });

  it('is undefined when the build did not define a remote entry (flag off)', () => {
    expect(getEnterpriseRemoteEntry()).toBeUndefined();
  });

  it('is undefined for an empty value', () => {
    globals.__GF_MF_REMOTE_ENTRY__ = '';
    expect(getEnterpriseRemoteEntry()).toBeUndefined();
  });

  it('returns the configured URL', () => {
    globals.__GF_MF_REMOTE_ENTRY__ = ENTRY;
    expect(getEnterpriseRemoteEntry()).toBe(ENTRY);
  });

  it('prefers the entry the page names over the build-time URL', () => {
    globals.__GF_MF_REMOTE_ENTRY__ = ENTRY;
    window.__grafana_enterprise_remote = 'https://cdn.example/grafana/1.2.3/public/build/enterprise/remoteEntry.abc.js';
    expect(getEnterpriseRemoteEntry()).toBe(
      'https://cdn.example/grafana/1.2.3/public/build/enterprise/remoteEntry.abc.js'
    );
  });

  it('resolves a relative entry from the page against the page base URL', () => {
    window.__grafana_enterprise_remote = 'public/build/enterprise/remoteEntry.abc.js';
    expect(getEnterpriseRemoteEntry()).toBe(
      new URL('public/build/enterprise/remoteEntry.abc.js', document.baseURI).href
    );
    expect(getEnterpriseRemoteEntry()).toMatch(/^https?:\/\//);
  });

  it('ignores an empty entry from the page', () => {
    window.__grafana_enterprise_remote = '';
    expect(getEnterpriseRemoteEntry()).toBeUndefined();
  });
});
