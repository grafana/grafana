import { skipToken } from '@reduxjs/toolkit/query';
import { dump } from 'js-yaml';
import { useMemo, useState } from 'react';

import {
  type AlertRule,
  type RecordingRule,
  useGetAlertRuleQuery,
  useGetRecordingRuleQuery,
} from '@grafana/api-clients/rtkq/rules.alerting/v1beta1';
import { Trans, t } from '@grafana/i18n';
import { Alert, LoadingPlaceholder } from '@grafana/ui';

import { FileExportPreview } from './FileExportPreview';
import { GrafanaExportDrawer } from './GrafanaExportDrawer';
import { type ExportFormats, type K8sManifestExportFormats, k8sManifestExportProviders } from './providers';
import { sanitizeRuleForExport } from './sanitizeRuleForExport';

// The caller's `rule` comes from a v0alpha1 list; v1beta1 is the server-preferred shape for k8s
// manifest consumers (kubectl, pipelines). Rather than relabeling v0alpha1 and mirroring every
// version difference on the client, re-fetch through v1beta1 and let the server convert.
type ExportableRule = AlertRule | RecordingRule;

interface K8sRuleManifestExporterProps {
  rule: Pick<ExportableRule, 'kind'> & { metadata: { name?: string } };
  onClose: () => void;
}

/**
 * Exports a single Grafana-managed rule as a Kubernetes manifest (YAML or JSON). Re-fetches the rule
 * through the v1beta1 API so the exported manifest is already in the shape the k8s rules API serves,
 * then the sanitizer strips server-populated metadata.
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

interface K8sRuleManifestPreviewProps {
  rule: K8sRuleManifestExporterProps['rule'];
  format: K8sManifestExportFormats;
  onClose: () => void;
}

function K8sRuleManifestPreview({ rule, format, onClose }: K8sRuleManifestPreviewProps) {
  const name = rule.metadata.name;
  // Only the hook for this rule's kind fires; the other sees skipToken.
  const alert = useGetAlertRuleQuery(rule.kind === 'AlertRule' && name ? { name } : skipToken);
  const recording = useGetRecordingRuleQuery(rule.kind === 'RecordingRule' && name ? { name } : skipToken);
  const query = rule.kind === 'AlertRule' ? alert : recording;
  const { currentData: fetched, isLoading, isError } = query;

  const text = useMemo(() => {
    if (!fetched) {
      return '';
    }
    const sanitized = sanitizeRuleForExport(fetched);
    return format === 'yaml' ? dump(sanitized, { noRefs: true }) : JSON.stringify(sanitized, null, 2);
  }, [fetched, format]);

  if (isLoading || !name) {
    return <LoadingPlaceholder text={t('alerting.k8s-rule-manifest-preview.loading', 'Loading rule…')} />;
  }
  if (isError || !fetched) {
    return (
      <Alert title={t('alerting.k8s-rule-manifest-preview.load-failed-title', 'Failed to load rule')} severity="error">
        <Trans i18nKey="alerting.k8s-rule-manifest-preview.load-failed-body">
          The rule could not be fetched from the alerting API.
        </Trans>
      </Alert>
    );
  }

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
