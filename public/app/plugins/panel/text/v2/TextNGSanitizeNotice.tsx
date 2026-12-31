import { type FilteredMarkup } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Badge } from '@grafana/ui';

export const SANITIZE_NOTICE_TEST_ID = 'TextNG-sanitize-notice';

export function describeFilteredMarkup({ tag, attribute }: FilteredMarkup): string {
  return attribute ? `${attribute} on <${tag}>` : `<${tag}>`;
}

interface Props {
  filtered: FilteredMarkup[];
}

/**
 * Shown in the editor when HTML sanitization removed part of the template, so markup that
 * silently does nothing (an onclick handler, a script tag) can be traced to the filter.
 */
export function TextNGSanitizeNotice({ filtered }: Props) {
  return (
    <Badge
      color="blue"
      icon="shield"
      text={t('textng.sanitize.label', 'HTML filtered')}
      tooltip={t(
        'textng.sanitize.tooltip',
        'Sanitization removed markup that is not allowed in the Text panel: {{items}}',
        { items: filtered.map(describeFilteredMarkup).join(', ') }
      )}
      data-testid={SANITIZE_NOTICE_TEST_ID}
    />
  );
}
