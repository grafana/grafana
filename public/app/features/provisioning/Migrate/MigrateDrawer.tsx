import { css } from '@emotion/css';
import { useCallback, useMemo, useRef, useState } from 'react';

import { type GrafanaTheme2, type SelectableValue } from '@grafana/data';
import { t, Trans } from '@grafana/i18n';
import {
  Alert,
  Button,
  Card,
  Checkbox,
  ConfirmModal,
  Drawer,
  Field,
  IconButton,
  Input,
  Select,
  Stack,
  Text,
  Toggletip,
  useStyles2,
} from '@grafana/ui';
import { type ProvisioningResourceRef as ResourceRef, type Repository } from 'app/api/clients/provisioning/v0alpha1';

import { JobStatus } from '../Job/JobStatus';
import { BranchValidationError } from '../Shared/BranchValidationError';
import { GitSyncLimitationsAlert } from '../Shared/GitSyncLimitationsAlert';
import { ProvisioningAlert } from '../Shared/ProvisioningAlert';
import { useSyncJob } from '../Wizard/hooks/useSyncJob';
import { type StepStatusInfo } from '../Wizard/types';
import { generateNewBranchName } from '../components/utils/newBranchName';
import { getRemoteConfig, validateBranchName } from '../utils/git';

// The write workflow the migration uses: commit directly to the configured
// branch, or open a pull request against a new branch.
type MigrateWorkflow = 'write' | 'branch';

// Resolve the write-workflow-relevant bits of a repository in one place, so the
// per-repo state reset (on selection change) and the initial mount state share
// the same derivation without adjusting state during render.
function getRepoWorkflowState(repo?: Repository) {
  const workflows = repo?.spec?.workflows ?? [];
  const supportsWrite = workflows.includes('write');
  const supportsBranch = workflows.includes('branch');
  // Reuse the shared, type-driven provider lookup so the configured branch can't
  // drift from the rest of the app when several provider blocks are present.
  const remote = getRemoteConfig(repo?.spec);
  return {
    supportsWrite,
    supportsBranch,
    // A branch-only repo can't commit to its configured branch, so opening a
    // pull request is the only option.
    branchRequired: supportsBranch && !supportsWrite,
    syncTarget: repo?.spec?.sync?.target,
    configuredBranch: remote?.branch ?? '',
  };
}

interface MigrateDrawerProps {
  repos: Repository[];
  onDismiss: () => void;
  /** Called once the migration job finishes successfully, so callers can refresh derived state. */
  onMigrated?: () => void;
  /**
   * Whether to scope the migration to `resources` (selective) or migrate every
   * unmanaged resource ("migrate everything"). Tracked explicitly rather than
   * inferred from `resources.length`, so a selection that happens to resolve to
   * no dashboard refs is never silently treated as a migrate-everything.
   */
  selective: boolean;
  /**
   * Refs to migrate in selective mode. A folder ref stands for the folder, its subfolders and the
   * resources in them. The folders that contain the other refs come along.
   */
  resources?: ResourceRef[];
  /** The folders picked and the resources they cover, used for the selective-mode summary copy. */
  selection?: { folders: number; resources: number };
}

/**
 * Drawer for running a migration, mirroring how other provisioning jobs run in
 * a drawer. The user selects the target repository here, confirms, and then the
 * migration job's progress and result are shown in the same drawer via the
 * shared JobStatus view.
 *
 * Two modes: "migrate everything" (no `resources`) exports every unmanaged
 * dashboard and folder; selective (with `resources`) exports only the picked
 * folders and the resources outside folders.
 */
export function MigrateDrawer({ repos, onDismiss, onMigrated, selective, resources, selection }: MigrateDrawerProps) {
  const styles = useStyles2(getStyles);
  const isSelective = selective;
  // In selective mode there must be at least one dashboard ref to send.
  // Otherwise `startJob(true, { resources: [] })` collapses to migrate-everything
  // server-side, which would contradict the user's selection — so guard against
  // it here in the drawer too, not just in the caller.
  const hasResourcesToMigrate = !isSelective || (resources?.length ?? 0) > 0;

  // A migration needs somewhere to land. The `write` workflow lets it commit
  // directly to the configured branch; the `branch` workflow lets it open a
  // pull request against another branch. A repository with neither (read-only)
  // can't run a migration, so it stays in the list but is disabled — the note
  // below explains how to enable it.
  const repoOptions = useMemo<Array<SelectableValue<string>>>(
    () =>
      repos
        .filter((repo) => Boolean(repo.metadata?.name))
        .map((repo) => {
          const workflows = repo.spec?.workflows ?? [];
          return {
            label: repo.spec?.title || repo.metadata?.name || '',
            value: repo.metadata?.name ?? '',
            description: repo.spec?.type,
            isDisabled: !workflows.includes('write') && !workflows.includes('branch'),
          };
        }),
    [repos]
  );

  const hasBlockedRepos = repoOptions.some((option) => option.isDisabled);

  // Only pre-select a repository when exactly one is usable. With several
  // options available we leave the choice to the user rather than guessing, and
  // we never pre-select a disabled (un-pushable) repository.
  const initialSelectedRepo = useMemo(() => {
    const selectable = repoOptions.filter((option) => !option.isDisabled);
    return selectable.length === 1 ? selectable[0].value : undefined;
  }, [repoOptions]);
  const [selectedRepo, setSelectedRepo] = useState<string | undefined>(initialSelectedRepo);
  const { job, startJob, isLoading } = useSyncJob({ repoName: selectedRepo ?? '' });
  const migratedRef = useRef(false);
  // Track the job's reported status so the drawer can surface errors/warnings.
  // Unlike the wizard, the drawer has no step-status chrome to render them, so
  // it renders the alert itself from the latest status reported by JobStatus.
  const [stepStatusInfo, setStepStatusInfo] = useState<StepStatusInfo>({ status: 'idle' });

  const selectedRepoObj = repos.find((repo) => repo.metadata?.name === selectedRepo);
  const { supportsWrite, supportsBranch, syncTarget, configuredBranch } = getRepoWorkflowState(selectedRepoObj);

  // Generating new folder UIDs never applies to an instance sync: it takes over
  // the whole instance and must preserve the existing folder UIDs. The control is
  // hidden and the submitted value forced off for that target. It also waits for a
  // repository, because picking one resets the choice.
  const folderIDsApplicable = Boolean(selectedRepo) && syncTarget !== 'instance';

  // The write workflow the user picked: commit directly to the configured branch
  // or open a pull request. These are mutually exclusive, and the target branch
  // is only relevant (and editable) for the pull-request workflow. Seeded from
  // the initially-selected repo; reset by the event handlers below.
  const [workflow, setWorkflow] = useState<MigrateWorkflow>(() =>
    getRepoWorkflowState(repos.find((repo) => repo.metadata?.name === initialSelectedRepo)).branchRequired
      ? 'branch'
      : 'write'
  );
  // Keep the migrated resources on the instance instead of deleting them.
  const [skipResourceDeletion, setSkipResourceDeletion] = useState(false);
  // Generate fresh folder UIDs on export. Off by default, so the folders keep
  // their UIDs, URLs and permissions. The user can turn it on, and must confirm
  // when turning it off again.
  const [generateNewFolderIDs, setGenerateNewFolderIDs] = useState(false);
  const [confirmDisableFolderIDs, setConfirmDisableFolderIDs] = useState(false);

  // The generated name is only a default; the user can edit it. Seeded on mount
  // for a branch-only repo, and re-seeded from the event handlers (not during
  // render) when the repo or workflow changes.
  const [branchRef, setBranchRef] = useState(() => {
    const initial = getRepoWorkflowState(repos.find((repo) => repo.metadata?.name === initialSelectedRepo));
    return initial.branchRequired && initialSelectedRepo ? generateNewBranchName(`migrate-${initialSelectedRepo}`) : '';
  });

  const isBranchWorkflow = supportsBranch && workflow === 'branch';

  // Reset the per-repo choices when the user selects a different repository, so a
  // choice made for one repo doesn't carry into another.
  const handleRepoChange = useCallback(
    (repoName?: string) => {
      const next = getRepoWorkflowState(repos.find((repo) => repo.metadata?.name === repoName));
      setSelectedRepo(repoName);
      setWorkflow(next.branchRequired ? 'branch' : 'write');
      setSkipResourceDeletion(false);
      setGenerateNewFolderIDs(false);
      setConfirmDisableFolderIDs(false);
      setBranchRef(next.branchRequired && repoName ? generateNewBranchName(`migrate-${repoName}`) : '');
    },
    [repos]
  );

  // Switching to the pull-request workflow seeds a branch name the first time.
  const selectBranchWorkflow = useCallback(() => {
    setWorkflow('branch');
    setBranchRef((current) => current || (selectedRepo ? generateNewBranchName(`migrate-${selectedRepo}`) : ''));
  }, [selectedRepo]);

  // The retain-resources override is only exposed in the pull-request workflow.
  // Restore its default when switching to a direct commit so a choice made in
  // the PR workflow doesn't silently ride along with the write (which would
  // otherwise still submit the stale value).
  const selectWriteWorkflow = useCallback(() => {
    setWorkflow('write');
    setSkipResourceDeletion(false);
  }, []);

  const trimmedBranch = branchRef.trim();

  // In the pull-request workflow the branch must be a valid git ref and must
  // differ from the configured branch: a PR against the configured branch is
  // meaningless, and the backend would silently fall back to a direct write
  // (and never return a pull-request URL).
  const branchIsConfigured = isBranchWorkflow && configuredBranch !== '' && trimmedBranch === configuredBranch;
  const branchNameValid = !isBranchWorkflow || (Boolean(validateBranchName(trimmedBranch)) && !branchIsConfigured);

  const canMigrate = Boolean(selectedRepo) && hasResourcesToMigrate && branchNameValid;

  const startMigration = useCallback(async () => {
    if (!canMigrate) {
      return;
    }
    await startJob(true, {
      syncTarget,
      generateNewFolderIDs: folderIDsApplicable ? generateNewFolderIDs : false,
      ...(isBranchWorkflow && trimmedBranch ? { branch: trimmedBranch } : {}),
      ...(isSelective ? { resources } : {}),
      ...(isBranchWorkflow && skipResourceDeletion ? { skipResourceDeletion: true } : {}),
    });
  }, [
    canMigrate,
    startJob,
    syncTarget,
    folderIDsApplicable,
    generateNewFolderIDs,
    isBranchWorkflow,
    trimmedBranch,
    isSelective,
    resources,
    skipResourceDeletion,
  ]);

  // Start a fresh job and let it replace the current one once created. We avoid
  // clearing `job` first so the drawer doesn't flash back to the setup form.
  const retryMigration = useCallback(() => {
    migratedRef.current = false;
    setStepStatusInfo({ status: 'idle' });
    void startMigration();
  }, [startMigration]);

  // JobStatus reports status changes as it polls. Keep the latest status so the
  // drawer can render error/warning alerts, and notify the caller once the
  // migration succeeds so it can refresh resource stats (the job invalidates
  // them server-side, but we trigger an explicit refetch to be safe).
  // Memoized so its identity is stable — JobContent re-runs its status effect
  // whenever this callback changes, so an unstable one would loop.
  const handleStatusChange = useCallback(
    (info: StepStatusInfo) => {
      setStepStatusInfo(info);
      if (info.status === 'success' && !migratedRef.current) {
        migratedRef.current = true;
        onMigrated?.();
      }
    },
    [onMigrated]
  );

  const title = t('provisioning.migrate.drawer-title', 'Migrate to GitOps');

  // Once the job is submitted, show only the job status view.
  if (job) {
    return (
      <Drawer title={title} onClose={onDismiss}>
        <Stack direction="column" gap={2}>
          {stepStatusInfo.status === 'error' && (
            <ProvisioningAlert error={stepStatusInfo.error} action={stepStatusInfo.action} />
          )}
          {'warning' in stepStatusInfo && stepStatusInfo.warning && (
            <ProvisioningAlert
              warning={stepStatusInfo.warning}
              action={stepStatusInfo.status === 'warning' ? stepStatusInfo.action : undefined}
            />
          )}
          <JobStatus watch={job} jobType="sync" onStatusChange={handleStatusChange} onRetry={retryMigration} />
        </Stack>
      </Drawer>
    );
  }

  return (
    <Drawer title={title} onClose={onDismiss}>
      <Stack direction="column" gap={2}>
        {isSelective ? (
          <Text color="secondary">
            {t('provisioning.migrate.drawer-description-selective', '', {
              count: selection?.resources ?? resources?.length ?? 0,
              defaultValue_one:
                '{{count}} selected resource (and the folder that contains it) will be migrated into the selected repository. This is a one-time operation.',
              defaultValue_other:
                '{{count}} selected resources (and the folders that contain them) will be migrated into the selected repository. This is a one-time operation.',
            })}
          </Text>
        ) : (
          <Text color="secondary">
            <Trans i18nKey="provisioning.migrate.drawer-description">
              All resources not yet managed by Git will be migrated into the selected repository. This is a one-time
              operation.
            </Trans>
          </Text>
        )}

        <Field
          noMargin
          label={t('provisioning.migrate.repo-label', 'Target repository')}
          description={t(
            'provisioning.migrate.repo-description',
            'The repository your resources will be migrated into.'
          )}
        >
          <Stack direction="row" gap={1} alignItems="center" wrap="wrap">
            {repoOptions.length > 0 && (
              <Select
                inputId="migrate-target-repository"
                width={40}
                options={repoOptions}
                value={selectedRepo ?? null}
                placeholder={t('provisioning.migrate.repo-placeholder', 'Select a repository')}
                onChange={(option) => {
                  handleRepoChange(option.value);
                }}
              />
            )}
          </Stack>
        </Field>

        {selectedRepo && (supportsWrite || supportsBranch) && (
          <Field noMargin label={t('provisioning.migrate.workflow-label', 'How should changes be applied?')}>
            <Stack direction="column" gap={1}>
              {supportsWrite && (
                <Card className={styles.card} noMargin isSelected={workflow === 'write'} onClick={selectWriteWorkflow}>
                  <Card.Heading>
                    <Trans i18nKey="provisioning.migrate.workflow-write-title">Commit to the configured branch</Trans>
                  </Card.Heading>
                  <Card.Description>
                    <Trans i18nKey="provisioning.migrate.workflow-write-description">
                      Write the migrated resources directly to the repository’s configured branch.
                    </Trans>
                  </Card.Description>
                </Card>
              )}
              {supportsBranch && (
                <Card
                  className={styles.card}
                  noMargin
                  isSelected={workflow === 'branch'}
                  onClick={selectBranchWorkflow}
                >
                  <Card.Heading>
                    <Trans i18nKey="provisioning.migrate.workflow-branch-title">Open a pull request</Trans>
                  </Card.Heading>
                  <Card.Description>
                    <Trans i18nKey="provisioning.migrate.workflow-branch-description">
                      Write the migrated resources to a new branch and open a pull request for review.
                    </Trans>
                  </Card.Description>
                </Card>
              )}
            </Stack>
          </Field>
        )}

        {isBranchWorkflow && (
          <Field
            noMargin
            label={t('provisioning.migrate.branch-label', 'Target branch')}
            description={t(
              'provisioning.migrate.branch-description-generated',
              'Grafana creates this branch and opens the pull request for you. Edit the name to use a different branch.'
            )}
            invalid={!branchNameValid}
            error={
              !branchNameValid ? (
                branchIsConfigured ? (
                  t(
                    'provisioning.migrate.branch-must-differ',
                    'Choose a branch other than the configured branch ({{branch}})',
                    { branch: configuredBranch }
                  )
                ) : (
                  <BranchValidationError />
                )
              ) : undefined
            }
          >
            <Input
              id="migrate-target-branch"
              width={40}
              value={branchRef}
              onChange={(e) => setBranchRef(e.currentTarget.value)}
            />
          </Field>
        )}

        {isBranchWorkflow && (
          <>
            <Field noMargin>
              <Checkbox
                label={t('provisioning.migrate.retain-resources-label', 'Keep existing resources during review')}
                description={t(
                  'provisioning.migrate.retain-resources-description',
                  'Keep the migrated resources on this instance while the pull request is open, so they stay live until the branch is merged. These resources must be manually deleted before the pull request is merged or else there will be errors during sync due to conflicting resources.'
                )}
                value={skipResourceDeletion}
                onChange={(e) => setSkipResourceDeletion(e.currentTarget.checked)}
              />
            </Field>

            {skipResourceDeletion && (
              <Alert
                severity="warning"
                title={t(
                  'provisioning.migrate.retain-resources-warning-title',
                  'Delete these resources before merging'
                )}
              >
                <Trans i18nKey="provisioning.migrate.retain-resources-warning-body">
                  You must delete the migrated resources yourself before merging the pull request. If they still exist
                  when the branch merges, they will conflict with the incoming managed resources and will not be
                  reconciled.
                </Trans>
              </Alert>
            )}
          </>
        )}

        {folderIDsApplicable && (
          <>
            <Field noMargin>
              <Stack direction="row" alignItems="flex-start" gap={1}>
                <Checkbox
                  label={t('provisioning.migrate.generate-folder-ids-label', 'Generate new folder IDs')}
                  description={t(
                    'provisioning.migrate.generate-folder-ids-description',
                    'Create the migrated folders anew instead of taking over the existing folders.'
                  )}
                  value={generateNewFolderIDs}
                  onChange={(e) => {
                    if (e.currentTarget.checked) {
                      setGenerateNewFolderIDs(true);
                    } else {
                      // Turning this off takes over existing folders — confirm first.
                      setConfirmDisableFolderIDs(true);
                    }
                  }}
                />
                <Toggletip
                  content={t(
                    'provisioning.migrate.generate-folder-ids-info',
                    'If this is enabled, permissions and the URLs for the folder will change.'
                  )}
                >
                  <IconButton
                    name="info-circle"
                    size="sm"
                    aria-label={t(
                      'provisioning.migrate.generate-folder-ids-info-label',
                      'More information about generating new folder IDs'
                    )}
                  />
                </Toggletip>
              </Stack>
            </Field>

            {!generateNewFolderIDs && (
              <Alert
                severity="info"
                title={t(
                  'provisioning.migrate.generate-folder-ids-warning-title',
                  'Existing folders will be taken over'
                )}
              >
                <Trans i18nKey="provisioning.migrate.generate-folder-ids-info-body">
                  Keeping the existing folder IDs retains folder permissions and existing links. However, if there are
                  resources that are not supported by GitSync and are in these folders, the resources will be orphaned.
                </Trans>
              </Alert>
            )}
          </>
        )}

        {hasBlockedRepos && (
          <Alert
            severity="info"
            title={t('provisioning.migrate.repo-no-push-title', 'Some repositories can’t be used for migration')}
          >
            <Trans i18nKey="provisioning.migrate.repo-no-push-body">
              Migration needs to write to the repository, either directly to its configured branch or through a pull
              request. Read-only repositories are disabled above. To migrate into one, enable the write or branch
              workflow in the repository’s settings — you may also need to allow pushes in your Git provider.
            </Trans>
          </Alert>
        )}

        <GitSyncLimitationsAlert syncTarget={syncTarget} />

        <Stack direction="row" gap={2}>
          <Button
            variant="primary"
            disabled={isLoading || !canMigrate}
            onClick={startMigration}
            tooltip={
              !selectedRepo
                ? t('provisioning.migrate.migrate-button-disabled-tooltip', 'Select a target repository first')
                : !hasResourcesToMigrate
                  ? t('provisioning.migrate.migrate-button-empty-tooltip', 'Select at least one resource to migrate')
                  : branchIsConfigured
                    ? t(
                        'provisioning.migrate.migrate-button-configured-branch-tooltip',
                        'Choose a target branch other than the configured branch'
                      )
                    : !branchNameValid
                      ? t(
                          'provisioning.migrate.migrate-button-invalid-branch-tooltip',
                          'Enter a valid target branch name'
                        )
                      : undefined
            }
          >
            {isSelective ? (
              <Trans i18nKey="provisioning.migrate.migrate-button-selected">Migrate selected</Trans>
            ) : (
              <Trans i18nKey="provisioning.migrate.migrate-button">Migrate everything</Trans>
            )}
          </Button>
          <Button variant="secondary" fill="outline" onClick={onDismiss}>
            <Trans i18nKey="provisioning.migrate.drawer-cancel">Cancel</Trans>
          </Button>
        </Stack>

        <ConfirmModal
          isOpen={confirmDisableFolderIDs}
          title={t('provisioning.migrate.generate-folder-ids-confirm-title', 'Keep existing folder IDs?')}
          body={t(
            'provisioning.migrate.generate-folder-ids-confirm-body',
            'The existing folders will be taken over instead of created anew, which can leave their alerts and library panels orphaned. Are you sure?'
          )}
          confirmText={t('provisioning.migrate.generate-folder-ids-confirm-button', 'Keep existing IDs')}
          onConfirm={() => {
            setGenerateNewFolderIDs(false);
            setConfirmDisableFolderIDs(false);
          }}
          onDismiss={() => setConfirmDisableFolderIDs(false)}
        />
      </Stack>
    </Drawer>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  card: css({
    background: theme.colors.background.secondary,

    '&:hover': {
      background: theme.colors.emphasize(theme.colors.background.secondary, 0.03),
    },
  }),
});
