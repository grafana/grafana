import { type ObjectMeta } from '@grafana/api-clients/rtkq/rules.alerting/v1beta1';

/**
 * Turns a rule built from form values into an update of `existing`. The form only knows the folder, so the rest of the
 * metadata has to be carried over: without its group labels a rule leaves its evaluation group, and without its manager
 * annotations the API rejects the update of a provisioned rule.
 */
export function keepExistingMetadata<Rule extends { metadata: ObjectMeta }>(
  edited: Rule,
  existing: { metadata: ObjectMeta }
): Rule {
  return {
    ...edited,
    metadata: {
      name: existing.metadata.name,
      labels: { ...existing.metadata.labels, ...edited.metadata.labels },
      annotations: { ...existing.metadata.annotations, ...edited.metadata.annotations },
    },
  };
}
