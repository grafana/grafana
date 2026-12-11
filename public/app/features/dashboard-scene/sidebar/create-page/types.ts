import { type Panel } from '@grafana/schema';

/** The RBAC action behind Create new page in Pages, so the button shows for the same users. */
export const PAGES_CREATE_ACTION = 'assistant.ext.grafana.app/pages:create';

/** The Pages the button offers. Each prompt names its format and audience, so the Assistant need not ask for them. */
export type DashboardPageKind = 'presentation' | 'exec-summary';

export interface DashboardPagePanel {
  /** The panel id. A panel added in edits that are not saved yet has no match in the saved dashboard. */
  id: number;
  /** The scene key, such as panel-3. */
  key: string;
  /** The title as the viewer sees it, with variables interpolated. */
  title: string;
  /** The panel plugin id, such as timeseries or stat. */
  type: string;
  /** The rows and tabs the panel sits in, outermost first, joined with " / ". Undefined at the top level. */
  section?: string;
  /**
   * The values of the variables the panel's rows and tabs define, which win over the dashboard's of the same name.
   * Undefined when its rows and tabs define none.
   */
  variables?: Record<string, string | string[]>;
  /** The panel as it is on screen, saved or not. A library panel is a reference to it. */
  definition: Panel;
}

/**
 * The dashboard as the user sees it, attached to the conversation. The Assistant's dashboard tools read the saved
 * dashboard, so this is what carries edits that are not saved yet.
 */
export interface DashboardPageSource {
  kind: 'dashboard';
  uid: string;
  title: string;
  /** Absolute, with the time range and variable values on screen. */
  url: string;
  folderUid?: string;
  folderTitle?: string;
  isEditing: boolean;
  hasUnsavedChanges: boolean;
  /** Every panel except repeat clones, in layout order. */
  panels: DashboardPagePanel[];
  timeRange: { from: string; to: string; fromMs: number; toMs: number; timezone: string };
  variables: Record<string, string | string[]>;
}
