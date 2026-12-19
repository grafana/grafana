import { defineFeatureEvents } from '@grafana/runtime/unstable';

import {
  type DocsContentCopied,
  type DocsLinkClicked,
  type DocsPageViewed,
  type DocsStateShown,
  type DocsTabAvailable,
  type DocsVideoPlayed,
} from './types';

/** @owner grafana-catalog */
const createPluginsCatalogEvent = defineFeatureEvents('grafana', 'plugins_catalog', {
  /** Version of the event schema, used to handle breaking changes in the properties contract. */
  schema_version: 1,
});

/** Fired once per plugin detail visit where the plugin has a Documentation tab, whatever tab the visit starts on. */
export const docsTabAvailable = createPluginsCatalogEvent<DocsTabAvailable>('docs_tab_available');

/** Fired when a docs page renders, at most once per page in a row. Not fired on hash changes or when a state shows instead. */
export const docsPageViewed = createPluginsCatalogEvent<DocsPageViewed>('docs_page_viewed');

/** Fired when the Documentation tab shows a state, such as 'page_not_found', instead of a docs page. */
export const docsStateShown = createPluginsCatalogEvent<DocsStateShown>('docs_state_shown');

/** Fired on click or middle-click of a link that leaves the plugin docs, such as a link to another site or to grafana.com. */
export const docsLinkClicked = createPluginsCatalogEvent<DocsLinkClicked>('docs_link_clicked');

/** Fired when text from a docs page is copied, with the copy button on a code block or by selecting it. */
export const docsContentCopied = createPluginsCatalogEvent<DocsContentCopied>('docs_content_copied');

/** Fired when the reader clicks the play button of a YouTube video in a docs page. */
export const docsVideoPlayed = createPluginsCatalogEvent<DocsVideoPlayed>('docs_video_played');
