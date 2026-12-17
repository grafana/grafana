import { type Panel } from '@grafana/schema';

/** The RBAC action behind Create new page in Pages, so the button shows for the same users. */
export const PAGES_CREATE_ACTION = 'assistant.ext.grafana.app/pages:create';

/**
 * The version of `DashboardPageSource`. The skill that reads it ships from another repository, so a change to the
 * payload's shape raises this and the skill can tell which shape it got.
 */
export const DASHBOARD_PAGE_SOURCE_VERSION = 1;

/** The Pages the button offers. */
export type DashboardPageKind = 'presentation' | 'exec-summary';

/** What the user asked for, so the Assistant reads the format from the data instead of from the prompt's wording. */
export interface DashboardPageRequest {
  kind: DashboardPageKind;
}

export interface DashboardPageSection {
  /** The scene key, unique on the dashboard. */
  key: string;
  kind: 'row' | 'tab';
  /**
   * The title as the viewer sees it, with variables interpolated. When it or a row or tab around it repeats, the title
   * as written. Empty for a row without a header, which is listed only when it repeats.
   */
  title: string;
  /** The variable the row or tab repeats by. It is shown once per value of that variable. */
  repeat?: string;
}

export interface DashboardPagePanel {
  /** The panel id. A panel added in edits that are not saved yet has no match in the saved dashboard. */
  id: number;
  /** The scene key, such as panel-3. */
  key: string;
  /**
   * The title as the viewer sees it, with variables interpolated. When the panel or a row or tab around it repeats,
   * the title as written, since a repeat shows it once per value.
   */
  title: string;
  /** The panel plugin id, such as timeseries or stat. */
  type: string;
  /** The rows and tabs the panel sits in, outermost first. Empty at the top level. */
  sections: DashboardPageSection[];
  /** The variable the panel repeats by. It is shown once per value of that variable. */
  repeat?: string;
  /** True when a show/hide rule on the panel or on a row or tab around it hides it from the viewer. */
  hidden?: boolean;
  /**
   * The values of the variables the panel's rows and tabs define, which win over the dashboard's of the same name.
   * Undefined when its rows and tabs define none.
   */
  variables?: Record<string, string | string[]>;
  /**
   * The window the panel shows, when its time settings differ from the dashboard's. Worked out by Grafana, so it can be
   * used as it is.
   */
  timeRange?: DashboardPagePanelTimeRange;
  /**
   * The panel as it is on screen. Sent only when the dashboard has unsaved changes, and for library panels, which the
   * saved dashboard holds only as a reference. Otherwise the saved dashboard has the same panel. A library panel keeps
   * its `libraryPanel` reference beside its queries, and is only the reference when it couldn't be loaded.
   */
  definition?: Panel;
}

export interface DashboardPagePanelTimeRange {
  fromMs: number;
  toMs: number;
  /** How the panel header describes it, such as "Last 1 hour timeshift -1d". */
  description: string;
  /** The second window the panel draws for comparison, such as the day before. */
  compare?: { offset: string; fromMs: number; toMs: number };
}

/**
 * The dashboard as the user sees it. The Assistant's dashboard tools read the saved dashboard, so this is what carries
 * edits that are not saved yet.
 */
export interface DashboardPageSource {
  kind: 'dashboard';
  version: typeof DASHBOARD_PAGE_SOURCE_VERSION;
  uid: string;
  title: string;
  /** Absolute, with the time range on screen pinned to absolute times and the variable values on screen. */
  url: string;
  /** Absolute, with the time range as the viewer chose it, such as the last 6 hours, so it opens the data as it is now. */
  liveUrl: string;
  folderUid?: string;
  folderTitle?: string;
  isEditing: boolean;
  hasUnsavedChanges: boolean;
  /** Every panel except repeat clones, in layout order. A repeated panel or section stands for all its repeats. */
  panels: DashboardPagePanel[];
  timeRange: { from: string; to: string; fromMs: number; toMs: number; timezone: string };
  variables: Record<string, string | string[]>;
}
