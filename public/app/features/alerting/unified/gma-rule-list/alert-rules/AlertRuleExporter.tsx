import { useGetAlertRuleQuery } from '@grafana/api-clients/rtkq/rules.alerting/v1beta1';

import { RuleManifestDrawer } from '../rule-manifest/RuleManifestDrawer';

interface AlertRuleExporterProps {
  uid: string;
  onClose: () => void;
}

/** Exports a saved alert rule. Reads it through v1beta1 so the server converts it to the exported version. */
export function AlertRuleExporter({ uid, onClose }: AlertRuleExporterProps) {
  // List-side mutations go through v0alpha1 and don't invalidate the v1beta1 cache, so refetch on every
  // open and wait for it rather than showing the cached rule.
  const { currentData, isFetching, error } = useGetAlertRuleQuery({ name: uid }, { refetchOnMountOrArgChange: true });

  return isFetching ? (
    <RuleManifestDrawer onClose={onClose} />
  ) : (
    <RuleManifestDrawer rule={currentData} error={error} onClose={onClose} />
  );
}
