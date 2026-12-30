import { dump } from 'js-yaml';
import { useMemo, useState } from 'react';

import { Trans, t } from '@grafana/i18n';
import { Alert, Box, Button, Spinner, Stack, Text } from '@grafana/ui';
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

  const name = existingK8sName ?? sanitized.metadata.name ?? values.name ?? 'rule';

  // FileExportPreview's inner CodeEditor measures its container via AutoSizer; wrapping it in a
  // layout that collapses vertically gives it height=0 and renders blank. The outer column has to
  // be a full-height flex box, and the FileExportPreview slot has to flex-grow so the editor gets
  // real space.
  return (
    <div style={{ display: 'flex', flexDirection: 'column', height: '100%', gap: 8 }}>
      <ValidateAlert state={validate.state} />
      <div style={{ flex: '1 1 0', minHeight: 0 }}>
        <FileExportPreview
          provider={kubernetesExportProviders[format]}
          textDefinition={text}
          downloadFileName={name}
          onClose={onClose}
        />
      </div>
      {canCreate && folderUid && (
        <Stack direction="row" justifyContent="flex-end">
          <Button
            variant="secondary"
            onClick={() => void validate.validate(built, folderUid)}
            disabled={validate.state.kind === 'loading'}
          >
            <Trans i18nKey="alerting.k8s-rule-manifest-from-form.validate">Validate</Trans>
          </Button>
        </Stack>
      )}
    </div>
  );
}

function ValidateAlert({ state }: { state: ReturnType<typeof useValidateRuleDryRun>['state'] }) {
  if (state.kind === 'idle') {
    return null;
  }
  if (state.kind === 'loading') {
    return (
      <Box padding={2} backgroundColor="secondary" borderRadius="default" borderColor="weak" borderStyle="solid">
        <Stack direction="row" gap={1} alignItems="center">
          <Spinner size="sm" />
          <Text color="secondary">
            <Trans i18nKey="alerting.k8s-rule-manifest-from-form.validating">Validating…</Trans>
          </Text>
        </Stack>
      </Box>
    );
  }
  if (state.kind === 'success') {
    return (
      <Alert
        role="status"
        severity="success"
        title={t(
          'alerting.k8s-rule-manifest-from-form.validate-success',
          'Manifest validated against the alerting API'
        )}
        topSpacing={0}
        bottomSpacing={0}
      />
    );
  }
  const title =
    state.httpStatus === 409
      ? t('alerting.k8s-rule-manifest-from-form.validate-409', 'A rule with this name already exists in the folder')
      : t('alerting.k8s-rule-manifest-from-form.validate-rejected', 'The manifest was not accepted');
  return (
    <Alert severity="error" title={title} topSpacing={0} bottomSpacing={0}>
      {state.message}
    </Alert>
  );
}
