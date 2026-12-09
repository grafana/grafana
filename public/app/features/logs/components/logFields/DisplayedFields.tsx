import { css } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Button, Icon, useStyles2 } from '@grafana/ui';

export interface DisplayedFieldsProps {
  fields: string[];
  onRemove(field: string): void;
  onReset(): void;
}

export const DisplayedFields = ({ fields, onRemove, onReset }: DisplayedFieldsProps) => {
  const styles = useStyles2(getStyles);

  return (
    <div className={styles.container}>
      <div className={styles.titleRow}>
        <Icon name="eye" />
        <span className={styles.title}>{t('logs.log-fields.displayed-fields', 'Displayed fields')}</span>
        <span className={styles.count}>{fields.length}</span>
        <Button className={styles.reset} fill="text" onClick={onReset} size="sm" variant="secondary">
          {t('logs.log-fields.reset', 'Reset')}
        </Button>
      </div>
      <ul className={styles.list}>
        {fields.map((field) => (
          <li key={field}>
            <button
              aria-label={t('logs.log-fields.remove-field', 'Remove {{field}}', { field })}
              className={styles.chip}
              onClick={() => onRemove(field)}
              type="button"
            >
              {field}
              <Icon name="times" size="sm" />
            </button>
          </li>
        ))}
      </ul>
    </div>
  );
};

function getStyles(theme: GrafanaTheme2) {
  return {
    container: css({
      display: 'flex',
      flexDirection: 'column',
      gap: theme.spacing(1),
    }),
    titleRow: css({
      alignItems: 'center',
      color: theme.colors.text.secondary,
      display: 'flex',
      gap: theme.spacing(1),
    }),
    title: css({
      color: theme.colors.text.primary,
      fontWeight: theme.typography.fontWeightMedium,
    }),
    count: css({
      color: theme.colors.text.secondary,
    }),
    reset: css({
      marginLeft: 'auto',
    }),
    list: css({
      display: 'flex',
      flexWrap: 'wrap',
      gap: theme.spacing(1),
      listStyle: 'none',
      margin: 0,
      padding: 0,
    }),
    chip: css({
      alignItems: 'center',
      background: 'transparent',
      border: `1px solid ${theme.colors.border.medium}`,
      borderRadius: theme.shape.radius.default,
      color: theme.colors.text.primary,
      cursor: 'pointer',
      display: 'flex',
      fontFamily: theme.typography.fontFamilyMonospace,
      fontSize: theme.typography.bodySmall.fontSize,
      gap: theme.spacing(0.5),
      padding: theme.spacing(0.25, 1),
      '&:hover': {
        background: theme.colors.action.hover,
      },
    }),
  };
}
