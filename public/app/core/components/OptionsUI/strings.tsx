import { css } from '@emotion/css';
import { memo, useState, useCallback } from 'react';
import * as React from 'react';

import { type StandardEditorProps, type StringFieldConfigSettings, type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Button, Icon, IconButton, Input, useStyles2 } from '@grafana/ui';

type Props = StandardEditorProps<string[], StringFieldConfigSettings>;

export const StringArrayEditor = memo(({ value, onChange, item }: Props) => {
  const [showAdd, setShowAdd] = useState(false);
  // Rows are keyed by value so removals remount the uncontrolled inputs, but a row edited here keeps
  // its key so the remount does not drop focus from its remove button after Tab.
  const [editedRow, setEditedRow] = useState<{ index: number; value: string; key: string }>();
  // Bumped when the edited row no longer matches the value, so every row remounts with the current text
  // instead of reusing a preserved key that a later value could collide with.
  const [keyGeneration, setKeyGeneration] = useState(0);
  const styles = useStyles2(getStyles);

  if (editedRow && value[editedRow.index] !== editedRow.value) {
    setEditedRow(undefined);
    setKeyGeneration(keyGeneration + 1);
  }

  const getRowKey = useCallback(
    (v: string, index: number) =>
      editedRow && editedRow.index === index && editedRow.value === v
        ? editedRow.key
        : `${keyGeneration}/${index}/${v}`,
    [editedRow, keyGeneration]
  );

  const onRemoveString = useCallback(
    (index: number) => {
      const copy = [...value];
      copy.splice(index, 1);
      onChange(copy);
    },
    [value, onChange]
  );

  const onValueChange = useCallback(
    (e: React.KeyboardEvent<HTMLInputElement> | React.FocusEvent<HTMLInputElement>, idx: number) => {
      if ('key' in e) {
        if (e.key !== 'Enter') {
          return;
        }
      }

      // Form event, or Enter
      const v = e.currentTarget.value.trim();
      if (idx < 0) {
        if (v) {
          e.currentTarget.value = ''; // reset last value
          onChange([...value, v]);
        }
        setShowAdd(false);
        return;
      }

      if (!v) {
        return onRemoveString(idx);
      }

      e.currentTarget.value = v;
      const copy = [...value];
      copy[idx] = v;
      setEditedRow({ index: idx, value: v, key: getRowKey(value[idx], idx) });
      onChange(copy);
    },
    [value, onChange, onRemoveString, getRowKey]
  );

  const placeholder = item.settings?.placeholder || 'Add text';

  return (
    <div>
      {value.map((v, index) => {
        return (
          <Input
            className={styles.textInput}
            key={getRowKey(v, index)}
            defaultValue={v || ''}
            onBlur={(e) => onValueChange(e, index)}
            onKeyDown={(e) => onValueChange(e, index)}
            suffix={
              <IconButton
                name="trash-alt"
                aria-label={
                  v
                    ? t('options-ui.strings.remove-aria-label', 'Remove {{value}}', {
                        value: v,
                        interpolation: { escapeValue: false },
                      })
                    : t('options-ui.strings.remove-item-aria-label', 'Remove item {{index}}', { index: index + 1 })
                }
                onClick={() => onRemoveString(index)}
              />
            }
          />
        );
      })}

      {showAdd ? (
        <Input
          autoFocus
          className={styles.textInput}
          placeholder={placeholder}
          defaultValue={''}
          onBlur={(e) => onValueChange(e, -1)}
          onKeyDown={(e) => onValueChange(e, -1)}
          suffix={<Icon name="plus-circle" />}
        />
      ) : (
        <Button icon="plus" size="sm" variant="secondary" onClick={() => setShowAdd(true)}>
          {placeholder}
        </Button>
      )}
    </div>
  );
});

StringArrayEditor.displayName = 'StringArrayEditor';

const getStyles = (theme: GrafanaTheme2) => {
  return {
    textInput: css({
      marginBottom: '5px',
      '&:hover': {
        border: `1px solid ${theme.components.input.borderHover}`,
      },
    }),
  };
};
