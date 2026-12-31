import { useCallback, useState } from 'react';

import { t } from '@grafana/i18n';
import { CustomVariable, type SceneVariable, type SceneVariableSet, useSceneObjectState } from '@grafana/scenes';
import { ConfirmModal, Drawer } from '@grafana/ui';
import { VariableEditorForm } from 'app/features/dashboard-scene/settings/variables/VariableEditorForm';
import { getNextAvailableId } from 'app/features/dashboard-scene/settings/variables/utils';
import { useDispatch } from 'app/types/store';

import { addExploreVariable, removeExploreVariable } from '../state/variables';

import { ExploreVariableListView } from './ExploreVariableListView';

interface DraftVariable {
  key: string;
  initialName: string;
}

interface Props {
  exploreId: string;
  variableSet: SceneVariableSet;
  initialVariableKey?: string;
  initialDraftName?: string;
  onClose: () => void;
}

function isUntouchedDraft(variable: SceneVariable, draft: DraftVariable): boolean {
  if (!(variable instanceof CustomVariable) || variable.state.key !== draft.key) {
    return false;
  }
  const { name, label, description, query, value } = variable.state;
  const hasValue = Array.isArray(value) ? value.length > 0 : Boolean(value);
  return name === draft.initialName && !label && !description && !query && !hasValue;
}

export function ExploreVariableEditor({
  exploreId,
  variableSet,
  initialVariableKey,
  initialDraftName,
  onClose,
}: Props) {
  const dispatch = useDispatch();
  const { variables } = useSceneObjectState(variableSet);

  const [editingVariableKey, setEditingVariableKey] = useState<string | null>(initialVariableKey ?? null);
  const [draft, setDraft] = useState<DraftVariable | null>(
    initialVariableKey && initialDraftName ? { key: initialVariableKey, initialName: initialDraftName } : null
  );
  const [deleteTarget, setDeleteTarget] = useState<SceneVariable | null>(null);

  const editingVariable = editingVariableKey
    ? (variables.find((v) => v.state.key === editingVariableKey) ?? null)
    : null;
  const view = editingVariable ? 'editor' : 'list';

  const cleanupUntouchedDraft = useCallback(() => {
    if (!draft) {
      return false;
    }
    const current = variableSet.state.variables.find((v) => v.state.key === draft.key);
    setDraft(null);
    if (current && isUntouchedDraft(current, draft)) {
      dispatch(removeExploreVariable({ exploreId, name: current.state.name }));
      return true;
    }
    return false;
  }, [dispatch, draft, exploreId, variableSet]);

  const handleClose = useCallback(() => {
    cleanupUntouchedDraft();
    onClose();
  }, [cleanupUntouchedDraft, onClose]);

  const onConfirmDeleteFromList = useCallback(
    (variable: SceneVariable) => {
      dispatch(removeExploreVariable({ exploreId, name: variable.state.name }));
      setDeleteTarget(null);
      if (editingVariableKey === variable.state.key) {
        setEditingVariableKey(null);
      }
      if (draft?.key === variable.state.key) {
        setDraft(null);
      }
    },
    [dispatch, draft, exploreId, editingVariableKey]
  );

  // VariableEditorForm already shows its own confirmation modal before invoking onDelete.
  const onDeleteFromEditor = useCallback(
    (variableName: string) => {
      dispatch(removeExploreVariable({ exploreId, name: variableName }));
      setEditingVariableKey(null);
      setDraft(null);
    },
    [dispatch, exploreId]
  );

  const onDeleteFromList = useCallback((variable: SceneVariable) => {
    setDeleteTarget(variable);
  }, []);

  const onEditFromList = useCallback((variable: SceneVariable) => {
    setDraft(null);
    setEditingVariableKey(variable.state.key ?? null);
  }, []);

  const onGoBack = useCallback(() => {
    const removedDraft = cleanupUntouchedDraft();
    setEditingVariableKey(null);
    const remainingCount = removedDraft ? variables.length - 1 : variables.length;
    if (remainingCount <= 0) {
      onClose();
    }
  }, [cleanupUntouchedDraft, variables.length, onClose]);

  const onAddFromList = useCallback(() => {
    const name = getNextAvailableId('custom', variableSet.state.variables);
    const variable = new CustomVariable({ name, allowCustomValue: true });
    dispatch(addExploreVariable({ exploreId, variable }));
    const key = variable.state.key ?? null;
    setEditingVariableKey(key);
    setDraft(key ? { key, initialName: name } : null);
  }, [dispatch, exploreId, variableSet]);

  const drawerTitle =
    view === 'list'
      ? t('explore.variable-editor.title-variables', 'Variables')
      : t('explore.variable-editor.title-edit-variable', 'Edit variable');

  return (
    <>
      <Drawer title={drawerTitle} onClose={handleClose} size="md">
        {view === 'list' && (
          <ExploreVariableListView
            variables={variables}
            onEdit={onEditFromList}
            onDelete={onDeleteFromList}
            onAdd={onAddFromList}
          />
        )}
        {view === 'editor' && editingVariable && (
          <VariableEditorForm
            variable={editingVariable}
            onGoBack={onGoBack}
            onDelete={onDeleteFromEditor}
            hideDisplaySelect
            key={editingVariable.state.key}
          />
        )}
      </Drawer>
      {deleteTarget && (
        <ConfirmModal
          isOpen
          title={t('explore.variable-editor.delete-title', 'Delete variable')}
          body={t('explore.variable-editor.delete-body', 'Are you sure you want to delete the variable "{{name}}"?', {
            name: deleteTarget.state.name,
          })}
          confirmText={t('explore.variable-editor.delete-confirm', 'Delete')}
          onConfirm={() => onConfirmDeleteFromList(deleteTarget)}
          onDismiss={() => setDeleteTarget(null)}
        />
      )}
    </>
  );
}
