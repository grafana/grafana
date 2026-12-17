import { css } from '@emotion/css';
import { useState, useSyncExternalStore } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { t } from '@grafana/i18n';
import { useFlagGrafanaNotebookComposer } from '@grafana/runtime/internal';
import { Dropdown, Icon, Menu, ToolbarButton, Tooltip, useStyles2, type IconName } from '@grafana/ui';
import { ComposerGradientIcon } from 'app/features/dashboard-scene/composer/ComposerGradientIcon';
import {
  clearPendingComposerEnterRequest,
  getPendingComposerEnterTarget,
  subscribeToComposerEnterRequests,
} from 'app/features/dashboard-scene/composer/composerEntryRequests';
import { useAssistantComposerEntry } from 'app/features/dashboard-scene/composer/useAssistantComposerEntry';

import { canEnterNotebookComposer } from '../composer/notebookComposerAccess';
import { canEditNotebooks } from '../permissions';

import { useIsNotebookEmbedded } from './NotebookEmbeddedContext';
import { type NotebookScene } from './NotebookScene';

type NotebookMode = 'view' | 'edit';

export function NotebookEditToggle({ notebook }: { notebook: NotebookScene }) {
  const { isEditing, isComposing, composerEditing, uid } = notebook.useState();
  const styles = useStyles2(getStyles);
  const [isMenuOpen, setIsMenuOpen] = useState(false);
  const composerEnabled = useFlagGrafanaNotebookComposer();
  const embedded = useIsNotebookEmbedded();
  const entry = useAssistantComposerEntry('notebook');
  const pending = useSyncExternalStore(subscribeToComposerEnterRequests, getPendingComposerEnterTarget);
  const requested = pending?.resource === 'notebook' && pending.uid === uid;

  // Offered only to users who can act on it. The scene refuses to enter edit mode without the same
  // permission, so hiding the control is presentation, not enforcement.
  if (!canEditNotebooks()) {
    return null;
  }

  const composerOffered =
    isComposing || (composerEnabled && entry && canEnterNotebookComposer(notebook, { onRoute: !embedded }).ok);
  const options: Record<NotebookMode, { label: string; description: string; icon: IconName }> = {
    view: {
      label: t('notebooks.view.mode-viewing', 'Viewing'),
      description: t('notebooks.view.mode-view-description', 'View and explore the notebook.'),
      icon: 'eye',
    },
    edit: {
      label: t('notebooks.view.mode-editing', 'Editing'),
      description: t('notebooks.view.mode-edit-description', 'Edit text and panels.'),
      icon: 'pen',
    },
  };
  const visibleModes: NotebookMode[] = ['view', 'edit'];
  const currentMode = (isComposing ? composerEditing : isEditing) ? 'edit' : 'view';
  const current = options[currentMode];
  const choose = (mode: NotebookMode) => {
    if (mode === currentMode) {
      return;
    }
    if (isComposing) {
      notebook.setComposerEditing(mode === 'edit');
    } else if (mode === 'edit') {
      notebook.onEnterEditMode();
    } else {
      notebook.onExitEditMode();
    }
  };
  const toggleAssistantSelection = () => {
    if (isComposing) {
      notebook.getComposerSession()?.exit('toolbar_button');
    } else if (requested) {
      clearPendingComposerEnterRequest();
    } else if (uid) {
      entry?.request({ resource: 'notebook', uid });
    }
  };

  const menu = (
    <div className={styles.menu}>
      <Menu ariaLabel={t('notebooks.view.mode-label', 'Notebook mode')}>
        {visibleModes.map((mode) => (
          <Menu.Item
            key={mode}
            label={options[mode].label}
            description={options[mode].description}
            icon={options[mode].icon}
            role="menuitemradio"
            ariaChecked={mode === currentMode}
            className={styles.item}
            component={mode === currentMode ? SelectedMode : undefined}
            onClick={() => choose(mode)}
          />
        ))}
      </Menu>
    </div>
  );

  return (
    <>
      <Dropdown placement="bottom-end" onVisibleChange={setIsMenuOpen} overlay={menu}>
        <ToolbarButton
          variant="canvas"
          icon={current.icon}
          isOpen={isMenuOpen}
          aria-label={t('notebooks.view.mode-current', 'Notebook mode: {{mode}}', { mode: current.label })}
          aria-haspopup="menu"
          data-testid={selectors.pages.Notebooks.Item.editModeToggle}
        >
          {current.label}
        </ToolbarButton>
      </Dropdown>
      {composerOffered && (
        <Tooltip
          placement="bottom"
          content={
            isComposing
              ? t('notebook.assistant.selection-close', 'Close selection and save notebook')
              : t('notebook.assistant.selection-open', 'Select notebook cells or regions for Assistant')
          }
        >
          <ToolbarButton
            variant={isComposing ? 'active' : 'canvas'}
            icon={requested ? 'spinner' : <ComposerGradientIcon />}
            aria-label={t('notebook.assistant.selection-label', 'Select for Assistant')}
            aria-pressed={Boolean(isComposing)}
            aria-busy={requested}
            onClick={toggleAssistantSelection}
          />
        </Tooltip>
      )}
    </>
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
