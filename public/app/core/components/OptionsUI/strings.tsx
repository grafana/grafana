import { css } from '@emotion/css';
import { memo, useState, useCallback, useLayoutEffect, useRef } from 'react';
import * as React from 'react';

import { type StandardEditorProps, type StringFieldConfigSettings, type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Button, Icon, IconButton, Input, useStyles2 } from '@grafana/ui';

type Props = StandardEditorProps<string[], StringFieldConfigSettings>;

type ValueChangeEvent = React.KeyboardEvent<HTMLInputElement> | React.FocusEvent<HTMLInputElement>;

interface StringArrayRowProps {
  value: string;
  index: number;
  className: string;
  onValueChange: (e: ValueChangeEvent, index: number) => void;
  onRemove: (index: number) => void;
}

// Rows are keyed by index so they never remount, which would drop focus from the remove button.
// The input stays uncontrolled while typing and is synced here when the value changes from outside,
// for example after a removal shifts the rows or the parent resets the value.
const StringArrayRow = ({ value, index, className, onValueChange, onRemove }: StringArrayRowProps) => {
  const inputRef = useRef<HTMLInputElement>(null);

  useLayoutEffect(() => {
    if (inputRef.current && inputRef.current.value !== value) {
      inputRef.current.value = value;
    }
  }, [value]);

  return (
    <Input
      ref={inputRef}
      className={className}
      defaultValue={value}
      onBlur={(e) => onValueChange(e, index)}
      onKeyDown={(e) => onValueChange(e, index)}
      suffix={
        <IconButton
          name="trash-alt"
          aria-label={
            value
              ? t('options-ui.strings.remove-aria-label', 'Remove {{value}}', {
                  value,
                  interpolation: { escapeValue: false },
                })
              : t('options-ui.strings.remove-item-aria-label', 'Remove item {{index}}', { index: index + 1 })
          }
          onClick={() => onRemove(index)}
          onBlur={(e) => {
            // A cleared row stays while focus moves to this button. Remove it once focus leaves the row.
            const input = inputRef.current;
            const leftRow = !(e.relatedTarget instanceof Node && input?.parentElement?.contains(e.relatedTarget));
            if (input && !input.value.trim() && leftRow) {
              onRemove(index);
            }
          }}
        />
      }
    />
  );
};

export const StringArrayEditor = memo(({ value, onChange, item }: Props) => {
  const [showAdd, setShowAdd] = useState(false);
  const styles = useStyles2(getStyles);

  const onRemoveString = useCallback(
    (index: number) => {
      const copy = [...value];
      copy.splice(index, 1);
      onChange(copy);
    },
    [value, onChange]
  );

  const onValueChange = useCallback(
    (e: ValueChangeEvent, idx: number) => {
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
        // Clicking this row's remove button blurs the input first. Leave the row in place so the click
        // removes it, instead of the rows shifting and the click hitting the next one.
        if (
          !('key' in e) &&
          e.relatedTarget instanceof Node &&
          e.currentTarget.parentElement?.contains(e.relatedTarget)
        ) {
          return;
        }
        return onRemoveString(idx);
      }

      e.currentTarget.value = v;
      const copy = [...value];
      copy[idx] = v;
      onChange(copy);
    },
    [value, onChange, onRemoveString]
  );

  const placeholder = item.settings?.placeholder || 'Add text';

  return (
    <div>
      {value.map((v, index) => (
        <StringArrayRow
          key={index}
          value={v || ''}
          index={index}
          className={styles.textInput}
          onValueChange={onValueChange}
          onRemove={onRemoveString}
        />
      ))}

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
