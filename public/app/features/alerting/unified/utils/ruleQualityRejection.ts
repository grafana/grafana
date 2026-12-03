import { isArray, isObject, isString } from 'lodash';

export const RULE_QUALITY_SETTINGS_PATH = '/alerting/admin/rule-quality';

const RULE_REJECTED_CAUSE_TYPE = 'RuleRejected';

export interface RuleQualityRejectionDetail {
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

function toDetail(value: unknown): RuleQualityRejectionDetail | undefined {
  if (!isObject(value)) {
    return undefined;
  }
  const { ruleUID, folderUID, group, title, policy, missingFields } = value as Record<string, unknown>;
  if (!isArray(missingFields) || !isObject(policy) || !isString((policy as { name?: unknown }).name)) {
    return undefined;
  }
  const { name, team } = policy as { name: string; team?: unknown };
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
  const body = isObject(error) && 'data' in error ? error.data : error;
  if (!isObject(body)) {
    return undefined;
  }
  const { message, details } = body as { message?: unknown; details?: unknown };

  let parsed: RuleQualityRejectionDetail[] = [];
  if (isArray(details)) {
    parsed = details.map(toDetail).filter((d) => d !== undefined);
  } else if (isObject(details) && isArray((details as { causes?: unknown }).causes)) {
    const causes: unknown[] = (details as { causes: unknown[] }).causes;
    parsed = causes
      .filter((cause) => isObject(cause) && (cause as { type?: unknown }).type === RULE_REJECTED_CAUSE_TYPE)
      .map((cause) => parseCauseMessage((cause as { message?: unknown }).message))
      .filter((d) => d !== undefined);
  }

  if (parsed.length === 0) {
    return undefined;
  }
  return { message: isString(message) ? message : '', details: parsed };
}
