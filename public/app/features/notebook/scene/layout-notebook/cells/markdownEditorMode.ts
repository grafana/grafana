import { useStoredBoolean } from 'app/core/hooks/useStored';

export const MARKDOWN_SOURCE_MODE_STORAGE_KEY = 'grafana.notebooks.markdownSourceMode';

/**
 * Whether Markdown cells show their raw source instead of the live preview. One setting per browser for
 * every cell and notebook, not part of the notebook itself, so collaborators each keep their own.
 */
export function useMarkdownSourceMode(): [boolean, (enabled: boolean) => void] {
  return useStoredBoolean(MARKDOWN_SOURCE_MODE_STORAGE_KEY, false);
}
