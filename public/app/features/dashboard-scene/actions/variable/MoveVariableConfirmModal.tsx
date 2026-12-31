import { css } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { ConfirmModal, useStyles2 } from '@grafana/ui';

interface Props {
  name: string;
  target: string;
  warnings: string[];
  onConfirm: () => void;
  onDismiss: () => void;
}

export function MoveVariableConfirmModal({ name, target, warnings, onConfirm, onDismiss }: Props) {
  const styles = useStyles2(getStyles);

  return (
    <ConfirmModal
      isOpen
      title={t('dashboard-scene.move-variable.confirm-title', 'Move variable')}
      body={t('dashboard-scene.move-variable.confirm-text', 'Move ${{name}} to {{target}}?', {
        name,
        target,
        interpolation: { escapeValue: false },
      })}
      description={
        <ul className={styles.warnings}>
          {warnings.map((warning) => (
            <li key={warning}>{warning}</li>
          ))}
        </ul>
      }
      confirmText={t('dashboard-scene.move-variable.confirm-yes', 'Move')}
      confirmVariant="primary"
      onConfirm={() => {
        onConfirm();
        onDismiss();
      }}
      onDismiss={onDismiss}
    />
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  warnings: css({
    margin: 0,
    paddingLeft: theme.spacing(2),
    display: 'flex',
    flexDirection: 'column',
    gap: theme.spacing(1),
  }),
});
