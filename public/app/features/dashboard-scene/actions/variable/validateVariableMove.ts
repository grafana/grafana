import { t } from '@grafana/i18n';
import {
  LocalValueVariable,
  type SceneObject,
  type SceneVariable,
  SceneVariableSet,
  VizPanel,
  getClosest,
  isRepeatCloneOrChildOf,
  sceneGraph,
  sceneUtils,
} from '@grafana/scenes';

import { type RowItem } from '../../scene/layout-rows/RowItem';
import { type TabItem } from '../../scene/layout-tabs/TabItem';
import { isTabItem } from '../../scene/types/LayoutItemTypeGuards';
import { getPredefinedVariableShadowWarning, isSceneVariable } from '../../settings/variables/utils';
import { getRepeatSourceObject } from '../../utils/clone';
import { isPredefinedOrigin } from '../../utils/predefinedVariables';
import { getDashboardSceneFor } from '../../utils/utils';

import { isSectionOwner, resolveVariableMoveTarget, type VariableMoveTarget } from './moveVariable';

export interface VariableMoveValidation {
  /** Set when the move cannot happen at all. */
  error?: string;
  /** Things that will change for the user; the move should be confirmed first. */
  warnings: string[];
}

export function getVariableMoveTargetLabel(target: VariableMoveTarget): string {
  if (isSectionOwner(target)) {
    return target.state.title || t('dashboard-scene.move-variable.untitled-section', 'Untitled section');
  }
  return t('dashboard-scene.move-variable.dashboard-target', 'Dashboard');
}

export function validateVariableMove(variable: SceneVariable, rawTarget: VariableMoveTarget): VariableMoveValidation {
  const target = resolveVariableMoveTarget(rawTarget);
  const name = variable.state.name;
  const targetLabel = getVariableMoveTargetLabel(target);
  const warnings: string[] = [];

  const targetSet = target.state.$variables;
  const existing = targetSet instanceof SceneVariableSet ? targetSet.getByName(name) : undefined;
  if (existing && existing !== variable && !isPredefinedOrigin(existing.state.origin)) {
    return {
      error: t(
        'dashboard-scene.move-variable.name-conflict',
        'A variable named {{name}} already exists in {{target}}.',
        { name, target: targetLabel, interpolation: { escapeValue: false } }
      ),
      warnings,
    };
  }

  const brokenRepeats = findRepeatsBrokenByMove(variable, target);
  if (brokenRepeats.length > 0) {
    return {
      error: t(
        'dashboard-scene.move-variable.breaks-repeat',
        '${{name}} cannot be moved to {{target}} because these sections repeat by it: {{sections}}.',
        {
          name,
          target: targetLabel,
          sections: formatItemList(brokenRepeats.map((s) => quoteTitle(getVariableMoveTargetLabel(s)))),
          interpolation: { escapeValue: false },
        }
      ),
      warnings,
    };
  }

  // Any other same-name variable was rejected above, so this one is global or from the folder.
  if (existing && existing !== variable) {
    warnings.push(getPredefinedVariableShadowWarning());
  }

  const lost = findReferencesLostByMove(variable, target);
  if (lost.length > 0) {
    warnings.push(
      t(
        'dashboard-scene.move-variable.lost-references',
        'Moving ${{name}} to {{target}} breaks references outside it in: {{items}}.',
        { name, target: targetLabel, items: formatItemList(lost), interpolation: { escapeValue: false } }
      )
    );
  }

  const unresolvedDeps = findUnresolvedDependencies(variable, target);
  if (unresolvedDeps.length > 0) {
    warnings.push(
      t(
        'dashboard-scene.move-variable.unresolved-dependencies',
        '${{name}} depends on {{deps}}, which is not available in {{target}}.',
        {
          name,
          deps: unresolvedDeps.map((d) => `$${d}`).join(', '),
          target: targetLabel,
          interpolation: { escapeValue: false },
        }
      )
    );
  }

  if (hasSameNameAbove(variable, target)) {
    warnings.push(
      t(
        'dashboard-scene.move-variable.shadows-ancestor',
        'A variable named {{name}} already exists above {{target}}. The moved variable will override it there.',
        { name, target: targetLabel, interpolation: { escapeValue: false } }
      )
    );
  }

  if (hasSameNameBelow(variable, target)) {
    warnings.push(
      t(
        'dashboard-scene.move-variable.shadowed-by-section',
        'A section inside {{target}} has its own {{name}} variable, which will keep overriding the moved one there.',
        { name, target: targetLabel, interpolation: { escapeValue: false } }
      )
    );
  }

  return { warnings };
}

/** True if `obj` sits under `target` (or under a repeat clone of it). */
function isUnder(obj: SceneObject, target: SceneObject): boolean {
  let current: SceneObject | undefined = obj;
  while (current) {
    if (current === target || (isSectionOwner(current) && getRepeatSourceObject(current) === target)) {
      return true;
    }
    current = current.parent;
  }
  return false;
}

/** True if `obj` resolves `name` to `variable` today but won't once the variable lives in `target`. */
function losesVariable(obj: SceneObject, variable: SceneVariable, target: SceneObject): boolean {
  return sceneGraph.lookupVariable(variable.state.name, obj) === variable && !isUnder(obj, target);
}

/**
 * Rows and tabs don't list their repeat variable as a dependency, and they look it up from
 * their parent layout rather than their own set, so they are checked separately.
 */
function findRepeatsBrokenByMove(variable: SceneVariable, target: SceneObject): Array<RowItem | TabItem> {
  const dashboard = getDashboardSceneFor(variable);
  const name = variable.state.name;
  const broken: Array<RowItem | TabItem> = [];
  sceneGraph.findAllObjects(dashboard, (obj) => {
    if (
      isSectionOwner(obj) &&
      obj.state.repeatByVariable === name &&
      !isRepeatCloneOrChildOf(obj) &&
      obj.parent &&
      losesVariable(obj.parent, variable, target)
    ) {
      broken.push(obj);
    }
    return false;
  });
  return broken;
}

function findReferencesLostByMove(variable: SceneVariable, target: SceneObject) {
  const dashboard = getDashboardSceneFor(variable);
  const name = variable.state.name;
  const dependents = sceneGraph.findAllObjects(
    dashboard,
    (obj) => obj !== variable && Boolean(obj.variableDependency?.hasDependencyOn(name))
  );

  // A Set, so repeat clones and several queries in one panel are listed once.
  const lost = new Set<string>();
  for (const obj of dependents) {
    if (losesVariable(obj, variable, target)) {
      lost.add(describeDependent(obj));
    }
  }
  for (const owner of findShowHideRuleOwners(dashboard, name)) {
    if (losesVariable(owner, variable, target)) {
      lost.add(
        t('dashboard-scene.move-variable.dependent-rule', 'show/hide rule of {{title}}', {
          title: quoteTitle(isSectionOwner(owner) ? owner.state.title : findPanel(owner)?.state.title),
          interpolation: { escapeValue: false },
        })
      );
    }
  }
  return [...lost];
}

/**
 * Rows, tabs and grid items with a show/hide rule on the variable. Rules don't list the variable as a
 * dependency, and they look it up from the object they belong to.
 */
function findShowHideRuleOwners(dashboard: SceneObject, name: string): SceneObject[] {
  const owners: SceneObject[] = [];
  sceneGraph.findAllObjects(dashboard, (obj) => {
    // Matches the state shape, because importing the condition class creates circular dependencies.
    if ('variable' in obj.state && obj.state.variable === name && 'operator' in obj.state) {
      const owner = obj.parent?.parent;
      if (owner) {
        owners.push(owner);
      }
    }
    return false;
  });
  return owners;
}

const MAX_LISTED_ITEMS = 5;
const MAX_TITLE_LENGTH = 40;

function formatItemList(items: string[]): string {
  const listed = items.slice(0, MAX_LISTED_ITEMS).join(', ');
  const rest = items.length - MAX_LISTED_ITEMS;
  return rest > 0
    ? t('dashboard-scene.move-variable.items-and-more', '{{listed}} and {{remaining}} more', {
        listed,
        remaining: rest,
        interpolation: { escapeValue: false },
      })
    : listed;
}

function quoteTitle(title: string | undefined): string {
  const text = title ?? '';
  return `"${text.length > MAX_TITLE_LENGTH ? `${text.slice(0, MAX_TITLE_LENGTH - 1)}…` : text}"`;
}

function describeDependent(obj: SceneObject): string {
  const panel = findPanel(obj);
  if (panel) {
    return t('dashboard-scene.move-variable.dependent-panel', 'panel {{title}}', {
      title: quoteTitle(panel.state.title),
      interpolation: { escapeValue: false },
    });
  }
  if (isSectionOwner(obj)) {
    const options = { title: quoteTitle(obj.state.title), interpolation: { escapeValue: false } };
    return isTabItem(obj)
      ? t('dashboard-scene.move-variable.dependent-tab', 'tab title {{title}}', options)
      : t('dashboard-scene.move-variable.dependent-row', 'row title {{title}}', options);
  }
  if (isSceneVariable(obj)) {
    return t('dashboard-scene.move-variable.dependent-variable', 'variable ${{name}}', {
      name: obj.state.name,
      interpolation: { escapeValue: false },
    });
  }
  return t('dashboard-scene.move-variable.dependent-other', 'another dashboard item');
}

/** The panel `obj` belongs to, or the panel inside it when `obj` is a grid item. */
function findPanel(obj: SceneObject): VizPanel | undefined {
  if ('body' in obj.state && obj.state.body instanceof VizPanel) {
    return obj.state.body;
  }
  return getClosest(obj, (o) => (o instanceof VizPanel ? o : undefined));
}

function findUnresolvedDependencies(variable: SceneVariable, target: SceneObject): string[] {
  const names = variable.variableDependency?.getNames() ?? new Set<string>();
  const unresolved: string[] = [];
  for (const dep of names) {
    if (dep === variable.state.name || dep.startsWith('__')) {
      continue;
    }
    // Names that aren't variables anywhere are data source macros such as $timeFilter, not dependencies.
    if (!sceneGraph.lookupVariable(dep, target) && isVariableNameInDashboard(target, dep)) {
      unresolved.push(dep);
    }
  }
  return unresolved;
}

function isVariableNameInDashboard(obj: SceneObject, name: string): boolean {
  const dashboard = getDashboardSceneFor(obj);
  const hasName = (o: SceneObject) => {
    const set = o.state.$variables;
    return set instanceof SceneVariableSet && set.getByName(name) !== undefined;
  };
  return hasName(dashboard) || sceneGraph.findAllObjects(dashboard, hasName).length > 0;
}

function hasSameNameAbove(variable: SceneVariable, target: SceneObject): boolean {
  const name = variable.state.name;
  let current = target.parent;
  while (current) {
    const set = current.state.$variables;
    if (set instanceof SceneVariableSet) {
      const found = set.getByName(name);
      if (found && found !== variable) {
        return true;
      }
    }
    current = current.parent;
  }
  return false;
}

function hasSameNameBelow(variable: SceneVariable, target: SceneObject): boolean {
  const name = variable.state.name;
  const ownSet = target.state.$variables;
  const matches = sceneGraph.findAllObjects(target, (obj) => {
    if (obj === target || !isSectionOwner(obj) || obj.state.repeatSourceKey) {
      return false;
    }
    const set = obj.state.$variables;
    if (!(set instanceof SceneVariableSet) || set === ownSet) {
      return false;
    }
    // Repeating by the variable adds a local copy of it to the section, which follows the moved variable.
    return set.state.variables.some(
      (v) =>
        v.state.name === name && v !== variable && !(v instanceof LocalValueVariable) && !sceneUtils.isAdHocVariable(v)
    );
  });
  return matches.length > 0;
}
