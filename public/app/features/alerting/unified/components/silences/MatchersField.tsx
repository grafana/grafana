import { css, cx } from '@emotion/css';
import { useCallback, useMemo, useRef } from 'react';
import { Controller, useFieldArray, useFormContext } from 'react-hook-form';

import { type GrafanaTheme2 } from '@grafana/data';
import { Trans, t } from '@grafana/i18n';
import { Button, Combobox, type ComboboxOption, Field, IconButton, Select, useStyles2 } from '@grafana/ui';
import { MatcherOperator } from 'app/plugins/datasource/alertmanager/types';

import { labelsApi } from '../../api/labelsApi';
import { usePluginBridge } from '../../hooks/usePluginBridge';
import { SupportedPlugin } from '../../types/pluginBridges';
import { type SilenceFormFields } from '../../types/silence-form';
import { matcherFieldOptions } from '../../utils/alertmanager';
import { catalogFirst, labelOptions } from '../rule-editor/labels/labelSources';

interface Props {
  className?: string;
  /** A rule-scoped silence already targets one rule, so matchers only narrow it and are optional. */
  scopedToRule: boolean;
}

const MatchersField = ({ className, scopedToRule }: Props) => {
  const required = !scopedToRule;
  const styles = useStyles2(getStyles);
  const formApi = useFormContext<SilenceFormFields>();
  const {
    control,
    watch,
    formState: { errors },
  } = formApi;

  const { fields: matchers = [], append, remove } = useFieldArray<SilenceFormFields>({ name: 'matchers' });

  // Matchers use the same picker as alert rule labels: it offers the labels Label management curates,
  // when it's installed, and always takes any label or value.
  const { installed: labelCatalogInstalled = false } = usePluginBridge(SupportedPlugin.Labels);
  const { currentData: catalogLabels = [] } = labelsApi.endpoints.getLabels.useQuery(undefined, {
    skip: !labelCatalogInstalled,
  });
  const [fetchLabelValues] = labelsApi.endpoints.getLabelValues.useLazyQuery();
  const catalogKeys = useMemo(() => new Set(catalogLabels.map((label) => label.name)), [catalogLabels]);
  const keyOptions = useMemo(() => labelOptions(catalogFirst(catalogKeys, []), { describe: true }), [catalogKeys]);
  const formMatchers = watch('matchers');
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

  return (
    <div className={className}>
      <Field
        label={
          scopedToRule
            ? t('alerting.matchers-field.label-refine-affected-alerts', 'Refine affected alerts')
            : t('alerting.matchers-field.label-matching-labels', 'Matching labels')
        }
        required={required}
      >
        <div>
          <div className={cx(styles.matchers, styles.indent)}>
            {matchers.map((matcher, index) => {
              return (
                <div className={styles.row} key={`${matcher.id}`} data-testid="matcher">
                  <Field
                    label={t('alerting.matchers-field.label-label', 'Label')}
                    htmlFor={`matcher-${index}-label`}
                    invalid={!!errors?.matchers?.[index]?.name}
                    error={errors?.matchers?.[index]?.name?.message}
                  >
                    <Controller
                      control={control}
                      name={`matchers.${index}.name`}
                      defaultValue={matcher.name}
                      rules={{
                        required: {
                          value: required,
                          message: t('alerting.matchers-field.message.required', 'Required.'),
                        },
                      }}
                      render={({ field: { onChange, onBlur, value } }) => (
                        <MatcherPicker
                          id={`matcher-${index}-label`}
                          placeholder={t('alerting.matchers-field.placeholder-label', 'label')}
                          options={keyOptions}
                          value={value}
                          onChange={onChange}
                          onBlur={onBlur}
                        />
                      )}
                    />
                  </Field>
                  <Field label={t('alerting.matchers-field.label-operator', 'Operator')}>
                    <Controller
                      control={control}
                      render={({ field: { onChange, ref, ...field } }) => (
                        <Select
                          {...field}
                          onChange={(value) => onChange(value.value)}
                          className={styles.matcherOptions}
                          options={matcherFieldOptions}
                          aria-label={t('alerting.matchers-field.aria-label-operator', 'operator')}
                          id={`matcher-${index}-operator`}
                        />
                      )}
                      defaultValue={matcher.operator || matcherFieldOptions[0].value}
                      name={`matchers.${index}.operator`}
                      rules={{
                        required: {
                          value: required,
                          message: t('alerting.matchers-field.message.required', 'Required.'),
                        },
                      }}
                    />
                  </Field>
                  <Field
                    label={t('alerting.matchers-field.label-value', 'Value')}
                    htmlFor={`matcher-${index}-value`}
                    invalid={!!errors?.matchers?.[index]?.value}
                    error={errors?.matchers?.[index]?.value?.message}
                  >
                    <Controller
                      control={control}
                      name={`matchers.${index}.value`}
                      defaultValue={matcher.value}
                      rules={{
                        required: {
                          value: required,
                          message: t('alerting.matchers-field.message.required', 'Required.'),
                        },
                      }}
                      render={({ field: { onChange, onBlur, value } }) => (
                        <MatcherPicker
                          id={`matcher-${index}-value`}
                          placeholder={t('alerting.matchers-field.placeholder-value', 'value')}
                          options={valuesFor(formMatchers?.[index]?.name ?? '')}
                          value={value}
                          onChange={onChange}
                          onBlur={onBlur}
                        />
                      )}
                    />
                  </Field>
                  {(matchers.length > 1 || !required) && (
                    <IconButton
                      aria-label={t('alerting.matchers-field.aria-label-remove-matcher', 'Remove matcher')}
                      className={styles.removeButton}
                      name="trash-alt"
                      onClick={() => remove(index)}
                    >
                      <Trans i18nKey="alerting.matchers-field.remove">Remove</Trans>
                    </IconButton>
                  )}
                </div>
              );
            })}
          </div>
          <Button
            className={styles.indent}
            tooltip={t(
              'alerting.matchers-field.tooltip-refine-which-alert-instances-silenced-selecting',
              'Refine which alert instances are silenced by selecting label matchers'
            )}
            type="button"
            icon="plus"
            variant="secondary"
            onClick={() => {
              const newMatcher = { name: '', value: '', operator: MatcherOperator.equal };
              append(newMatcher);
            }}
          >
            <Trans i18nKey="alerting.matchers-field.add-matcher">Add matcher</Trans>
          </Button>
        </div>
      </Field>
    </div>
  );
};

interface MatcherPickerProps {
  id: string;
  placeholder: string;
  options: Array<ComboboxOption<string>> | ((query: string) => Promise<Array<ComboboxOption<string>>>);
  value: string;
  onChange: (value: string) => void;
  onBlur: () => void;
}

/**
 * The label picker, holding a matcher's label or value. Text typed and left without picking an option is kept,
 * as it was when matchers were text fields, instead of being cleared.
 */
const MatcherPicker = ({ id, placeholder, options, value, onChange, onBlur }: MatcherPickerProps) => {
  const inputRef = useRef<HTMLInputElement>(null);

  return (
    <Combobox<string>
      id={id}
      inputRef={inputRef}
      placeholder={placeholder}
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

const getStyles = (theme: GrafanaTheme2) => {
  return {
    row: css({
      marginTop: theme.spacing(1),
      display: 'flex',
      alignItems: 'flex-start',
      flexDirection: 'row',
      backgroundColor: theme.colors.background.secondary,
      padding: `${theme.spacing(1)} ${theme.spacing(1)} 0 ${theme.spacing(1)}`,
      '& > * + *': {
        marginLeft: theme.spacing(2),
      },
    }),
    removeButton: css({
      marginLeft: theme.spacing(1),
      marginTop: theme.spacing(2.5),
    }),
    matcherOptions: css({
      minWidth: '140px',
    }),
    matchers: css({
      maxWidth: `${theme.breakpoints.values.sm}px`,
      margin: `${theme.spacing(1)} 0`,
      paddingTop: theme.spacing(0.5),
    }),
    indent: css({
      marginLeft: theme.spacing(2),
    }),
  };
};

export default MatchersField;
