import { locationSearchToObject, locationService, reportInteraction } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { contextSrv } from 'app/core/services/context_srv';
import { KioskMode } from 'app/types/dashboard';

import { AppChromeService, getPageTitle, MENU_WIDTH_LOCAL_STORAGE_KEY } from './AppChromeService';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  reportInteraction: jest.fn(),
}));

describe('AppChromeService', () => {
  describe('kiosk mode', () => {
    afterEach(() => {
      jest.restoreAllMocks();
    });

    it('enables full kiosk mode when the renderer serializes ?kiosk as ?kiosk=', () => {
      const chrome = new AppChromeService();

      chrome.setKioskModeFromUrl(locationSearchToObject('?kiosk=&orgId=1&render=1').kiosk);

      expect(chrome.state.getValue().kioskMode).toBe(KioskMode.Full);
    });

    it.each([undefined, null, false, '0'])('resets kiosk mode to null when kiosk param is %p', (kiosk) => {
      const chrome = new AppChromeService();
      chrome.setMatchedRoute({ path: '/playlists', component: () => null, chromeless: false });
      chrome.setKioskModeFromUrl(true);
      expect(chrome.state.getValue().kioskMode).toBe(KioskMode.Full);
      expect(chrome.state.getValue().chromeless).toBe(true);

      chrome.setKioskModeFromUrl(kiosk);

      expect(chrome.state.getValue().kioskMode).toBeNull();
      expect(chrome.state.getValue().chromeless).toBe(false);
    });

    it('does not emit redundant state updates when kiosk mode does not change', () => {
      const chrome = new AppChromeService();
      let stateChanges = 0;
      chrome.state.subscribe(() => stateChanges++);
      expect(stateChanges).toBe(1);

      chrome.setKioskModeFromUrl(undefined);
      expect(stateChanges).toBe(1);

      chrome.setKioskModeFromUrl(true);
      expect(stateChanges).toBe(2);

      chrome.setKioskModeFromUrl('1');
      expect(stateChanges).toBe(2);

      chrome.setKioskModeFromUrl(false);
      expect(stateChanges).toBe(3);

      chrome.setKioskModeFromUrl(null);
      expect(stateChanges).toBe(3);
    });

    it('resets kiosk mode to null and clears the query param on exitKioskMode', () => {
      const partialSpy = jest.spyOn(locationService, 'partial').mockImplementation(() => {});
      const chrome = new AppChromeService();
      chrome.setKioskModeFromUrl(true);

      chrome.exitKioskMode();

      expect(chrome.state.getValue().kioskMode).toBeNull();
      expect(partialSpy).toHaveBeenCalledWith({ kiosk: null });
    });
  });

  describe('mega menu events', () => {
    afterEach(() => {
      setTestFlags({});
      jest.clearAllMocks();
    });

    it('stamps the nav flags on open and dock', () => {
      setTestFlags({ 'grafana.navigationInfoArchRefresh': true });
      const chrome = new AppChromeService();

      chrome.setMegaMenuOpen(true, false);
      chrome.setMegaMenuDocked(true, false);

      const flags = { nav_info_arch_refresh: true, nav_admin_sub_nav: false };
      expect(reportInteraction).toHaveBeenCalledWith('grafana_mega_menu_open', expect.objectContaining(flags));
      expect(reportInteraction).toHaveBeenCalledWith(
        'grafana_mega_menu_docked',
        expect.objectContaining({ state: true, ...flags })
      );
    });
  });

  it('does not read the location when login tab title preservation is disabled', () => {
    const originalSignedIn = contextSrv.user.isSignedIn;
    setTestFlags({ [FlagKeys.GrafanaPreserveLoginTabTitle]: false });
    contextSrv.user.isSignedIn = true;
    const readLocation = jest.spyOn(locationService, 'getLocation').mockImplementation(() => {
      throw new Error('Location is unavailable');
    });
    try {
      const chrome = new AppChromeService();
      const node = { id: 'explore', text: 'Explore' };
      chrome.update({ sectionNav: { node, main: node } });
      expect(chrome.state.getValue().sectionNav.node.id).toBe('explore');
      expect(readLocation).not.toHaveBeenCalled();
    } finally {
      readLocation.mockRestore();
      contextSrv.user.isSignedIn = originalSignedIn;
      setTestFlags({});
    }
  });

  it('Ignore state updates when sectionNav and pageNav have new instance but same text, url or active child', () => {
    const chromeService = new AppChromeService();
    let stateChanges = 0;

    chromeService.state.subscribe(() => stateChanges++);
    chromeService.update({
      sectionNav: { node: { text: 'hello' }, main: { text: '' } },
      pageNav: { text: 'test', url: 'A' },
    });
    chromeService.update({
      sectionNav: { node: { text: 'hello' }, main: { text: '' } },
      pageNav: { text: 'test', url: 'A' },
    });

    expect(stateChanges).toBe(2);

    // if url change we should update
    chromeService.update({
      sectionNav: { node: { text: 'hello' }, main: { text: '' } },
      pageNav: { text: 'test', url: 'new/url' },
    });
    expect(stateChanges).toBe(3);

    // if active child changed should update state
    chromeService.update({
      sectionNav: { node: { text: 'hello' }, main: { text: '' } },
      pageNav: { text: 'test', url: 'A', children: [{ text: 'child', active: true }] },
    });
    expect(stateChanges).toBe(4);

    // If active child is the same we should not update state
    chromeService.update({
      sectionNav: { node: { text: 'hello' }, main: { text: '' } },
      pageNav: { text: 'test', url: 'A', children: [{ text: 'child', active: true }] },
    });
    expect(stateChanges).toBe(4);
    // A breadcrumb badge (highlightText) appearing or going away should update state
    chromeService.update({
      sectionNav: { node: { text: 'hello' }, main: { text: '' } },
      pageNav: { text: 'test', url: 'A', highlightText: 'Draft', children: [{ text: 'child', active: true }] },
    });
    expect(stateChanges).toBe(5);
  });

  it('updates state when the active tab changes between tabs without a url', () => {
    const chromeService = new AppChromeService();
    const sectionNav = { node: { text: 'Alert rules' }, main: { text: 'Alerting' } };

    // Tabs that switch with onClick, like the alert rule page, have no url to compare
    const pageNavWithActiveTab = (activeTab: string) => ({
      text: 'My rule',
      children: ['Query and conditions', 'Instances', 'Versions'].map((text) => ({ text, active: text === activeTab })),
    });

    chromeService.update({ sectionNav, pageNav: pageNavWithActiveTab('Instances') });
    const versionsTabActive = pageNavWithActiveTab('Versions');
    chromeService.update({ sectionNav, pageNav: versionsTabActive });

    expect(chromeService.state.getValue().pageNav).toBe(versionsTabActive);
  });

  it('keeps the previous page nav when only the side panel is set after a route change', () => {
    const chromeService = new AppChromeService();
    chromeService.update({ sectionNav: { node: { text: 'Teams' }, main: { text: 'Administration' } } });

    chromeService.setMatchedRoute({ path: '/other', component: () => null });
    const sidePanel = { full: 'panel', compact: 'menu' };
    chromeService.setSidePanel(sidePanel);

    expect(chromeService.state.getValue().sidePanel).toBe(sidePanel);
    expect(chromeService.state.getValue().sectionNav.node.text).toBe('Teams');

    chromeService.update({ actions: null });
    expect(chromeService.state.getValue().sectionNav.node.text).toBe('Home');
  });

  describe('menu width', () => {
    beforeEach(() => {
      window.localStorage.removeItem(MENU_WIDTH_LOCAL_STORAGE_KEY);
    });

    it('starts at the default width', () => {
      expect(new AppChromeService().state.getValue().megaMenuWidth).toBe(320);
    });

    it('keeps the width within its limits and remembers it', () => {
      const chrome = new AppChromeService();

      chrome.setMegaMenuWidth(1000);
      expect(chrome.state.getValue().megaMenuWidth).toBe(560);

      chrome.setMegaMenuWidth(100);
      expect(chrome.state.getValue().megaMenuWidth).toBe(240);

      chrome.setMegaMenuWidth(400);
      expect(new AppChromeService().state.getValue().megaMenuWidth).toBe(400);
    });

    it('falls back to the default for a stored value that is not a width', () => {
      window.localStorage.setItem(MENU_WIDTH_LOCAL_STORAGE_KEY, 'wide');

      expect(new AppChromeService().state.getValue().megaMenuWidth).toBe(320);
    });
  });

  describe('getPageTitle', () => {
    it('is the pageNav text, else the section text, and undefined until a page sets its nav after a route change', () => {
      const chromeService = new AppChromeService();
      expect(getPageTitle(chromeService.state.getValue())).toBeUndefined();

      chromeService.update({ sectionNav: { node: { text: 'Alert rules' }, main: { text: 'Alerting' } } });
      expect(getPageTitle(chromeService.state.getValue())).toBe('Alert rules');

      chromeService.update({ pageNav: { text: 'High CPU' } });
      expect(getPageTitle(chromeService.state.getValue())).toBe('High CPU');

      // A non-nav update after a route change clears the previous page's nav; no title until the new page sets one.
      chromeService.setMatchedRoute({ path: '/other', component: () => null });
      chromeService.update({ actions: null });
      expect(getPageTitle(chromeService.state.getValue())).toBeUndefined();
    });
  });
});
