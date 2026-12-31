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
  type SceneTimeRangeLike,
  type SceneVariable,
  type VizPanel,
} from '@grafana/scenes';
import { type LibraryPanel, type Panel } from '@grafana/schema';
import { getLibraryPanel } from 'app/features/library-panels/state/api';

import { ConditionalRenderingGroup } from '../../conditional-rendering/group/ConditionalRenderingGroup';
import { type DashboardScene } from '../../scene/DashboardScene';
import { type LibraryPanelBehavior } from '../../scene/LibraryPanelBehavior';
import { AutoGridItem } from '../../scene/layout-auto-grid/AutoGridItem';
import { DashboardGridItem } from '../../scene/layout-default/DashboardGridItem';
import { RowRepeaterBehavior } from '../../scene/layout-default/RowRepeaterBehavior';
import {
  getPanelTimeOverride,
  PanelTimeRange,
  type PanelTimeRangeState,
} from '../../scene/panel-timerange/PanelTimeRange';
import { getCompareTimeRange } from '../../scene/panel-timerange/timeCompare/getCompareTimeRange';
import { isRowItem, isTabItem } from '../../scene/types/LayoutItemTypeGuards';
import { vizPanelToPanel } from '../../serialization/transformSceneToSaveModel';
import { isRepeatCloneOrChildOf } from '../../utils/clone';
import { getDashboardUrl } from '../../utils/getDashboardUrl';
import { getLibraryPanelBehavior } from '../../utils/utils';
import { getPanelIdForVizPanel } from '../../utils/utils-panels';

import {
  DASHBOARD_PAGE_SOURCE_VERSION,
  type DashboardPagePanel,
  type DashboardPagePanelTimeRange,
  type DashboardPageSection,
  type DashboardPageSource,
} from './types';

export interface PagePanelEntry {
  panel: VizPanel;
  id: number;
  key: string;
  title: string;
  /** Outermost first. */
  sections: DashboardPageSection[];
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
      // A repeat interpolates its first value into the title, while the panel stands for every value.
      title: (isRepeated(panel) ? panel.state.title : interpolateText(panel, panel.state.title)) || key,
      sections: getSections(panel),
    });
  }

  return entries;
}

export async function buildDashboardPageSource(dashboard: DashboardScene): Promise<DashboardPageSource> {
  const { uid, title, meta, isEditing, isDirty } = dashboard.state;
  const timeRange = getTimeRange(dashboard);
  const context: PanelContext = {
    includeDefinitions: Boolean(isDirty),
    dashboardTimeRange: sceneGraph.getTimeRange(dashboard),
    loadLibraryPanel: memoizeLibraryPanelLoads(),
  };
  const panels = await Promise.all(getPagePanels(dashboard).map((entry) => toPagePanel(entry, context)));
  const variables = getVariableValues(dashboard);
  const viewParams = getViewParams(dashboard);
  const toUrl = (updateQuery: SceneObjectUrlValues) =>
    getDashboardUrl({ uid, slug: meta.slug, currentQueryParams: '', updateQuery, absolute: true });

  return {
    kind: 'dashboard',
    version: DASHBOARD_PAGE_SOURCE_VERSION,
    uid: uid ?? '',
    title,
    // The Page shows the data of one window, so its link pins that window. Auto-refresh would move it.
    url: toUrl({ ...viewParams, from: String(timeRange.fromMs), to: String(timeRange.toMs), refresh: undefined }),
    liveUrl: toUrl(viewParams),
    folderUid: meta.folderUid,
    folderTitle: meta.folderTitle,
    isEditing: Boolean(isEditing),
    hasUnsavedChanges: Boolean(isDirty),
    panels,
    timeRange,
    variables,
  };
}

interface PanelContext {
  /** The saved dashboard has every other panel as it is on screen, so definitions only go with unsaved changes. */
  includeDefinitions: boolean;
  dashboardTimeRange: SceneTimeRangeLike;
  loadLibraryPanel: (uid: string) => Promise<LibraryPanel | undefined>;
}

type TimeSettings = Pick<PanelTimeRangeState, 'timeFrom' | 'timeShift' | 'compareWith'>;

async function toPagePanel(
  { panel, id, key, title, sections }: PagePanelEntry,
  context: PanelContext
): Promise<DashboardPagePanel> {
  const library = getLibraryPanelBehavior(panel);
  const { definition, timeSettings } = library
    ? await getLibraryPanelDefinition(panel, library, context)
    : {
        definition: context.includeDefinitions ? getDefinition(panel) : undefined,
        timeSettings: getTimeSettings(panel),
      };

  return {
    id,
    key,
    title,
    type: definition?.type ?? panel.state.pluginId,
    sections,
    repeat: getPanelRepeat(panel),
    hidden: isConditionallyHidden(panel) || undefined,
    variables: getSectionVariableValues(panel),
    timeRange: getPanelTimeRange(panel, timeSettings, context.dashboardTimeRange),
    definition,
  };
}

function getDefinition(panel: VizPanel, serialized = panel): Panel {
  const gridItem = panel.parent;
  // The grid item holds the panel's repeat settings.
  return vizPanelToPanel(serialized, undefined, false, gridItem instanceof DashboardGridItem ? gridItem : undefined);
}

// The saved dashboard only has a reference to a library panel, so its queries go with it whether or not anything is
// unsaved. A library panel loads when it first comes on screen, so one in a tab the viewer hasn't opened or in a
// collapsed row is fetched here instead.
async function getLibraryPanelDefinition(
  panel: VizPanel,
  library: LibraryPanelBehavior,
  context: PanelContext
): Promise<{ definition: Panel; timeSettings?: TimeSettings }> {
  const { uid, name, isLoaded } = library.state;
  const libraryPanel = { uid, name };

  if (isLoaded) {
    // Without the behavior, the panel serializes as the panel it renders instead of as the reference.
    return {
      definition: { ...getDefinition(panel, panel.clone({ $behaviors: undefined })), libraryPanel },
      timeSettings: getTimeSettings(panel),
    };
  }

  const loaded = await context.loadLibraryPanel(uid);
  if (!loaded) {
    return { definition: vizPanelToPanel(panel) };
  }

  const { model } = loaded;
  return {
    // The dashboard's own title and repeat settings win over the library panel's, as they do once it loads.
    definition: {
      ...model,
      ...getRepeatSettings(panel),
      id: getPanelIdForVizPanel(panel),
      title: panel.state.title || model.title,
      libraryPanel: { uid, name: loaded.name },
    },
    timeSettings: { timeFrom: model.timeFrom, timeShift: model.timeShift, compareWith: model.timeCompare },
  };
}

function getRepeatSettings(panel: VizPanel): Pick<Panel, 'repeat' | 'maxPerRow' | 'repeatDirection'> {
  const gridItem = panel.parent;
  if (!(gridItem instanceof DashboardGridItem) || !gridItem.state.variableName) {
    return {};
  }
  // Every field is set, even when undefined, so none of the library panel's own repeat settings survive beside these.
  return {
    repeat: gridItem.state.variableName,
    repeatDirection: gridItem.getRepeatDirection(),
    maxPerRow: gridItem.state.maxPerRow,
  };
}

// A library panel used several times on a dashboard is fetched once.
function memoizeLibraryPanelLoads(): PanelContext['loadLibraryPanel'] {
  const loads = new Map<string, Promise<LibraryPanel | undefined>>();

  return (uid) => {
    let load = loads.get(uid);
    if (!load) {
      load = getLibraryPanel(uid, true).catch(() => undefined);
      loads.set(uid, load);
    }
    return load;
  };
}

function getTimeSettings(panel: VizPanel): TimeSettings | undefined {
  const { $timeRange } = panel.state;
  return $timeRange instanceof PanelTimeRange ? $timeRange.state : undefined;
}

// A panel on screen keeps the window it shows. One that isn't holds a placeholder until it activates, so its window is
// worked out from the dashboard's the way it would be on screen.
function getPanelTimeRange(
  panel: VizPanel,
  settings: TimeSettings | undefined,
  dashboardTimeRange: SceneTimeRangeLike
): DashboardPagePanelTimeRange | undefined {
  if (!settings?.timeFrom && !settings?.timeShift && !settings?.compareWith) {
    return undefined;
  }

  const { $timeRange } = panel.state;
  const { timeRange, timeInfo } =
    $timeRange instanceof PanelTimeRange && $timeRange.isActive
      ? { timeRange: $timeRange.state.value, timeInfo: $timeRange.state.timeInfo ?? '' }
      : getPanelTimeOverride(settings, dashboardTimeRange.state.value, {
          interpolate: (text) => sceneGraph.interpolate(panel, text),
          getTimeZone: () => dashboardTimeRange.getTimeZone(),
          getFiscalYearStartMonth: () => dashboardTimeRange.state.fiscalYearStartMonth,
        });
  const { compareWith } = settings;
  const compare = getCompareTimeRange(timeRange, compareWith);

  return {
    fromMs: timeRange.from.valueOf(),
    toMs: timeRange.to.valueOf(),
    description: timeInfo,
    ...(compare &&
      compareWith && { compare: { offset: compareWith, fromMs: compare.from.valueOf(), toMs: compare.to.valueOf() } }),
  };
}

function isRepeated(panel: VizPanel): boolean {
  return Boolean(getPanelRepeat(panel)) || isInRepeatedSection(panel.parent);
}

function isInRepeatedSection(object: SceneObject | undefined): boolean {
  for (let section = object; section; section = section.parent) {
    if (getSectionRepeat(section)) {
      return true;
    }
  }
  return false;
}

function getPanelRepeat(panel: VizPanel): string | undefined {
  const item = panel.parent;
  if (item instanceof DashboardGridItem || item instanceof AutoGridItem) {
    return item.state.variableName || undefined;
  }
  return undefined;
}

function getSectionRepeat(section: SceneObject): string | undefined {
  if (section instanceof SceneGridRow) {
    const repeater = section.state.$behaviors?.find(
      (behavior): behavior is RowRepeaterBehavior => behavior instanceof RowRepeaterBehavior
    );
    return repeater?.state.variableName;
  }
  const { state } = section;
  return 'repeatByVariable' in state && typeof state.repeatByVariable === 'string' && state.repeatByVariable
    ? state.repeatByVariable
    : undefined;
}

// The panel's own rule sits on its auto-grid item, and the rules of the rows and tabs around it hide everything inside.
function isConditionallyHidden(panel: VizPanel): boolean {
  for (let parent: SceneObject | undefined = panel.parent; parent; parent = parent.parent) {
    const { state } = parent;
    if ('conditionalRendering' in state && state.conditionalRendering instanceof ConditionalRenderingGroup) {
      const rule = state.conditionalRendering;
      if (rule.isActive ? !rule.state.result : hidesWhateverUnknownConditionsTurnOut(rule)) {
        return true;
      }
    }
  }
  return false;
}

// A rule is only evaluated while its section is on screen, so one in a tab the viewer hasn't opened still holds its
// default. Its variable and time range conditions can be evaluated without activating or changing anything, but a
// data condition needs its panel's query, so its result stays unknown. The rule's own check would drop that condition,
// and with "or" in a show rule, or "and" in a hide rule, the others alone could hide a panel the data would show. So
// the panel counts as hidden only when the rule hides it whichever way the unknown conditions turn out.
function hidesWhateverUnknownConditionsTurnOut(rule: ConditionalRenderingGroup): boolean {
  const { conditions, condition, visibility } = rule.state;
  if (conditions.length === 0) {
    return false;
  }
  const known = conditions.map((item) => item.evaluate());
  const shows = (unknown: boolean) => {
    const results = known.map((result) => result ?? unknown);
    const matched = condition === 'and' ? results.every(Boolean) : results.some(Boolean);
    return visibility === 'show' ? matched : !matched;
  };
  return !shows(true) && !shows(false);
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

function getSections(panel: VizPanel): DashboardPageSection[] {
  const sections: DashboardPageSection[] = [];

  for (let parent: SceneObject | undefined = panel.parent; parent; parent = parent.parent) {
    const key = parent.state.key;
    if (!key) {
      continue;
    }
    const repeat = getSectionRepeat(parent);
    // A row without a header still counts when it repeats, since its panels stand for every repeat.
    const kind = isTabItem(parent)
      ? 'tab'
      : (isRowItem(parent) && (!isHeaderHidden(parent) || repeat)) || parent instanceof SceneGridRow
        ? 'row'
        : undefined;
    if (kind) {
      const title = getStateTitle(parent) ?? '';
      sections.unshift({
        key,
        kind,
        // A repeat interpolates its first value into the title, while the section stands for every value.
        title: isInRepeatedSection(parent) ? title : interpolateText(parent, title),
        ...(repeat && { repeat }),
      });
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
