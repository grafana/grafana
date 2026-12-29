import { useSearchParams } from 'react-router-dom-v5-compat';

import { t } from '@grafana/i18n';

import { getAlertRulesNavId } from '../../navigation/useAlertRulesNav';
import { withPageErrorBoundary } from '../../withPageErrorBoundary';
import { AlertingPageWrapper } from '../AlertingPageWrapper';
import { RuleManifestForm } from '../rule-editor/alert-rule-form/RuleManifestForm';

function ExportNewGrafanaRulePage() {
  const [params] = useSearchParams();
  const kind = params.get('kind') === 'recording' ? 'RecordingRule' : 'AlertRule';

  return (
    <AlertingPageWrapper
      navId={getAlertRulesNavId()}
      pageNav={{
        text: t('alerting.export-new-grafana-rule-page.text.export-new-grafana-rule', 'Export new Grafana rule'),
        subTitle: 'Export a new rule definition in Terraform(HCL) format. Any changes you make will not be saved.',
      }}
    >
      <RuleManifestForm kind={kind} />
    </AlertingPageWrapper>
  );
}

export default withPageErrorBoundary(ExportNewGrafanaRulePage);
