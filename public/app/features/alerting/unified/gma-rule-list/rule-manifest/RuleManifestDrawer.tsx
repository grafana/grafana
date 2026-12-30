import { dump } from 'js-yaml';
import { useMemo, useState } from 'react';

import { type AlertRule, type RecordingRule } from '@grafana/api-clients/rtkq/rules.alerting/v1beta1';
import { t } from '@grafana/i18n';
import { Alert, LoadingPlaceholder } from '@grafana/ui';

import { FileExportPreview } from '../../components/export/FileExportPreview';
import { GrafanaExportDrawer } from '../../components/export/GrafanaExportDrawer';
import {
  type ExportFormats,
  type K8sManifestExportFormats,
  kubernetesExportProviders,
} from '../../components/export/providers';
import { sanitizeRuleForExport } from '../../components/export/sanitizeRuleForExport';
import { stringifyErrorLike } from '../../utils/misc';

interface RuleManifestDrawerProps {
  /** The rule as the API returned it. The drawer shows a loading state until there is a rule or an error. */
  rule?: AlertRule | RecordingRule;
  error?: unknown;
  onClose: () => void;
}

export function RuleManifestDrawer({ rule, error, onClose }: RuleManifestDrawerProps) {
  const [format, setFormat] = useState<K8sManifestExportFormats>('yaml');

  return (
    <GrafanaExportDrawer
      activeTab={format}
      onTabChange={(tab: ExportFormats) => {
        // The drawer is typed against every export format, but only these two are offered here.
        if (tab === 'yaml' || tab === 'json') {
          setFormat(tab);
        }
      }}
      onClose={onClose}
      formatProviders={Object.values(kubernetesExportProviders)}
    >
      <RuleManifestDrawerContent rule={rule} error={error} format={format} onClose={onClose} />
    </GrafanaExportDrawer>
  );
}

interface RuleManifestDrawerContentProps extends RuleManifestDrawerProps {
  format: K8sManifestExportFormats;
}

function RuleManifestDrawerContent({ rule, error, format, onClose }: RuleManifestDrawerContentProps) {
  if (error) {
    return (
      <Alert
        title={t('alerting.gma-rule-list.rule-manifest.error-title', 'Failed to generate the manifest')}
        severity="error"
      >
        {stringifyErrorLike(error)}
      </Alert>
    );
  }
  if (!rule) {
    return <LoadingPlaceholder text={t('alerting.gma-rule-list.rule-manifest.loading', 'Generating manifest…')} />;
  }
  return <RuleManifestPreview rule={rule} format={format} onClose={onClose} />;
}

interface RuleManifestPreviewProps {
  rule: AlertRule | RecordingRule;
  format: K8sManifestExportFormats;
  onClose: () => void;
}

function RuleManifestPreview({ rule, format, onClose }: RuleManifestPreviewProps) {
  const text = useMemo(() => {
    const manifest = sanitizeRuleForExport(rule);
    return format === 'yaml' ? dump(manifest, { noRefs: true }) : JSON.stringify(manifest, null, 2);
  }, [rule, format]);

  return (
    <FileExportPreview
      provider={kubernetesExportProviders[format]}
      textDefinition={text}
      downloadFileName={rule.metadata.name ?? rule.spec.title}
      onClose={onClose}
    />
  );
}
