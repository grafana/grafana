import { type Labels } from '@grafana/data';

import { generateRowKey } from './rows/utils';
import { type RuleInstances } from './scene/AlertRuleInstances';
import { type AlertRuleRow, EmptyLabelValue, type GenericGroupedRow, type WorkbenchRow } from './types';

export interface ExpansionState {
  /** Set by "Expand all" / "Collapse all"; decides groups the user hasn't toggled since. */
  mode: 'default' | 'expanded' | 'collapsed';
  groups: Map<string, boolean>;
  openRules: Set<string>;
}

export type FlatRow =
  | { type: 'group'; key: string; depth: number; row: GenericGroupedRow; isOpen: boolean }
  | { type: 'alertRule'; key: string; depth: number; row: AlertRuleRow; isOpen: boolean }
  | {
      type: 'instance';
      key: string;
      depth: number;
      ruleUID: string;
      instance: RuleInstances['instances'][number];
      commonLabels: Labels;
    }
  | { type: 'instancesLoading'; key: string; depth: number }
  | { type: 'noInstances'; key: string; depth: number; ruleUID: string };

export interface ExpandedRule {
  key: string;
  ruleUID: string;
  /** label=value of every group above the rule, so its instance query is scoped to them. */
  groupLabels: Record<string, string>;
}

/** Turns the row tree into the rows currently visible, in display order, so they can be virtualised. */
export function flattenWorkbenchRows(
  rows: WorkbenchRow[],
  expansion: ExpansionState,
  instancesByRule: Map<string, RuleInstances>
): { flatRows: FlatRow[]; expandedRules: ExpandedRule[] } {
  const flatRows: FlatRow[] = [];
  const expandedRules: ExpandedRule[] = [];

  const visit = (row: WorkbenchRow, key: string, depth: number, groupLabels: Record<string, string>) => {
    if (row.type === 'alertRule') {
      const isOpen = expansion.openRules.has(key);
      flatRows.push({ type: 'alertRule', key, depth, row, isOpen });
      if (!isOpen) {
        return;
      }

      const { ruleUID } = row.metadata;
      expandedRules.push({ key, ruleUID, groupLabels });
      const loaded = instancesByRule.get(key);
      if (!loaded) {
        flatRows.push({ type: 'instancesLoading', key: `${key}-loading`, depth });
      } else if (loaded.instances.length === 0) {
        flatRows.push({ type: 'noInstances', key: `${key}-empty`, depth, ruleUID });
      } else {
        loaded.instances.forEach((instance) => {
          // Keyed by labels, so an open instance drawer stays on its instance when a refresh adds or removes others.
          flatRows.push({
            type: 'instance',
            key: `${key}-instance-${instance.key}`,
            depth,
            ruleUID,
            instance,
            commonLabels: loaded.commonLabels,
          });
        });
      }
      return;
    }

    const isOpen = isGroupOpen(row, key, expansion);
    flatRows.push({ type: 'group', key, depth, row, isOpen });
    if (!isOpen) {
      return;
    }

    // EmptyLabelValue (instances missing this label) maps to "" which produces label="" in PromQL.
    const childGroupLabels = {
      ...groupLabels,
      [row.metadata.label]: row.metadata.value === EmptyLabelValue ? '' : row.metadata.value,
    };
    row.rows.forEach((child, index) =>
      visit(child, `${key}-${generateRowKey(child, index)}`, depth + 1, childGroupLabels)
    );
  };

  rows.forEach((row, index) => visit(row, generateRowKey(row, index), 0, {}));

  return { flatRows, expandedRules };
}

function isGroupOpen(row: GenericGroupedRow, key: string, { mode, groups }: ExpansionState): boolean {
  const toggled = groups.get(key);
  if (toggled !== undefined) {
    return toggled;
  }
  if (mode !== 'default') {
    return mode === 'expanded';
  }
  return row.metadata.label === 'grafana_folder' || row.metadata.value !== EmptyLabelValue;
}
