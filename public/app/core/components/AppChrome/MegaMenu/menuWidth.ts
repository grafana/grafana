export const DEFAULT_MENU_WIDTH = 320;
export const MIN_MENU_WIDTH = 240;
const MAX_MENU_WIDTH = 560;

export const MENU_WIDTH_VARIABLE = '--mega-menu-width';
// Falls back to the default while `grafana.megaMenuResizable` is off, because the variable is only set while it is on.
export const MENU_WIDTH = `var(${MENU_WIDTH_VARIABLE}, ${DEFAULT_MENU_WIDTH}px)`;

// The scopes dashboards panel keeps its own width beside the menu.
export const SCOPES_PANEL_WIDTH = '320px';

// The menu leaves at least 60% of the window for the page.
export const getMaxMenuWidth = (viewportWidth: number): number =>
  Math.max(MIN_MENU_WIDTH, Math.min(MAX_MENU_WIDTH, Math.round(viewportWidth * 0.4)));

export const clampMenuWidth = (width: number): number =>
  Math.round(Math.max(MIN_MENU_WIDTH, Math.min(MAX_MENU_WIDTH, width)));

// A saved width is held to the window by the browser, so it survives a narrow window and applies again on a wide one.
export const toCssWidth = (width: number): string => `clamp(${MIN_MENU_WIDTH}px, ${width}px, 40vw)`;
