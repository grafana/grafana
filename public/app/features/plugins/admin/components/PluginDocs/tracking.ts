import { type MouseEvent } from 'react';

import { docsLinkClicked } from '../../analytics/main';
import { type DocsEventBase, type DocsLinkClicked, type DocsSource } from '../../analytics/types';
import { type CatalogPlugin } from '../../types';

let pendingSource: DocsSource | undefined;

// the tab click and the nav and content link clicks happen before the page they lead to renders
export function setPendingDocsSource(source: DocsSource) {
  pendingSource = source;
}

export function takePendingDocsSource(): DocsSource {
  const source = pendingSource ?? 'url';
  pendingSource = undefined;
  return source;
}

export function getDocsEventBase(plugin: CatalogPlugin, version: string): DocsEventBase {
  return {
    plugin_id: plugin.id,
    plugin_type: plugin.type ?? '',
    version,
    installed: plugin.isInstalled && Boolean(plugin.installedVersion),
  };
}

// a modified click opens the link elsewhere, so the page this tab renders next is not the link's target
export function isPlainLeftClick(event: MouseEvent): boolean {
  return event.button === 0 && !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey;
}

export function getLinkHost(href: string): string | undefined {
  try {
    return new URL(href, 'https://grafana.com').hostname || undefined;
  } catch {
    return undefined;
  }
}

export function getCodeLanguage(element: Element | null | undefined): string {
  const code = element?.matches('code') ? element : element?.querySelector('code');
  return /(?:^|\s)language-(\S+)/.exec(code?.getAttribute('class') ?? '')?.[1] ?? '';
}

export function getLeavingLinkHandlers(
  base: DocsEventBase | undefined,
  href: string,
  placement: DocsLinkClicked['placement']
) {
  const host = getLinkHost(href);
  const track = () => {
    if (base && host) {
      docsLinkClicked({ ...base, placement, host });
    }
  };

  return {
    onClick: track,
    onAuxClick: (event: MouseEvent) => {
      if (event.button === 1) {
        track();
      }
    },
  };
}
