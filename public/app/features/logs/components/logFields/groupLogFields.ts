import { t } from '@grafana/i18n';

import { LOG_LINE_BODY_FIELD_NAME } from '../fieldSelector/logFields';
import { groupOTelAttributes, type OTelAttributeCategory } from '../otel/details';
import { OTEL_PROBE_FIELD } from '../otel/formats';
import { getNormalizedFieldName } from '../panel/processing';

interface NamedField {
  name: string;
}

interface FieldWithPercent extends NamedField {
  stats: { percentOfLinesWithLabel: number };
}

/**
 * The log level is a logs panel setting, not a field, so it has no name.
 */
export type LogFieldItem =
  | { label: string; type: 'level' }
  | { label: string; name: string; percentOfLines?: number; suggested?: boolean; type: 'field' };

export interface LogFieldGroup {
  fields: LogFieldItem[];
  icon: OTelAttributeCategory['icon'];
  id: string;
  label: string;
}

const toLogFieldItem = ({ name, stats }: FieldWithPercent): LogFieldItem => ({
  label: getNormalizedFieldName(name),
  name,
  percentOfLines: stats.percentOfLinesWithLabel,
  type: 'field',
});

function getLogGroup(
  fields: FieldWithPercent[],
  suggestedFields: FieldWithPercent[],
  hasLevel: boolean
): LogFieldGroup {
  // Suggested fields carry placeholder stats, so prefer the measured ones
  const measured = new Map(fields.map((field) => [field.name, field]));
  const bodyItem: LogFieldItem = {
    label: t('logs.log-fields.log-line-body', 'Log line body'),
    name: LOG_LINE_BODY_FIELD_NAME,
    type: 'field',
  };
  const levelItems: LogFieldItem[] = hasLevel
    ? [{ label: t('logs.log-fields.log-level', 'Log level'), type: 'level' }]
    : [];

  return {
    fields: [
      ...levelItems,
      bodyItem,
      ...suggestedFields
        .filter((field) => field.name !== LOG_LINE_BODY_FIELD_NAME)
        .map((field) => ({ ...toLogFieldItem(measured.get(field.name) ?? field), suggested: true })),
    ],
    icon: 'file-alt',
    id: 'log',
    label: t('logs.log-fields.group-log', 'Log'),
  };
}

/**
 * Builds the displayed groups, starting with the log group. Suggested fields are listed there only.
 * OTel logs get the remaining fields grouped by attribute category, like the log details do.
 * Any other logs get them in a single group.
 */
export function groupLogFields(
  fields: FieldWithPercent[],
  suggestedFields: FieldWithPercent[],
  hasLevel: boolean
): LogFieldGroup[] {
  const suggested = new Set(suggestedFields.map((field) => field.name));
  const remaining = fields.filter((field) => !suggested.has(field.name));
  const groups = [getLogGroup(fields, suggestedFields, hasLevel)];

  if (!remaining.length) {
    return groups;
  }

  const isOTel = fields.some((field) => field.name === OTEL_PROBE_FIELD);
  if (!isOTel) {
    groups.push({
      fields: remaining.map(toLogFieldItem),
      icon: 'list-ul',
      id: 'fields',
      label: t('logs.log-fields.group-fields', 'Fields'),
    });
    return groups;
  }

  groupOTelAttributes(remaining, (field) => field.name).forEach(({ category, items }) => {
    groups.push({
      fields: items.map(toLogFieldItem),
      icon: category.icon,
      id: category.id,
      label: t(category.labelKey, category.defaultLabel),
    });
  });
  return groups;
}
