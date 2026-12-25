import { dump } from 'js-yaml';
import { useMemo, useState } from 'react';

import { type AlertRule, type RecordingRule } from '@grafana/api-clients/rtkq/rules.alerting/v0alpha1';

import { FileExportPreview } from './FileExportPreview';
import { GrafanaExportDrawer } from './GrafanaExportDrawer';
import { type ExportFormats, type K8sManifestExportFormats, k8sManifestExportProviders } from './providers';
import { sanitizeRuleForExport } from './sanitizeRuleForExport';

// The rule in the list is loaded through the v0alpha1 client, but the manifest the k8s API consumes
// is v1beta1, so the export is pinned to v1beta1 regardless of which client the list uses.
const K8S_RULE_API_VERSION = 'rules.alerting.grafana.app/v1beta1';

interface K8sRuleManifestExporterProps {
  rule: AlertRule | RecordingRule;
  onClose: () => void;
}

/**
 * Exports a single Grafana-managed rule as a Kubernetes manifest (YAML or JSON). The rule is already
 * in memory from the list, so no API call is made — the sanitizer runs client-side and the result goes
 * straight into the preview.
 */
export function K8sRuleManifestExporter({ rule, onClose }: K8sRuleManifestExporterProps) {
  const [activeTab, setActiveTab] = useState<K8sManifestExportFormats>('yaml');

  return (
    <GrafanaExportDrawer
      activeTab={activeTab}
      onTabChange={(tab: ExportFormats) => {
        // The drawer is typed against every export format, but this flow only offers yaml / json,
        // so narrow back before setting state.
        if (tab === 'yaml' || tab === 'json') {
          setActiveTab(tab);
        }
      }}
      onClose={onClose}
      formatProviders={Object.values(k8sManifestExportProviders)}
    >
      <K8sRuleManifestPreview rule={rule} format={activeTab} onClose={onClose} />
    </GrafanaExportDrawer>
  );
}

// v0alpha1 defaults a missing notificationSettings.type to SimplifiedRouting server-side; v1beta1
// requires the discriminator and drops the settings otherwise. Stamp the default on export so a
// labeled v1beta1 manifest keeps the rule's routing.
function withExplicitNotificationType(spec: unknown): unknown {
  if (!spec || typeof spec !== 'object' || !('notificationSettings' in spec)) {
    return spec;
  }
  const notificationSettings = spec.notificationSettings;
  if (!notificationSettings || typeof notificationSettings !== 'object' || 'type' in notificationSettings) {
    return spec;
  }
  return {
    ...spec,
    notificationSettings: { ...notificationSettings, type: 'SimplifiedRouting' },
  };
}

interface K8sRuleManifestPreviewProps {
  rule: AlertRule | RecordingRule;
  format: K8sManifestExportFormats;
  onClose: () => void;
}

function K8sRuleManifestPreview({ rule, format, onClose }: K8sRuleManifestPreviewProps) {
  const text = useMemo(() => {
    const sanitized = sanitizeRuleForExport(rule);
    const manifest = {
      ...sanitized,
      apiVersion: K8S_RULE_API_VERSION,
      spec: withExplicitNotificationType(sanitized.spec),
    };
    return format === 'yaml' ? dump(manifest, { noRefs: true }) : JSON.stringify(manifest, null, 2);
  }, [rule, format]);

  const name = rule.metadata.name ?? 'rule';

  return (
    <FileExportPreview
      format={format}
      textDefinition={text}
      downloadFileName={name}
      onClose={onClose}
      provider={k8sManifestExportProviders[format]}
    />
  );
}
