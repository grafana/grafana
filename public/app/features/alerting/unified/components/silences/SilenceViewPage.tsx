import { t } from '@grafana/i18n';
import { isFetchError } from '@grafana/runtime';
import { Alert, LoadingPlaceholder, Stack, Text } from '@grafana/ui';
import { EntityNotFound } from 'app/core/components/PageNotFound/EntityNotFound';
import { SilenceState } from 'app/plugins/datasource/alertmanager/types';

import { alertSilencesApi } from '../../api/alertSilencesApi';
import { isSupported } from '../../hooks/abilities/abilityUtils';
import { useSilenceAbility } from '../../hooks/abilities/alertmanager/useSilenceAbility';
import { SilenceAction } from '../../hooks/abilities/types';
import { useSilenceViewData } from '../../hooks/useSilenceViewData';
import { stringifyErrorLike } from '../../utils/misc';
import { withPageErrorBoundary } from '../../withPageErrorBoundary';
import { AlertmanagerPageWrapper } from '../AlertingPageWrapper';

import { SilenceStateTag } from './SilenceStateTag';
import { SilenceViewContent } from './SilenceViewContent';

function Title({ title }: { title: string }) {
  const { silence } = useSilenceViewData();
  const silenceState = silence?.status.state;

  return (
    <Stack direction="row" gap={1} alignItems="center">
      <Text variant="h1">{title}</Text>
      {silenceState && <SilenceStateTag state={silenceState} />}
    </Stack>
  );
}

function SilenceView() {
  const { datasourceUid, isGrafanaAlertmanager, silence, silencedAlerts, isLoading, error } = useSilenceViewData();
  const updateAbility = useSilenceAbility({ action: SilenceAction.Update });
  const [expireSilence, { isLoading: isExpiring }] = alertSilencesApi.endpoints.expireSilence.useMutation();
  const isNotFound = isFetchError(error) && error.status === 404;

  if (isLoading) {
    return <LoadingPlaceholder text={t('alerting.silence-view.loading', 'Loading silence...')} />;
  }

  if (isNotFound) {
    return <EntityNotFound entity="Silence" />;
  }

  if (error) {
    return (
      <Alert severity="error" title={t('alerting.silence-view.error', 'Error loading silence')}>
        {stringifyErrorLike(error)}
      </Alert>
    );
  }

  if (!silence) {
    return <EntityNotFound entity="Silence" />;
  }

  const canExpire =
    isSupported(updateAbility) &&
    silence.status.state !== SilenceState.Expired &&
    (isGrafanaAlertmanager ? silence.accessControl?.write : updateAbility.granted);

  return (
    <SilenceViewContent
      silence={silence}
      silencedAlerts={silencedAlerts}
      onUnsilence={canExpire ? () => expireSilence({ datasourceUid, silenceId: silence.id }) : undefined}
      isExpiring={isExpiring}
    />
  );
}

function SilenceViewPage() {
  const pageNav = {
    id: 'silence-view',
    text: t('alerting.silence-view.page-nav.text', 'Silence'),
    parentItem: {
      text: t('alerting.silence-view.page-nav.parent', 'Silences'),
      url: '/alerting/silences',
    },
  };

  return (
    <AlertmanagerPageWrapper
      navId="silences"
      pageNav={pageNav}
      accessType="instance"
      renderTitle={(title) => <Title title={title} />}
    >
      <SilenceView />
    </AlertmanagerPageWrapper>
  );
}

export default withPageErrorBoundary(SilenceViewPage);
