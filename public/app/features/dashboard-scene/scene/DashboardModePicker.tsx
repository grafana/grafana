import { css } from '@emotion/css';
import { useEffect, useState } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { t } from '@grafana/i18n';
import { Dropdown, Icon, Menu, ToolbarButton, useStyles2, type IconName } from '@grafana/ui';

import { isNewDashboard } from '../saving/shared';
import { useIsMobileEditDeprecated } from '../utils/mobileEditDeprecation';

import { type DashboardScene } from './DashboardScene';
import { dashboardModesEnabled, getPickerMode, isComposerMode, type DashboardMode } from './dashboardModes';

export function DashboardModePicker({ dashboard }: { dashboard: DashboardScene }) {
  const state = dashboard.useState();
  const styles = useStyles2(getStyles);
  const [isMenuOpen, setIsMenuOpen] = useState(false);
  // In Composer the picker shows and switches the mode Composer is over; Composer stays on.
  const mode = getPickerMode(state);
  const inComposer = isComposerMode(state);
  const isMobileEditDeprecated = useIsMobileEditDeprecated();
  const editBlockedOnMobile = isMobileEditDeprecated && mode === 'view';
  const saveRequired = isNewDashboard(state);
  const hidden =
    !dashboardModesEnabled() ||
    !dashboard.canEditDashboard() ||
    (!state.editable && mode === 'view') ||
    state.editPanel ||
    state.editview ||
    state.planning;
  // In panel view the dropdown shows only in Composer, the one place to switch Composer between Viewing and Editing.
  const showModePicker = !hidden && (!state.viewPanel || inComposer);
  // Impressions count the full dashboard only.
  const tracksImpression = showModePicker && !state.viewPanel;
  useEffect(() => {
    if (tracksImpression) {
      dashboard.trackModePickerShown();
    }
  }, [dashboard, tracksImpression]);
  if (!showModePicker) {
    return null;
  }

  const saveBeforeViewing = t('dashboard.modes.save-before-viewing', 'Save the dashboard before switching to Viewing.');

  const options: Array<{ value: DashboardMode; label: string; description: string; icon: IconName }> = [
    {
      value: 'view',
      label: t('dashboard.modes.view', 'Viewing'),
      description: saveRequired
        ? saveBeforeViewing
        : t('dashboard.modes.view-description', 'View and explore the dashboard.'),
      icon: 'eye',
    },
    {
      value: 'edit',
      label: t('dashboard.modes.edit', 'Editing'),
      description: t('dashboard.modes.edit-description', 'Manually edit panels, layout, and settings.'),
      icon: 'pen',
    },
  ];
  const current =
    mode === 'agent'
      ? { label: t('dashboard.modes.agent-edit', 'Agent editing'), icon: 'pen' as const }
      : options.find((option) => option.value === mode)!;
  const choose = (value: 'view' | 'edit') =>
    inComposer ? dashboard.setComposerEditing(value === 'edit') : dashboard.setDashboardMode(value, 'picker');

  const menu = (
    <div className={styles.menu}>
      <Menu ariaLabel={t('dashboard.modes.label', 'Dashboard mode')}>
        {options.map((option) => (
          <Menu.Item
            key={option.value}
            label={option.label}
            description={option.description}
            icon={option.icon}
            role="menuitemradio"
            testId={
              option.value === 'view'
                ? selectors.components.NavToolbar.editDashboard.modeViewingOption
                : selectors.components.NavToolbar.editDashboard.modeEditingOption
            }
            ariaChecked={mode === option.value}
            disabled={!state.editable && option.value !== 'view'}
            className={styles.item}
            component={mode === option.value ? SelectedMode : undefined}
            onClick={() => choose(option.value === 'view' ? 'view' : 'edit')}
          />
        ))}
      </Menu>
    </div>
  );

  return (
    <Dropdown
      placement="bottom-end"
      onVisibleChange={(visible) => {
        setIsMenuOpen(visible);
        if (visible) {
          dashboard.trackModePickerOpened();
        }
      }}
      overlay={menu}
    >
      <ToolbarButton
        variant="canvas"
        icon={current.icon}
        isOpen={isMenuOpen}
        aria-label={t('dashboard.modes.current', 'Dashboard mode: {{mode}}', { mode: current.label })}
        aria-haspopup="menu"
        data-testid={selectors.components.NavToolbar.editDashboard.modePickerButton}
        disabled={editBlockedOnMobile}
      >
        {current.label}
      </ToolbarButton>
    </Dropdown>
  );
}

function SelectedMode() {
  const styles = useStyles2(getStyles);
  return <Icon name="check" className={styles.check} aria-hidden />;
}

function getStyles(theme: GrafanaTheme2) {
  return {
    menu: css({ width: 360, maxWidth: 'calc(100vw - 32px)', '> [role="menu"]': { width: '100%' } }),
    item: css({ padding: theme.spacing(1.5, 5, 1.5, 1.5) }),
    check: css({ position: 'absolute', right: theme.spacing(1.5), top: theme.spacing(1.5) }),
  };
}
