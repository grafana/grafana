import { dump } from 'js-yaml';
import { useMemo, useState } from 'react';

import { type AlertRule, type RecordingRule } from '@grafana/api-clients/rtkq/rules.alerting/v0alpha1';

import { FileExportPreview } from './FileExportPreview';
import { GrafanaExportDrawer } from './GrafanaExportDrawer';
import { type ExportFormats, k8sManifestExportProviders } from './providers';
import { sanitizeRuleForExport } from './sanitizeRuleForExport';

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
  const [activeTab, setActiveTab] = useState<ExportFormats>('yaml');

  return (
    <GrafanaExportDrawer
      activeTab={activeTab}
      onTabChange={setActiveTab}
      onClose={onClose}
      formatProviders={Object.values(k8sManifestExportProviders)}
    >
      <K8sRuleManifestPreview rule={rule} format={activeTab} onClose={onClose} />
    </GrafanaExportDrawer>
  );
}

interface K8sRuleManifestPreviewProps {
  rule: AlertRule | RecordingRule;
  format: ExportFormats;
  onClose: () => void;
}

function K8sRuleManifestPreview({ rule, format, onClose }: K8sRuleManifestPreviewProps) {
  const text = useMemo(() => {
    const sanitized = sanitizeRuleForExport(rule);
    return format === 'yaml' ? dump(sanitized, { noRefs: true }) : JSON.stringify(sanitized, null, 2);
  }, [rule, format]);

  const name = rule.metadata.name ?? 'rule';

  // Suppress the preview's default banner: it says "format is only valid for File Provisioning",
  // which doesn't describe a Kubernetes manifest applied through the k8s rules API.
  return (
    <FileExportPreview
      format={format}
      textDefinition={text}
      downloadFileName={name}
      onClose={onClose}
      inlineDocumentation={null}
    />
  );
}
