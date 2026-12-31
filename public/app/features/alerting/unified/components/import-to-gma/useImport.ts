import { useCallback } from 'react';

import { isDefaultRoutingTreeName } from '@grafana/alerting';
import { type NotificationSettings } from '@grafana/alerting/convert';
import { type RulerCloudRulesConfigDTO } from 'app/types/unified-alerting-dto';

import { convertApi } from '../../api/convertToGMAApi';

import { type NotificationsSourceParams, resolveAlertmanagerConfig } from './resolveAlertmanagerConfig';

interface MigrateRulesBaseParams {
  dataSourceUID: string;
  targetFolderUID?: string;
  pauseAlertingRules: boolean;
  pauseRecordingRules: boolean;
  payload: RulerCloudRulesConfigDTO;
  targetDatasourceUID?: string;
}

type MigrateRulesParams = MigrateRulesBaseParams & { notificationSettings?: NotificationSettings | null };

export function buildRoutingParams(
  selectedRoutingTreeName: string | undefined
): Pick<MigrateRulesParams, 'notificationSettings'> {
  return {
    notificationSettings:
      !selectedRoutingTreeName || isDefaultRoutingTreeName(selectedRoutingTreeName)
        ? null
        : { type: 'NamedRoutingTree', routingTree: selectedRoutingTreeName },
  };
}

/**
 * Hook to import notification resources (contact points, policies, templates, time intervals)
 * Uses the /api/convert/api/v1/alerts endpoint via RTK Query
 */
export function useImportNotifications() {
  const [convertAlertmanagerConfig] = convertApi.usePostAlertmanagerConfigMutation();

  return useCallback(
    async (params: NotificationsSourceParams) => {
      const payload = await resolveAlertmanagerConfig(params);

      return await convertAlertmanagerConfig({
        payload,
        identifier: params.configIdentifier,
        forceReplace: true,
        promote: params.promote,
        source: 'wizard',
      }).unwrap();
    },
    [convertAlertmanagerConfig]
  );
}

/**
 * Hook to import alert rules and recording rules
 * Uses the convert API client from @grafana/alerting/convert
 */
export function useImportRules() {
  const [convert] = convertApi.usePostRuleGroupsMutation();

  return useCallback(
    async (params: MigrateRulesParams) => {
      const {
        dataSourceUID,
        targetFolderUID,
        pauseAlertingRules,
        pauseRecordingRules,
        payload,
        targetDatasourceUID,
        notificationSettings,
      } = params;

      await convert({
        payload,
        datasourceUid: dataSourceUID,
        folderUid: targetFolderUID,
        recordingRulesPaused: pauseRecordingRules,
        alertRulesPaused: pauseAlertingRules,
        targetDatasourceUid: targetDatasourceUID,
        notificationSettings,
        // Imported rules stay editable in the UI.
        disableProvenance: true,
        source: 'wizard',
      }).unwrap();
    },
    [convert]
  );
}
