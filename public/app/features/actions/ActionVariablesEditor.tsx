import { css, cx } from '@emotion/css';
import { useId, useState } from 'react';

import { type ActionVariable, ActionVariableType, type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Field, IconButton, Input, Stack, Combobox, type ComboboxOption, useStyles2 } from '@grafana/ui';

interface Props {
  onChange: (v: ActionVariable[]) => void;
  value: ActionVariable[];
}

interface VariableRowProps {
  entry: ActionVariable;
  rowClassName: string;
  keyLabel: string;
  nameLabel: string;
  typeLabel: string;
  onRemove: () => void;
}

const VariableRow = ({ entry, rowClassName, keyLabel, nameLabel, typeLabel, onRemove }: VariableRowProps) => {
  const keyId = useId();
  const nameId = useId();
  const typeId = useId();

  return (
    <div className={rowClassName}>
      <Input id={keyId} disabled value={entry.key} aria-label={keyLabel} />
      <Input id={nameId} disabled value={entry.name} aria-label={nameLabel} />
      <Input id={typeId} disabled value={entry.type} aria-label={typeLabel} />
      <IconButton
        aria-label={t('actions.params-editor.aria-label-delete', 'Delete')}
        onClick={onRemove}
        name="trash-alt"
      />
    </div>
  );
};

const collator = new Intl.Collator();

export const ActionVariablesEditor = ({ value, onChange }: Props) => {
  const styles = useStyles2(getStyles);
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

  const keyId = useId();
  const nameId = useId();
  const typeId = useId();
  const keyLabel = t('actions.params-editor.placeholder-key', 'Key');
  const nameLabel = t('actions.params-editor.placeholder-name', 'Name');
  const typeLabel = t('actions.variables-editor.placeholder-type', 'Type');

  return (
    <Stack direction="column" gap={1}>
      <div className={styles.row}>
        <Field label={keyLabel} noMargin>
          <Input id={keyId} value={key} onChange={(e) => changeKey(e.currentTarget.value)} />
        </Field>
        <Field label={nameLabel} noMargin>
          <Input id={nameId} value={name} onChange={(e) => changeName(e.currentTarget.value)} />
        </Field>
        <Field label={typeLabel} noMargin>
          <Combobox id={typeId} value={type} onChange={changeType} options={variableTypeOptions} />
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
          <VariableRow
            key={entry.key}
            entry={entry}
            rowClassName={cx(styles.row, styles.listRow)}
            keyLabel={keyLabel}
            nameLabel={nameLabel}
            typeLabel={typeLabel}
            onRemove={removeVariable(entry.key)}
          />
        ))}
      </Stack>
    </Stack>
  );
};

const getStyles = (theme: GrafanaTheme2) => ({
  row: css({
    display: 'grid',
    gridTemplateColumns: `minmax(0, 1fr) minmax(0, 1fr) ${theme.spacing(14)} auto`,
    gap: theme.spacing(1),
    alignItems: 'end',
  }),
  listRow: css({
    alignItems: 'center',
  }),
  addButton: css({
    display: 'flex',
    alignItems: 'center',
    height: theme.spacing(theme.components.height.md),
  }),
});
