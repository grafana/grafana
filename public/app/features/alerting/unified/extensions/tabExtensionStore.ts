import type { NavModelItem } from '@grafana/data';
import { getLogger } from '@grafana/runtime/unstable';

export type TabExtensionNav<Url extends string> = Pick<NavModelItem, 'id' | 'text' | 'icon' | 'tabSuffix'> & {
  url: Url;
};

// Lives apart from tabExtensionRegistry so that registering a tab does not load the redux store hooks.
export function createTabExtensionStore<Url extends string>(parentNavId: string) {
  const tabExtensions: Map<Url, { nav: TabExtensionNav<Url> }> = new Map();

  /**
   * Registers a new tab. The tab nav must have a unique url.
   * Returns a function that unregisters the tab.
   */
  function addTab(tabNav: TabExtensionNav<Url>) {
    if (tabExtensions.has(tabNav.url)) {
      getLogger('features.alerting').logWarning('Unable to add tab extension, tab must have a unique url', {
        parentNavId,
        url: tabNav.url,
      });
      return () => undefined;
    }
    tabExtensions.set(tabNav.url, { nav: tabNav });

    return () => {
      tabExtensions.delete(tabNav.url);
    };
  }

  return { tabExtensions, addTab };
}
