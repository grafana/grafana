import { omit } from 'lodash';
import { useState } from 'react';

import { selectors } from '@grafana/e2e-selectors';
import { Trans, t } from '@grafana/i18n';
import { logWarning } from '@grafana/runtime';
import { Button, Checkbox, TextArea, Stack, Alert, Box, Field } from '@grafana/ui';
import { LabelKeyLifecycle } from 'app/features/apiserver/types';
import { type SaveDashboardOptions } from 'app/features/dashboard/components/SaveDashboard/types';

import { type DashboardScene } from '../scene/DashboardScene';
import { DashboardInteractions } from '../utils/interactions';
import { writePredefinedVariableValues } from '../utils/persistUseCrossDashboardVariables';

import { type SaveDashboardDrawer } from './SaveDashboardDrawer';
import { getDraftDashboardExtension } from './enterprise-components/DraftDashboardExtension';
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

  const { state, onSaveDashboard } = useSaveDashboard();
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

  // The overwrite prompt after a failed save continues the action the user started, so it must
  // keep publishing if that save was Save and publish.
  const [publishIntent, setPublishIntent] = useState(false);

  const onSave = async (overwrite: boolean, publish = false) => {
    setPublishIntent(publish);
    const publishesDraft = publish && dashboard.isDraft();
    const restorePredefinedValues = drawer.state.saveVariables ? writePredefinedVariableValues(dashboard) : undefined;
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
      collapseRows: drawer.state.collapseRows,
      overwrite,
      publish,
    });
    if (result.status === 'success') {
      if (publish) {
        // The save response carries no labels, so update the open dashboard to match what was stored
        dashboard.setK8sLabels(omit(dashboard.state.meta.k8s?.labels ?? {}, LabelKeyLifecycle));
      }
      if (publishesDraft) {
        // Reporting must not stop a save that went through from closing the drawer
        try {
          DashboardInteractions.draftPublished({ dashboardUid: result.uid, publishedFrom: 'save_drawer' });
        } catch (error) {
          logWarning('Failed to report draft published', { error: String(error) });
        }
      }
      dashboard.closeModal();
      drawer.state.onSaveSuccess?.();
    } else {
      restorePredefinedValues?.();
    }
  };

  const cancelButton = (
    <Button variant="secondary" onClick={drawer.onClose} fill="outline">
      <Trans i18nKey="dashboard-scene.save-dashboard-form.cancel-button.cancel">Cancel</Trans>
    </Button>
  );

  const SaveAndPublishButton = dashboard.isDraft() ? getDraftDashboardExtension()?.SaveAndPublishButton : undefined;

  const saveButton = (overwrite: boolean) => (
    <SaveButton
      isValid={hasChanges}
      isLoading={state.loading}
      onSave={(ow) => onSave(ow, ow && publishIntent)}
      overwrite={overwrite}
      asDraft={SaveAndPublishButton !== undefined}
    />
  );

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
          {!hasChanges && (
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
    collapseRows = false,
    showVariablesWarning = false,
  } = drawer.useState();
  const { hasTimeChanges, hasVariableValueChanges, hasRefreshChange, hasExpandedRows } = changeInfo;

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
      {hasExpandedRows && (
        <Checkbox
          id="save-collapse-rows"
          label={t(
            'dashboard-scene.save-dashboard-form-common-options.save-collapse-rows-label-collapse-all-rows',
            'Collapse all rows'
          )}
          description={t(
            'dashboard-scene.save-dashboard-form-common-options.save-collapse-rows-description-save-rows-collapsed',
            'Will save every row collapsed'
          )}
          checked={collapseRows}
          onChange={drawer.onToggleCollapseRows}
        />
      )}
    </Stack>
  );
}
