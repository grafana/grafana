import { css } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Button, Icon, Stack, Text, useStyles2 } from '@grafana/ui';

export interface DisplayedFieldsProps {
  fields: string[];
  onRemove(field: string): void;
  onReset(): void;
}

export const DisplayedFields = ({ fields, onRemove, onReset }: DisplayedFieldsProps) => {
  const styles = useStyles2(getStyles);

  return (
    <Stack direction="column" gap={1}>
      <Stack alignItems="center" justifyContent="space-between">
        <Stack alignItems="center" gap={1}>
          <Text color="secondary">
            <Icon name="eye" />
          </Text>
          <Text weight="medium">{t('logs.log-fields.displayed-fields', 'Displayed fields')}</Text>
          <Text color="secondary">{fields.length}</Text>
        </Stack>
        <Button fill="text" onClick={onReset} size="sm" variant="secondary">
          {t('logs.log-fields.reset', 'Reset')}
        </Button>
      </Stack>
      <Stack gap={1} role="list" wrap="wrap">
        {fields.map((field) => (
          <div key={field} role="listitem">
            <button
              aria-label={t('logs.log-fields.remove-field', 'Remove {{field}}', { field })}
              className={styles.chip}
              onClick={() => onRemove(field)}
              type="button"
            >
              {field}
              <Icon name="times" size="sm" />
            </button>
          </div>
        ))}
      </Stack>
    </Stack>
  );
};

function getStyles(theme: GrafanaTheme2) {
  return {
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
