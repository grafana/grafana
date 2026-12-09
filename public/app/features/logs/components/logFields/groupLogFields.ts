import { t } from '@grafana/i18n';

import { groupOTelAttributes, type OTelAttributeCategory } from '../otel/details';
import { OTEL_PROBE_FIELD } from '../otel/formats';

export interface LogFieldGroup<T> {
  fields: T[];
  icon: OTelAttributeCategory['icon'];
  id: string;
  label: string;
}

/**
 * OTel logs are grouped by attribute category, like the log details do. Any other logs get a single group.
 */
export function groupLogFields<T extends { name: string }>(fields: T[]): Array<LogFieldGroup<T>> {
  if (!fields.length) {
    return [];
  }

  const isOTel = fields.some((field) => field.name === OTEL_PROBE_FIELD);
  if (!isOTel) {
    return [{ fields, icon: 'list-ul', id: 'fields', label: t('logs.log-fields.group-fields', 'Fields') }];
  }

  return groupOTelAttributes(fields, (field) => field.name).map(({ category, items }) => ({
    fields: items,
    icon: category.icon,
    id: category.id,
    label: t(category.labelKey, category.defaultLabel),
  }));
}
