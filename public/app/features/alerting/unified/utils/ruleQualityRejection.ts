import { isArray, isString } from 'lodash';

export const RULE_QUALITY_SETTINGS_PATH = '/alerting/admin/rule-quality';

const RULE_REJECTED_CAUSE_TYPE = 'RuleRejected';

interface RuleQualityRejectionDetail {
  /** Empty for rules that are being created. */
  ruleUID: string;
  folderUID: string;
  group: string;
  title: string;
  policy: { name: string; team?: string };
  missingFields: string[];
}

export interface RuleQualityRejection {
  message: string;
  details: RuleQualityRejectionDetail[];
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !isArray(value);
}

function toDetail(value: unknown): RuleQualityRejectionDetail | undefined {
  if (!isRecord(value)) {
    return undefined;
  }
  const { ruleUID, folderUID, group, title, policy, missingFields } = value;
  if (!isArray(missingFields) || !isRecord(policy) || !isString(policy.name)) {
    return undefined;
  }
  const { name, team } = policy;
  return {
    ruleUID: isString(ruleUID) ? ruleUID : '',
    folderUID: isString(folderUID) ? folderUID : '',
    group: isString(group) ? group : '',
    title: isString(title) ? title : '',
    policy: isString(team) && team ? { name, team } : { name },
    missingFields: missingFields.filter(isString),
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
        isRecord(cause) && cause.type === RULE_REJECTED_CAUSE_TYPE ? parseCauseMessage(cause.message) : undefined
      )
      .filter((d) => d !== undefined);
  }

  if (parsed.length === 0) {
    return undefined;
  }
  return { message: isString(message) ? message : '', details: parsed };
}
