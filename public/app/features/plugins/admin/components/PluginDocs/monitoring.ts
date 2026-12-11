import { isFetchError } from '@grafana/runtime';
import { getLogger } from '@grafana/runtime/unstable';

import { type DocsEventBase, type DocsState } from '../../analytics/types';
import { type DocsManifest } from '../../api';

function getLogContext({ plugin_id, version }: DocsEventBase, doc?: string): Record<string, string> {
  const context = { feature: 'catalog-docs', plugin_id, version };
  return doc === undefined ? context : { ...context, doc };
}

function toError(error: unknown, message: string): Error {
  if (error instanceof Error) {
    return error;
  }
  return new Error(isFetchError(error) ? `${message} (status ${error.status})` : message);
}

export function logDocsError(error: unknown, message: string, tracking: DocsEventBase, doc?: string) {
  getLogger('features.plugins').logError(toError(error, message), getLogContext(tracking, doc));
}

export function logDocsState(
  state: DocsState,
  tracking: DocsEventBase,
  { error, value }: { error?: unknown; value?: DocsManifest | null }
) {
  if (state === 'load_error' && error) {
    logDocsError(error, 'Failed to load the docs manifest', tracking);
  } else if (state === 'manifest_missing') {
    getLogger('features.plugins').logWarning(
      value ? 'Docs manifest has no landing page' : 'No docs manifest for a version with documentation',
      getLogContext(tracking)
    );
  } else if (state === 'unsupported_schema') {
    getLogger('features.plugins').logWarning('Unsupported docs manifest schema', {
      ...getLogContext(tracking),
      schema_version: String(value?.manifest.version),
    });
  }
}
