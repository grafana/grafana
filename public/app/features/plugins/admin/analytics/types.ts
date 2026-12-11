import { type EventProperty } from '@grafana/runtime/unstable';

/** How the reader got to a docs page. */
export type DocsSource = 'tab' | 'nav' | 'breadcrumb' | 'content_link' | 'url';

/** What the Documentation tab shows instead of a docs page. */
export type DocsState = 'page_not_found' | 'newer_only' | 'unsupported_schema' | 'manifest_missing' | 'load_error';

/** Properties on every docs event. */
export interface DocsEventBase extends EventProperty {
  /** The plugin id. */
  plugin_id: string;
  /** The plugin type as Grafana reports it, such as 'panel', 'datasource' or 'app'. */
  plugin_type: string;
  /** The version whose docs are shown. For the 'newer_only' kind it is the newer version that has docs. */
  version: string;
  /** Whether the plugin is installed and its installed version is known. */
  installed: boolean;
}

export interface DocsTabAvailable extends EventProperty, DocsEventBase {
  /** The tab the visit is on when the event fires: 'overview', 'documentation' or the id of another tab. */
  active_tab: string;
  /** 'docs' when the tab shows the docs of the installed or latest compatible version, 'newer_only' when only a newer version has docs. */
  kind: 'docs' | 'newer_only';
}

export interface DocsPageViewed extends EventProperty, DocsEventBase {
  /** The manifest page slug, decoded. The landing page is 'index'. */
  doc: string;
  /**
   * How the reader got to the page: 'tab' (clicked the Documentation tab), 'nav' (the docs page nav),
   * 'breadcrumb' (the breadcrumb above a nested page), 'content_link' (a link inside a doc page) or 'url' (anything else, such as a full load, a refresh,
   * back or forward or a link from outside the tab).
   */
  source: DocsSource;
}

export interface DocsStateShown extends EventProperty, DocsEventBase {
  /**
   * What the tab shows instead of a page. 'page_not_found' means the requested page does not exist in the shown
   * version, which is a version drift signal (a link shared from a newer version, an old bookmark or a renamed
   * page) and not a broken link in the docs, because published versions have no broken internal links.
   * 'newer_only' means only a newer version has docs. 'unsupported_schema' means the manifest needs a newer
   * Grafana. 'manifest_missing' means the version reported docs but the manifest was a 404, which is a data bug
   * in grafana.com. 'load_error' means the docs failed to load or render.
   */
  state: DocsState;
  /** The requested page slug, decoded. Only for 'page_not_found'. */
  doc?: string;
  /**
   * How the reader got to the missing page, with the values of `source` on the page view event. Only for
   * 'page_not_found'. 'content_link' should never happen: if it does, the link resolver and the docs validator
   * disagree, which is a bug in Grafana and not in the plugin docs.
   */
  source?: DocsSource;
}

export interface DocsLinkClicked extends EventProperty, DocsEventBase {
  /** Where the link is: 'content' for a link inside a doc page, 'alert' for a link in an alert shown instead of a page. */
  placement: 'content' | 'alert';
  /** The host the link goes to, such as 'grafana.com'. Never the full URL. */
  host: string;
}

export interface DocsContentCopied extends EventProperty, DocsEventBase {
  /** The manifest page slug the text was copied from, decoded. */
  doc: string;
  /** 'button' for the copy button on a code block, 'selection' for text the reader selected and copied. */
  method: 'button' | 'selection';
  /** Whether the copied text is from a code block or inline code. Always true for 'button'. */
  in_code: boolean;
  /** The code block language from its 'language-*' class, or an empty string when there is none. */
  language: string;
}

export interface DocsVideoPlayed extends EventProperty, DocsEventBase {
  /** The manifest page slug the video is on, decoded. */
  doc: string;
  /** The YouTube video id. */
  video_id: string;
}
