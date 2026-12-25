import { useState } from 'react';

import { Trans, t } from '@grafana/i18n';
import { Button, Field, Modal, Stack } from '@grafana/ui';
import { type Variable } from 'app/api/clients/dashboard/v2beta1';
import { useGetCombinedFolderQuery } from 'app/api/clients/folder/v1beta1/hooks';
import { FolderPicker } from 'app/core/components/Select/FolderPicker';

import { canManageGlobalVariables, canManageVariableScope, getVariableFolderPickerExcludeUIDs } from '../utils';

import { useVariablesUsage, VariablesUsage } from './VariablesUsage';

export interface MoveVariablesModalProps {
  variables: Variable[];
  isMoving: boolean;
  onConfirm: (targetFolderUid: string | undefined) => void;
  onDismiss: () => void;
}

export function MoveVariablesModal({ variables, isMoving, onConfirm, onDismiss }: MoveVariablesModalProps) {
  const count = variables.length;
  const { isFetching } = useVariablesUsage(variables);
  const allowGlobalScope = canManageGlobalVariables();
  // '' is root/global. Without root rights, start empty (undefined) — NestedFolderPicker
  // labels '' as "Dashboards" even when showRootFolder is false.
  const [targetFolderUid, setTargetFolderUid] = useState<string | undefined>(() => (allowGlobalScope ? '' : undefined));
  const { data: targetFolder } = useGetCombinedFolderQuery(targetFolderUid || undefined);
  // Match the editor Save gate: require CanEdit on folder targets (picker alone is not enough
  // for team folders / other surfaces that may still appear without Edit).
  const targetFolderMatches = Boolean(targetFolderUid && targetFolder?.uid === targetFolderUid);
  const targetFolderCanEdit = targetFolderMatches ? targetFolder?.canEdit : undefined;
  const targetScopeReady = !targetFolderUid || targetFolderMatches;
  const canConfirm = targetScopeReady && canManageVariableScope(targetFolderUid, targetFolderCanEdit, allowGlobalScope);

  return (
    <Modal isOpen title={t('variables-management.move-modal.title', 'Move variables')} onDismiss={onDismiss}>
      <p>
        {allowGlobalScope
          ? t('variables-management.move-modal.body', '', {
              count,
              defaultValue_one:
                'Move {{count}} selected variable. Choosing the root Dashboards folder makes it global (available to all dashboards).',
              defaultValue_other:
                'Move {{count}} selected variables. Choosing the root Dashboards folder makes them global (available to all dashboards).',
            })
          : t('variables-management.move-modal.body-folder-only', '', {
              count,
              defaultValue_one: 'Move {{count}} selected variable to a folder you can edit.',
              defaultValue_other: 'Move {{count}} selected variables to a folder you can edit.',
            })}
      </p>
      <Field noMargin label={t('variables-management.move-modal.folder-label', 'Folder')}>
        <FolderPicker
          showRootFolder={allowGlobalScope}
          value={targetFolderUid}
          onChange={(uid) => setTargetFolderUid(allowGlobalScope ? (uid ?? '') : uid)}
          excludeUIDs={getVariableFolderPickerExcludeUIDs()}
        />
      </Field>
      <VariablesUsage variables={variables} targetFolderUid={targetFolderUid} />
      <Modal.ButtonRow>
        <Stack gap={2}>
          <Button variant="secondary" onClick={onDismiss} fill="outline">
            <Trans i18nKey="variables-management.move-modal.cancel">Cancel</Trans>
          </Button>
          <Button
            disabled={isMoving || isFetching || !canConfirm}
            onClick={() => onConfirm(targetFolderUid || undefined)}
          >
            {isMoving
              ? t('variables-management.move-modal.moving', 'Moving...')
              : t('variables-management.move-modal.move', 'Move')}
          </Button>
        </Stack>
      </Modal.ButtonRow>
    </Modal>
  );
}
