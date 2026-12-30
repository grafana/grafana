import { t } from '@grafana/i18n';

import { AlertingPageWrapper } from '../../components/AlertingPageWrapper';
import { defaultFormValuesForRuleType } from '../../rule-editor/formDefaults';
import { RuleFormType } from '../../types/rule-form';
import { withPageErrorBoundary } from '../../withPageErrorBoundary';

import { AlertRuleManifestForm } from './AlertRuleManifestForm';

function AlertRuleExportNewPage() {
  return (
    <AlertingPageWrapper
      navId="alert-rules"
      pageNav={{
        text: t('alerting.gma-rule-list.alert-rule-export-new.title', 'Export new alert rule'),
        subTitle: t(
          'alerting.gma-rule-list.alert-rule-export-new.subtitle',
          'Design an alert rule and export it as a Kubernetes manifest. The rule is not saved.'
        ),
      }}
    >
      <AlertRuleManifestForm defaultValues={defaultFormValuesForRuleType(RuleFormType.grafana)} />
    </AlertingPageWrapper>
  );
}

export default withPageErrorBoundary(AlertRuleExportNewPage);
