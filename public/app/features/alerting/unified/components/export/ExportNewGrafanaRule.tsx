import { t } from '@grafana/i18n';

import { getAlertRulesNavId } from '../../navigation/useAlertRulesNav';
import { withPageErrorBoundary } from '../../withPageErrorBoundary';
import { AlertingPageWrapper } from '../AlertingPageWrapper';
import { RuleManifestForm } from '../rule-editor/alert-rule-form/RuleManifestForm';

function ExportNewGrafanaRulePage() {
  return (
    <AlertingPageWrapper
      navId={getAlertRulesNavId()}
      pageNav={{
        text: t('alerting.export-new-grafana-rule-page.text.export-new-grafana-rule', 'Export new Grafana rule'),
        subTitle: 'Export a new rule definition in Terraform(HCL) format. Any changes you make will not be saved.',
      }}
    >
      <RuleManifestForm kind="AlertRule" />
    </AlertingPageWrapper>
  );
}

export default withPageErrorBoundary(ExportNewGrafanaRulePage);
