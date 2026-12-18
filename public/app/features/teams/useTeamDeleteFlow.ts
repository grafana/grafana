import { useCallback, useEffect, useRef } from 'react';

import { t } from '@grafana/i18n';
import { reportInteraction } from '@grafana/runtime';
import { useLazySearchDashboardsAndFoldersQuery } from 'app/api/clients/dashboard/v0alpha1';
import { appEvents } from 'app/core/app_events';
import { useAppNotification } from 'app/core/copy/appNotification';
import { ShowModalReactEvent } from 'app/types/events';

import { TeamDeleteModal } from './TeamDeleteModal';
import { useDeleteTeam } from './hooks';

interface Options {
  source: 'list' | 'details';
  onDeleted?: () => void;
}

/**
 * Checks whether the team owns folders, then opens the delete confirmation modal.
 * Teams that own folders cannot be deleted, so the modal blocks confirmation in that case.
 */
export function useTeamDeleteFlow({ source, onDeleted }: Options) {
  const [deleteTeam] = useDeleteTeam();
  const [triggerFoldersQuery] = useLazySearchDashboardsAndFoldersQuery();
  const notifyApp = useAppNotification();
  const foldersQueryRef = useRef<ReturnType<typeof triggerFoldersQuery> | null>(null);

  useEffect(() => {
    return () => {
      foldersQueryRef.current?.abort();
    };
  }, []);

  return useCallback(
    async (team: { uid: string; name: string }) => {
      foldersQueryRef.current = triggerFoldersQuery({
        type: 'folder',
        ownerReference: [`iam.grafana.app/Team/${team.uid}`],
        limit: 1,
      });

      const { data: foldersData, isError, error } = await foldersQueryRef.current;

      const isAbortError = error && typeof error === 'object' && 'name' in error && error.name === 'AbortError';
      if (isAbortError) {
        return;
      }

      if (isError) {
        notifyApp.error(
          t('teams.team-list.failed-to-check-folders', 'Failed to check if the team owns folders. Please try again.')
        );
        console.error(error);
        return;
      }

      const ownedFolder = Boolean(foldersData?.hits?.length);

      reportInteraction('grafana_teams_list_delete_button_clicked', { ownedFolder, source });
      appEvents.publish(
        new ShowModalReactEvent({
          component: TeamDeleteModal,
          props: {
            onConfirm: async () => {
              reportInteraction('grafana_teams_list_delete_modal_confirm_clicked', { source });
              await deleteTeam({ uid: team.uid }).unwrap();
              onDeleted?.();
            },
            teamName: team.name,
            ownedFolder,
          },
        })
      );
    },
    [deleteTeam, triggerFoldersQuery, notifyApp, source, onDeleted]
  );
}
