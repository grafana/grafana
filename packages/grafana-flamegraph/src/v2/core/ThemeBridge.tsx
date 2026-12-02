import * as React from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { ThemeContext } from '@grafana/ui';

/**
 * Provide a theme to the engine components through context when the host passes one explicitly. Without a `theme`
 * prop the components read the theme already in context, which is the normal case inside Grafana. The explicit prop
 * exists for non-Grafana hosts, replacing v1's mandatory `getTheme` callback.
 */
export function ThemeBridge({ theme, children }: { theme?: GrafanaTheme2; children: React.ReactNode }) {
  if (!theme) {
    return <>{children}</>;
  }
  return <ThemeContext.Provider value={theme}>{children}</ThemeContext.Provider>;
}
