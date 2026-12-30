import { cx } from '@emotion/css';
import { useState } from 'react';

import { type ActionVariable, ActionVariableType } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Field, IconButton, Input, Stack, Combobox, type ComboboxOption, useStyles2 } from '@grafana/ui';

import { getEditorRowStyles } from './editorRowStyles';

// the variable type field will always be shorter than key/name
const TYPE_COLUMN_WIDTH = 14;

interface Props {
  onChange: (v: ActionVariable[]) => void;
  value: ActionVariable[];
}

const collator = new Intl.Collator();

export const ActionVariablesEditor = ({ value, onChange }: Props) => {
  const styles = useStyles2(getEditorRowStyles, TYPE_COLUMN_WIDTH);
  const [key, setKey] = useState('');
  const [name, setName] = useState('');
  const [type, setType] = useState<ActionVariableType>(ActionVariableType.String);

  const changeKey = (key: string) => {
    setKey(key);
  };

  const changeName = (name: string) => {
    setName(name);
  };

  const changeType = (type: ComboboxOption) => {
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    setType(type.value as ActionVariableType);
  };

  const addVariable = () => {
    let newVariables: ActionVariable[];

    if (value) {
      newVariables = value.filter((e) => e.key !== key);
    } else {
      newVariables = [];
    }

    newVariables.push({ key, name, type });
    newVariables.sort((a, b) => collator.compare(a.key, b.key));
    onChange(newVariables);

    setKey('');
    setName('');
    setType(ActionVariableType.String);
  };

  const removeVariable = (key: string) => () => {
    const updatedVariables = value.filter((variable) => variable.key !== key);
    onChange(updatedVariables);
  };

  const isAddButtonDisabled = name === '' || key === '';

  const variableTypeOptions: ComboboxOption[] = [
    {
      // eslint-disable-next-line @grafana/i18n/no-untranslated-strings
      label: 'string',
      value: ActionVariableType.String,
    },
  ];

  const keyLabel = t('actions.params-editor.label-key', 'Key');
  const nameLabel = t('actions.params-editor.label-name', 'Name');
  const typeLabel = t('actions.variables-editor.label-type', 'Type');

  return (
    <Stack direction="column" gap={1}>
      <div className={styles.row}>
        <Field label={keyLabel} noMargin>
          <Input value={key} onChange={(e) => changeKey(e.currentTarget.value)} />
        </Field>
        <Field label={nameLabel} noMargin>
          <Input value={name} onChange={(e) => changeName(e.currentTarget.value)} />
        </Field>
        <Field label={typeLabel} noMargin>
          <Combobox value={type} onChange={changeType} options={variableTypeOptions} />
        </Field>
        <div className={styles.addButton}>
          <IconButton
            aria-label={t('actions.params-editor.aria-label-add', 'Add')}
            name="plus-circle"
            onClick={() => addVariable()}
            disabled={isAddButtonDisabled}
          />
        </div>
      </div>

      <Stack direction="column" gap={1}>
        {value.map((entry) => (
          <div key={entry.key} className={cx(styles.row, styles.listRow)}>
            <Input disabled value={entry.key} aria-label={keyLabel} />
            <Input disabled value={entry.name} aria-label={nameLabel} />
            <Input disabled value={entry.type} aria-label={typeLabel} />
            <IconButton
              aria-label={t('actions.params-editor.aria-label-delete-entry', 'Delete {{key}}', { key: entry.key })}
              onClick={removeVariable(entry.key)}
              name="trash-alt"
            />
          </div>
        ))}
      </Stack>
    </Stack>
  );
};
