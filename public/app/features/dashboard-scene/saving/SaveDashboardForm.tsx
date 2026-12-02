import { omit } from 'lodash';
import { useState } from 'react';

import { selectors } from '@grafana/e2e-selectors';
import { Trans, t } from '@grafana/i18n';
import { type VizPanel } from '@grafana/scenes';
import { Button, Checkbox, TextArea, Stack, Alert, Box, Field } from '@grafana/ui';
import { createErrorNotification } from 'app/core/copy/appNotification';
import { notifyApp } from 'app/core/reducers/appNotification';
import { LabelKeyLifecycle } from 'app/features/apiserver/types';
import { type SaveDashboardOptions } from 'app/features/dashboard/components/SaveDashboard/types';
import { saveLibPanel } from 'app/features/library-panels/state/api';
import { dispatch } from 'app/store/store';

import { type DashboardScene } from '../scene/DashboardScene';
import { getLibraryPanelBehavior } from '../utils/utils';

import { type SaveDashboardDrawer } from './SaveDashboardDrawer';
import { getDraftDashboardExtension } from './enterprise-components/DraftDashboardExtension';
import { getLibraryPanelsWithUnsavedChanges } from './getLibraryPanelsWithUnsavedChanges';
import { getSaveDashboardErrorInfo } from './saveErrors';
import { type DashboardChangeInfo, SaveButton, SaveDashboardErrorAlert } from './shared';
import { useSaveDashboard } from './useSaveDashboard';

export interface Props {
  dashboard: DashboardScene;
  drawer: SaveDashboardDrawer;
  changeInfo: DashboardChangeInfo;
}

export function SaveDashboardForm({ dashboard, drawer, changeInfo }: Props) {
  const { hasChanges, hasMigratedToV2, changedSaveModel } = changeInfo;

  const { state, onSaveDashboard } = useSaveDashboard(false);
  const k8sMeta = dashboard.serializer.getK8SMetadata();
  const [options, setOptions] = useState<SaveDashboardOptions>({
    folderUid: dashboard.state.meta.folderUid,
    // we need to set the uid here in order to save the dashboard
    // in schema v2 we don't have the uid in the spec
    // meta.k8s.annotations is the editor source of truth for the denylist / other client annotations
    k8s: {
      ...k8sMeta,
      annotations: {
        ...k8sMeta?.annotations,
        ...dashboard.state.meta.k8s?.annotations,
      },
    },
  });

  const [libraryPanels] = useState(() => getLibraryPanelsWithUnsavedChanges(dashboard));
  const [skippedLibraryPanels, setSkippedLibraryPanels] = useState<VizPanel[]>([]);
  const libraryPanelsToSave = libraryPanels.filter((panel) => !skippedLibraryPanels.includes(panel));
  const canSave = hasChanges || libraryPanelsToSave.length > 0;

  const onToggleLibraryPanel = (panel: VizPanel) => {
    setSkippedLibraryPanels((skipped) =>
      skipped.includes(panel) ? skipped.filter((p) => p !== panel) : [...skipped, panel]
    );
  };

  // The overwrite prompt after a failed save continues the action the user started, so it must
  // keep publishing if that save was Save and publish.
  const [publishIntent, setPublishIntent] = useState(false);

  const onSave = async (overwrite: boolean, publish = false) => {
    setPublishIntent(publish);
    // Saved first, so the dashboard's post-save snapshot no longer holds them as unsaved
    const savedLibraryPanels = await saveLibraryPanels(
      libraryPanelsToSave.filter((panel) => getLibraryPanelBehavior(panel)?.hasUnsavedOptionChanges())
    );
    if (!savedLibraryPanels) {
      return;
    }

    if (!hasChanges) {
      dashboard.closeModal();
      drawer.state.onSaveSuccess?.();
      return;
    }

    // Re-merge annotations at save time so denylist edits after the form mounted still persist.
    const latestK8s = dashboard.serializer.getK8SMetadata();
    const result = await onSaveDashboard(dashboard, {
      ...options,
      k8s: {
        ...latestK8s,
        ...options.k8s,
        annotations: {
          ...latestK8s?.annotations,
          ...options.k8s?.annotations,
          ...dashboard.state.meta.k8s?.annotations,
        },
      },
      rawDashboardJSON: changedSaveModel,
      overwrite,
      publish,
    });
    if (result.status === 'success') {
      if (publish) {
        // The save response carries no labels, so update the open dashboard to match what was stored
        dashboard.setK8sLabels(omit(dashboard.state.meta.k8s?.labels ?? {}, LabelKeyLifecycle));
      }
      dashboard.closeModal();
      drawer.state.onSaveSuccess?.();
    }
  };

  const cancelButton = (
    <Button variant="secondary" onClick={drawer.onClose} fill="outline">
      <Trans i18nKey="dashboard-scene.save-dashboard-form.cancel-button.cancel">Cancel</Trans>
    </Button>
  );

  const saveButton = (overwrite: boolean) => (
    <SaveButton
      isValid={canSave}
      isLoading={state.loading}
      onSave={(ow) => onSave(ow, ow && publishIntent)}
      overwrite={overwrite}
    />
  );

  const SaveAndPublishButton = dashboard.isDraft() ? getDraftDashboardExtension()?.SaveAndPublishButton : undefined;

  const isMessageTooLongError = (message?: string) => {
    return message && message.length > 500;
  };

  function renderFooter(error?: Error) {
    if (isMessageTooLongError(options.message)) {
      const messageLength = options.message?.length ?? 0;

      return (
        <Alert title={t('save-dashboards.message-length.title', 'Message too long')} severity="error">
          <p>
            <Trans i18nKey="save-dashboards.message-length.info">
              The message is {{ messageLength }} characters, which exceeds the maximum length of 500 characters. Please
              shorten it before saving.
            </Trans>
          </p>
        </Alert>
      );
    }

    const errorInfo = getSaveDashboardErrorInfo(error);

    if (errorInfo?.kind === 'version-mismatch') {
      return (
        <Alert
          title={t(
            'dashboard-scene.save-dashboard-form.render-footer.title-someone-else-has-updated-this-dashboard',
            'Someone else has updated this dashboard'
          )}
          severity="error"
        >
          <p>
            <Trans i18nKey="dashboard-scene.save-dashboard-form.render-footer.would-still-dashboard">
              Would you still like to save this dashboard?
            </Trans>
          </p>
          {/* Bare text: a <p> here would stack its bottom margin onto the Box padding below. */}
          {errorInfo.message}
          <Box paddingTop={2}>
            <Stack alignItems="center">
              {saveButton(true)}
              {cancelButton}
            </Stack>
          </Box>
        </Alert>
      );
    }

    if (errorInfo?.kind === 'plugin-dashboard') {
      return (
        <Alert
          title={t('dashboard-scene.save-dashboard-form.render-footer.title-plugin-dashboard', 'Plugin dashboard')}
          severity="error"
        >
          <p>
            <Trans i18nKey="dashboard-scene.save-dashboard-form.render-footer.body-plugin-dashboard">
              Your changes will be lost when you update the plugin. Use <strong>Save as</strong> to create custom
              version.
            </Trans>
          </p>
          <Box paddingTop={2}>
            <Stack alignItems="center">
              {saveButton(true)}
              {cancelButton}
            </Stack>
          </Box>
        </Alert>
      );
    }

    // Everything else, `already-exists` included, keeps Save and Cancel. This form has no title or
    // folder field, so the "pick a different name or folder" alert would be unactionable advice
    // that also replaced the footer, leaving the user no way to retry.
    return (
      <>
        {errorInfo && <SaveDashboardErrorAlert info={errorInfo} />}
        <Stack alignItems="center">
          {saveButton(false)}
          {SaveAndPublishButton && (
            <SaveAndPublishButton disabled={!hasChanges || state.loading} onClick={() => onSave(false, true)} />
          )}
          {cancelButton}
          {!canSave && (
            <div>
              <Trans i18nKey="dashboard-scene.save-dashboard-form.render-footer.no-changes-to-save">
                No changes to save
              </Trans>
            </div>
          )}
        </Stack>
      </>
    );
  }

  return (
    <Stack gap={2} direction="column">
      <SaveDashboardFormCommonOptions drawer={drawer} changeInfo={changeInfo} />
      {libraryPanels.length > 0 && (
        <Field
          label={t('dashboard-scene.save-dashboard-form.label-library-panels', 'Library panels')}
          description={t(
            'dashboard-scene.save-dashboard-form.description-library-panels',
            'These library panels have unsaved changes. Updating a library panel changes it in every dashboard that uses it.'
          )}
          noMargin
        >
          <Stack direction="column" alignItems="flex-start">
            {libraryPanels.map((panel) => (
              <Checkbox
                key={panel.state.key}
                id={`save-library-panel-${panel.state.key}`}
                checked={!skippedLibraryPanels.includes(panel)}
                onChange={() => onToggleLibraryPanel(panel)}
                label={t('dashboard-scene.save-dashboard-form.label-update-library-panel', 'Update "{{name}}"', {
                  name: getLibraryPanelBehavior(panel)?.state.name,
                })}
              />
            ))}
          </Stack>
        </Field>
      )}
      {hasMigratedToV2 && (
        <Alert
          title={t(
            'dashboard-scene.save-dashboard-form.title-dashboard-drastically-changed',
            'Dashboard irreversibly changed'
          )}
          severity="warning"
        >
          <p>
            <Trans i18nKey="dashboard-scene.save-dashboard-form.body-dashboard-drastically-changed">
              The dashboard will be saved using the new experimental Grafana dashboard schema. This action can’t be
              reverted and could result in the irreversible loss of data. We recommend that you save this dashboard as a
              copy instead. If you’re seeing this message in a production environment, contact Support to have the
              feature disabled.
            </Trans>
          </p>
        </Alert>
      )}
      <Field label={t('dashboard-scene.save-dashboard-form.label-message', 'Message')} noMargin>
        <TextArea
          aria-label={t('dashboard-scene.save-dashboard-form.aria-label-message', 'message')}
          value={options.message ?? ''}
          onChange={(e) => {
            setOptions({
              ...options,
              message: e.currentTarget.value,
            });
          }}
          placeholder={t(
            'dashboard-scene.save-dashboard-form.placeholder-describe-changes-optional',
            'Add a note to describe your changes (optional).'
          )}
          autoFocus
          rows={5}
        />
      </Field>
      {renderFooter(state.error)}
    </Stack>
  );
}

export interface SaveDashboardFormCommonOptionsProps {
  drawer: SaveDashboardDrawer;
  changeInfo: DashboardChangeInfo;
}

export function SaveDashboardFormCommonOptions({ drawer, changeInfo }: SaveDashboardFormCommonOptionsProps) {
  const {
    saveVariables = false,
    saveTimeRange = false,
    saveRefresh = false,
    showVariablesWarning = false,
  } = drawer.useState();
  const { hasTimeChanges, hasVariableValueChanges, hasRefreshChange } = changeInfo;

  return (
    <Stack direction={'column'} alignItems={'flex-start'}>
      {hasTimeChanges && (
        <Checkbox
          id="save-timerange"
          checked={saveTimeRange}
          onChange={drawer.onToggleSaveTimeRange}
          label={t(
            'dashboard-scene.save-dashboard-form-common-options.save-timerange-label-update-default-time-range',
            'Update default time range'
          )}
          description={t(
            'dashboard-scene.save-dashboard-form-common-options.save-timerange-description-current-range-default',
            'Will make current time range the new default'
          )}
          data-testid={selectors.pages.SaveDashboardModal.saveTimerange}
        />
      )}
      {hasRefreshChange && (
        <Checkbox
          id="save-refresh"
          label={t(
            'dashboard-scene.save-dashboard-form-common-options.save-refresh-label-update-default-refresh-value',
            'Update default refresh value'
          )}
          description={t(
            'dashboard-scene.save-dashboard-form-common-options.save-refresh-description-current-refresh-default',
            'Will make the current refresh the new default'
          )}
          checked={saveRefresh}
          onChange={drawer.onToggleSaveRefresh}
          data-testid={selectors.pages.SaveDashboardModal.saveRefresh}
        />
      )}
      {hasVariableValueChanges && (
        <>
          <Checkbox
            id="save-variables"
            label={t(
              'dashboard-scene.save-dashboard-form-common-options.save-variables-label-update-default-variable-values',
              'Update default variable values'
            )}
            description={t(
              'dashboard-scene.save-dashboard-form-common-options.save-variables-description-current-values-default',
              'Will make the current values the new default'
            )}
            checked={saveVariables}
            onChange={drawer.onToggleSaveVariables}
            data-testid={selectors.pages.SaveDashboardModal.saveVariables}
          />
          {saveVariables && showVariablesWarning && (
            <Alert
              data-testid={selectors.pages.SaveDashboardModal.variablesWarningAlert}
              title={t(
                'dashboard-scene.save-dashboard-form-common-options.show-variables-warning-alert-title',
                'Variable queries failed'
              )}
              severity="warning"
            >
              <Trans i18nKey="dashboard-scene.save-dashboard-form-common-options.show-variables-warning-alert-body">
                Some variables failed to load. If you keep “Update default variable values” checked, the current
                (failed) values will become the dashboard defaults. You can save anyway or uncheck the option to avoid
                storing those (failed) values.
              </Trans>
            </Alert>
          )}
        </>
      )}
    </Stack>
  );
}

async function saveLibraryPanels(panels: VizPanel[]): Promise<boolean> {
  try {
    await Promise.all(panels.map((panel) => saveLibPanel(panel)));
    return true;
  } catch (error) {
    dispatch(
      notifyApp(
        createErrorNotification(
          t('dashboard-scene.save-dashboard-form.library-panel-save-error', 'Failed to save library panel'),
          error instanceof Error ? error.message : undefined
        )
      )
    );
    return false;
  }
}
