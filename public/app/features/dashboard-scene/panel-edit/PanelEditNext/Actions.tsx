import { css } from '@emotion/css';
import { useCallback, useMemo } from 'react';

import { type GrafanaTheme2, type IconName } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Button, Icon, Stack, Tooltip, useStyles2, useTheme2 } from '@grafana/ui';

import { ConfirmationStyle, DeleteConfirm } from './DeleteConfirm';
import { useQueryEditorTypeConfig, useQueryEditorUIContext } from './QueryEditor/QueryEditorContext';
import { type ActionItem, getActionItemKey } from './actionItem';
import { QueryEditorType } from './constants';
import { trackCardAction, type CardActionSource } from './tracking';

enum ActionButtonId {
  duplicate = 'duplicate',
  delete = 'delete',
  hide = 'hide',
}

interface ActionButtonConfig {
  id: ActionButtonId;
  icon: IconName;
  label: string;
  onClick: (e: React.MouseEvent<HTMLButtonElement>) => void;
}

interface ActionsProps {
  contentHeader?: boolean;
  confirmStyle?: ConfirmationStyle;
  handleResetFocus?: () => void;
  item: ActionItem;
  onDelete?: () => void;
  onDuplicate?: () => void;
  onToggleHide?: () => void;
  order?: {
    delete: number;
    duplicate: number;
    hide: number;
  };
  source?: CardActionSource;
}

const getToggleLabel = (item: ActionItem, labels: Record<string, string>) => {
  const isTransformation = item.type === QueryEditorType.Transformation;
  const isHidden = item.isHidden;

  if (isTransformation) {
    return isHidden ? labels.enable : labels.disable;
  }
  return isHidden ? labels.show : labels.hide;
};

const getDeleteConfirmationDescription = (item: ActionItem): string | undefined => {
  if (item.type === QueryEditorType.Transformation) {
    return t('query-editor-next.delete-modal.body-transformation', 'Removing one transformation may break others.');
  }

  return undefined;
};

export function Actions({
  contentHeader = false,
  confirmStyle = ConfirmationStyle.compact,
  handleResetFocus,
  item,
  onDelete,
  onDuplicate,
  onToggleHide,
  order,
  source,
}: ActionsProps) {
  const theme = useTheme2();
  const typeConfig = useQueryEditorTypeConfig();
  const styles = useStyles2(getStyles);
  const { confirmingDeleteActionKey, setConfirmingDeleteActionKey } = useQueryEditorUIContext();
  const typeLabel = typeConfig[item.type].getLabel();
  const requiresDeleteConfirmation = typeConfig[item.type].deleteConfirmation;
  const cardActionSource: CardActionSource = source ?? (contentHeader ? 'content_header' : 'sidebar_card');
  const itemKey = getActionItemKey(item);
  const confirmationKey = `${cardActionSource}:${itemKey}`;
  const showDeleteConfirmation = confirmingDeleteActionKey === confirmationKey;
  const deleteConfirmationDescription = getDeleteConfirmationDescription(item);

  const labels = useMemo(
    () => ({
      duplicate: t('query-editor-next.action.duplicate', 'Duplicate {{type}}', { type: typeLabel }),
      remove: t('query-editor-next.action.remove', 'Remove {{type}}', { type: typeLabel }),
      show: t('query-editor-next.action.show', 'Show {{type}}', { type: typeLabel }),
      hide: t('query-editor-next.action.hide', 'Hide {{type}}', { type: typeLabel }),
      enable: t('query-editor-next.action.enable', 'Enable {{type}}', { type: typeLabel }),
      disable: t('query-editor-next.action.disable', 'Disable {{type}}', { type: typeLabel }),
    }),
    [typeLabel]
  );

  const handleDelete = useCallback(
    (e: React.MouseEvent<HTMLButtonElement>) => {
      e.stopPropagation();

      if (!onDelete) {
        return;
      }

      if (requiresDeleteConfirmation) {
        setConfirmingDeleteActionKey(confirmationKey);
      } else {
        trackCardAction('delete', item.type, cardActionSource);
        onDelete();
        handleResetFocus?.();
      }
    },
    [
      requiresDeleteConfirmation,
      onDelete,
      handleResetFocus,
      confirmationKey,
      item.type,
      cardActionSource,
      setConfirmingDeleteActionKey,
    ]
  );

  const handleConfirmDelete = useCallback(() => {
    if (!onDelete) {
      return;
    }

    trackCardAction('delete', item.type, cardActionSource);
    onDelete();
    setConfirmingDeleteActionKey(null);
    handleResetFocus?.();
  }, [onDelete, handleResetFocus, item.type, cardActionSource, setConfirmingDeleteActionKey]);

  const handleCancelDelete = useCallback(() => {
    setConfirmingDeleteActionKey(null);
    handleResetFocus?.();
  }, [handleResetFocus, setConfirmingDeleteActionKey]);

  const actionButtons = useMemo<ActionButtonConfig[]>(() => {
    const orderMap: Record<ActionButtonId, number> = {
      [ActionButtonId.duplicate]: order?.duplicate ?? 0,
      [ActionButtonId.delete]: order?.delete ?? 1,
      [ActionButtonId.hide]: order?.hide ?? 2,
    };

    return [
      onDuplicate && {
        id: ActionButtonId.duplicate,
        icon: 'copy',
        label: labels.duplicate,
        onClick: (e: React.MouseEvent<HTMLButtonElement>) => {
          e.stopPropagation();
          trackCardAction('duplicate', item.type, cardActionSource);
          onDuplicate();
        },
      },
      onDelete && {
        id: ActionButtonId.delete,
        icon: 'trash-alt',
        label: labels.remove,
        onClick: handleDelete,
      },
      onToggleHide && {
        id: ActionButtonId.hide,
        icon: item.isHidden ? 'eye-slash' : 'eye',
        label: getToggleLabel(item, labels),
        onClick: (e: React.MouseEvent<HTMLButtonElement>) => {
          e.stopPropagation();
          trackCardAction('toggle_hide', item.type, cardActionSource);
          onToggleHide();
        },
      },
    ]
      .filter((btn): btn is ActionButtonConfig => Boolean(btn))
      .sort((a, b) => orderMap[a.id] - orderMap[b.id]);
  }, [order, onDuplicate, labels, onDelete, handleDelete, onToggleHide, item, cardActionSource]);

  return (
    <Stack direction="row" gap={contentHeader ? 1 : 0} alignItems="center">
      {actionButtons.map(({ label, id, icon, onClick }) => {
        if (id === ActionButtonId.delete && showDeleteConfirmation) {
          return (
            <DeleteConfirm
              key="delete-confirm"
              confirmStyle={confirmStyle}
              description={deleteConfirmationDescription}
              onConfirm={handleConfirmDelete}
              onCancel={handleCancelDelete}
            />
          );
        }
        // Compact mode hides sibling actions while confirming so the row stays focused on the choice.
        if (id !== ActionButtonId.delete && showDeleteConfirmation && confirmStyle === ConfirmationStyle.compact) {
          return null;
        }

        return (
          <Tooltip content={label} key={id}>
            <Button
              className={styles.actionButton}
              size="sm"
              fill="text"
              icon={icon}
              variant="secondary"
              aria-label={label}
              onClick={onClick}
            />
          </Tooltip>
        );
      })}
      {!!item.error && (
        <Tooltip theme="error" content={item.error}>
          <Icon
            size="sm"
            name="exclamation-triangle"
            aria-label={t('query-editor-next.action.error', 'Error')}
            className={styles.errorIcon}
            color={theme.colors.error.text}
          />
        </Tooltip>
      )}
    </Stack>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  // Icon-only small buttons are 22px wide; WCAG 2.5.8 needs 24px targets.
  actionButton: css({
    minWidth: theme.spacing(3),
    justifyContent: 'center',
  }),
  errorIcon: css({
    margin: theme.spacing(0, 0.5, 0, 0.5),
  }),
});
