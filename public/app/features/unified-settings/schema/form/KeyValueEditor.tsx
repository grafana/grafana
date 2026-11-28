import { css } from '@emotion/css';
import { useState } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Button, IconButton, Input, useStyles2 } from '@grafana/ui';

import { isObject } from '../paths';

interface Row {
  id: number;
  key: string;
  value: string;
}

interface Props {
  id: string;
  label: string;
  value: unknown;
  onChange: (value: Record<string, string> | undefined) => void;
  disabled?: boolean;
  invalid?: boolean;
  describedBy?: string;
}

let lastRowId = 0;
const nextId = () => ++lastRowId;

function toRows(value: unknown): Row[] {
  return isObject(value)
    ? Object.entries(value).map(([key, entry]) => ({ id: nextId(), key, value: String(entry ?? '') }))
    : [];
}

/**
 * Editor for `additionalProperties: {type: string}`. Rows are local state because a half typed row (no key yet)
 * has no representation in the record; the record is derived on every change. Remount to reset from outside.
 */
export function KeyValueEditor({ id, label, value, onChange, disabled, invalid, describedBy }: Props) {
  const styles = useStyles2(getStyles);
  const [rows, setRows] = useState<Row[]>(() => toRows(value));

  const update = (next: Row[]) => {
    setRows(next);
    const record: Record<string, string> = {};
    for (const row of next) {
      if (row.key.trim()) {
        record[row.key.trim()] = row.value;
      }
    }
    onChange(Object.keys(record).length > 0 ? record : undefined);
  };

  const patch = (rowId: number, change: Partial<Row>) =>
    update(rows.map((row) => (row.id === rowId ? { ...row, ...change } : row)));

  return (
    <div role="group" aria-label={label} aria-describedby={describedBy} id={id} className={styles.wrapper}>
      {rows.map((row, index) => (
        <div key={row.id} className={styles.row}>
          <Input
            aria-label={t('unified-settings.key-value.key-label', '{{label}} name {{index}}', {
              label,
              index: index + 1,
            })}
            value={row.key}
            onChange={(e) => patch(row.id, { key: e.currentTarget.value })}
            placeholder={t('unified-settings.key-value.key-placeholder', 'Name')}
            disabled={disabled}
            invalid={invalid}
          />
          <Input
            aria-label={t('unified-settings.key-value.value-label', '{{label}} value {{index}}', {
              label,
              index: index + 1,
            })}
            value={row.value}
            onChange={(e) => patch(row.id, { value: e.currentTarget.value })}
            placeholder={t('unified-settings.key-value.value-placeholder', 'Value')}
            disabled={disabled}
            invalid={invalid}
          />
          <IconButton
            name="trash-alt"
            tooltip={t('unified-settings.key-value.remove', 'Remove entry {{index}}', { index: index + 1 })}
            onClick={() => update(rows.filter((other) => other.id !== row.id))}
            disabled={disabled}
          />
        </div>
      ))}
      <div>
        <Button
          type="button"
          variant="secondary"
          size="sm"
          icon="plus"
          disabled={disabled}
          onClick={() => setRows([...rows, { id: nextId(), key: '', value: '' }])}
        >
          {t('unified-settings.key-value.add', 'Add entry')}
        </Button>
      </div>
    </div>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  wrapper: css({ display: 'flex', flexDirection: 'column', gap: theme.spacing(1) }),
  row: css({
    display: 'grid',
    gridTemplateColumns: 'minmax(0, 1fr) minmax(0, 2fr) auto',
    gap: theme.spacing(1),
    alignItems: 'center',
  }),
});
