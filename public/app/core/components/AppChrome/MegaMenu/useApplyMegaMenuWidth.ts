import { useLayoutEffect } from 'react';

import { useFlagGrafanaMegaMenuResizable } from '@grafana/runtime/internal';
import { useGrafana } from 'app/core/context/GrafanaContext';

import { MENU_WIDTH_VARIABLE, toCssWidth } from './menuWidth';

/** Sets the menu's width on the document, where the docked menu, the overlay and the page offsets all read it. */
export function useApplyMegaMenuWidth() {
  const enabled = useFlagGrafanaMegaMenuResizable();
  const { chrome } = useGrafana();
  const { megaMenuWidth } = chrome.useState();

  // Before paint, so a saved width does not show as the default for a frame.
  useLayoutEffect(() => {
    const root = document.documentElement;
    if (enabled) {
      root.style.setProperty(MENU_WIDTH_VARIABLE, toCssWidth(megaMenuWidth));
    }
    return () => {
      root.style.removeProperty(MENU_WIDTH_VARIABLE);
    };
  }, [enabled, megaMenuWidth]);
}
