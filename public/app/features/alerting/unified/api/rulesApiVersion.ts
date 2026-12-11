import { API_GROUP } from '@grafana/api-clients/rtkq/rules.alerting/v1beta1';
import { resolveAPIVersion } from '@grafana/runtime';

export type RulesAPIVersion = 'v1beta1' | 'v0alpha1';

const SUPPORTED_VERSIONS: RulesAPIVersion[] = ['v1beta1', 'v0alpha1'];

// Every backend that serves the rules API group serves v0alpha1, so it is the safe choice
// when discovery can't tell us whether v1beta1 is there.
const FALLBACK_VERSION: RulesAPIVersion = 'v0alpha1';

// The frontend can be deployed ahead of a backend that only serves v0alpha1.
export async function resolveRulesAPIVersion(): Promise<RulesAPIVersion> {
  return (await resolveAPIVersion(API_GROUP, SUPPORTED_VERSIONS)) ?? FALLBACK_VERSION;
}

export function rulesAPIGroupVersion(version: RulesAPIVersion): string {
  return `${API_GROUP}/${version}`;
}
