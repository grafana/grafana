import { type ReactNode, useState } from 'react';

import { Trans, t } from '@grafana/i18n';
import { Alert, Button, Text } from '@grafana/ui';
import { type AlertmanagerConfig } from 'app/plugins/datasource/alertmanager/types';

import { PromoteConfirmModal } from './PromoteConfirmModal';
import { ResourceAccordion } from './ResourceAccordion';
import { RevertConfirmModal } from './RevertConfirmModal';
import { StagedCard, StagedConfigBadge } from './StagedCard';
import { type StagedExtraConfig } from './stagedConfig';
import { useStagedConfigSections } from './useStagedConfigSections';

interface Props {
  stagedConfig: StagedExtraConfig;
  /** Whether the current user can merge the staged configuration into the live one. */
  canPromote: boolean;
  /** Whether the current user can discard the staged configuration. */
  canRevert: boolean;
  /** Written by the external Alertmanager sync, so reverting it would only be undone by the next tick. */
  isSyncManaged?: boolean;
  /**
   * The live Grafana Alertmanager config the staged one is merged against. Needed to work out which staged
   * resources the backend renames on a name collision, so their View links address the staged copy.
   */
  liveConfig?: AlertmanagerConfig;
  /** Replaces the identifier heading, for example with the datasource auto-sync mirrors from. */
  title?: ReactNode;
  /** Replaces the staged/synced badge, for example with the auto-sync status. */
  badge?: ReactNode;
  /** Shown before the promote button, for example to disable auto-sync. */
  extraActions?: ReactNode;
  /** Shown under the header, for example what is wrong with the sync. */
  notices?: ReactNode;
}

export function StagedConfiguration({
  stagedConfig,
  canPromote,
  canRevert,
  isSyncManaged,
  liveConfig,
  title,
  badge,
  extraActions,
  notices,
}: Props) {
  const [openModal, setOpenModal] = useState<'promote' | 'revert' | null>(null);
  const noPermissionTooltip = t(
    'alerting.settings.import.no-write-permission',
    "You don't have permission to modify the imported configuration."
  );
  const sections = useStagedConfigSections(stagedConfig, liveConfig);

  if (!sections) {
    return (
      <Alert
        severity="error"
        title={t('alerting.settings.import.parse-error-title', "Couldn't read the staged configuration")}
      >
        <Trans i18nKey="alerting.settings.import.parse-error-body">
          The imported Alertmanager configuration could not be parsed.
        </Trans>
      </Alert>
    );
  }

  return (
    <StagedCard
      title={
        title ?? (
          <Text element="h3" variant="h5">
            {stagedConfig.identifier}
          </Text>
        )
      }
      badge={badge ?? <StagedConfigBadge isSyncManaged={isSyncManaged} />}
      actions={
        <>
          {extraActions}
          {!isSyncManaged && (
            <Button
              variant="secondary"
              disabled={!canRevert}
              tooltip={canRevert ? undefined : noPermissionTooltip}
              onClick={() => setOpenModal('revert')}
            >
              <Trans i18nKey="alerting.settings.import.revert-button">Revert</Trans>
            </Button>
          )}
          <Button
            variant="primary"
            disabled={!canPromote}
            tooltip={canPromote ? undefined : noPermissionTooltip}
            onClick={() => setOpenModal('promote')}
          >
            <Trans i18nKey="alerting.settings.import.promote-button">Promote</Trans>
          </Button>
        </>
      }
    >
      {notices}

      {isSyncManaged && (
        <Text variant="bodySmall" color="secondary">
          <Trans i18nKey="alerting.settings.import.sync-managed-description">
            This configuration is kept up to date by auto-sync, so it can&apos;t be reverted — disable auto-sync to
            remove it. Promoting it merges these resources into your live config and stops the sync.
          </Trans>
        </Text>
      )}

      <ResourceAccordion sections={sections} />

      {openModal === 'promote' && (
        <PromoteConfirmModal
          stagedConfig={stagedConfig}
          isSyncManaged={isSyncManaged}
          onDismiss={() => setOpenModal(null)}
        />
      )}
      {openModal === 'revert' && (
        <RevertConfirmModal stagedConfig={stagedConfig} onDismiss={() => setOpenModal(null)} />
      )}
    </StagedCard>
  );
}
