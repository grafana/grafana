import { useEffect, useMemo } from 'react';
import { useAsyncRetry } from 'react-use';

import { t } from '@grafana/i18n';
import { isFetchError, logWarning } from '@grafana/runtime';
import { Alert, Button, LoadingPlaceholder, Stack } from '@grafana/ui';

import { type SettingsModel } from '../schema';
import { SettingsEditorForm, type SettingsEditorSource, useSettingsEditor } from '../schema/form/SettingsEditor';
import { type LoadedSettings, type SettingsPayload } from '../schema/formState';
import { createRecord } from '../schema/paths';
import { type SettingsResourceRef, type SettingsResourceUi } from '../types';

import { getResource, type LoadedResource, loadResourceModel, type ResourceModel, saveResourceSpec } from './api';

interface Props {
  /** The destination source: where the object lives and, optionally, how its fields are presented */
  resource: SettingsResourceRef & { ui?: SettingsResourceUi };
}

/** Cause fields of a rejected write point into the object; the form's keys start below `spec` */
const RESOURCE_ERROR_PREFIXES = ['spec.'];

function describeError(err: unknown): string {
  if (isFetchError(err)) {
    if (err.status === 401 || err.status === 403) {
      return t('unified-settings.resource.denied', 'You do not have access to these settings.');
    }
    if (typeof err.data?.message === 'string') {
      return err.data.message;
    }
  }
  return err instanceof Error && err.message
    ? err.message
    : t('unified-settings.page.load-unknown', 'Check your connection and try again.');
}

/**
 * The body of a `resource` destination: renders any App Platform object from its kind's OpenAPI (`spec` only) with
 * the destination's presentation overlay, reads it with a GET and saves it as a JSON merge patch guarded by
 * `resourceVersion`.
 */
export function ResourceSettings({ resource }: Props) {
  const { group, version, resource: plural, name, namespaced, ui } = resource;
  const ref = useMemo(
    () => ({ group, version, resource: plural, name, namespaced }),
    [group, version, plural, name, namespaced]
  );
  const state = useAsyncRetry(async () => {
    const [kind, object] = await Promise.all([loadResourceModel(ref, ui), getResource(ref)]);
    return kind ? { kind, object } : undefined;
  }, [ref, ui]);

  const issues = state.value?.kind.model.issues;
  useEffect(() => {
    if (issues && issues.length > 0) {
      // Developers read these in the console; users cannot act on them
      logWarning('Unified settings: resource schema has issues', {
        resource: `${ref.group}/${ref.version}/${ref.resource}`,
        issues: issues.map((issue) => `${issue.path}: ${issue.message}`).join('\n'),
      });
    }
  }, [issues, ref]);

  if (state.loading) {
    return <LoadingPlaceholder text={t('unified-settings.page.loading', 'Loading settings…')} />;
  }
  if (state.error) {
    return (
      <Alert severity="error" title={t('unified-settings.page.load-failed', 'Settings could not be loaded')}>
        <Stack direction="column" alignItems="flex-start" gap={1}>
          <span>{describeError(state.error)}</span>
          <Button type="button" variant="secondary" onClick={state.retry}>
            {t('unified-settings.page.retry', 'Try again')}
          </Button>
        </Stack>
      </Alert>
    );
  }
  if (!state.value || state.value.kind.model.fields.length === 0) {
    return (
      <Alert severity="warning" title={t('unified-settings.resource.unusable-title', 'These settings cannot be shown')}>
        {t(
          'unified-settings.resource.unusable-body',
          'The server does not describe this resource in a way the settings form can show.'
        )}
      </Alert>
    );
  }
  return <ResourceEditor key={ref.name} resource={ref} kind={state.value.kind} initial={state.value.object} />;
}

interface EditorProps {
  resource: SettingsResourceRef;
  kind: ResourceModel;
  initial: LoadedResource;
}

/**
 * The object as the shared editor sees it. Resource schemas have no secure values (the parser skips writeOnly
 * fields); provenance and per-key locks come from the same annotations as on plugin settings.
 */
function toSettings(loaded: LoadedResource): LoadedSettings {
  return {
    jsonData: loaded.spec,
    secureJsonFields: createRecord<boolean>(),
    resourceVersion: loaded.resourceVersion,
    annotations: loaded.annotations,
  };
}

function ResourceEditor({ resource, kind, initial }: EditorProps) {
  const model: SettingsModel = kind.model;
  const source: SettingsEditorSource<LoadedResource> = {
    initial,
    toSettings,
    load: () => getResource(resource),
    save: (loaded: LoadedResource, payload: SettingsPayload) =>
      saveResourceSpec(resource, kind.gvk, loaded, payload.jsonData),
    errorPrefixes: RESOURCE_ERROR_PREFIXES,
    describeError,
  };
  const editor = useSettingsEditor(model, source);
  return <SettingsEditorForm model={model} editor={editor} ariaLabel={model.title ?? resource.resource} />;
}
