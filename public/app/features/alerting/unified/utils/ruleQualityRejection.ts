import * as z from 'zod/mini';

import { t } from '@grafana/i18n';
import { type useAppNotification } from 'app/core/copy/appNotification';
import { parseJsonWithSchema } from 'app/core/utils/parseJsonWithSchema';

function validItems<T>(schema: z.ZodMiniType<T>) {
  return z.pipe(
    z.array(z.unknown()),
    z.transform((items) => items.map((item) => schema.safeParse(item).data).filter((item) => item !== undefined))
  );
}

const missingFieldSchema = z.object({
  field: z.string(),
  policies: z.catch(validItems(z.object({ name: z.string() })), []),
});

const detailSchema = z.object({
  // New rules don't have a UID yet.
  ruleUID: z.catch(z.string(), ''),
  folderUID: z.catch(z.string(), ''),
  group: z.catch(z.string(), ''),
  title: z.catch(z.string(), ''),
  missingFields: validItems(missingFieldSchema).check(z.minLength(1)),
});

const rulerSchema = z.object({ details: validItems(detailSchema) });
const causeSchema = z.object({ reason: z.literal('RuleQualityPolicyViolation'), message: z.string() });
const statusSchema = z.object({ details: z.object({ causes: validItems(causeSchema) }) });

export type RuleQualityRejection = z.infer<typeof rulerSchema>;

/** One line naming each rejected rule and its missing fields, for places too small for the full alert. */
function summarizeRuleQualityRejection(rejection: RuleQualityRejection): string {
  return rejection.details
    .map((detail) => {
      const fields = detail.missingFields.map(({ field }) => field).join(', ');
      return `${detail.title || detail.ruleUID}: ${fields}`;
    })
    .join('; ');
}

export function parseRuleQualityRejection(error: unknown): RuleQualityRejection | undefined {
  const body = typeof error === 'object' && error !== null && 'data' in error ? error.data : error;
  const ruler = rulerSchema.safeParse(body);
  if (ruler.success) {
    return ruler.data.details.length ? ruler.data : undefined;
  }

  const status = statusSchema.safeParse(body);
  if (!status.success) {
    return undefined;
  }

  // Kubernetes encodes each rejected rule as JSON in a Status cause message.
  const details = status.data.details.causes
    .map(({ message }) => parseJsonWithSchema(message, detailSchema, undefined))
    .filter((detail) => detail !== undefined);

  return details.length ? { details } : undefined;
}

/** Shows the rejection toast and returns true when the error is a rule quality rejection. */
export function notifyRuleQualityRejection(notifyApp: ReturnType<typeof useAppNotification>, error: unknown): boolean {
  const rejection = parseRuleQualityRejection(error);
  if (!rejection) {
    return false;
  }

  notifyApp.error(
    t('alerting.rule-quality-rejection.title', 'The rule does not meet the alert rule quality policy'),
    summarizeRuleQualityRejection(rejection)
  );
  return true;
}
