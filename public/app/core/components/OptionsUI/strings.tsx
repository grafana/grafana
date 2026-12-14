import { css } from '@emotion/css';
import { memo, useState, useCallback, useLayoutEffect, useRef } from 'react';
import * as React from 'react';

import { type StandardEditorProps, type StringFieldConfigSettings, type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Button, Icon, IconButton, Input, useStyles2 } from '@grafana/ui';

type Props = StandardEditorProps<string[], StringFieldConfigSettings>;

type ValueChangeEvent = React.KeyboardEvent<HTMLInputElement> | React.FocusEvent<HTMLInputElement>;

interface StringArrayRowProps {
  id: string;
  value: string;
  index: number;
  className: string;
  onValueChange: (e: ValueChangeEvent, id: string) => void;
  onRemove: (id: string) => void;
}

// Rows are keyed by a stable id, so removing one row never moves focus or a click onto another row.
// The input stays uncontrolled while typing and is synced here when the value changes from outside,
// for example when the parent resets the value.
const StringArrayRow = ({ id, value, index, className, onValueChange, onRemove }: StringArrayRowProps) => {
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
      onBlur={(e) => onValueChange(e, id)}
      onKeyDown={(e) => onValueChange(e, id)}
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
          onClick={() => onRemove(id)}
          onBlur={(e) => {
            // A cleared row stays while focus moves to this button. Remove it once focus leaves the row.
            const input = inputRef.current;
            const leftRow = !(e.relatedTarget instanceof Node && input?.parentElement?.contains(e.relatedTarget));
            if (input && !input.value.trim() && leftRow) {
              onRemove(id);
            }
          }}
        />
      }
    />
  );
};

interface Rows {
  values: string[];
  ids: string[];
  nextId: number;
}

interface RowState {
  // The rows that match the current value prop.
  confirmed: Rows;
  // Rows we sent with onChange that the parent has not passed back yet.
  pending: Rows | null;
}

const sameValues = (a: string[], b: string[]) => a.length === b.length && a.every((v, i) => v === b[i]);

// Keep ids by position when the value changes from outside, adding or dropping them at the end.
const syncRows = (rows: Rows, value: string[]): Rows => {
  const ids = rows.ids.slice(0, value.length);
  let nextId = rows.nextId;
  while (ids.length < value.length) {
    ids.push(String(nextId++));
  }
  return { values: [...value], ids, nextId };
};

const withoutIndex = <T,>(list: T[], idx: number) => list.filter((_, i) => i !== idx);

export const StringArrayEditor = memo(({ value, onChange, item }: Props) => {
  const [showAdd, setShowAdd] = useState(false);
  const styles = useStyles2(getStyles);
  const [rowState, setRowState] = useState<RowState>(() => ({
    confirmed: syncRows({ values: [], ids: [], nextId: 0 }, value),
    pending: null,
  }));

  let { confirmed } = rowState;
  if (!sameValues(confirmed.values, value)) {
    const { pending } = rowState;
    confirmed = pending && sameValues(pending.values, value) ? pending : syncRows(confirmed, value);
    setRowState({ confirmed, pending: null });
  }

  // The latest rows, including any change sent to the parent but not passed back yet. Handlers use it
  // so a second event right after a removal (for example a click after a blur) still finds its row.
  const latest = useRef<Rows>(confirmed);
  useLayoutEffect(() => {
    latest.current = confirmed;
  }, [confirmed]);

  const commit = useCallback(
    (next: Rows) => {
      latest.current = next;
      setRowState((state) => ({ ...state, pending: next }));
      onChange(next.values);
    },
    [onChange]
  );

  const onRemoveString = useCallback(
    (id: string) => {
      const rows = latest.current;
      const idx = rows.ids.indexOf(id);
      if (idx < 0) {
        return;
      }
      commit({ ...rows, values: withoutIndex(rows.values, idx), ids: withoutIndex(rows.ids, idx) });
    },
    [commit]
  );

  const onValueChange = useCallback(
    (e: ValueChangeEvent, id: string | null) => {
      if ('key' in e) {
        if (e.key !== 'Enter') {
          return;
        }
      }

      // Form event, or Enter
      const rows = latest.current;
      const v = e.currentTarget.value.trim();
      if (id === null) {
        if (v) {
          e.currentTarget.value = ''; // reset last value
          commit({ values: [...rows.values, v], ids: [...rows.ids, String(rows.nextId)], nextId: rows.nextId + 1 });
        }
        setShowAdd(false);
        return;
      }

      const idx = rows.ids.indexOf(id);
      if (idx < 0) {
        return;
      }

      if (!v) {
        // Clicking this row's remove button blurs the input first. Leave the row in place so the click
        // removes it.
        if (
          !('key' in e) &&
          e.relatedTarget instanceof Node &&
          e.currentTarget.parentElement?.contains(e.relatedTarget)
        ) {
          return;
        }
        return onRemoveString(id);
      }

      e.currentTarget.value = v;
      const values = [...rows.values];
      values[idx] = v;
      commit({ ...rows, values });
    },
    [commit, onRemoveString]
  );

  const placeholder = item.settings?.placeholder || 'Add text';

  return (
    <div>
      {value.map((v, index) => (
        <StringArrayRow
          key={confirmed.ids[index]}
          id={confirmed.ids[index]}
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
          onBlur={(e) => onValueChange(e, null)}
          onKeyDown={(e) => onValueChange(e, null)}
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
