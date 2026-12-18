import { t } from '@grafana/i18n';

import { useTimeIntervalsNav } from '../../navigation/useNotificationConfigNav';
import { ALERTING_PATHS } from '../../utils/navigation';
import { withPageErrorBoundary } from '../../withPageErrorBoundary';
import { AlertmanagerPageWrapper } from '../AlertingPageWrapper';

import MuteTimingForm from './MuteTimingForm';
import { TimeIntervalAlternatives } from './TimeIntervalAlternatives';

function NewMuteTimingPage() {
  const { navId } = useTimeIntervalsNav();
  const parentUrl = ALERTING_PATHS.TIME_INTERVALS;

  return (
    <AlertmanagerPageWrapper
      navId={navId}
      pageNav={{
        id: 'alert-policy-new',
        text: t('alerting.new-mute-timing-page.text.add-time-interval', 'New time interval'),
        parentItem: {
          text: t('alerting.time-intervals.title', 'Time intervals'),
          url: parentUrl,
        },
      }}
      accessType="notification"
    >
      <TimeIntervalAlternatives />
      <MuteTimingForm />
    </AlertmanagerPageWrapper>
  );
}

export default withPageErrorBoundary(NewMuteTimingPage);
