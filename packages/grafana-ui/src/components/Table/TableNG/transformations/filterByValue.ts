import { isEqual, omit } from 'lodash';

import {
  type DataFrame,
  type DataTransformerConfig,
  type Field,
  type MatcherConfig,
  DataTransformerID,
} from '@grafana/data';
import {
  getFieldUniqueId,
  getRowIdentity,
  FilterByValueType,
  FilterByValueMatch,
  type FilterByValueConfig,
} from '@grafana/data/unstable';

export interface RowFilterContext {
  source: DataFrame;
  frameKey: string;
  frameIndex: number;
  field: Field;
  parentIndex?: number;
}

export function tableFilterKey(field: Pick<Field, 'name' | 'labels' | 'state'>, parentIndex?: number) {
  return JSON.stringify([
    field.name,
    Object.entries(field.labels ?? {}).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)),
    parentIndex,
    field.state?.uniqueId,
  ]);
}

export function matchesTableFilter(config: FilterByValueConfig, field: Field, parentIndex?: number) {
  return (
    config.options.target?.parentIndex === parentIndex &&
    config.options.filters.some((predicate) =>
      predicate.field
        ? predicate.field.name === field.name &&
          isEqual(predicate.field.labels, field.labels) &&
          (predicate.fieldId === undefined || predicate.fieldId === field.state?.uniqueId)
        : predicate.fieldName === (field.state?.displayName ?? field.name)
    )
  );
}

function isTableFilter(config: DataTransformerConfig, frameKey: string): config is FilterByValueConfig {
  return config.id === DataTransformerID.filterByValue && config.options.target?.frameKey === frameKey;
}

export function activeFilters(
  configs: readonly DataTransformerConfig[],
  frameKey: string,
  source: DataFrame
): FilterByValueConfig[] {
  const parentKeys = new Map<number, string>();
  const active = configs.filter((config): config is FilterByValueConfig => {
    if (!isTableFilter(config, frameKey) || config.disabled) {
      return false;
    }
    const target = config.options.target;
    if (target?.parentIndex != null && target.parentKey != null) {
      let currentKey = parentKeys.get(target.parentIndex);
      if (currentKey === undefined) {
        currentKey = getRowIdentity(source, target.parentIndex);
        parentKeys.set(target.parentIndex, currentKey);
      }
      return target.parentKey === currentKey;
    }
    return true;
  });
  return active.map((config) => withFirstFieldIds(config, source));
}

// A filter saved without an id applies to the first field with its name and labels, as in the
// transformer. Giving it that field's id keeps the other fields that share them from claiming it.
function withFirstFieldIds(config: FilterByValueConfig, source: DataFrame): FilterByValueConfig {
  if (config.options.target?.parentIndex != null) {
    return config;
  }
  let changed = false;
  const filters = config.options.filters.map((filter) => {
    const shared = filter.field && filter.fieldId === undefined ? withIdentity(source, filter.field) : [];
    if (shared.length < 2) {
      return filter;
    }
    changed = true;
    return { ...filter, fieldId: getFieldUniqueId(shared[0], source) };
  });
  return changed ? { ...config, options: { ...config.options, filters } } : config;
}

function readFieldFilters(configs: readonly DataTransformerConfig[], context: RowFilterContext) {
  return configs.filter(
    (config): config is FilterByValueConfig =>
      isTableFilter(config, context.frameKey) &&
      !config.disabled &&
      matchesTableFilter(withFirstFieldIds(config, context.source), context.field, context.parentIndex)
  );
}

export function writeTableFilter(
  current: readonly DataTransformerConfig[],
  predicate: MatcherConfig,
  { source, frameKey, frameIndex, field, parentIndex }: RowFilterContext
): readonly DataTransformerConfig[] {
  const selected = readFieldFilters(current, { source, frameKey, frameIndex, field, parentIndex });
  const parentKey = parentIndex == null ? undefined : getRowIdentity(source, parentIndex);
  const previous = selected.find(
    (config) => config.options.target?.parentKey == null || config.options.target.parentKey === parentKey
  );
  const target = { frameKey, frameIndex, refId: source.refId, parentIndex, parentKey };
  // Only fields that share a name and labels need the id. The others keep resolving by name and
  // labels, which hold when field overrides change display names.
  const fieldId =
    parentIndex == null && withIdentity(source, field).length > 1 ? getFieldUniqueId(field, source) : undefined;
  const withFieldId = fieldId === undefined ? {} : { fieldId };
  const next: FilterByValueConfig = previous
    ? {
        ...previous,
        options: {
          ...previous.options,
          target: { ...previous.options.target, ...target },
          // A filter saved before its field shared a name and labels gets the id when edited.
          filters: [{ ...omit(previous.options.filters[0], 'fieldId'), ...withFieldId, config: predicate }],
        },
      }
    : {
        id: DataTransformerID.filterByValue,
        options: {
          type: FilterByValueType.include,
          match: FilterByValueMatch.all,
          missingField: 'ignore',
          target,
          filters: [
            {
              fieldName: field.state?.displayName ?? field.name,
              field: { name: field.name, labels: field.labels },
              ...withFieldId,
              config: predicate,
            },
          ],
        },
      };
  const replacement = previous ?? selected[0];
  if (replacement) {
    const selectedSet = new Set<DataTransformerConfig>(selected);
    return current.flatMap((config) => (config === replacement ? [next] : selectedSet.has(config) ? [] : [config]));
  }
  // Child predicates must run before parent rows are removed; all filters precede organization.
  const insertion = current.findIndex(
    (config) =>
      config.id !== DataTransformerID.filterByValue ||
      (parentIndex != null && config.options.target?.parentIndex == null)
  );
  const index = insertion < 0 ? current.length : insertion;
  return [...current.slice(0, index), next, ...current.slice(index)];
}

function withIdentity(frame: DataFrame, identity: Pick<Field, 'name' | 'labels'>) {
  return frame.fields.filter((field) => field.name === identity.name && isEqual(field.labels, identity.labels));
}

export function clearFieldFilter(current: readonly DataTransformerConfig[], context: RowFilterContext) {
  const selected = readFieldFilters(current, context);
  return selected.length ? current.filter((config) => !selected.some((selected) => selected === config)) : current;
}

export function clearFrameFilters(current: readonly DataTransformerConfig[], frameKey: string) {
  const next = current.filter((config) => !isTableFilter(config, frameKey) || config.disabled);
  return next.length === current.length ? current : next;
}
