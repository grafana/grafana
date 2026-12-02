import { type ReactNode, useCallback, useMemo, useState } from 'react';

import { PluginExtensionPoints } from '@grafana/data';
import { renderLimitedComponents, usePluginComponents } from '@grafana/runtime';
import { ASSISTANT_APP_ID } from 'app/core/appPluginIds';
import { HOME_NAV_ID } from 'app/core/reducers/navModel';
import { useSelector } from 'app/types/store';

import { getPageName } from '../../Page/usePageTitle';
import { type AppChromeState, getPageTitle } from '../AppChromeService';

import { parsePageCanvasModel } from './parsePageCanvasModel';
import { type PageCanvasModel, type PageCanvasProps } from './types';

export interface PageCanvasState {
  /** The canvas to show above the page, or `null` when there is none. */
  canvas: PageCanvasModel | null;
  /** The plugin's component, which core keeps mounted in the canvas pane whether or not a canvas shows. */
  pane: ReactNode;
}

/**
 * The page canvas a plugin fills through `grafana/page-canvas/v0-alpha`. Only the Assistant can, with one component
 * that both decides the canvas and renders its pane tabs' content.
 */
export function usePageCanvas(enabled: boolean, chromeState: AppChromeState): PageCanvasState {
  const [model, setModel] = useState<PageCanvasModel | null>(null);
  const setCanvas = useCallback<PageCanvasProps['setCanvas']>(
    (value: unknown) => setModel(parsePageCanvasModel(value)),
    []
  );
  const title = usePageTitleForCanvas(chromeState);
  const props = useMemo<PageCanvasProps>(
    () => (title ? { setCanvas, page: { title } } : { setCanvas }),
    [setCanvas, title]
  );
  const { components } = usePluginComponents<PageCanvasProps>({
    extensionPointId: PluginExtensionPoints.PageCanvas,
  });
  const pane = enabled ? renderLimitedComponents({ props, components, limit: 1, pluginId: ASSISTANT_APP_ID }) : null;
  // The model's callbacks belong to the mounted component: a remount starts with no canvas until it sets one.
  if (pane === null && model !== null) {
    setModel(null);
  }
  return { canvas: pane === null ? null : model, pane };
}

/**
 * The page's name from the chrome's navigation, so the plugin can label the page's tab without waiting for
 * `document.title`. Undefined until the page sets its navigation.
 */
function usePageTitleForCanvas(chromeState: AppChromeState): string | undefined {
  const homeNav = useSelector((state) => state.navIndex)?.[HOME_NAV_ID];
  if (getPageTitle(chromeState) === undefined) {
    return undefined;
  }
  return getPageName(chromeState.sectionNav, chromeState.pageNav, homeNav);
}
