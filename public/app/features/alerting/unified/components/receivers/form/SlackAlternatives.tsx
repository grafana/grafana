import { Trans } from '@grafana/i18n';
import { Box, Text, TextLink } from '@grafana/ui';

import { usePluginBridge } from '../../../hooks/usePluginBridge';
import { SupportedPlugin } from '../../../types/pluginBridges';
import { createBridgeURL } from '../../PluginBridge';

const IRM_SLACK_URL = createBridgeURL(SupportedPlugin.Irm, '/integrations/apps/grate.irm.slack');
const ASSISTANT_SLACK_URL = createBridgeURL(SupportedPlugin.Assistant, '/settings/external-connections/slack');

/**
 * IRM and the Grafana Assistant connect to Slack too, each with its own Slack app, and none of the
 * three setups named the others. Says which one does what, in the same "Need something else?" line their
 * pages use, naming only the apps the stack has.
 */
export function SlackAlternatives() {
  const { installed: hasIrm } = usePluginBridge(SupportedPlugin.Irm);
  const { installed: hasAssistant } = usePluginBridge(SupportedPlugin.Assistant);

  if (!hasIrm && !hasAssistant) {
    return null;
  }

  return (
    <Box marginBottom={2}>
      <Text element="p" color="secondary">
        {hasIrm && hasAssistant && (
          <Trans i18nKey="alerting.slack-alternatives.irm-and-assistant">
            Need something else? The <TextLink href={IRM_SLACK_URL}>IRM app for Slack</TextLink> sends on-call
            notifications and runs incidents in Slack, and the{' '}
            <TextLink href={ASSISTANT_SLACK_URL}>Assistant&apos;s Slack app</TextLink> lets your team ask Grafana
            Assistant from Slack.
          </Trans>
        )}
        {hasIrm && !hasAssistant && (
          <Trans i18nKey="alerting.slack-alternatives.irm">
            Need something else? The <TextLink href={IRM_SLACK_URL}>IRM app for Slack</TextLink> sends on-call
            notifications and runs incidents in Slack.
          </Trans>
        )}
        {!hasIrm && hasAssistant && (
          <Trans i18nKey="alerting.slack-alternatives.assistant">
            Need something else? The <TextLink href={ASSISTANT_SLACK_URL}>Assistant&apos;s Slack app</TextLink> lets
            your team ask Grafana Assistant from Slack.
          </Trans>
        )}
      </Text>
    </Box>
  );
}
