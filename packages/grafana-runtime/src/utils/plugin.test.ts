import { getThemeById } from '@grafana/data';

import { config } from '../config';

import { loadPluginCss } from './plugin';

const cssOptions = { light: 'plugins/test/light.css', dark: 'plugins/test/dark.css' };

const originalMatchMedia = window.matchMedia;
const originalSystem = window.System;
const originalUserTheme = config.bootData.user.theme;
const originalTheme2 = config.theme2;

const importMock = jest.fn();

function setSystemPreference(mode: 'light' | 'dark') {
  window.matchMedia = (query) => ({
    ...originalMatchMedia(query),
    matches: query === `(prefers-color-scheme: ${mode})`,
  });
}

// Same steps as the GrafanaBootConfig constructor
function setThemePreference(id: string) {
  config.bootData.user.theme = id;
  config.theme2 = getThemeById(id);
}

describe('loadPluginCss', () => {
  beforeEach(() => {
    importMock.mockReset();
    Object.assign(window, { System: { import: importMock } });
  });

  afterEach(() => {
    window.matchMedia = originalMatchMedia;
    window.System = originalSystem;
    config.bootData.user.theme = originalUserTheme;
    config.theme2 = originalTheme2;
  });

  it.each([
    { theme: 'system', os: 'light', expected: cssOptions.light },
    { theme: 'system', os: 'dark', expected: cssOptions.dark },
    { theme: 'light', os: 'dark', expected: cssOptions.light },
    { theme: 'dark', os: 'light', expected: cssOptions.dark },
    { theme: 'desertbloom', os: 'dark', expected: cssOptions.light },
    { theme: 'aubergine', os: 'light', expected: cssOptions.dark },
    { theme: '', os: 'light', expected: cssOptions.dark },
  ] as const)('imports $expected when the theme is "$theme" and the OS is $os', async ({ theme, os, expected }) => {
    setSystemPreference(os);
    setThemePreference(theme);

    await loadPluginCss(cssOptions);

    expect(importMock.mock.calls).toEqual([[expected]]);
  });

  it('follows the active theme when it was changed after boot', async () => {
    setThemePreference('dark');
    config.theme2 = getThemeById('light');

    await loadPluginCss(cssOptions);

    expect(importMock.mock.calls).toEqual([[cssOptions.light]]);
  });
});
