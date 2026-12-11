import { useCallback, useMemo, useRef } from 'react';

import { Combobox, type ComboboxOption } from '@grafana/ui';

import { labelsApi } from '../api/labelsApi';
import { usePluginBridge } from '../hooks/usePluginBridge';
import { SupportedPlugin } from '../types/pluginBridges';

import { catalogFirst, labelOptions } from './rule-editor/labels/labelSources';

type PickerOptions = Array<ComboboxOption<string>> | ((query: string) => Promise<Array<ComboboxOption<string>>>);

/**
 * What a label matcher's pickers offer: the labels and values Label management curates, where it's installed,
 * and nothing otherwise, so the pickers take any label or value as typed.
 */
export function useLabelCatalogOptions() {
  const { installed = false } = usePluginBridge(SupportedPlugin.Labels);
  const { currentData: catalogLabels = [] } = labelsApi.endpoints.getLabels.useQuery(undefined, {
    skip: !installed,
  });
  const [fetchLabelValues] = labelsApi.endpoints.getLabelValues.useLazyQuery();

  const catalogKeys = useMemo(() => new Set(catalogLabels.map((label) => label.name)), [catalogLabels]);
  const keyOptions = useMemo(() => labelOptions(catalogFirst(catalogKeys, []), { describe: true }), [catalogKeys]);

  const valuesFor = useCallback(
    (key: string) =>
      async (query: string): Promise<Array<ComboboxOption<string>>> => {
        if (!catalogKeys.has(key)) {
          return [];
        }
        const result = await fetchLabelValues({ key }, true).unwrap();
        const values = (result?.values ?? []).map((value) => value.name);
        const lowerQuery = query.toLowerCase();
        const matching = catalogFirst(values, []).filter(({ value }) => value.toLowerCase().includes(lowerQuery));
        return labelOptions(matching, { describe: true });
      },
    [catalogKeys, fetchLabelValues]
  );

  return { keyOptions, valuesFor };
}

interface MatcherLabelPickerProps {
  id: string;
  placeholder: string;
  options: PickerOptions;
  value: string;
  onChange: (value: string) => void;
  onBlur: () => void;
  autoFocus?: boolean;
}

/**
 * The label picker alert rules use, holding a matcher's label or value. Text typed and left without picking an
 * option is kept, as it was when matchers were text fields, instead of being cleared.
 */
export const MatcherLabelPicker = ({
  id,
  placeholder,
  options,
  value,
  onChange,
  onBlur,
  autoFocus,
}: MatcherLabelPickerProps) => {
  const inputRef = useRef<HTMLInputElement>(null);

  return (
    <Combobox<string>
      id={id}
      inputRef={inputRef}
      placeholder={placeholder}
      autoFocus={autoFocus}
      width={22}
      options={options}
      value={value ? { label: value, value } : null}
      onChange={(option) => onChange(option.value)}
      onBlur={() => {
        const typed = inputRef.current?.value ?? '';
        if (typed && typed !== value) {
          onChange(typed);
        }
        onBlur();
      }}
      createCustomValue
    />
  );
};
