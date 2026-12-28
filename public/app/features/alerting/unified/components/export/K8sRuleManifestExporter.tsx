import { skipToken } from '@reduxjs/toolkit/query';
import { dump } from 'js-yaml';
import { useEffect, useMemo, useState } from 'react';

import {
  useGetAlertRuleQuery as useGetAlertRuleQueryV0alpha1,
  useGetRecordingRuleQuery as useGetRecordingRuleQueryV0alpha1,
} from '@grafana/api-clients/rtkq/rules.alerting/v0alpha1';
import {
  useGetAlertRuleQuery as useGetAlertRuleQueryV1beta1,
  useGetRecordingRuleQuery as useGetRecordingRuleQueryV1beta1,
} from '@grafana/api-clients/rtkq/rules.alerting/v1beta1';
import { Trans, t } from '@grafana/i18n';
import { Alert, LoadingPlaceholder } from '@grafana/ui';

import { type RulesAPIVersion, resolveRulesAPIVersion } from '../../api/rulesApiVersion';

import { FileExportPreview } from './FileExportPreview';
import { GrafanaExportDrawer } from './GrafanaExportDrawer';
import { type ExportFormats, type K8sManifestExportFormats, k8sManifestExportProviders } from './providers';
import { sanitizeRuleForExport } from './sanitizeRuleForExport';

interface K8sRuleManifestExporterProps {
  // The generated AlertRule and RecordingRule types from either version type `kind` as a plain
  // `string`, so widen here and discriminate on the value at render time.
  rule: { kind: string; metadata: { name?: string } };
  onClose: () => void;
}

/**
 * Exports a single Grafana-managed rule as a Kubernetes manifest (YAML or JSON). Re-fetches the rule
 * through whichever rules API version the backend serves — v1beta1 where available, falling back to
 * v0alpha1 — so the exported manifest is already in the shape the k8s rules API serves and the
 * sanitizer only needs to strip server-populated metadata.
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
  const [version, setVersion] = useState<RulesAPIVersion>();

  useEffect(() => {
    resolveRulesAPIVersion().then(setVersion);
  }, []);

  // Hooks can't be conditional, so both versions' queries are wired up for both kinds; only the
  // one matching the resolved version + kind runs, the other three see skipToken.
  // refetchOnMountOrArgChange keeps a reopened drawer from serving a stale cached rule after an
  // edit — list-side mutations go through v0alpha1 and wouldn't invalidate the v1beta1 cache.
  const refetchOption = { refetchOnMountOrArgChange: true };
  const v1Alert = useGetAlertRuleQueryV1beta1(
    version === 'v1beta1' && rule.kind === 'AlertRule' && name ? { name } : skipToken,
    refetchOption
  );
  const v1Recording = useGetRecordingRuleQueryV1beta1(
    version === 'v1beta1' && rule.kind === 'RecordingRule' && name ? { name } : skipToken,
    refetchOption
  );
  const v0Alert = useGetAlertRuleQueryV0alpha1(
    version === 'v0alpha1' && rule.kind === 'AlertRule' && name ? { name } : skipToken,
    refetchOption
  );
  const v0Recording = useGetRecordingRuleQueryV0alpha1(
    version === 'v0alpha1' && rule.kind === 'RecordingRule' && name ? { name } : skipToken,
    refetchOption
  );

  const activeQuery = (() => {
    if (version === 'v1beta1') {
      return rule.kind === 'AlertRule' ? v1Alert : v1Recording;
    }
    if (version === 'v0alpha1') {
      return rule.kind === 'AlertRule' ? v0Alert : v0Recording;
    }
    return undefined;
  })();

  const fetched = activeQuery?.currentData;
  const isLoading = !version || Boolean(activeQuery?.isLoading);
  const isError = Boolean(activeQuery?.isError);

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
