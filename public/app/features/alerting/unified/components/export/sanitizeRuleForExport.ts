import { type ObjectMeta } from '@grafana/api-clients/rtkq/rules.alerting/v0alpha1';

interface RuleResource {
  apiVersion: string;
  kind: string;
  metadata: ObjectMeta;
  spec: unknown;
  status?: unknown;
}

// managedBy and managerId stay: the API rejects a replace of a provisioned rule without them.
const SERVER_OWNED_ANNOTATION_BASES = [
  'provenance',
  'managerAllowsEdits',
  'managerSuspended',
  'createdBy',
  'updatedBy',
  'updatedTimestamp',
  // Legacy storage stamps the singular form (no 'd'); unified uses `updatedTimestamp`. Both are listed
  // so either spelling is stripped.
  'updateTimestamp',
];
const SERVER_OWNED_ANNOTATIONS_EXACT = new Set<string>([
  ...SERVER_OWNED_ANNOTATION_BASES.flatMap((base) => [`grafana.app/${base}`, `grafana.com/${base}`]),
  'alerting.grafana.app/prometheus-rule-definition',
]);

function isServerOwnedAnnotation(key: string): boolean {
  if (SERVER_OWNED_ANNOTATIONS_EXACT.has(key)) {
    return true;
  }
  return key.startsWith('grafana.app/source') || key.startsWith('grafana.com/source');
}

export function sanitizeRuleForExport<Rule extends RuleResource>(
  rule: Rule
): Pick<Rule, 'apiVersion' | 'kind' | 'spec'> & { metadata: ObjectMeta } {
  const { name, labels, annotations } = rule.metadata ?? {};

  // Group labels stay: a PUT without them ungroups the rule.
  const cleanLabels = labels ?? {};

  const cleanAnnotations = Object.fromEntries(
    Object.entries(annotations ?? {}).filter(([key]) => !isServerOwnedAnnotation(key))
  );

  const cleanMetadata: ObjectMeta = {};
  if (name !== undefined) {
    cleanMetadata.name = name;
  }
  if (Object.keys(cleanLabels).length > 0) {
    cleanMetadata.labels = cleanLabels;
  }
  if (Object.keys(cleanAnnotations).length > 0) {
    cleanMetadata.annotations = cleanAnnotations;
  }

  return {
    apiVersion: rule.apiVersion,
    kind: rule.kind,
    metadata: cleanMetadata,
    spec: rule.spec,
  };
}
