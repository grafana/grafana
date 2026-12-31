import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Controller, useForm, FormProvider } from 'react-hook-form';
import { useNavigate } from 'react-router-dom-v5-compat';

import { locationUtil } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { Trans, t } from '@grafana/i18n';
import { locationService, reportInteraction } from '@grafana/runtime';
import { type Dashboard } from '@grafana/schema';
import { type Spec as DashboardV2Spec } from '@grafana/schema/apis/dashboard.grafana.app/v2';
import { Alert, Button, Field, Input, Stack, TextArea, Switch } from '@grafana/ui';
import {
  type RepositoryView,
  type ResourceWrapper,
  type Unstructured,
  useCreateRepositoryFilesWithPathMutation,
} from 'app/api/clients/provisioning/v0alpha1';
import { CORE_KINDS } from 'app/core/kinds/coreKinds';
import kbn from 'app/core/utils/kbn';
import { type Resource } from 'app/features/apiserver/types';
import { isPendingChangesStale } from 'app/features/dashboard-scene/lifecycle/pendingChangePreview';
import {
  finishCommittingPendingChanges,
  getCommittedPendingChanges,
} from 'app/features/dashboard-scene/lifecycle/pendingChangesSave';
import { SaveDashboardFormCommonOptions } from 'app/features/dashboard-scene/saving/SaveDashboardForm';
import { nextMetaAfterFolderPick } from 'app/features/dashboard-scene/saving/shared';
import { useParkSaveFormDraft } from 'app/features/dashboard-scene/saving/useParkSaveFormDraft';
import { getDashboardUrl } from 'app/features/dashboard-scene/utils/getDashboardUrl';
import { dashboardWatcher } from 'app/features/live/dashboard/dashboardWatcher';
import { validationSrv } from 'app/features/manage-dashboards/services/ValidationSrv';
import { PROVISIONING_PREVIEW_URL } from 'app/features/provisioning/constants';
import { useCreateOrUpdateRepositoryFile } from 'app/features/provisioning/hooks/useCreateOrUpdateRepositoryFile';
import {
  type ProvisionedOperationInfo,
  useProvisionedRequestHandler,
} from 'app/features/provisioning/hooks/useProvisionedRequestHandler';
import { type SaveDashboardResponseDTO } from 'app/types/dashboard';

import { ProvisioningAlert } from '../../Shared/ProvisioningAlert';
import { useCommitMessageTemplate } from '../../hooks/useCommitMessageTemplate';
import { useCommitTarget } from '../../hooks/useCommitTarget';
import { type ProvisionedDashboardFormData } from '../../types/form';
import { generateBranchToken } from '../../utils/branchName';
import { type CommitDetails, getCommitDetailsPrompt, getCommitTitle } from '../../utils/commitDetails';
import { type CommitTemplateVars, getResourceCommitMessage } from '../../utils/commitMessage';
import { getCurrentCommitUser } from '../../utils/currentUser';
import { supportsPullRequestDescription } from '../../utils/pullRequestTitle';
import { buildResourceBranchRedirectUrl, getSavedDashboardPath } from '../../utils/redirect';
import { isGitProvider } from '../../utils/repositoryTypes';
import { getRequestRef } from '../../utils/workflow';
import { GenerateCommitDetailsButton } from '../Shared/GenerateCommitDetailsButton';
import { ProvisioningAwareFolderPicker } from '../Shared/ProvisioningAwareFolderPicker';
import { RepoInvalidStateBanner } from '../Shared/RepoInvalidStateBanner';
import { ResourceEditFormSharedFields } from '../Shared/ResourceEditFormSharedFields';
import { getProvisionedRequestError } from '../utils/errors';
import { validateProvisionedFolderName } from '../utils/folderName';
import { ensureFolderPathTrailingSlash, joinPath, slugifyForFilename, splitPath } from '../utils/path';

import { type SaveProvisionedDashboardProps } from './SaveProvisionedDashboard';

export interface Props extends SaveProvisionedDashboardProps {
  isNew: boolean;
  defaultValues: ProvisionedDashboardFormData;
  canPushToConfiguredBranch: boolean;
  readOnly: boolean;
  repository?: RepositoryView;
  /** The view behind these defaults is held: the picked folder's lookup is still loading or dead-ended, so they describe the previous folder and saving must wait */
  isHeld: boolean;
}

export function SaveProvisionedDashboardForm({
  defaultValues,
  dashboard,
  drawer,
  changeInfo,
  isNew,
  canPushToConfiguredBranch,
  readOnly,
  repository,
  saveAsCopy,
  recoverToNewBranch,
  isHeld,
}: Props) {
  const navigate = useNavigate();
  const { isDirty } = dashboard.useState();
  const [error, setError] = useState<string | undefined>(undefined);
  const [newFolderName, setNewFolderName] = useState('');
  const [folderError, setFolderError] = useState<string | undefined>(undefined);
  const [showNewFolderForm, setShowNewFolderForm] = useState(false);
  // Spans the whole create-folder flow, unlike the mutation's isLoading which ends before the selection sync
  const [isCreatingFolder, setIsCreatingFolder] = useState(false);
  const isCreatingFolderRef = useRef(false);
  // Lets an in-flight folder creation know the user backed out, so its result isn't applied after the fact
  const folderCreationCancelledRef = useRef(false);
  // Snapshot of the spec actually committed by the last submit. saveCompleted must
  // baseline against this (not getSaveModel()) so post-save change detection matches
  // what was written — on the update path getSaveModel() would re-include values the
  // save-option toggles omitted.
  const savedSpecRef = useRef<Dashboard | DashboardV2Spec | undefined>(undefined);
  const saveAsSourceRef = useRef<typeof dashboard.state | undefined>(undefined);
  const mountedRef = useRef(true);
  useEffect(() => {
    return () => {
      mountedRef.current = false;
    };
  }, []);
  const methods = useForm<ProvisionedDashboardFormData>({ defaultValues });
  const [createFolder] = useCreateRepositoryFilesWithPathMutation();

  const {
    handleSubmit,
    watch,
    control,
    reset,
    register,
    setValue,
    getValues,
    resetField,
    formState: { dirtyFields, isSubmitting, isValidating },
  } = methods;

  const path = watch('path');
  // Whether this commit creates the file (POST) rather than updates it (PUT). Distinct from isNew,
  // which is about the dashboard never having been saved: the recovery branch is cut from the
  // configured branch, so a file that only ever lived on the deleted branch has to be created there.
  const createsFile = isNew || recoverToNewBranch?.fileExistsOnConfiguredBranch === false;
  const originalPath = createsFile ? undefined : defaultValues.path;
  const isRename = Boolean(originalPath && path !== originalPath);

  const [createOrUpdateFile, request] = useCreateOrUpdateRepositoryFile(isRename ? undefined : originalPath);

  // Pending changes the page shows to this dashboard go into the commit, and their plugin discards
  // them once it's made. Someone may have saved the dashboard since they started.
  const pendingChanges = isNew ? undefined : getCommittedPendingChanges(dashboard);
  const stalePendingChanges = pendingChanges ? isPendingChangesStale(pendingChanges.preview) : false;

  // Retargeting to another branch is a committable change on its own. In the recovery flow the new
  // branch is a form default (never dirty), so the flag itself has to enable Save.
  const rawDashboardJSON = dashboard.getRawJsonFromEditor();
  const isDirtyState =
    // A new file is written, so there is nothing to compare against. Save as copy needs no edit first.
    isNew ||
    Boolean(dirtyFields.comment) ||
    Boolean(dirtyFields.path) ||
    Boolean(dirtyFields.ref) ||
    Boolean(recoverToNewBranch) ||
    isDirty ||
    // Pending changes are changes to commit, though the page loaded them.
    Boolean(pendingChanges) ||
    Boolean(rawDashboardJSON);
  const ref = watch('ref') ?? '';
  const isFolderless = repository?.target === 'folderless';
  const title = watch('title');
  const description = watch('description');

  // Clear indefinite save-event suppression on unmount (covers cancel, error, navigation away).
  useEffect(() => {
    return () => {
      dashboardWatcher.clearIgnoreSave();
    };
  }, []);

  const canBranch = Boolean(repository?.workflows?.includes('branch'));
  // Update the form if default values change. keepDirtyValues so a background refetch
  // (e.g. cache invalidation after creating a folder) doesn't wipe fields the user changed.
  useEffect(() => {
    const switchedRepository = getValues('repo') !== defaultValues.repo;
    reset(defaultValues, { keepDirtyValues: true });
    // A branch picked in the previous repository can't carry over to one that only takes its configured branch.
    if (switchedRepository && !canBranch) {
      resetField('ref');
    }
    if (!isNew) {
      return;
    }
    // A customised filename survives the reset with the previous folder's prefix; the picked folder owns the directory
    const currentPath = getValues('path');
    const nextPath = joinPath(splitPath(defaultValues.path).directory, splitPath(currentPath).filename);
    if (nextPath !== currentPath) {
      setValue('path', nextPath, { shouldDirty: true });
    }
  }, [defaultValues, reset, resetField, canBranch, isNew, getValues, setValue]);

  useParkSaveFormDraft(drawer, title, description);

  const templateVars: CommitTemplateVars = {
    action: createsFile ? 'create' : 'update',
    resourceKind: CORE_KINDS.dashboard.kind.toLowerCase(),
    resourceID: dashboard.state.meta.uid ?? dashboard.state.meta.k8s?.name ?? '',
    title: title ?? '',
    ...getCurrentCommitUser(),
  };
  const { locked, message } = useCommitMessageTemplate({
    repository,
    vars: templateVars,
    comment: watch('comment') ?? '',
    isCommentDirty: Boolean(dirtyFields.comment),
    setComment: (value) => setValue('comment', value, { shouldDirty: false }),
  });

  const { workflow, isNewBranch, isResolving, lockBranch, prTitle } = useCommitTarget({
    repository,
    vars: templateVars,
    ref,
    isRefDirty: Boolean(dirtyFields.ref),
    setRef: (value) => setValue('ref', value, { shouldDirty: false }),
  });

  // A generated name only replaces a branch the commit would create; it never moves the commit off
  // the configured branch or an existing branch the user picked.
  const canGenerateBranch = isNewBranch && !lockBranch;
  const showPrDescription = isNewBranch && supportsPullRequestDescription(repository?.type);
  const showGenerateCommitDetails =
    !readOnly && isGitProvider(repository?.type) && (!locked || canGenerateBranch || showPrDescription);
  // Suffix keeps a generated name from landing on an existing branch with the same name.
  const generatedBranchToken = useMemo(() => generateBranchToken(4), []);
  const [isCommitMessageGenerated, setIsCommitMessageGenerated] = useState(false);

  // The commit message's first line titles the PR, unless the repository enforces its PR title template.
  const commitTitle = isNewBranch ? getCommitTitle(message) : '';
  const preferCommitTitle = isCommitMessageGenerated && !repository?.pullRequest?.enforceTemplate;
  const pullRequestTitle = (preferCommitTitle ? commitTitle : prTitle) || commitTitle;
  const prDescription = showPrDescription ? (watch('prDescription') ?? '').trim() : '';

  const getGeneratePrompt = () =>
    getCommitDetailsPrompt({
      action: createsFile ? 'create' : 'update',
      title: title ?? '',
      description,
      path,
      saveModel: changeInfo.changedSaveModel,
      diffs: isNew ? undefined : changeInfo.diffs,
      includeBranch: canGenerateBranch,
      includePullRequestDescription: showPrDescription,
    });

  const applyCommitDetails = (details: CommitDetails) => {
    // Marked dirty so the repository's commit/branch templates don't overwrite the generated values.
    if (details.commitMessage && !locked) {
      setValue('comment', details.commitMessage, { shouldDirty: true });
      setIsCommitMessageGenerated(true);
    }
    if (details.branch && canGenerateBranch) {
      setValue('ref', `${details.branch}-${generatedBranchToken}`, { shouldDirty: true, shouldValidate: true });
    }
    if (details.pullRequestDescription && showPrDescription) {
      setValue('prDescription', details.pullRequestDescription, { shouldDirty: true });
    }
  };

  // Sync filename from title for new dashboards.
  // dirtyFields.path is false when only setValue() has updated the path (shouldDirty defaults to false),
  // and becomes true when the user manually types in the filename input (Controller onChange marks it dirty).
  // This lets us stop auto-syncing once the user has intentionally customised the filename.
  // `path` is a dep so the sync re-applies after a defaults recompute replaces the filename.
  useEffect(() => {
    if (!isNew || dirtyFields.path) {
      return;
    }
    const slugified = slugifyForFilename(title);
    if (!slugified) {
      return;
    }
    const { directory } = splitPath(path);
    const nextPath = joinPath(directory, `${slugified}.json`);
    if (nextPath !== path) {
      setValue('path', nextPath);
    }
  }, [title, path, isNew, dirtyFields.path, setValue]);

  const showError = (error: unknown) => {
    setError(
      getProvisionedRequestError(
        error,
        t('dashboard-scene.save-provisioned-dashboard-form.error-saving', 'An error occurred while saving.')
      )
    );
  };

  const handleNewDashboard = useCallback(
    (upsert: Resource<Dashboard>) => {
      navigate(getSavedDashboardPath(upsert.metadata.name, upsert.spec.title));
    },
    [navigate]
  );

  const navigateToPreview = useCallback(
    (ref: string, path: string, repoType?: string) => {
      const url = buildResourceBranchRedirectUrl({
        baseUrl: `${PROVISIONING_PREVIEW_URL}/${defaultValues.repo}/preview/${path}`,
        paramName: 'ref',
        paramValue: ref,
        repoType,
        prTitle: pullRequestTitle,
        prDescription,
      });
      navigate(url);
    },
    [navigate, defaultValues.repo, pullRequestTitle, prDescription]
  );

  const handleDismiss = useCallback(
    async (wrapper: ResourceWrapper, { showSaved }: { showSaved: boolean }) => {
      // Baseline against exactly what was committed. On the update path that is the
      // change-trimmed model; getSaveModel() would re-include values the toggles
      // omitted, so change detection would treat them as already saved until reload.
      const model = savedSpecRef.current ?? dashboard.getSaveModel();
      const resourceData = wrapper.resource.upsert || wrapper.resource.dryRun;
      const saveResponse = createSaveResponseFromResource(resourceData);
      await dashboard.saveCompleted(model, saveResponse, defaultValues.folder?.uid, saveAsSourceRef.current);
      dashboardWatcher.clearIgnoreSave();
      if (pendingChanges) {
        await finishCommittingPendingChanges(dashboard, pendingChanges, { showSaved });
      }
    },
    [dashboard, defaultValues.folder?.uid, pendingChanges]
  );

  const onWriteSuccess = useCallback(
    (upsert: Resource<Dashboard>, wrapper: ResourceWrapper) => {
      // With sync disabled the copy is only in the repository until the next pull, so there is
      // nothing to redirect to and the page stays on the original. Completing the save here would
      // give the original the copy's uid, and the next save would write it into the original's file.
      // Closing the drawer instead also restores the meta the Save As folder picker changed.
      if (saveAsCopy && !upsert?.metadata?.name) {
        dashboardWatcher.clearIgnoreSave();
        drawer.onClose();
        return;
      }

      // The configured branch is the dashboard here, unless the commit made a new one.
      handleDismiss(wrapper, { showSaved: !isNew && !recoverToNewBranch });
      if (isNew && upsert?.metadata.name) {
        handleNewDashboard(upsert);
      }

      // Staying on the preview URL would keep showing the deleted branch (and its recovery banner)
      // for a draft that was just saved, so go to the saved dashboard instead.
      if (recoverToNewBranch && upsert?.metadata?.name) {
        navigate(CORE_KINDS.dashboard.getRoute(upsert.metadata.name));
        return;
      }

      locationService.partial({
        viewPanel: null,
        editPanel: null,
      });
    },
    [isNew, saveAsCopy, recoverToNewBranch, navigate, handleDismiss, handleNewDashboard, drawer]
  );

  const onBranchSuccess = useCallback(
    (
      ref: string,
      path: string,
      info: ProvisionedOperationInfo,
      upsert: Resource<Dashboard>,
      wrapper: ResourceWrapper
    ) => {
      handleDismiss(wrapper, { showSaved: false });
      if (isNew && upsert?.metadata?.name) {
        handleNewDashboard(upsert);
      } else {
        navigateToPreview(ref, path, info.repoType);
      }
    },
    [isNew, navigateToPreview, handleNewDashboard, handleDismiss]
  );
  // Meta is where the drawer resolves the repository from and where the defaults (path, folder) recompute from
  const selectFolder = useCallback(
    (uid?: string, title?: string) => {
      setValue('folder', { uid, title });
      dashboard.setState({ meta: nextMetaAfterFolderPick(dashboard.state.meta, uid, title) });
    },
    [setValue, dashboard]
  );

  const handleCreateFolder = useCallback(async () => {
    if (isCreatingFolderRef.current || isHeld) {
      return;
    }
    setFolderError(undefined);
    const folderName = newFolderName.trim();
    if (!repository?.name) {
      return;
    }
    const validationResult = validateProvisionedFolderName(folderName);
    if (validationResult !== true) {
      setFolderError(validationResult);
      return;
    }
    // Nest the new folder under the currently selected target folder
    const { directory, filename } = splitPath(getValues('path'));
    const folderPath = ensureFolderPathTrailingSlash(joinPath(directory, folderName));
    reportInteraction('grafana_provisioning_folder_create_submitted', {
      workflow: 'write',
      repositoryName: repository.name,
      repositoryType: repository.type ?? 'unknown',
      source: 'save-dashboard',
    });
    isCreatingFolderRef.current = true;
    folderCreationCancelledRef.current = false;
    setIsCreatingFolder(true);
    let uid: string | undefined;
    try {
      const data = await createFolder({
        name: repository.name,
        path: folderPath,
        message: getResourceCommitMessage({
          comment: '',
          repository,
          action: 'create',
          resourceKind: CORE_KINDS.folder.kind.toLowerCase(),
          resourceID: '',
          title: folderName,
          ...getCurrentCommitUser(),
        }),
        body: { title: folderName, type: 'folder' },
      }).unwrap();
      uid = data.resource?.upsert?.metadata?.name;
    } catch (err) {
      isCreatingFolderRef.current = false;
      if (!mountedRef.current) {
        return;
      }
      if (!folderCreationCancelledRef.current) {
        setFolderError(
          getProvisionedRequestError(
            err,
            t('dashboard-scene.save-provisioned-dashboard-form.folder-create-error', 'Failed to create folder')
          )
        );
      }
      setIsCreatingFolder(false);
      return;
    }
    // The folder was already created on the backend; only skip applying its selection if the
    // user backed out of the flow (or the form unmounted) while the commit was in flight
    if (!mountedRef.current) {
      isCreatingFolderRef.current = false;
      return;
    }
    if (!folderCreationCancelledRef.current) {
      if (uid) {
        setValue('path', joinPath(folderPath, filename));
        selectFolder(uid, folderName);
      } else {
        // Sync disabled: no folder resource to select, mark path dirty so resets keep the new location
        setValue('path', joinPath(folderPath, filename), { shouldDirty: true });
      }
      setShowNewFolderForm(false);
      setNewFolderName('');
    }
    isCreatingFolderRef.current = false;
    setIsCreatingFolder(false);
  }, [newFolderName, repository, createFolder, setValue, getValues, selectFolder, isHeld]);

  const { handleSuccess } = useProvisionedRequestHandler<Dashboard>({
    folderUID: defaultValues.folder?.uid,
    repository,
    isNewBranch,
    handlers: {
      onBranchSuccess: ({ ref, path }, info, resource, wrapper) => onBranchSuccess(ref, path, info, resource, wrapper),
      onWriteSuccess,
    },
  });

  // Submit handler for saving the form data
  const handleFormSubmit = async ({ title, description, repo, path, copyTags }: ProvisionedDashboardFormData) => {
    setError(undefined);
    // Validate required fields
    if (!repo || !path) {
      showError(
        t('dashboard-scene.save-provisioned-dashboard-form.repo-path-required', 'Missing required fields for saving')
      );
      return;
    }

    const body = rawDashboardJSON
      ? dashboard.getSaveResourceFromSpec(rawDashboardJSON)
      : isNew
        ? dashboard.getSaveResource({
            isNew,
            title,
            description,
            copyTags,
            saveAsCopy,
          })
        : // Existing dashboards: commit the change-trimmed model so the "Change default
          // variables / time range / refresh" toggles are honored. getSaveResource()
          // serializes the full scene and would re-include the current variable values
          // (and time/refresh) even when the toggle is left off, diverging from the diff
          // shown in the drawer. This mirrors the non-provisioned save path. Pending changes have
          // no toggles and go in whole: the model their diff shows leaves out empty values a
          // dashboard needs.
          dashboard.getSaveResourceFromSpec(pendingChanges ? dashboard.getSaveModel() : changeInfo.changedSaveModel);

    // Single source of truth: baseline against exactly the spec we committed, so
    // post-save change detection matches what was written (handleDismiss → saveCompleted).
    // Deriving from body.spec avoids re-running getSaveAsModel() on the new/save-as path.
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    savedSpecRef.current = body.spec as Dashboard | DashboardV2Spec;
    saveAsSourceRef.current = isNew ? dashboard.state : undefined;

    reportInteraction('grafana_provisioning_dashboard_save_submitted', {
      workflow,
      repositoryName: repo,
      repositoryType: repository?.type ?? 'unknown',
    });

    // Suppress live save events for the duration of the provisioned save.
    // Git operations can exceed the default 5s ignoreNextSave window.
    dashboardWatcher.ignoreSaveIndefinitely();

    try {
      const data = await createOrUpdateFile({
        ref: getRequestRef(repository, ref),
        name: repo,
        path,
        message,
        body,
        originalPath: isRename ? originalPath : undefined,
      }).unwrap();
      handleSuccess(data);
    } catch (err) {
      // Release suppression so later live save/conflict events from other sessions
      // aren't hidden while the user retries or abandons the save.
      dashboardWatcher.clearIgnoreSave();
      showError(err);
    }
  };

  // Creating a folder from here writes it to the configured branch, which the repository must allow.
  const isDirectWrite = canPushToConfiguredBranch && workflow === 'write';

  return (
    <FormProvider {...methods}>
      <form onSubmit={handleSubmit(handleFormSubmit)} name="save-provisioned-form">
        <Stack direction="column" gap={2}>
          {readOnly && (
            <RepoInvalidStateBanner
              noRepository={false}
              isReadOnlyRepo={true}
              readOnlyMessage="If you have direct access to the target, copy the JSON and paste it there."
            />
          )}

          {isNew && (
            <>
              <Field
                noMargin
                label={t('dashboard-scene.save-provisioned-dashboard-form.label-title', 'Title')}
                invalid={!!methods.formState.errors.title}
                error={methods.formState.errors.title?.message}
              >
                <Input
                  id="dashboard-title"
                  data-testid={selectors.components.Drawer.DashboardSaveDrawer.saveAsTitleInput}
                  {...register('title', {
                    required: t(
                      'dashboard-scene.save-provisioned-dashboard-form.title-required',
                      'Dashboard title is required'
                    ),
                    validate: validateTitle,
                  })}
                />
              </Field>
              <Field
                noMargin
                label={t('dashboard-scene.save-provisioned-dashboard-form.label-description', 'Description')}
                invalid={!!methods.formState.errors.description}
                error={methods.formState.errors.description?.message}
              >
                <TextArea id="dashboard-description" {...register('description')} />
              </Field>

              <Field
                noMargin
                label={t('dashboard-scene.save-provisioned-dashboard-form.label-target-folder', 'Target folder')}
              >
                <Controller
                  control={control}
                  name={'folder'}
                  render={({ field: { ref, value, onChange, ...field } }) => {
                    return (
                      <ProvisioningAwareFolderPicker
                        onChange={selectFolder}
                        value={value.uid}
                        {...field}
                        showAllFolders
                      />
                    );
                  }}
                />
              </Field>
              {isFolderless && isDirectWrite && (
                <>
                  {!showNewFolderForm && (
                    <div>
                      <Button
                        variant="secondary"
                        size="sm"
                        icon="plus"
                        onClick={() => {
                          setFolderError(undefined);
                          setShowNewFolderForm(true);
                        }}
                        disabled={isHeld}
                      >
                        <Trans i18nKey="dashboard-scene.save-provisioned-dashboard-form.new-folder">New folder</Trans>
                      </Button>
                    </div>
                  )}

                  {showNewFolderForm && (
                    <Stack direction="column" gap={1}>
                      <Field
                        noMargin
                        label={t('dashboard-scene.save-provisioned-dashboard-form.label-folder-name', 'Folder name')}
                      >
                        <Input
                          value={newFolderName}
                          onChange={(e) => setNewFolderName(e.currentTarget.value)}
                          onKeyDown={(e) => {
                            if (e.key === 'Enter') {
                              e.preventDefault();
                              handleCreateFolder();
                            }
                          }}
                        />
                      </Field>
                      {folderError && <ProvisioningAlert error={folderError} />}
                      <Stack gap={1}>
                        <Button
                          variant="primary"
                          size="sm"
                          icon={isCreatingFolder ? 'spinner' : undefined}
                          onClick={handleCreateFolder}
                          disabled={!newFolderName || isCreatingFolder || isHeld}
                        >
                          <Trans i18nKey="dashboard-scene.save-provisioned-dashboard-form.create-folder">Create</Trans>
                        </Button>
                        <Button
                          variant="secondary"
                          size="sm"
                          fill="outline"
                          onClick={() => {
                            folderCreationCancelledRef.current = true;
                            setShowNewFolderForm(false);
                            setNewFolderName('');
                            setFolderError(undefined);
                          }}
                        >
                          <Trans i18nKey="dashboard-scene.save-provisioned-dashboard-form.cancel-folder">Cancel</Trans>
                        </Button>
                      </Stack>
                    </Stack>
                  )}
                </>
              )}
            </>
          )}

          {!isNew && !readOnly && <SaveDashboardFormCommonOptions drawer={drawer} changeInfo={changeInfo} />}

          {showGenerateCommitDetails && (
            <div>
              <GenerateCommitDetailsButton
                getPrompt={getGeneratePrompt}
                onGenerate={applyCommitDetails}
                disabled={isSubmitting || request.isLoading}
              />
            </div>
          )}

          <ResourceEditFormSharedFields
            kind={CORE_KINDS.dashboard}
            readOnly={readOnly}
            canPushToConfiguredBranch={canPushToConfiguredBranch}
            repository={repository}
            isNew={isNew}
            allowPathEdit={!isNew && !readOnly}
            lockComment={locked}
            commitMessage={message}
            lockBranch={lockBranch}
          />

          {showPrDescription && (
            <Field
              noMargin
              htmlFor="provisioned-pr-description"
              label={t(
                'dashboard-scene.save-provisioned-dashboard-form.label-pr-description',
                'Pull request description'
              )}
              description={t(
                'dashboard-scene.save-provisioned-dashboard-form.description-pr-description',
                'Pre-fills the description when you open the pull request (optional)'
              )}
            >
              <TextArea id="provisioned-pr-description" {...register('prDescription')} rows={5} />
            </Field>
          )}

          {saveAsCopy && (
            <Field noMargin label={t('dashboard-scene.save-dashboard-as-form.label-copy-tags', 'Copy tags')}>
              <Switch {...register('copyTags')} />
            </Field>
          )}

          {error && <ProvisioningAlert error={error} />}

          {stalePendingChanges && (
            <Alert
              title={t(
                'dashboard-scene.save-dashboard-form.render-footer.title-someone-else-has-updated-this-dashboard',
                'Someone else has updated this dashboard'
              )}
              severity="error"
            >
              <Stack direction="column" alignItems="flex-start">
                <Trans i18nKey="dashboard-scene.save-dashboard-form.render-footer.would-still-dashboard">
                  Would you still like to save this dashboard?
                </Trans>
                {pendingChanges?.preview.pending.update && (
                  <Button
                    variant="secondary"
                    onClick={() => {
                      drawer.onClose();
                      pendingChanges.preview.pending.update?.();
                    }}
                  >
                    <Trans i18nKey="dashboard-scene.lifecycle.ask-assistant-to-update">Ask Assistant to update</Trans>
                  </Button>
                )}
              </Stack>
            </Alert>
          )}

          <Stack gap={2}>
            <Button variant="secondary" onClick={drawer.onClose} fill="outline">
              <Trans i18nKey="dashboard-scene.save-provisioned-dashboard-form.cancel">Cancel</Trans>
            </Button>
            <Button
              variant={stalePendingChanges ? 'destructive' : 'primary'}
              type="submit"
              data-testid={selectors.components.Drawer.DashboardSaveDrawer.saveButton}
              disabled={
                request.isLoading ||
                readOnly ||
                !isDirtyState ||
                isSubmitting ||
                isValidating ||
                isResolving ||
                isCreatingFolder ||
                isHeld
              }
            >
              {request.isLoading || isSubmitting || isValidating
                ? t('dashboard-scene.save-provisioned-dashboard-form.saving', 'Saving...')
                : stalePendingChanges
                  ? t('dashboard-scene.save-button.save-and-overwrite', 'Save and overwrite')
                  : t('dashboard-scene.save-provisioned-dashboard-form.save', 'Save')}
            </Button>
          </Stack>
        </Stack>
      </form>
    </FormProvider>
  );
}

/**
 * Dashboard title validation to ensure it's not the same as the folder name
 * and meets other naming requirements.
 */
async function validateTitle(title: string, formValues: ProvisionedDashboardFormData) {
  if (title === formValues.folder.title?.trim()) {
    return t(
      'dashboard-scene.save-provisioned-dashboard-form.title-same-as-folder',
      'Dashboard name cannot be the same as the folder name'
    );
  }
  try {
    await validationSrv.validateNewDashboardName(formValues.folder.uid ?? 'general', title);
    return true;
  } catch (error) {
    return error instanceof Error
      ? error.message
      : t(
          'dashboard-scene.save-provisioned-dashboard-form.title-validation-failed',
          'Dashboard title validation failed.'
        );
  }
}

/**
 * Creates a SaveDashboardResponseDTO from a provisioning resource response
 * This allows us to use the standard dashboard save completion flow
 */
function createSaveResponseFromResource(resource?: Unstructured): SaveDashboardResponseDTO {
  const uid = resource?.metadata?.name;
  const title = resource?.spec?.title;
  const slug = kbn.slugifyForUrl(title);

  return {
    uid,
    // Use the current dashboard state version to maintain consistency
    version: resource?.metadata?.generation,
    status: 'success',
    url: locationUtil.assureBaseUrl(
      getDashboardUrl({
        uid,
        slug,
        currentQueryParams: '',
      })
    ),
    slug,
  };
}
