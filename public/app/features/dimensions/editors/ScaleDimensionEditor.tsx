import { css } from '@emotion/css';
import { useCallback, useId, useMemo } from 'react';

import { type DataFrame, type GrafanaTheme2, type SelectableValue, type StandardEditorProps } from '@grafana/data';
import { t } from '@grafana/i18n';
import { type ScaleDimensionConfig } from '@grafana/schema';
import { Combobox, InlineField, InlineFieldRow, useStyles2 } from '@grafana/ui';
import { useFieldDisplayNames, useMatcherSelectOptions } from '@grafana/ui/internal';
import { NumberInput } from 'app/core/components/OptionsUI/NumberInput';

import { validateScaleOptions, validateScaleConfig } from '../scale';
import { type ScaleDimensionOptions } from '../types';
import { findField } from '../utils';

export function useDimensionFieldOptions(
  data: DataFrame[],
  fieldName: string | undefined,
  fixedValueOption: { label: string; value: string },
  fieldType?: string
) {
  const names = useFieldDisplayNames(data);
  const options = useMatcherSelectOptions(names, fieldName, {
    firstItem: fixedValueOption,
    scope: fieldType ? 'series' : undefined,
  });
  // Dimensions resolve the first matching raw or display name in each top-level frame.
  return useMemo(() => {
    if (!fieldType) {
      return { selectOptions: options, filtered: false };
    }
    const seen = new Set<string>();
    const selectOptions = options.filter(({ value }) => {
      if (value === fixedValueOption.value || !names.fields.has(value)) {
        return true;
      }
      if (seen.has(value)) {
        return false;
      }
      seen.add(value);
      return data.some((frame) => findField(frame, value)?.type === fieldType);
    });
    const filtered = Boolean(
      fieldName && names.fields.has(fieldName) && !selectOptions.some(({ value }) => value === fieldName)
    );
    return { selectOptions, filtered };
  }, [data, fieldName, fixedValueOption, fieldType, names, options]);
}

export const ScaleDimensionEditor = (
  props: StandardEditorProps<ScaleDimensionConfig, ScaleDimensionOptions> & { fixedForFilteredField?: boolean }
) => {
  const { value, context, onChange, item, id } = props;
  const { settings } = item;
  const styles = useStyles2(getStyles);

  const fixedValueOption = useMemo(
    () => ({
      label: t('dimensions.scale-dimension-editor.fixed-value-option.label.fixed-value', 'Fixed value'),
      value: '_____fixed_____',
    }),
    []
  );

  const fieldName = value?.field;
  const { selectOptions, filtered } = useDimensionFieldOptions(
    context.data,
    fieldName,
    fixedValueOption,
    settings?.filteredFieldType
  );
  const isFixed = !fieldName || (props.fixedForFilteredField && filtered);
  const minMaxStep = useMemo(() => {
    return validateScaleOptions(settings);
  }, [settings]);

  // Validate and update
  const validateAndDoChange = useCallback(
    (v: ScaleDimensionConfig) => {
      // always called with a copy so no need to spread
      onChange(validateScaleConfig(v, minMaxStep));
    },
    [onChange, minMaxStep]
  );

  const onSelectChange = useCallback(
    (selection: SelectableValue<string>) => {
      const field = selection.value;
      if (field && field !== fixedValueOption.value) {
        validateAndDoChange({
          ...value,
          field,
        });
      } else {
        validateAndDoChange({
          ...value,
          field: undefined,
        });
      }
    },
    [validateAndDoChange, value, fixedValueOption.value]
  );

  const onMinChange = useCallback(
    (min?: number) => {
      if (min !== undefined) {
        validateAndDoChange({
          ...value,
          min,
        });
      }
    },
    [validateAndDoChange, value]
  );

  const onMaxChange = useCallback(
    (max?: number) => {
      if (max !== undefined) {
        validateAndDoChange({
          ...value,
          max,
        });
      }
    },
    [validateAndDoChange, value]
  );

  const onValueChange = useCallback(
    (fixed?: number) => {
      if (fixed !== undefined) {
        validateAndDoChange({
          ...value,
          fixed,
        });
      }
    },
    [validateAndDoChange, value]
  );

  const valueInputId = useId();
  const minInputId = useId();
  const maxInputId = useId();

  const val = value ?? {};
  return (
    <>
      <div>
        <Combobox
          id={id}
          value={fieldName || fixedValueOption.value}
          options={selectOptions}
          onChange={onSelectChange}
          noOptionsMessage={t('dimensions.scale-dimension-editor.noOptionsMessage-no-fields-found', 'No fields found')}
        />
      </div>
      <div className={styles.range}>
        {isFixed && (
          <InlineFieldRow>
            <InlineField label={t('dimensions.scale-dimension-editor.label-value', 'Value')} labelWidth={8} grow={true}>
              <NumberInput id={valueInputId} value={val.fixed} {...minMaxStep} onChange={onValueChange} />
            </InlineField>
          </InlineFieldRow>
        )}
        {!isFixed && !minMaxStep.hideRange && (
          <>
            <InlineFieldRow>
              <InlineField label={t('dimensions.scale-dimension-editor.label-min', 'Min')} labelWidth={8} grow={true}>
                <NumberInput id={minInputId} value={val.min} {...minMaxStep} onChange={onMinChange} />
              </InlineField>
            </InlineFieldRow>
            <InlineFieldRow>
              <InlineField label={t('dimensions.scale-dimension-editor.label-max', 'Max')} labelWidth={8} grow={true}>
                <NumberInput id={maxInputId} value={val.max} {...minMaxStep} onChange={onMaxChange} />
              </InlineField>
            </InlineFieldRow>
          </>
        )}
      </div>
    </>
  );
};

const getStyles = (theme: GrafanaTheme2) => ({
  range: css({
    paddingTop: theme.spacing(1),
  }),
});
