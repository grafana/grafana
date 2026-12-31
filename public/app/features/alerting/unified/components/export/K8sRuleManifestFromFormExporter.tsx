import { dump } from 'js-yaml';
import { useEffect, useMemo, useState } from 'react';

import { Trans, t } from '@grafana/i18n';
import { Button } from '@grafana/ui';
import { useAppNotification } from 'app/core/copy/appNotification';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';

import {
  type RuleManifestKind,
  type RuleManifestResource,
  useValidateRuleDryRun,
} from '../../hooks/useValidateRuleDryRun';
import { type RuleFormValues } from '../../types/rule-form';
import {
  buildAlertRuleResource,
  buildRecordingRuleResource,
} from '../rule-editor/alert-rule-form/formValuesToAppPlatform';

import { FileExportPreview } from './FileExportPreview';
import { GrafanaExportDrawer } from './GrafanaExportDrawer';
import { type ExportFormats, type K8sManifestExportFormats, kubernetesExportProviders } from './providers';
import { sanitizeRuleForExport } from './sanitizeRuleForExport';

interface K8sRuleManifestFromFormExporterProps {
  values: RuleFormValues;
  kind: RuleManifestKind;
  /** Pass to update an existing rule. Omit (or leave undefined) for the copy flow default. */
  existingK8sName?: string;
  onClose: () => void;
}

/**
 * Builds a v1beta1 Kubernetes manifest from in-memory form values and shows it in the shared k8s
 * export drawer. Validate uses a `dryRun=All` POST against the create endpoint. Nothing is saved.
 */
export function K8sRuleManifestFromFormExporter({
  values,
  kind,
  existingK8sName,
  onClose,
}: K8sRuleManifestFromFormExporterProps) {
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
      formatProviders={Object.values(kubernetesExportProviders)}
    >
      <K8sRuleManifestFromFormPreview
        values={values}
        kind={kind}
        existingK8sName={existingK8sName}
        format={activeTab}
        onClose={onClose}
      />
    </GrafanaExportDrawer>
  );
}

interface K8sRuleManifestFromFormPreviewProps {
  values: RuleFormValues;
  kind: RuleManifestKind;
  existingK8sName?: string;
  format: K8sManifestExportFormats;
  onClose: () => void;
}

function K8sRuleManifestFromFormPreview({
  values,
  kind,
  existingK8sName,
  format,
  onClose,
}: K8sRuleManifestFromFormPreviewProps) {
  // `built` is the full AlertRule/RecordingRule shape (what Validate posts); `sanitized` is the
  // narrower shape rendered in the editor. For a freshly-built resource the sanitizer finds nothing
  // to strip, so the two are structurally identical — but the types differ, and the mutation
  // endpoints expect the full shape.
  const { built, sanitized, text } = useMemo(() => {
    const builtResource: RuleManifestResource =
      kind === 'AlertRule'
        ? buildAlertRuleResource(values, existingK8sName)
        : buildRecordingRuleResource(values, existingK8sName);
    const sanitizedResource = sanitizeRuleForExport(builtResource);
    const rendered =
      format === 'yaml' ? dump(sanitizedResource, { noRefs: true }) : JSON.stringify(sanitizedResource, null, 2);
    return { built: builtResource, sanitized: sanitizedResource, text: rendered };
  }, [values, kind, existingK8sName, format]);

  const canCreate = contextSrv.hasPermission(AccessControlAction.AlertingRuleCreate);
  const validate = useValidateRuleDryRun(kind);
  const folderUid = values.folder?.uid;
  const notifyApp = useAppNotification();

  // Surface Validate's result as a toast so the drawer's layout (FileExportPreview assumes a
  // single, full-height child) stays intact. Inline alerts here collapsed the code editor.
  useEffect(() => {
    if (validate.state.kind === 'success') {
      notifyApp.success(
        t('alerting.k8s-rule-manifest-from-form.validate-success', 'Manifest validated against the alerting API')
      );
    } else if (validate.state.kind === 'error') {
      const title =
        validate.state.httpStatus === 409
          ? t('alerting.k8s-rule-manifest-from-form.validate-409', 'A rule with this name already exists in the folder')
          : t('alerting.k8s-rule-manifest-from-form.validate-rejected', 'The manifest was not accepted');
      notifyApp.error(title, validate.state.message);
    }
  }, [validate.state, notifyApp]);

  const name = existingK8sName ?? sanitized.metadata.name ?? values.name ?? 'rule';

  return (
    <FileExportPreview
      provider={kubernetesExportProviders[format]}
      textDefinition={text}
      downloadFileName={name}
      onClose={onClose}
      extraActions={
        canCreate && folderUid ? (
          <Button
            variant="secondary"
            onClick={() => void validate.validate(built, folderUid)}
            disabled={validate.state.kind === 'loading'}
            icon={validate.state.kind === 'loading' ? 'spinner' : undefined}
          >
            <Trans i18nKey="alerting.k8s-rule-manifest-from-form.validate">Validate</Trans>
          </Button>
        ) : undefined
      }
    />
  );
}
