import { isEqual } from 'lodash';

import {
  type DataFrame,
  type DataTransformerConfig,
  type Field,
  type MatcherConfig,
  DataTransformerID,
} from '@grafana/data';
import {
  getRowIdentity,
  FilterByValueType,
  FilterByValueMatch,
  type FilterByValueConfig,
  type FilterByValueFilter,
  resolveFilterField,
} from '@grafana/data/internal';

export interface RowFilterContext {
  source: DataFrame;
  frameKey: string;
  frameIndex: number;
  field: Field;
  parentIndex?: number;
}

const displayName = (field: Pick<Field, 'name' | 'state'>) => field.state?.displayName ?? field.name;

export function tableFilterKey(field: Pick<Field, 'name' | 'labels' | 'state'>, parentIndex?: number) {
  return JSON.stringify([
    field.name,
    Object.entries(field.labels ?? {}).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)),
    parentIndex,
    // Fields that share a name and labels differ by display name.
    displayName(field),
  ]);
}

/**
 * Whether `predicate` refers to `field`. Given the other fields of its frame, a name and labels
 * several of them share resolve by display name, as the transformer resolves them.
 */
function refersTo(predicate: FilterByValueFilter, field: Field, fields?: readonly Field[]) {
  if (!predicate.field) {
    return predicate.fieldName === displayName(field);
  }
  if (predicate.field.name !== field.name || !isEqual(predicate.field.labels, field.labels)) {
    return false;
  }
  if (!fields) {
    return true;
  }
  const index = resolveFilterField(fields, predicate, displayName);
  return index >= 0 && displayName(fields[index]) === displayName(field);
}

export function matchesTableFilter(
  config: FilterByValueConfig,
  field: Field,
  parentIndex?: number,
  fields?: readonly Field[]
) {
  return (
    config.options.target?.parentIndex === parentIndex &&
    config.options.filters.some((predicate) => refersTo(predicate, field, fields))
  );
}

/** A top-level field's frame fields, which tell apart fields that share a name and labels. */
export function frameFields(source: DataFrame, parentIndex?: number) {
  return parentIndex == null ? source.fields : undefined;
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
  return configs.filter((config): config is FilterByValueConfig => {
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
}

function readFieldFilters(configs: readonly DataTransformerConfig[], context: RowFilterContext) {
  return configs.filter(
    (config): config is FilterByValueConfig =>
      isTableFilter(config, context.frameKey) &&
      !config.disabled &&
      matchesTableFilter(config, context.field, context.parentIndex, frameFields(context.source, context.parentIndex))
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
  const next: FilterByValueConfig = previous
    ? {
        ...previous,
        options: {
          ...previous.options,
          target: { ...previous.options.target, ...target },
          filters: [{ ...previous.options.filters[0], config: predicate }],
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

export function clearFieldFilter(current: readonly DataTransformerConfig[], context: RowFilterContext) {
  const selected = readFieldFilters(current, context);
  return selected.length ? current.filter((config) => !selected.some((selected) => selected === config)) : current;
}

export function clearFrameFilters(current: readonly DataTransformerConfig[], frameKey: string) {
  const next = current.filter((config) => !isTableFilter(config, frameKey) || config.disabled);
  return next.length === current.length ? current : next;
}
