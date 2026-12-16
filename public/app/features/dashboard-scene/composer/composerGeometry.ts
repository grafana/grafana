/**
 * Layout helpers and DOM hooks shared by the Composer session, its overlay and its documents. Free of scene
 * imports, so a document's renderer can mount the overlay without loading the dashboard document.
 */

import { selectors } from '@grafana/e2e-selectors';

/** A rectangle in CSS pixels; relative to the overlay unless said otherwise. */
export interface Box {
  top: number;
  left: number;
  width: number;
  height: number;
}

/** The DOM roots a dashboard capture is narrowed to. */
export const PANEL_ROOT_SELECTOR = '[data-viz-panel-key]';

/** The dashboard controls (time picker, refresh, save, share, variables) stay usable in Composer. */
export const CONTROLS_SELECTOR = `[data-testid="${selectors.pages.Dashboard.Controls}"]`;

/** The DOM root of a variable's control in the dashboard controls. */
export const VARIABLE_CONTROL_SELECTOR = '[data-dashboard-element-type="variable"]';

/** A document's native control for selecting an element without a pointer. */
export const COMPOSER_SELECTION_CONTROL_ATTRIBUTE = 'data-composer-selection-control';

/** The DOM root of an annotation's or another data layer's control in the dashboard controls. */
export const DATA_LAYER_CONTROL_SELECTOR =
  '[data-dashboard-element-type="annotation"], [data-dashboard-element-type="data-layer"]';

/** A screenshot cannot include the dashboard's own buttons (time picker, refresh, share, mode). */
export function overlapsDashboardActions(rect: Box, container: Element): boolean {
  return [...container.querySelectorAll('[data-dashboard-actions]')].some((element) =>
    overlaps(element.getBoundingClientRect(), rect)
  );
}

/**
 * The smallest element under `container` that holds the whole `rect` (viewport coordinates): the nearest
 * common ancestor of the `selector` roots it overlaps, widened until it covers the rect, else the container.
 */
export function findCaptureRoot(rect: Box, container: HTMLElement, selector = PANEL_ROOT_SELECTOR): HTMLElement {
  const overlapping = [...container.querySelectorAll<HTMLElement>(selector)].filter((element) =>
    overlaps(element.getBoundingClientRect(), rect)
  );
  const holdsAll = (candidate: HTMLElement) => overlapping.every((element) => candidate.contains(element));
  let root: HTMLElement | null = overlapping[0] ?? null;
  while (root && root !== container && !holdsAll(root)) {
    root = root.parentElement;
  }
  while (root && root !== container && !covers(root.getBoundingClientRect(), rect)) {
    root = root.parentElement;
  }
  return root && container.contains(root) ? root : container;
}

/** Whether `bounds` and `rect` (both viewport coordinates) overlap with a positive area. */
export function overlaps(bounds: DOMRect, rect: Box): boolean {
  return (
    Math.min(rect.left + rect.width, bounds.right) > Math.max(rect.left, bounds.left) &&
    Math.min(rect.top + rect.height, bounds.bottom) > Math.max(rect.top, bounds.top)
  );
}

/** Half a pixel of slack for sub-pixel layout. */
function covers(bounds: DOMRect, rect: Box): boolean {
  return (
    bounds.left <= rect.left + 0.5 &&
    bounds.top <= rect.top + 0.5 &&
    bounds.right >= rect.left + rect.width - 0.5 &&
    bounds.bottom >= rect.top + rect.height - 0.5
  );
}

/** The `overflow` values that clip what lies outside a box. */
const CLIPPING_OVERFLOW = new Set(['auto', 'scroll', 'hidden', 'clip']);

/**
 * The part of the dashboard controls that shows. DashboardControlsChrome caps the height of a long variable list
 * and scrolls the controls inside it, so what lies outside the chrome is clipped away, to the app header or the
 * dashboard under it. Where the controls' parent does not clip (an embedded dashboard, panel edit, or a wrapper
 * without a box of its own such as `display: contents`) they show as measured.
 */
export function visibleControls(container: HTMLElement | null | undefined) {
  const element = container?.querySelector(CONTROLS_SELECTOR);
  if (!element) {
    return undefined;
  }
  const { top, bottom, left, right } = element.getBoundingClientRect();
  const parent = element.parentElement;
  const style = parent ? getComputedStyle(parent) : undefined;
  const clipsX = Boolean(style && CLIPPING_OVERFLOW.has(style.overflowX));
  const clipsY = Boolean(style && CLIPPING_OVERFLOW.has(style.overflowY));
  const bounds = parent && (clipsX || clipsY) ? parent.getBoundingClientRect() : undefined;
  return {
    element,
    top: bounds && clipsY ? Math.max(top, bounds.top) : top,
    bottom: bounds && clipsY ? Math.min(bottom, bounds.bottom) : bottom,
    left: bounds && clipsX ? Math.max(left, bounds.left) : left,
    right: bounds && clipsX ? Math.min(right, bounds.right) : right,
  };
}

export function clamp01(value: number): number {
  return Number.isFinite(value) ? Math.min(1, Math.max(0, value)) : 0;
}
