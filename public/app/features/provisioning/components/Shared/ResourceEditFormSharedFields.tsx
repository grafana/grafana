import { skipToken } from '@reduxjs/toolkit/query/react';
import { memo, useCallback } from 'react';
import { Controller, useFormContext } from 'react-hook-form';

import { selectors } from '@grafana/e2e-selectors';
import { t } from '@grafana/i18n';
import { type KindInfo } from '@grafana/runtime/unstable';
import { Combobox, Field, Input, TextArea } from '@grafana/ui';
import {
  type RepositoryView,
  useGetRepositoryRefsQuery,
  useLazyGetRepositoryFilesWithPathQuery,
} from 'app/api/clients/provisioning/v0alpha1';
import { CORE_KINDS, isSameKind } from 'app/core/kinds/coreKinds';
import { BranchValidationError } from 'app/features/provisioning/Shared/BranchValidationError';
import { stripSlashes, validateBranchName } from 'app/features/provisioning/utils/git';
import { isGitProvider } from 'app/features/provisioning/utils/repositoryTypes';

import { useBranchDropdownOptions } from '../../hooks/useBranchDropdownOptions';
import { useGetRepositoryFolders } from '../../hooks/useGetRepositoryFolders';
import { useLastBranch } from '../../hooks/useLastBranch';
import { usePRBranch } from '../../hooks/usePRBranch';
import { type BaseProvisionedFormData } from '../../types/form';
import { isKnownRef } from '../../utils/workflow';
import { joinPath, splitPath } from '../utils/path';

type SharedFieldName = 'path' | 'comment';

interface DashboardEditFormSharedFieldsProps {
  kind: KindInfo;
  canPushToConfiguredBranch: boolean;
  isNew?: boolean;
  readOnly?: boolean;
  repository?: RepositoryView;
  hiddenFields?: SharedFieldName[];
  allowPathEdit?: boolean;
  /** When true, the comment field renders read-only (template enforcement). */
  lockComment?: boolean;
  /** The resolved, read-only commit message to display when `lockComment` is true. */
  commitMessage?: string;
  /** Template enforcement: the branch is `templateBranch`, the configured branch or the PR branch; no other name can be entered. */
  lockBranch?: boolean;
  /** The branch name rendered from the repository's template, offered as a branch option. */
  templateBranch?: string;
}

export const ResourceEditFormSharedFields = memo<DashboardEditFormSharedFieldsProps>(
  ({
    readOnly = false,
    canPushToConfiguredBranch,
    repository,
    isNew,
    kind,
    hiddenFields,
    allowPathEdit,
    lockComment = false,
    commitMessage,
    lockBranch = false,
    templateBranch,
  }) => {
    const {
      control,
      register,
      formState: { errors },
      setValue,
      watch,
    } = useFormContext<BaseProvisionedFormData>();

    const [checkFile] = useLazyGetRepositoryFilesWithPathQuery();

    const validatePath = useCallback(
      async (path: string) => {
        if (!path || !repository?.name) {
          return true;
        }
        const ref = watch('ref');
        try {
          await checkFile({ name: repository.name, path, ref: ref || undefined }).unwrap();
          return t(
            'provisioned-resource-form.save-or-delete-resource-shared-fields.path-exists',
            'A file with this name already exists at this path'
          );
        } catch {
          return true;
        }
      },
      [checkFile, repository?.name, watch]
    );

    // A new resource with an editable path gets a path-exists check, so a duplicate path is caught
    // before submit rather than only by the API.
    const shouldValidatePath = isNew && !hiddenFields?.includes('path');

    const canPushToNonConfiguredBranch = repository?.workflows?.includes('branch');
    const canOnlyPushToConfiguredBranch = canPushToConfiguredBranch && !canPushToNonConfiguredBranch;
    const prBranch = usePRBranch();

    // Only the selected repository's refs: after switching repositories, the previous one's branches
    // must not reach the branch dropdown or decide which branch the folder picker lists.
    const {
      currentData: branchData,
      isFetching: branchFetching,
      error: branchError,
    } = useGetRepositoryRefsQuery(
      // Without the branch workflow the ref is always the configured branch, so the list is never used.
      !repository?.name || !isGitProvider(repository.type) || !canPushToNonConfiguredBranch
        ? skipToken
        : { name: repository.name }
    );

    // `?ref=` is a URL anyone can edit: under an enforced template it is only offered while it may name
    // an existing branch (refs loading or unavailable), never once the refs show it doesn't exist.
    const lockedPrBranch = prBranch && (!branchData || isKnownRef(branchData, prBranch)) ? prBranch : undefined;
    // An enforced template leaves a choice when the configured branch accepts direct writes, or when
    // the resource was opened from an existing pull-request branch.
    const canChooseLockedBranch =
      lockBranch && (canPushToConfiguredBranch || Boolean(lockedPrBranch && lockedPrBranch !== repository?.branch));

    const isBranchReadOnly = canOnlyPushToConfiguredBranch || (lockBranch && !canChooseLockedBranch);
    // A refs failure (e.g. 403 for folder-scoped users) only matters when the branch list is offered.
    const listsBranches = !isBranchReadOnly && !lockBranch;

    const { getLastBranch } = useLastBranch();
    const lastBranch = getLastBranch(repository?.name);
    const selectedBranch = watch('ref');

    const branchOptions = useBranchDropdownOptions({
      repository,
      prBranch: lockBranch ? lockedPrBranch : prBranch,
      lastBranch,
      selectedBranch,
      branchData,
      canPushToConfiguredBranch,
      canPushToNonConfiguredBranch,
      templateBranch,
      lockBranch,
    });

    const showFolderFilename = (isNew || allowPathEdit) && isSameKind(kind, CORE_KINDS.dashboard);
    const configuredRepoPath = isGitProvider(repository?.type) ? stripSlashes(repository?.path ?? '') : undefined;

    // A new branch only exists after the save creates it; until the selected branch is a known
    // remote ref, list folders from the configured branch instead of requesting an unborn ref
    // (which 404s).
    const selectedBranchExists = isKnownRef(branchData, selectedBranch);

    const { options: folderOptions, loading: isFoldersLoading } = useGetRepositoryFolders({
      repositoryName: showFolderFilename ? repository?.name : undefined,
      ref: selectedBranchExists ? selectedBranch : undefined,
    });

    const pathText = isSameKind(kind, CORE_KINDS.folder)
      ? t(
          'provisioned-resource-form.save-or-delete-resource-shared-fields.description-folder-path',
          'Folder path inside the repository'
        )
      : t(
          'provisioned-resource-form.save-or-delete-resource-shared-fields.description-file-path',
          'File path inside the repository (.json or .yaml)'
        );

    return (
      <>
        {/* Workflow */}
        {repository?.type && isGitProvider(repository.type) && !readOnly && (
          <>
            <Field
              // Do not disable for lockBranch: `Field` clones `disabled` onto the input, and
              // react-hook-form drops disabled fields from the submitted values, which would strip
              // the enforced template branch from `ref`. The Input below stays read-only instead.
              disabled={canOnlyPushToConfiguredBranch}
              htmlFor="provisioned-ref"
              noMargin
              label={t('provisioned-resource-form.save-or-delete-resource-shared-fields.label-branch', 'Branch')}
              description={
                canChooseLockedBranch
                  ? t(
                      'provisioned-resource-form.save-or-delete-resource-shared-fields.description-branch-enforced-choice',
                      "New branches are named by the repository's branch naming template"
                    )
                  : lockBranch
                    ? t(
                        'provisioned-resource-form.save-or-delete-resource-shared-fields.description-branch-enforced',
                        "The branch name is set by the repository's branch naming template and can't be changed"
                      )
                    : canOnlyPushToConfiguredBranch
                      ? t(
                          'provisioned-resource-form.save-or-delete-resource-shared-fields.description-branch-restricted',
                          'This repository is restricted to the configured branch only'
                        )
                      : t(
                          'provisioned-resource-form.save-or-delete-resource-shared-fields.description-branch',
                          'Select an existing branch or enter a new branch name to create a branch'
                        )
              }
              invalid={Boolean(errors.ref || (listsBranches && branchError))}
              error={
                errors.ref
                  ? errors.ref.message || <BranchValidationError />
                  : listsBranches && branchError
                    ? t('provisioning.config-form.error-fetch-branches', 'Failed to fetch branches')
                    : undefined
              }
            >
              <Controller
                name="ref"
                control={control}
                rules={{
                  validate: {
                    name: validateBranchName,
                    // The configured branch stays listed for context when pushes to it are disabled, and
                    // a typed name can still match it; the backend would reject that commit with a 403.
                    target: (value) =>
                      canPushToConfiguredBranch ||
                      value !== repository?.branch ||
                      t(
                        'provisioned-resource-form.save-or-delete-resource-shared-fields.error-configured-branch-disabled',
                        'Pushing to the configured branch is disabled for this repository'
                      ),
                  },
                  // When the branch changes, re-run path validation: a file may exist on one
                  // branch but not another, so the previous result is stale on the new ref.
                  deps: shouldValidatePath ? ['path'] : undefined,
                }}
                render={({ field: { ref, onChange, ...field } }) => (
                  <>
                    {isBranchReadOnly ? (
                      // Only one branch can be pushed to (the configured branch, or the enforced template's)
                      <Input {...field} id="provisioned-ref" readOnly />
                    ) : canChooseLockedBranch ? (
                      // An enforced template: pick the template branch or an allowed existing branch, nothing else.
                      <Combobox
                        {...field}
                        id="provisioned-ref"
                        onChange={(option) => onChange(option.value)}
                        options={branchOptions}
                        prefixIcon="code-branch"
                      />
                    ) : (
                      <Combobox
                        {...field}
                        invalid={!!errors.ref}
                        id="provisioned-ref"
                        onChange={(option) => onChange(option ? option.value : '')}
                        placeholder={t(
                          'provisioned-resource-form.save-or-delete-resource-shared-fields.placeholder-branch',
                          'Select or enter branch name'
                        )}
                        options={branchOptions}
                        // Spins until the selected repository's refs arrive, but not during a background refetch.
                        loading={branchFetching && !branchData}
                        createCustomValue
                        isClearable
                        customValueDescription={t(
                          'provisioned-resource-form.save-or-delete-resource-shared-fields.custom-value-description',
                          'Press Enter to create new branch'
                        )}
                        prefixIcon="code-branch"
                      />
                    )}
                  </>
                )}
              />
            </Field>
          </>
        )}

        {/* Path — split into folder + filename for new dashboards */}
        {!hiddenFields?.includes('path') && showFolderFilename && (
          <Controller
            name="path"
            control={control}
            rules={shouldValidatePath ? { validate: validatePath } : undefined}
            render={({ field: { ref: _ref, onChange, value } }) => {
              const { directory: dir, filename: file } = splitPath(value || '');
              return (
                <>
                  <Field
                    noMargin
                    htmlFor="folder-path"
                    label={t(
                      'provisioned-resource-form.save-or-delete-resource-shared-fields.label-repository-folder',
                      'Repository folder'
                    )}
                    description={
                      configuredRepoPath
                        ? t(
                            'provisioned-resource-form.save-or-delete-resource-shared-fields.description-folder-with-path',
                            'Folder inside the repository. Leave empty for the configured repository path ({{path}}).',
                            { path: configuredRepoPath, interpolation: { escapeValue: false } }
                          )
                        : t(
                            'provisioned-resource-form.save-or-delete-resource-shared-fields.description-folder',
                            'Folder inside the repository. Leave empty for the repository root.'
                          )
                    }
                  >
                    <Combobox
                      id="folder-path"
                      value={dir}
                      onChange={(option) => {
                        setValue('path', joinPath(option?.value ?? '', file), {
                          shouldDirty: !isNew,
                          shouldValidate: true,
                        });
                      }}
                      options={folderOptions}
                      loading={isFoldersLoading}
                      createCustomValue
                      isClearable
                      placeholder={t(
                        'provisioned-resource-form.save-or-delete-resource-shared-fields.placeholder-folder',
                        'Select or enter folder path'
                      )}
                    />
                  </Field>
                  <Field
                    noMargin
                    htmlFor="dashboard-filename"
                    label={t(
                      'provisioned-resource-form.save-or-delete-resource-shared-fields.label-filename',
                      'Filename'
                    )}
                    description={t(
                      'provisioned-resource-form.save-or-delete-resource-shared-fields.description-filename',
                      'File name for the dashboard (.json or .yaml)'
                    )}
                    invalid={!!errors.path}
                    error={errors?.path?.message}
                  >
                    <Input
                      id="dashboard-filename"
                      type="text"
                      value={file}
                      onChange={(e) => {
                        onChange(joinPath(dir, e.currentTarget.value));
                      }}
                    />
                  </Field>
                </>
              );
            }}
          />
        )}

        {/* Path — single field (read-only for existing resources, editable + validated when new) */}
        {!hiddenFields?.includes('path') && !showFolderFilename && (
          <Field
            noMargin
            label={t('provisioned-resource-form.save-or-delete-resource-shared-fields.label-path', 'Path')}
            description={t(
              'provisioned-resource-form.save-or-delete-resource-shared-fields.description-inside-repository',
              pathText
            )}
            invalid={!!errors.path}
            error={errors?.path?.message}
          >
            <Input
              id="dashboard-path"
              type="text"
              {...register('path', shouldValidatePath ? { validate: validatePath } : undefined)}
              readOnly={!isNew}
            />
          </Field>
        )}

        {/* Comment */}
        {!hiddenFields?.includes('comment') && (
          <Field
            noMargin
            label={t('provisioned-resource-form.save-or-delete-resource-shared-fields.label-comment', 'Comment')}
          >
            {lockComment ? (
              <TextArea
                id="provisioned-resource-form-comment"
                data-testid={selectors.components.ProvisionedResourceForm.commentInput}
                value={commitMessage ?? ''}
                readOnly
                disabled={readOnly}
                rows={5}
              />
            ) : (
              <TextArea
                id="provisioned-resource-form-comment"
                data-testid={selectors.components.ProvisionedResourceForm.commentInput}
                {...register('comment')}
                disabled={readOnly}
                placeholder={t(
                  'provisioned-resource-form.save-or-delete-resource-shared-fields.comment-placeholder-describe-changes-optional',
                  'Add a note to describe your changes (optional)'
                )}
                rows={5}
              />
            )}
          </Field>
        )}
      </>
    );
  }
);
ResourceEditFormSharedFields.displayName = 'ResourceEditFormSharedFields';
