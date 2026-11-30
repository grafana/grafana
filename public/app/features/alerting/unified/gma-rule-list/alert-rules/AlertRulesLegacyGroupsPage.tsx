import { AlertingPageWrapper } from '../../components/AlertingPageWrapper';
import { useAlertRulesNav } from '../../navigation/useAlertRulesNav';
import { withPageErrorBoundary } from '../../withPageErrorBoundary';
import { LegacyGroupsView } from '../legacy-groups/LegacyGroupsView';

function AlertRulesLegacyGroupsPage() {
  const { navId, pageNav } = useAlertRulesNav();

  return (
    <AlertingPageWrapper navId={navId} pageNav={pageNav}>
      <LegacyGroupsView />
    </AlertingPageWrapper>
  );
}

export default withPageErrorBoundary(AlertRulesLegacyGroupsPage);
