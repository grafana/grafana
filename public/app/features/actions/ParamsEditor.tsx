import { css } from '@emotion/css';
import { useState } from 'react';

import { contentTypeOptions, type GrafanaTheme2, type VariableSuggestion } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Field, IconButton, InlineField, Input, Stack, Select, useStyles2 } from '@grafana/ui';
import { SuggestionsInput } from 'app/core/components/SuggestionsInput/SuggestionsInput';

interface Props {
  onChange: (v: Array<[string, string]>) => void;
  value: Array<[string, string]>;
  suggestions: VariableSuggestion[];
  contentTypeHeader?: boolean;
}

const collator = new Intl.Collator();

export const ParamsEditor = ({ value, onChange, suggestions, contentTypeHeader = false }: Props) => {
  const styles = useStyles2(getStyles);

  const headersContentType = value.find(([key, value]) => key === 'Content-Type');

  const [paramName, setParamName] = useState('');
  const [paramValue, setParamValue] = useState('');
  const [contentTypeParamValue, setContentTypeParamValue] = useState('');

  if (contentTypeParamValue === '' && headersContentType && headersContentType[1] !== '') {
    setContentTypeParamValue(headersContentType[1]);
  }

  // forces re-init of first SuggestionsInput(s), since they are stateful and don't respond to 'value' prop changes to be able to clear them :(
  const [entryKey, setEntryKey] = useState(() => Math.random().toString());

  const changeParamValue = (paramValue: string) => {
    setParamValue(paramValue);
  };

  const changeParamName = (paramName: string) => {
    setParamName(paramName);
  };

  const removeParam = (key: string) => () => {
    const updatedParams = value.filter((param) => param[0] !== key);
    onChange(updatedParams);
  };

  const addParam = (contentType?: [string, string]) => {
    let newParams: Array<[string, string]>;

    if (value) {
      newParams = value.filter((e) => e[0] !== (contentType ? contentType[0] : paramName));
    } else {
      newParams = [];
    }

    newParams.push(contentType ?? [paramName, paramValue]);
    newParams.sort((a, b) => collator.compare(a[0], b[0]));
    onChange(newParams);

    setParamName('');
    setParamValue('');
    setEntryKey(Math.random().toString());
  };

  const changeContentTypeParamValue = (value: string) => {
    setContentTypeParamValue(value);
    addParam(['Content-Type', value]);
  };

  const isAddParamsDisabled = paramName === '' || paramValue === '';
  const keyLabel = t('actions.params-editor.placeholder-key', 'Key');
  const valueLabel = t('actions.params-editor.placeholder-value', 'Value');

  return (
    <Stack direction="column" gap={1}>
      <Stack direction="row" alignItems="flex-end" key={entryKey}>
        <Field label={keyLabel} noMargin>
          <SuggestionsInput
            value={paramName}
            onChange={changeParamName}
            suggestions={suggestions}
            placeholder={keyLabel}
            style={{ width: 332 }}
          />
        </Field>
        <Field label={valueLabel} noMargin>
          <SuggestionsInput
            value={paramValue}
            onChange={changeParamValue}
            suggestions={suggestions}
            placeholder={valueLabel}
            style={{ width: 332 }}
          />
        </Field>
        <div className={styles.addButton}>
          <IconButton
            aria-label={t('actions.params-editor.aria-label-add', 'Add')}
            name="plus-circle"
            onClick={() => addParam()}
            disabled={isAddParamsDisabled}
          />
        </div>
      </Stack>

      <Stack direction="column" gap={1}>
        {Array.from(value.filter((param) => param[0] !== 'Content-Type') || []).map((entry) => (
          <Stack key={entry[0]} direction="row">
            <Input disabled value={entry[0]} aria-label={keyLabel} />
            <Input disabled value={entry[1]} aria-label={valueLabel} />
            <IconButton
              aria-label={t('actions.params-editor.aria-label-delete', 'Delete')}
              onClick={removeParam(entry[0])}
              name="trash-alt"
            />
          </Stack>
        ))}
      </Stack>

      {contentTypeHeader && (
        <div className={styles.extraHeader}>
          <InlineField label={t('actions.params-editor.label-content-type', 'Content-Type')} grow>
            <Select
              onChange={(select) => select.value !== undefined && changeContentTypeParamValue(select.value)}
              options={contentTypeOptions}
              value={contentTypeParamValue}
            />
          </InlineField>
        </div>
      )}
    </Stack>
  );
};

const getStyles = (theme: GrafanaTheme2) => ({
  addButton: css({
    display: 'flex',
    alignItems: 'center',
    height: theme.spacing(theme.components.height.md),
  }),
  extraHeader: css({
    marginTop: theme.spacing(1),
    marginBottom: theme.spacing(1),
    maxWidth: 673,
  }),
});
