import { Stack } from '@grafana/ui';

import { type RuleFormType } from '../../../types/rule-form';
import { isGrafanaManagedRuleByType, isRecordingRuleByType } from '../../../utils/rules';
import AnnotationsStep from '../AnnotationsStep';
import { GrafanaEvaluationBehaviorStep } from '../GrafanaEvaluationBehavior';
import { GrafanaFolderAndLabelsStep } from '../GrafanaFolderAndLabelsStep';
import { NotificationsStep } from '../NotificationsStep';

interface GrafanaRuleFormStepsProps {
  type: RuleFormType;
  existing?: boolean;
  alertUid?: string;
  /** Quality rejection feedback to surface on folder and annotation fields. */
  qualityFeedback?: {
    labels?: ReadonlyMap<string, string>;
    annotations?: ReadonlyMap<string, string>;
  };
  /** Whether to enable provisioned-groups selection (false on the save flow, true on export). */
  enableProvisionedGroups?: boolean;
}

/**
 * Renders the step sequence a Grafana-managed rule form uses, keyed off `type`. Shared between the
 * save flow (`AlertRuleForm`) and the export flow (`RuleManifestForm`) so recording-rule support
 * comes from one place.
 */
export function GrafanaRuleFormSteps({
  type,
  existing = false,
  alertUid,
  qualityFeedback,
  enableProvisionedGroups = false,
}: GrafanaRuleFormStepsProps) {
  return (
    <Stack direction="column" gap={3}>
      {isGrafanaManagedRuleByType(type) && <GrafanaFolderAndLabelsStep qualityErrors={qualityFeedback?.labels} />}
      {isGrafanaManagedRuleByType(type) && (
        <GrafanaEvaluationBehaviorStep existing={existing} enableProvisionedGroups={enableProvisionedGroups} />
      )}
      <NotificationsStep alertUid={alertUid} />
      {!isRecordingRuleByType(type) && <AnnotationsStep qualityErrors={qualityFeedback?.annotations} />}
    </Stack>
  );
}
