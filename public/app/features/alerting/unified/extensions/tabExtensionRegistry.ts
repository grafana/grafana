import { useLocation } from 'react-router-dom-v5-compat';

import { type NavModelItem } from '@grafana/data';
import { useSelector } from 'app/types/store';

import { createTabExtensionStore } from './tabExtensionStore';

/**
 * Creates a registry that lets code compiled into the core bundle (e.g. Grafana Enterprise)
 * register extra tabs under an alerting nav section. Tabs are keyed by url; registering the
 * same url twice is ignored.
 * @param parentNavId - The navIndex id of the nav section the tabs belong to
 * @param store - The tab store to read from, created here when the caller does not need to register tabs separately
 */
export function createTabExtensionRegistry<Url extends string>(
  parentNavId: string,
  store = createTabExtensionStore<Url>(parentNavId)
) {
  const { tabExtensions, addTab } = store;

  /**
   * Returns the navigation configuration for all registered extension tabs.
   */
  function useExtensionTabs(): NavModelItem[] {
    const location = useLocation();

    const navIndex = useSelector((state) => state.navIndex);
    const parentNav = navIndex[parentNavId];

    return Array.from(tabExtensions.entries()).map(([url, { nav }]) => ({
      ...nav,
      active: location.pathname === url,
      url,
      parentItem: parentNav,
    }));
  }

  return { addTab, useExtensionTabs };
}
