import { useCallback } from 'react';

import { t, Trans } from '@grafana/i18n';
import { reportInteraction } from '@grafana/runtime';
import { Button, Dropdown, Icon, Menu, Stack } from '@grafana/ui';
import {
  type Repository,
  useDeleteRepositoryMutation,
  useReplaceRepositoryMutation,
} from 'app/api/clients/provisioning/v0alpha1';
import { appEvents } from 'app/core/app_events';
import { ShowConfirmModalEvent } from 'app/types/events';

// The cleanup finalizer removes the provider-side webhook on delete. keep-resources
// keeps it (the webhook is still removed) but swaps the resource finalizer so
// resources are released instead of removed.
const CLEANUP_FINALIZER = 'cleanup';

type DeleteAction = 'remove-resources' | 'keep-resources';

interface Props {
  name: string;
  repository: Repository;
  /** Runs once the repository is gone. The caller owns the navigation so it can drop
   * its own state first. */
  onDeleted?: () => void;
}

export function DeleteRepositoryButton({ name, repository, onDeleted }: Props) {
  const [deleteRepository, deleteRequest] = useDeleteRepositoryMutation();
  const [replaceRepository, replaceRequest] = useReplaceRepositoryMutation();

  const performDelete = useCallback(
    async (deleteAction: DeleteAction) => {
      const keepResources = deleteAction === 'keep-resources';

      // keep-resources swaps remove-orphan for release-orphan; remove-resources
      // leaves the repository's finalizers as they are. If a delete then wedges
      // (e.g. dead credentials block webhook cleanup) the backend surfaces it as
      // status.deleteError and the Overview banner offers "Delete anyway".
      let finalizers: string[] | undefined;
      if (keepResources) {
        finalizers = [CLEANUP_FINALIZER, 'release-orphan-resources'];
      }

      if (finalizers && repository) {
        try {
          // unwrap so a rejected PUT throws: RTK Query triggers resolve to an
          // action even on error. If we don't stop here, deletion proceeds with
          // the wrong finalizer set.
          await replaceRepository({
            name,
            repository: { ...repository, metadata: { ...repository.metadata, finalizers } },
          }).unwrap();
        } catch {
          return;
        }
      }

      reportInteraction('grafana_provisioning_repository_deleted', {
        repositoryName: name,
        repositoryType: repository?.spec?.type ?? 'unknown',
        deleteAction,
        forceDelete: false,
        target: repository?.spec?.sync?.target ?? 'unknown',
        workflows: repository?.spec?.workflows ?? [],
      });

      try {
        // unwrap for the same reason as the PUT above: a failed delete must not look
        // like a success to the caller, which is about to drop the page.
        await deleteRepository({ name }).unwrap();
      } catch {
        return;
      }

      onDeleted?.();
    },
    [deleteRepository, replaceRepository, name, repository, onDeleted]
  );

  const showDeleteWithResourcesModal = useCallback(() => {
    appEvents.publish(
      new ShowConfirmModalEvent({
        title: t(
          'provisioning.delete-repository-button.title-delete-repository-and-resources',
          'Delete repository configuration and resources'
        ),
        text: t(
          'provisioning.delete-repository-button.confirm-delete-with-resources',
          'Are you sure you want to delete the repository configuration and all its resources?'
        ),
        yesText: t('provisioning.delete-repository-button.button-delete', 'Delete'),
        noText: t('provisioning.delete-repository-button.button-cancel', 'Cancel'),
        yesButtonVariant: 'destructive',
        onConfirm: () => performDelete('remove-resources'),
      })
    );
  }, [performDelete]);

  const showDeleteKeepResourcesModal = useCallback(() => {
    appEvents.publish(
      new ShowConfirmModalEvent({
        title: t(
          'provisioning.delete-repository-button.title-delete-repository-only',
          'Delete repository configuration only'
        ),
        text: t(
          'provisioning.delete-repository-button.confirm-delete-keep-resources',
          'Are you sure you want to delete the repository configuration but keep its resources?'
        ),
        yesText: t('provisioning.delete-repository-button.button-delete', 'Delete'),
        noText: t('provisioning.delete-repository-button.button-cancel', 'Cancel'),
        yesButtonVariant: 'destructive',
        onConfirm: () => performDelete('keep-resources'),
      })
    );
  }, [performDelete]);

  const isLoading = deleteRequest.isLoading || replaceRequest.isLoading;

  return (
    <Dropdown
      overlay={
        <Menu>
          <Menu.Item
            label={t(
              'provisioning.delete-repository-button.delete-and-remove-resources',
              'Delete and remove resources (default)'
            )}
            onClick={showDeleteWithResourcesModal}
          />
          <Menu.Item
            label={t('provisioning.delete-repository-button.delete-and-keep-resources', 'Delete and keep resources')}
            onClick={showDeleteKeepResourcesModal}
          />
        </Menu>
      }
    >
      <Button variant="destructive" disabled={isLoading}>
        <Stack alignItems="center">
          <Trans i18nKey="provisioning.delete-repository-button.delete">Delete</Trans>
          <Icon name={'angle-down'} />
        </Stack>
      </Button>
    </Dropdown>
  );
}
