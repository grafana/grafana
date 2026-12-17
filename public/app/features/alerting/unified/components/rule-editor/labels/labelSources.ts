import { t } from '@grafana/i18n';
import { type ComboboxOption } from '@grafana/ui';

export interface LabelSuggestion {
  value: string;
  /** Curated in Label management, rather than only used by an existing alert rule. */
  fromCatalog: boolean;
}

/**
 * Label management curates the labels everyone picks from, and existing alert rules show what is in use.
 * Every label picker lists the catalog's first, then the ones only rules use, each once.
 */
export function catalogFirst(catalog: Iterable<string>, inUse: Iterable<string>): LabelSuggestion[] {
  const fromCatalog = [...new Set(catalog)];
  const known = new Set(fromCatalog);
  const onlyInUse = [...new Set(inUse)].filter((value) => !known.has(value));
  return [
    ...fromCatalog.map((value) => ({ value, fromCatalog: true })),
    ...onlyInUse.map((value) => ({ value, fromCatalog: false })),
  ];
}

/** Picker options that say where each label comes from, when Label management is there to name. */
export function labelOptions(
  suggestions: LabelSuggestion[],
  { describe, taken = new Set<string>() }: { describe: boolean; taken?: Set<string> }
): Array<ComboboxOption<string>> {
  return suggestions.map(({ value, fromCatalog }) => ({
    label: value,
    value,
    disabled: taken.has(value),
    ...(describe && {
      description: fromCatalog
        ? t('alerting.label-sources.from-label-management', 'From Label management')
        : t('alerting.label-sources.used-by-alert-rules', 'Used by other alert rules'),
    }),
  }));
}
