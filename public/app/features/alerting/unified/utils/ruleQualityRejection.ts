import { isArray, isString } from 'lodash';

import { t } from '@grafana/i18n';

import { Annotation } from './constants';
import { isPrivateLabelKey } from './labels';

export const RULE_QUALITY_SETTINGS_PATH = '/alerting/list/quality';

const RULE_REJECTED_CAUSE_TYPE = 'RuleQualityPolicyViolation';

interface RuleQualityRejectionPolicy {
  name: string;
  uid: string;
}

interface RuleQualityRejectionMissingField {
  field: string;
  policies: RuleQualityRejectionPolicy[];
}

interface RuleQualityRejectionDetail {
  /** Empty for rules that are being created. */
  ruleUID: string;
  folderUID: string;
  group: string;
  title: string;
  missingFields: RuleQualityRejectionMissingField[];
}

export interface RuleQualityRejection {
  message: string;
  details: RuleQualityRejectionDetail[];
}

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

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !isArray(value);
}

function toPolicy(value: unknown): RuleQualityRejectionPolicy | undefined {
  if (!isRecord(value) || !isString(value.name)) {
    return undefined;
  }
  return { name: value.name, uid: isString(value.uid) ? value.uid : '' };
}

function toMissingField(value: unknown): RuleQualityRejectionMissingField | undefined {
  if (!isRecord(value) || !isString(value.field)) {
    return undefined;
  }
  const policies = isArray(value.policies) ? value.policies.map(toPolicy).filter((p) => p !== undefined) : [];
  return { field: value.field, policies };
}

function toDetail(value: unknown): RuleQualityRejectionDetail | undefined {
  if (!isRecord(value)) {
    return undefined;
  }
  const { ruleUID, folderUID, group, title, missingFields } = value;
  if (!isArray(missingFields)) {
    return undefined;
  }
  const fields = missingFields.map(toMissingField).filter((f) => f !== undefined);
  if (fields.length === 0) {
    return undefined;
  }
  return {
    ruleUID: isString(ruleUID) ? ruleUID : '',
    folderUID: isString(folderUID) ? folderUID : '',
    group: isString(group) ? group : '',
    title: isString(title) ? title : '',
    missingFields: fields,
  };
}

function parseCauseMessage(message: unknown): RuleQualityRejectionDetail | undefined {
  if (!isString(message)) {
    return undefined;
  }
  try {
    return toDetail(JSON.parse(message));
  } catch {
    return undefined;
  }
}

/**
 * Extracts a structured rule quality rejection from a failed rule write.
 * Handles the ruler and provisioning body (`details` array) and the k8s Status (`details.causes`).
 */
export function parseRuleQualityRejection(error: unknown): RuleQualityRejection | undefined {
  const body = isRecord(error) && 'data' in error ? error.data : error;
  if (!isRecord(body)) {
    return undefined;
  }
  const { message, details } = body;

  let parsed: RuleQualityRejectionDetail[] = [];
  if (isArray(details)) {
    parsed = details.map(toDetail).filter((d) => d !== undefined);
  } else if (isRecord(details) && isArray(details.causes)) {
    parsed = details.causes
      .map((cause) =>
        isRecord(cause) && cause.reason === RULE_REJECTED_CAUSE_TYPE ? parseCauseMessage(cause.message) : undefined
      )
      .filter((d) => d !== undefined);
  }

  if (parsed.length === 0) {
    return undefined;
  }
  return { message: isString(message) ? message : '', details: parsed };
}
