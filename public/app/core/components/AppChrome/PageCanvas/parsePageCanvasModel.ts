import { isIconName } from '@grafana/data';

import { type PageCanvasModel, type PageCanvasTab, type PageCanvasTabIndicator } from './types';

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null;
}

function isFunction(value: unknown): value is (...args: unknown[]) => unknown {
  return typeof value === 'function';
}

/**
 * A path in this Grafana: a plugin's data must not send the router to another origin or a script URL. A backslash,
 * whitespace or a control character never belongs in one.
 */
function isAppPath(value: unknown): value is string {
  return typeof value === 'string' && value.startsWith('/') && !value.startsWith('//') && !/[\\\s\p{Cc}]/u.test(value);
}

function parseIndicator(value: unknown): PageCanvasTabIndicator | undefined {
  if (!isRecord(value) || typeof value.label !== 'string') {
    return undefined;
  }
  if (value.kind === 'working' || value.kind === 'updated') {
    return { kind: value.kind, label: value.label };
  }
  return undefined;
}

function parseTab(value: unknown): PageCanvasTab | undefined {
  if (!isRecord(value) || typeof value.id !== 'string' || value.id === '' || typeof value.label !== 'string') {
    return undefined;
  }
  if (value.shows !== 'pane' && value.shows !== 'page') {
    return undefined;
  }
  const href = isAppPath(value.href) ? value.href : undefined;
  if (value.shows === 'page' && href === undefined) {
    return undefined;
  }
  const count =
    typeof value.count === 'number' && Number.isFinite(value.count) && value.count >= 0 ? value.count : undefined;
  return {
    id: value.id,
    label: value.label,
    icon: isIconName(value.icon) ? value.icon : undefined,
    count,
    indicator: parseIndicator(value.indicator),
    closable: value.closable === true,
    reorderable: value.reorderable === true,
    shows: value.shows,
    href,
  };
}

function parseTabs(value: unknown, seen: Set<string>): PageCanvasTab[] {
  if (!Array.isArray(value)) {
    return [];
  }
  return value.flatMap((entry) => {
    const tab = parseTab(entry);
    if (!tab || seen.has(tab.id)) {
      return [];
    }
    seen.add(tab.id);
    return [tab];
  });
}

/**
 * The model a plugin passed to `setCanvas`, checked field by field, or `null` when it is not one. Core and plugins
 * ship separately, so a tab core can't show is dropped rather than trusted.
 */
export function parsePageCanvasModel(value: unknown): PageCanvasModel | null {
  if (!isRecord(value) || typeof value.label !== 'string') {
    return null;
  }
  const { onSelect, onClose, onReopen, onReorder, onOpenAsPage, onCloseCanvas } = value;
  if (!isFunction(onSelect) || !isFunction(onClose) || !isFunction(onReopen) || !isFunction(onReorder)) {
    return null;
  }
  if (!isFunction(onCloseCanvas)) {
    return null;
  }
  const seen = new Set<string>();
  const tabs = parseTabs(value.tabs, seen);
  const closedTabs = parseTabs(value.closedTabs, seen);
  const activeTabId =
    typeof value.activeTabId === 'string' && tabs.some((tab) => tab.id === value.activeTabId)
      ? value.activeTabId
      : (tabs[0]?.id ?? '');
  return {
    label: value.label,
    tabs,
    activeTabId,
    closedTabs,
    onSelect: (tabId) => onSelect.call(value, tabId),
    onClose: (tabIds) => onClose.call(value, tabIds),
    onReopen: (tabIds) => onReopen.call(value, tabIds),
    onReorder: (tabIds) => onReorder.call(value, tabIds),
    onOpenAsPage: isFunction(onOpenAsPage) ? (tabId) => onOpenAsPage.call(value, tabId) : undefined,
    onCloseCanvas: () => onCloseCanvas.call(value),
  };
}
