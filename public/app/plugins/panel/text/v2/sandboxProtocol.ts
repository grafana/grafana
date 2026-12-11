import type { MermaidConfig } from 'mermaid';

import { isInteractionEvent, type InteractionEvent, type RowUpdate } from './afterRender';
import {
  MAX_BLOCKED_URL_CHARS,
  MAX_BLOCKED_URL_COUNT,
  urlChars,
  type BlockedResource,
  type BlockedUrl,
} from './sandboxPolicy';

export const TEXT_FRAME_PROTOCOL = 'grafana-text-frame-v1';
export const CSP_CHECK_URL = 'https://grafana-csp-check.invalid/';

export function randomId() {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), (value) => value.toString(16).padStart(2, '0')).join(
    ''
  );
}

export interface RenderCommand {
  protocol: typeof TEXT_FRAME_PROTOCOL;
  channel: string;
  revision: number;
  type: 'render';
  html: string;
  interactionRows?: string[];
  inputScope?: string;
  customCSS?: string;
  /** Required for the first render; omitted on updates to retain the document's stylesheet. */
  globalCss?: string;
  mermaid?: MermaidConfig;
  diagramError: string;
}

export interface MermaidCommand {
  protocol: typeof TEXT_FRAME_PROTOCOL;
  channel: string;
  revision: number;
  type: 'mermaid-source';
  source: string;
}

/**
 * Updates frame stylesheets without replacing panel content or advancing its render revision.
 * Content revisions invalidate pending content work; font/style updates must let that work (such as Mermaid) finish.
 * A separate styleRevision rejects superseded style updates and font completions without cancelling content work.
 */
export interface StylesCommand {
  protocol: typeof TEXT_FRAME_PROTOCOL;
  channel: string;
  type: 'styles';
  revision: number;
  styleRevision: number;
  globalCss?: string;
  customCSS?: string;
}

export interface InteractionCommand {
  protocol: typeof TEXT_FRAME_PROTOCOL;
  channel: string;
  revision: number;
  type: 'disclosure-state';
  updates: RowUpdate[];
}

export type FrameNotification =
  | { type: 'interaction'; event: InteractionEvent }
  | { type: 'ready'; document: string }
  | { type: 'rendered' | 'error' | 'mermaid-needed' }
  | { type: 'resize'; height: number; contentHeight: number }
  | { type: 'blocked'; resources: BlockedResource[] };

export function isFrameNotification(
  value: unknown
): value is FrameNotification & { protocol: string; channel: string; revision?: number } {
  if (
    !value ||
    typeof value !== 'object' ||
    !('protocol' in value) ||
    value.protocol !== TEXT_FRAME_PROTOCOL ||
    !('channel' in value) ||
    typeof value.channel !== 'string' ||
    !('type' in value)
  ) {
    return false;
  }
  if (
    value.type !== 'ready' &&
    (!('revision' in value) || !Number.isSafeInteger(value.revision) || Number(value.revision) < 0)
  ) {
    return false;
  }
  switch (value.type) {
    case 'interaction':
      return 'event' in value && isInteractionEvent(value.event);
    case 'ready':
      return 'document' in value && typeof value.document === 'string';
    case 'rendered':
    case 'error':
    case 'mermaid-needed':
      return true;
    case 'resize':
      return (
        'height' in value &&
        typeof value.height === 'number' &&
        Number.isFinite(value.height) &&
        value.height >= 1 &&
        value.height <= 10_000_000 &&
        'contentHeight' in value &&
        typeof value.contentHeight === 'number' &&
        Number.isFinite(value.contentHeight) &&
        value.contentHeight >= 0 &&
        value.contentHeight <= 10_000_000
      );
    case 'blocked':
      return (
        'resources' in value &&
        Array.isArray(value.resources) &&
        value.resources.length > 0 &&
        value.resources.every(
          (resource) =>
            resource &&
            typeof resource.directive === 'string' &&
            (resource.origin === undefined || typeof resource.origin === 'string') &&
            (resource.urls === undefined || isBlockedUrls(resource.urls)) &&
            (resource.truncated === undefined || typeof resource.truncated === 'boolean')
        )
      );
    default:
      return false;
  }
}

function isBlockedUrls(value: unknown): value is BlockedUrl[] {
  return (
    Array.isArray(value) &&
    value.every(
      (entry) =>
        entry &&
        typeof entry.url === 'string' &&
        Number.isInteger(entry.count) &&
        entry.count >= 1 &&
        entry.count <= MAX_BLOCKED_URL_COUNT
    ) &&
    urlChars(value) <= MAX_BLOCKED_URL_CHARS
  );
}
