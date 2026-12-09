import { type ObjectMeta } from '@grafana/api-clients/rtkq/rules.alerting/v0alpha1';

interface RuleResource {
  apiVersion: string;
  kind: string;
  metadata: ObjectMeta;
  spec: unknown;
  status?: unknown;
}

/** Labels the server owns; a POST with them returns 403. */
const SERVER_OWNED_LABELS = new Set(['grafana.com/group', 'grafana.com/group-index']);

/**
 * Annotations the server owns. The same keys can appear under `grafana.app/` (current) or `grafana.com/` (legacy)
 * prefixes; both forms are stripped. The `source` family is a prefix match (`sourceHash`, `sourcePath`, …).
 */
const SERVER_OWNED_ANNOTATION_BASES = [
  'provenance',
  'managedBy',
  'managerId',
  'managerAllowsEdits',
  'managerSuspended',
  'createdBy',
  'updatedBy',
  'updatedTimestamp',
  // Legacy storage stamps the singular form (no 'd'); unified storage uses `updatedTimestamp`.
  // Listed here so both server-stamped spellings are stripped on export.
  'updateTimestamp',
];
const SOURCE_ANNOTATION_PREFIX = 'source';
const SERVER_OWNED_ANNOTATIONS_EXACT = new Set<string>([
  ...SERVER_OWNED_ANNOTATION_BASES.flatMap((base) => [`grafana.app/${base}`, `grafana.com/${base}`]),
  'alerting.grafana.app/prometheus-rule-definition',
]);

function isServerOwnedAnnotation(key: string): boolean {
  if (SERVER_OWNED_ANNOTATIONS_EXACT.has(key)) {
    return true;
  }
  return (
    key.startsWith(`grafana.app/${SOURCE_ANNOTATION_PREFIX}`) ||
    key.startsWith(`grafana.com/${SOURCE_ANNOTATION_PREFIX}`)
  );
}

/**
 * Strips server-populated metadata, status, and server-owned labels/annotations from a rule so the result
 * POSTs cleanly to another instance. Keeps `metadata.name` so the export round-trips as the same rule under
 * PUT — a caller that wants a copy can drop the name itself.
 *
 * Shared across the single-rule export, folder export, import, restore, and the rule-form manifest
 * generator so every sanitizer-dependent flow strips the same set of fields.
 */
export function sanitizeRuleForExport<Rule extends RuleResource>(
  rule: Rule
): Pick<Rule, 'apiVersion' | 'kind' | 'spec'> & { metadata: ObjectMeta } {
  const { name, labels, annotations } = rule.metadata ?? {};

  const cleanLabels = Object.fromEntries(Object.entries(labels ?? {}).filter(([key]) => !SERVER_OWNED_LABELS.has(key)));

  const cleanAnnotations = Object.fromEntries(
    Object.entries(annotations ?? {}).filter(([key]) => !isServerOwnedAnnotation(key))
  );

  const cleanMetadata: ObjectMeta = {};
  // Omit absent fields rather than keeping `name: undefined` own properties — a future stricter YAML or
  // JSON Schema check would reject them, and the shape should reflect what the rule actually has.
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
