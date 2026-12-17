import { css } from '@emotion/css';
import { useId, useState } from 'react';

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

interface ParamRowProps {
  entryKey: string;
  entryValue: string;
  keyLabel: string;
  valueLabel: string;
  onRemove: () => void;
}

const ParamRow = ({ entryKey, entryValue, keyLabel, valueLabel, onRemove }: ParamRowProps) => {
  const keyId = useId();
  const valueId = useId();

  return (
    <Stack direction="row">
      <Input id={keyId} disabled value={entryKey} aria-label={keyLabel} />
      <Input id={valueId} disabled value={entryValue} aria-label={valueLabel} />
      <IconButton
        aria-label={t('actions.params-editor.aria-label-delete', 'Delete')}
        onClick={onRemove}
        name="trash-alt"
      />
    </Stack>
  );
};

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
  const keyId = useId();
  const valueId = useId();
  const contentTypeId = useId();
  const keyLabel = t('actions.params-editor.placeholder-key', 'Key');
  const valueLabel = t('actions.params-editor.placeholder-value', 'Value');

  return (
    <Stack direction="column" gap={1}>
      <Stack direction="row" alignItems="flex-end" key={entryKey}>
        <Field label={keyLabel} noMargin>
          <SuggestionsInput
            id={keyId}
            value={paramName}
            onChange={changeParamName}
            suggestions={suggestions}
            style={{ width: 332 }}
          />
        </Field>
        <Field label={valueLabel} noMargin>
          <SuggestionsInput
            id={valueId}
            value={paramValue}
            onChange={changeParamValue}
            suggestions={suggestions}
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
          <ParamRow
            key={entry[0]}
            entryKey={entry[0]}
            entryValue={entry[1]}
            keyLabel={keyLabel}
            valueLabel={valueLabel}
            onRemove={removeParam(entry[0])}
          />
        ))}
      </Stack>

      {contentTypeHeader && (
        <div className={styles.extraHeader}>
          <InlineField label={t('actions.params-editor.label-content-type', 'Content-Type')} grow>
            <Select
              inputId={contentTypeId}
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
