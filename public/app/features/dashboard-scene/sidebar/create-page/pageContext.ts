import { type DateTime } from '@grafana/data';
import {
  getUrlState,
  isAdHocVariable,
  LocalValueVariable,
  SceneGridRow,
  sceneGraph,
  SceneVariableSet,
  type SceneObject,
  type SceneObjectUrlValues,
  type SceneVariable,
  type VizPanel,
} from '@grafana/scenes';

import { type DashboardScene } from '../../scene/DashboardScene';
import { isRowItem, isTabItem } from '../../scene/types/LayoutItemTypeGuards';
import { vizPanelToPanel } from '../../serialization/transformSceneToSaveModel';
import { isRepeatCloneOrChildOf } from '../../utils/clone';
import { getDashboardUrl } from '../../utils/getDashboardUrl';
import { getPanelIdForVizPanel } from '../../utils/utils-panels';

import { type DashboardPagePanel, type DashboardPageSource } from './types';

const SECTION_SEPARATOR = ' / ';

interface PageSection {
  key: string;
  kind: 'row' | 'tab';
  title: string;
}

export interface PagePanelEntry {
  panel: VizPanel;
  id: number;
  key: string;
  title: string;
  /** Outermost first. */
  sections: PageSection[];
}

/**
 * The panels a Page can be made from, in layout order. Repeat clones are left out: the panel they repeat
 * from stands for them, and their keys change between loads.
 */
export function getPagePanels(dashboard: DashboardScene): PagePanelEntry[] {
  const entries: PagePanelEntry[] = [];

  for (const panel of dashboard.state.body.getVizPanels()) {
    const { key } = panel.state;
    if (!key || isRepeatCloneOrChildOf(panel)) {
      continue;
    }

    entries.push({
      panel,
      id: getPanelIdForVizPanel(panel),
      key,
      title: interpolateText(panel, panel.state.title) || key,
      sections: getSections(panel),
    });
  }

  return entries;
}

export function buildDashboardPageSource(dashboard: DashboardScene): DashboardPageSource {
  const { uid, title, meta, isEditing, isDirty } = dashboard.state;
  const timeRange = getTimeRange(dashboard);
  const variables = getVariableValues(dashboard);

  return {
    kind: 'dashboard',
    uid: uid ?? '',
    title,
    url: getDashboardUrl({
      uid,
      slug: meta.slug,
      currentQueryParams: '',
      updateQuery: getViewParams(dashboard),
      absolute: true,
    }),
    folderUid: meta.folderUid,
    folderTitle: meta.folderTitle,
    isEditing: Boolean(isEditing),
    hasUnsavedChanges: Boolean(isDirty),
    panels: getPagePanels(dashboard).map(toPagePanel),
    timeRange,
    variables,
  };
}

function toPagePanel({ panel, id, key, title, sections }: PagePanelEntry): DashboardPagePanel {
  return {
    id,
    key,
    title,
    type: panel.state.pluginId,
    section: sections.length > 0 ? sections.map((section) => section.title).join(SECTION_SEPARATOR) : undefined,
    variables: getSectionVariableValues(panel),
    definition: vizPanelToPanel(panel),
  };
}

/** The variables the panel's rows and tabs define. The closest set wins, as it does when the panel interpolates. */
function getSectionVariableValues(panel: VizPanel): DashboardPagePanel['variables'] {
  const variables: SceneVariable[] = [];
  const seen = new Set<string>();
  const root = panel.getRoot();

  for (let parent: SceneObject | undefined = panel.parent; parent && parent !== root; parent = parent.parent) {
    const set = parent.state.$variables;
    if (!(set instanceof SceneVariableSet)) {
      continue;
    }
    for (const variable of set.state.variables) {
      // A repeat keeps its current value as a local variable. The panel the repeat comes from stands for every
      // value, so its first one must not narrow the dashboard's variable.
      if (variable instanceof LocalValueVariable) {
        continue;
      }
      if (!seen.has(variable.state.name)) {
        seen.add(variable.state.name);
        variables.push(variable);
      }
    }
  }

  return variables.length > 0 ? readVariableValues(variables) : undefined;
}

function getSections(panel: VizPanel): PageSection[] {
  const sections: PageSection[] = [];

  for (let parent: SceneObject | undefined = panel.parent; parent; parent = parent.parent) {
    const key = parent.state.key;
    if (!key) {
      continue;
    }
    if (isTabItem(parent)) {
      sections.unshift({ key, kind: 'tab', title: interpolateText(parent, getStateTitle(parent)) });
    } else if ((isRowItem(parent) && !isHeaderHidden(parent)) || parent instanceof SceneGridRow) {
      sections.unshift({ key, kind: 'row', title: interpolateText(parent, getStateTitle(parent)) });
    }
  }

  return sections;
}

// A row without a header, such as the one holding the panels above a dashboard's first row, isn't a section the
// viewer sees, so its panels belong to the level around it.
function isHeaderHidden(object: SceneObject): boolean {
  const { state } = object;
  return 'hideHeader' in state && state.hideHeader === true;
}

// The row and tab guards narrow to the types the classes declare, which don't include the title.
function getStateTitle(object: SceneObject): string | undefined {
  const { state } = object;
  return 'title' in state && typeof state.title === 'string' ? state.title : undefined;
}

function getTimeRange(dashboard: DashboardScene): DashboardPageSource['timeRange'] {
  const timeRange = sceneGraph.getTimeRange(dashboard);
  const { value } = timeRange.state;

  return {
    from: toRawTime(value.raw.from),
    to: toRawTime(value.raw.to),
    fromMs: value.from.valueOf(),
    toMs: value.to.valueOf(),
    timezone: timeRange.getTimeZone(),
  };
}

function toRawTime(time: string | DateTime): string {
  return typeof time === 'string' ? time : time.toISOString();
}

function getVariableValues(dashboard: DashboardScene): Record<string, string | string[]> {
  return readVariableValues(sceneGraph.getVariables(dashboard)?.state.variables ?? []);
}

function readVariableValues(variables: SceneVariable[]): Record<string, string | string[]> {
  const values: Record<string, string | string[]> = {};

  for (const variable of variables) {
    if (isAdHocVariable(variable)) {
      values[variable.state.name] = variable.state.filters.map(
        ({ key, operator, value, values: multiValues }) => `${key} ${operator} ${multiValues?.join(', ') ?? value}`
      );
      continue;
    }
    const value = variable.getValue();
    if (value === undefined || value === null) {
      continue;
    }
    values[variable.state.name] = Array.isArray(value)
      ? value.map((item) => toText(variable, item))
      : toText(variable, value);
  }

  return values;
}

// The scene writes its own URL values, so a filter keeps the key|operator|value form the link restores it from. The
// link keeps what describes the view: the time range, auto-refresh, the variables and the open tab of every tabs
// layout, nested ones included. The rest, such as editview or inspect, describes the editor.
function getViewParams(dashboard: DashboardScene): SceneObjectUrlValues {
  return Object.fromEntries(Object.entries(getUrlState(dashboard)).filter(([key]) => isViewParam(key)));
}

function isViewParam(key: string): boolean {
  return VIEW_PARAMS.has(key) || key.startsWith('var-') || key === TABS_URL_KEY || key.endsWith(`-${TABS_URL_KEY}`);
}

const VIEW_PARAMS = new Set(['from', 'to', 'timezone', 'refresh']);
const TABS_URL_KEY = 'dtab';

function toText(variable: SceneVariable, value: unknown): string {
  // A custom value object carries its own formatting, which only the variable knows how to print.
  if (typeof value === 'object' && value !== null) {
    return variable.getValueText?.() ?? '';
  }
  return String(value);
}

function interpolateText(object: SceneObject, text: string | undefined): string {
  return text ? sceneGraph.interpolate(object, text, undefined, 'text') : '';
}
