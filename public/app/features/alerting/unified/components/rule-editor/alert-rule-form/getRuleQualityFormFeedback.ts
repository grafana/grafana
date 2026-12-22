import { t } from '@grafana/i18n';

import { Annotation } from '../../../utils/constants';
import { isPrivateLabelKey } from '../../../utils/labels';
import { type RuleQualityRejection } from '../../../utils/ruleQualityRejection';

export function getRuleQualityFormFeedback(rejection: RuleQualityRejection, ruleUID: string) {
  const labels = new Map<string, string>();
  const annotations = new Map<string, string>();
  const remainingDetails = rejection.details.flatMap((detail) => {
    if (detail.ruleUID !== ruleUID) {
      return [detail];
    }

    const missingFields = detail.missingFields.filter(({ field, policies }) => {
      const separator = field.indexOf('.');
      const kind = field.slice(0, separator);
      const key = separator < 0 ? '' : field.slice(separator + 1);
      if (!key) {
        return true;
      }

      const names = policies.map(({ name }) => name).join(', ');
      const message = names
        ? t('alerting.rule-quality-rejection.field-required-by', 'Required by {{policies}}', { policies: names })
        : t('alerting.rule-quality-rejection.field-required', 'Required by an alert rule quality policy');

      if (kind === 'labels' && !isPrivateLabelKey(key)) {
        labels.set(key, message);
        return false;
      }
      if (kind === 'annotations' && key !== Annotation.dashboardUID && key !== Annotation.panelID) {
        annotations.set(key, message);
        return false;
      }
      return true;
    });

    return missingFields.length ? [{ ...detail, missingFields }] : [];
  });

  const summary = remainingDetails.length ? { ...rejection, details: remainingDetails } : undefined;
  return { labels, annotations, summary };
}
