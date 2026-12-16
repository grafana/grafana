import { css } from '@emotion/css';
import { useId, useMemo } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { INSTRUMENTATION_SCOPE, SERVICE, SPAN_KIND, type SpanBarOptions, TAG } from '@grafana/o11y-ds-frontend';
import { Combobox, type ComboboxOption, useStyles2 } from '@grafana/ui';

import { type Trace } from '../types/trace';

export type SpanColorBy = Pick<SpanBarOptions, 'colorBy' | 'colorTag'>;

// A tag option's value carries its key, so a key can never clash with the service or span kind options.
const TAG_VALUE_PREFIX = 'tag:';

/**
 * Returns every attribute and resource attribute key in the trace, sorted.
 */
export function getTraceTagKeys(trace: Trace): string[] {
  const keys = new Set<string>();
  for (const span of trace.spans) {
    span.tags.forEach((tag) => keys.add(tag.key));
    span.process?.tags?.forEach((tag) => keys.add(tag.key));
  }
  return [...keys].sort();
}

type Props = {
  trace: Trace;
  spanBarOptions: SpanBarOptions | undefined;
  onChange: (colorBy: SpanColorBy) => void;
};

export function SpanColorByPicker({ trace, spanBarOptions, onChange }: Props) {
  const styles = useStyles2(getStyles);
  const labelId = useId();
  const colorTag = spanBarOptions?.colorBy === TAG ? spanBarOptions.colorTag?.trim() : undefined;

  const options = useMemo(() => {
    const keys = getTraceTagKeys(trace);
    // A default tag from the data source settings stays selectable when this trace lacks it.
    if (colorTag && !keys.includes(colorTag)) {
      keys.push(colorTag);
    }
    const attributes = t('explore.span-color-by.attributes', 'Attributes');
    const tagOptions: Array<ComboboxOption<string>> = keys.map((key) => ({
      label: key,
      value: TAG_VALUE_PREFIX + key,
      group: attributes,
    }));
    return [
      { label: t('explore.span-color-by.service', 'Service'), value: SERVICE },
      { label: t('explore.span-color-by.span-kind', 'Span kind'), value: SPAN_KIND },
      {
        label: t('explore.span-color-by.instrumentation-scope', 'Instrumentation scope'),
        value: INSTRUMENTATION_SCOPE,
      },
      ...tagOptions,
    ];
  }, [trace, colorTag]);

  let value = SERVICE;
  if (colorTag) {
    value = TAG_VALUE_PREFIX + colorTag;
  } else if (spanBarOptions?.colorBy === SPAN_KIND || spanBarOptions?.colorBy === INSTRUMENTATION_SCOPE) {
    value = spanBarOptions.colorBy;
  }

  return (
    <div className={styles.container}>
      <span id={labelId} className={styles.label}>
        {t('explore.span-color-by.label', 'Color by')}
      </span>
      <Combobox
        aria-labelledby={labelId}
        options={options}
        value={value}
        width="auto"
        minWidth={14}
        maxWidth={40}
        onChange={(option) => {
          if (option.value.startsWith(TAG_VALUE_PREFIX)) {
            onChange({ colorBy: TAG, colorTag: option.value.slice(TAG_VALUE_PREFIX.length) });
          } else {
            onChange({ colorBy: option.value, colorTag: undefined });
          }
        }}
      />
    </div>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  container: css({
    display: 'flex',
    alignItems: 'center',
    gap: theme.spacing(1),
  }),
  label: css({
    fontSize: theme.typography.sm.fontSize,
    whiteSpace: 'nowrap',
  }),
});
