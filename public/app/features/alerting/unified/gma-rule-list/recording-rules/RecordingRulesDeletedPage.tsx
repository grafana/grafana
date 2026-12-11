import { AlertingPageWrapper } from '../../components/AlertingPageWrapper';
import { useRecordingRulesNav } from '../../navigation/useAlertRulesNav';
import { withPageErrorBoundary } from '../../withPageErrorBoundary';
import { DeletedRulesView } from '../deleted-rules/DeletedRulesView';

import { useDeletedRecordingRules } from './useDeletedRecordingRules';

function RecordingRulesDeletedPage() {
  const { navId, pageNav } = useRecordingRulesNav();
  const list = useDeletedRecordingRules();

  return (
    <AlertingPageWrapper navId={navId} pageNav={pageNav}>
      <DeletedRulesView kind="recording" list={list} />
    </AlertingPageWrapper>
  );
}

export default withPageErrorBoundary(RecordingRulesDeletedPage);
