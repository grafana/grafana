/* eslint-disable no-restricted-imports */
import i18n from 'i18next';
import { initReactI18next, setDefaults, setI18n } from 'react-i18next';

import { DEFAULT_LANGUAGE } from './constants';
import {
  addResourceBundle,
  changeLanguage,
  getLanguage,
  loadNamespacedResources,
  initDefaultI18nInstance,
  initDefaultReactI18nInstance,
  initializeI18n,
  initPluginTranslations,
  t,
} from './i18n';
import { type ResourceLoader } from './types';

jest.mock('react-i18next', () => ({
  getI18n: () => i18n,
  initReactI18next: jest.requireActual('react-i18next').initReactI18next,
  setDefaults: jest.fn(),
  setI18n: jest.fn(),
}));

describe('i18n', () => {
  beforeEach(() => {
    jest.resetAllMocks();
  });

  describe('loadNamespacedResources', () => {
    it('should load all resources for a plugin', async () => {
      const loaders: ResourceLoader[] = [
        () => Promise.resolve({ hello: 'Bonjour' }),
        () => Promise.resolve({ i18n: 'i18n' }),
      ];
      const addResourceBundleSpy = jest.spyOn(i18n, 'addResourceBundle');

      await loadNamespacedResources('test', 'fr-FR', loaders);

      expect(addResourceBundleSpy).toHaveBeenCalledTimes(2);
      expect(addResourceBundleSpy).toHaveBeenNthCalledWith(1, 'fr-FR', 'test', { hello: 'Bonjour' }, true, false);
      expect(addResourceBundleSpy).toHaveBeenNthCalledWith(2, 'fr-FR', 'test', { i18n: 'i18n' }, true, false);
    });

    it('should load all resources for a plugin even if a loader throws', async () => {
      const loaders: ResourceLoader[] = [
        () => Promise.reject({ hello: 'Bonjour' }),
        () => Promise.resolve({ i18n: 'i18n' }),
      ];
      jest.spyOn(console, 'error').mockImplementation();
      const addResourceBundleSpy = jest.spyOn(i18n, 'addResourceBundle');

      await loadNamespacedResources('test', 'fr-FR', loaders);

      expect(addResourceBundleSpy).toHaveBeenCalledTimes(1);
      expect(addResourceBundleSpy).toHaveBeenCalledWith('fr-FR', 'test', { i18n: 'i18n' }, true, false);
    });

    it('should not load resources if no loaders are provided', async () => {
      const loaders: ResourceLoader[] = [];
      const addResourceBundleSpy = jest.spyOn(i18n, 'addResourceBundle');

      await loadNamespacedResources('test', 'fr-FR', loaders);

      expect(addResourceBundleSpy).toHaveBeenCalledTimes(0);
    });

    it('should load resources for pseudo locale', async () => {
      const loaders: ResourceLoader[] = [jest.fn(() => Promise.resolve({ hello: 'Hi' }))];
      const addResourceBundleSpy = jest.spyOn(i18n, 'addResourceBundle');

      await loadNamespacedResources('test', 'pseudo', loaders);

      expect(loaders[0]).toHaveBeenCalled();
      expect(addResourceBundleSpy).toHaveBeenCalledWith('en-US', 'test', { hello: 'Hi' }, true, false);
    });

    it('should not load resources for the default language', async () => {
      const loaders: ResourceLoader[] = [
        jest.fn(() => Promise.resolve({ hello: 'Hi' })),
        jest.fn(() => Promise.resolve({ i18n: 'i18n' })),
      ];
      const addResourceBundleSpy = jest.spyOn(i18n, 'addResourceBundle');

      await loadNamespacedResources('test', 'en-US', loaders);

      expect(loaders[0]).not.toHaveBeenCalled();
      expect(loaders[1]).not.toHaveBeenCalled();
      expect(addResourceBundleSpy).not.toHaveBeenCalled();
    });
  });

  describe('initDefaultI18nInstance', () => {
    it('should not initialize the i18n instance if the resources are already initialized', async () => {
      const useSpy = jest.spyOn(i18n, 'use').mockImplementation();
      const initSpy = jest.spyOn(i18n, 'init').mockImplementation();

      await initDefaultI18nInstance();

      expect(useSpy).not.toHaveBeenCalled(); // not called because the resources are already initialized in public/test/setupTests.ts
      expect(initSpy).not.toHaveBeenCalled(); // not called because the resources are already initialized in public/test/setupTests.ts
    });

    it('should initialize the i18n instance if the resources are not initialized', async () => {
      jest.replaceProperty(i18n, 'options', { resources: undefined });
      const useSpy = jest.spyOn(i18n, 'use').mockImplementation(() => i18n);
      const initSpy = jest.spyOn(i18n, 'init').mockImplementation();

      await initDefaultI18nInstance();

      expect(useSpy).toHaveBeenCalledTimes(1);
      expect(useSpy).toHaveBeenCalledWith(initReactI18next);
      expect(initSpy).toHaveBeenCalledTimes(1);
      expect(initSpy).toHaveBeenCalledWith({
        resources: {},
        returnEmptyString: false,
        lng: DEFAULT_LANGUAGE,
      });
    });
  });

  describe('initDefaultReactI18nInstance', () => {
    it('should not initialize the react i18n instance if the react options are already initialized', async () => {
      jest.replaceProperty(i18n, 'options', { react: {} });

      initDefaultReactI18nInstance();

      expect(setDefaults).not.toHaveBeenCalled();
      expect(setI18n).not.toHaveBeenCalled();
    });

    it('should initialize the react i18n instance if the react options are not initialized', async () => {
      jest.replaceProperty(i18n, 'options', { react: undefined });

      initDefaultReactI18nInstance();

      expect(setDefaults).toHaveBeenCalledTimes(1);
      expect(setDefaults).toHaveBeenCalledWith({});
      expect(setI18n).toHaveBeenCalledTimes(1);
      expect(setI18n).toHaveBeenCalledWith(i18n);
    });
  });

  describe('initPluginTranslations', () => {
    it('should not initialize the i18n instance and the react i18n instance if they are already initialized', async () => {
      const loaders: ResourceLoader[] = [
        () => Promise.resolve({ hello: 'Bonjour' }),
        () => Promise.resolve({ i18n: 'i18n' }),
      ];
      const addResourceBundleSpy = jest.spyOn(i18n, 'addResourceBundle');
      const useSpy = jest.spyOn(i18n, 'use').mockImplementation();
      const initSpy = jest.spyOn(i18n, 'init').mockImplementation();
      jest.replaceProperty(i18n, 'options', { react: {}, resources: {} });
      jest.replaceProperty(i18n, 'resolvedLanguage', 'fr-FR');

      const { language } = await initPluginTranslations('test', loaders);

      expect(language).toBe('fr-FR');
      expect(useSpy).not.toHaveBeenCalled();
      expect(initSpy).not.toHaveBeenCalled();
      expect(setDefaults).not.toHaveBeenCalled();
      expect(setI18n).not.toHaveBeenCalled();
      expect(addResourceBundleSpy).toHaveBeenCalledTimes(2);
      expect(addResourceBundleSpy).toHaveBeenNthCalledWith(1, 'fr-FR', 'test', { hello: 'Bonjour' }, true, false);
      expect(addResourceBundleSpy).toHaveBeenNthCalledWith(2, 'fr-FR', 'test', { i18n: 'i18n' }, true, false);
    });

    it('should initialize the i18n instance and the react i18n instance if they are not initialized', async () => {
      const loaders: ResourceLoader[] = [
        () => Promise.resolve({ hello: 'Bonjour' }),
        () => Promise.resolve({ i18n: 'i18n' }),
      ];
      const addResourceBundleSpy = jest.spyOn(i18n, 'addResourceBundle');
      const useSpy = jest.spyOn(i18n, 'use').mockImplementation(() => i18n);
      const initSpy = jest.spyOn(i18n, 'init').mockImplementation();
      jest.replaceProperty(i18n, 'options', { react: undefined, resources: undefined });
      jest.replaceProperty(i18n, 'resolvedLanguage', 'fr-FR');

      const { language } = await initPluginTranslations('test', loaders);

      expect(language).toBe('fr-FR');
      expect(useSpy).toHaveBeenCalledTimes(1);
      expect(useSpy).toHaveBeenCalledWith(initReactI18next);
      expect(initSpy).toHaveBeenCalledTimes(1);
      expect(initSpy).toHaveBeenCalledWith({
        resources: {},
        returnEmptyString: false,
        lng: DEFAULT_LANGUAGE,
      });
      expect(setDefaults).toHaveBeenCalledTimes(1);
      expect(setDefaults).toHaveBeenCalledWith({});
      expect(setI18n).toHaveBeenCalledTimes(1);
      expect(setI18n).toHaveBeenCalledWith(i18n);
      expect(addResourceBundleSpy).toHaveBeenCalledTimes(2);
      expect(addResourceBundleSpy).toHaveBeenNthCalledWith(1, 'fr-FR', 'test', { hello: 'Bonjour' }, true, false);
      expect(addResourceBundleSpy).toHaveBeenNthCalledWith(2, 'fr-FR', 'test', { i18n: 'i18n' }, true, false);
    });

    it('should not load resources when language is the default language', async () => {
      const loaders: ResourceLoader[] = [
        jest.fn(() => Promise.resolve({ hello: 'Hi' })),
        jest.fn(() => Promise.resolve({ i18n: 'i18n' })),
      ];
      const addResourceBundleSpy = jest.spyOn(i18n, 'addResourceBundle');
      jest.replaceProperty(i18n, 'options', { react: {}, resources: {} });
      jest.replaceProperty(i18n, 'resolvedLanguage', undefined);

      const { language } = await initPluginTranslations('test', loaders);

      expect(language).toBe('en-US');
      expect(loaders[0]).not.toHaveBeenCalled();
      expect(loaders[1]).not.toHaveBeenCalled();
      expect(addResourceBundleSpy).not.toHaveBeenCalled();
    });
  });

  describe('initializeI18n', () => {
    beforeEach(() => {
      // earlier tests replace i18n.init and i18n.options, and resetAllMocks leaves those replacements in place
      jest.restoreAllMocks();
    });

    afterEach(async () => {
      await changeLanguage(DEFAULT_LANGUAGE);
    });

    it('detects the browser language after translations initialize in English', async () => {
      jest.spyOn(window.navigator, 'languages', 'get').mockReturnValue(['fr-FR']);
      jest.replaceProperty(i18n, 'options', { resources: undefined });
      await initDefaultI18nInstance();

      await initializeI18n({ language: 'detect', ns: ['grafana'] });

      expect(getLanguage()).toBe('fr-FR');
    });

    it('resolves t() keys from a namespace after the first one in ns', async () => {
      await initializeI18n({ language: 'it-IT', ns: ['grafana', 'grafana-enterprise'] });
      addResourceBundle('it-IT', 'grafana-enterprise', { 'enterprise-key': 'Chiave enterprise' });

      expect(t('enterprise-key', 'Enterprise key')).toBe('Chiave enterprise');
    });
  });
});
