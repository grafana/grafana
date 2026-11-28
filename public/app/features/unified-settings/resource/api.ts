import { isEqual } from 'lodash';

import { config, getBackendSrv, isFetchError } from '@grafana/runtime';

import { parseSettingsJsonSchema, type SettingsIssue, type SettingsModel } from '../schema';
import { createRecord, getOwn, isObject, setOwn, type Values } from '../schema/paths';
import { type SettingsResourceRef, type SettingsResourceUi } from '../types';

import { findKindSchema, type GroupVersionKind, openApiUrl } from './openapi';
import { applyResourceUi } from './overlay';

export interface ResourceModel {
  gvk: GroupVersionKind;
  model: SettingsModel;
}

export interface LoadedResource {
  spec: Values;
  /** Undefined while the object does not exist yet */
  resourceVersion?: string;
  annotations: Record<string, string>;
  exists: boolean;
}

const documents = new Map<string, Promise<unknown>>();

function loadOpenApi(ref: SettingsResourceRef): Promise<unknown> {
  const url = openApiUrl(ref);
  let request = documents.get(url);
  if (!request) {
    request = getBackendSrv()
      .get(url, undefined, undefined, { showErrorAlert: false })
      .catch((error) => {
        // Not kept, so the next page view retries
        documents.delete(url);
        throw error;
      });
    documents.set(url, request);
  }
  return request;
}

export function resetResourceApiCacheForTests() {
  documents.clear();
}

/**
 * The form model of the resource's kind, from its group version's OpenAPI with the destination's presentation
 * overlay applied. Undefined when the kind is not in it.
 */
export async function loadResourceModel(
  ref: SettingsResourceRef,
  ui?: SettingsResourceUi
): Promise<ResourceModel | undefined> {
  const kind = findKindSchema(await loadOpenApi(ref), ref);
  if (!kind) {
    return undefined;
  }
  const issues: SettingsIssue[] = [...kind.issues];
  const spec = applyResourceUi(kind.spec ?? {}, ui, issues);
  const model = parseSettingsJsonSchema(`${ref.group}/${ref.resource}`, { spec });
  return { gvk: kind.gvk, model: { ...model, issues: [...issues, ...model.issues] } };
}

function collectionUrl(ref: SettingsResourceRef): string {
  const base = `/apis/${encodeURIComponent(ref.group)}/${encodeURIComponent(ref.version)}`;
  const scope = ref.namespaced ? `/namespaces/${encodeURIComponent(config.namespace)}` : '';
  return `${base}${scope}/${encodeURIComponent(ref.resource)}`;
}

export function resourceUrl(ref: SettingsResourceRef): string {
  return `${collectionUrl(ref)}/${encodeURIComponent(ref.name)}`;
}

function toLoaded(object: unknown): LoadedResource {
  const metadata = isObject(object) && isObject(object.metadata) ? object.metadata : {};
  const annotations = createRecord<string>();
  for (const [key, value] of Object.entries(isObject(metadata.annotations) ? metadata.annotations : {})) {
    if (typeof value === 'string') {
      setOwn(annotations, key, value);
    }
  }
  return {
    spec: isObject(object) && isObject(object.spec) ? object.spec : {},
    resourceVersion: typeof metadata.resourceVersion === 'string' ? metadata.resourceVersion : undefined,
    annotations,
    exists: true,
  };
}

/** A missing object is an empty one: saving creates it */
export async function getResource(ref: SettingsResourceRef): Promise<LoadedResource> {
  try {
    return toLoaded(await getBackendSrv().get(resourceUrl(ref), undefined, undefined, { showErrorAlert: false }));
  } catch (error) {
    if (isFetchError(error) && error.status === 404) {
      return { spec: {}, annotations: createRecord(), exists: false };
    }
    throw error;
  }
}

/**
 * JSON merge patch from `before` to `after`: changed and added keys with their new value, removed keys as `null`.
 * Objects are diffed key by key; arrays and scalars are replaced whole, as merge patch does.
 */
export function mergePatch(before: Values, after: Values): Values {
  const patch = createRecord<unknown>();
  for (const key of Object.keys(before)) {
    if (!Object.hasOwn(after, key)) {
      setOwn(patch, key, null);
    }
  }
  for (const [key, value] of Object.entries(after)) {
    const previous = getOwn(before, key);
    if (isEqual(previous, value)) {
      continue;
    }
    setOwn(patch, key, isObject(previous) && isObject(value) ? mergePatch(previous, value) : value);
  }
  return patch;
}

/**
 * Saves `spec` as a JSON merge patch guarded by the version the form loaded: the server answers 409 when the
 * object changed since. An object that does not exist yet is created.
 */
export async function saveResourceSpec(
  ref: SettingsResourceRef,
  gvk: GroupVersionKind,
  loaded: LoadedResource,
  spec: Values
): Promise<LoadedResource> {
  if (!loaded.exists) {
    const created = await getBackendSrv().post(
      collectionUrl(ref),
      { apiVersion: `${gvk.group}/${gvk.version}`, kind: gvk.kind, metadata: { name: ref.name }, spec },
      { showErrorAlert: false }
    );
    return toLoaded(created);
  }
  const updated = await getBackendSrv().patch(
    resourceUrl(ref),
    { metadata: { resourceVersion: loaded.resourceVersion }, spec: mergePatch(loaded.spec, spec) },
    { showErrorAlert: false, headers: { 'Content-Type': 'application/merge-patch+json' } }
  );
  return toLoaded(updated);
}
