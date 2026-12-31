import { escapePathComponent, type Operation } from 'fast-json-patch';
import { omit } from 'lodash';

import { config, logWarning } from '@grafana/runtime';
import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';
import { type Dashboard } from '@grafana/schema';
import { type Status, type Spec as DashboardV2Spec } from '@grafana/schema/apis/dashboard.grafana.app/v2';
import { isRecord } from 'app/core/utils/isRecord';
import {
  AnnoKeyFolder,
  AnnoKeyGrantPermissions,
  AnnoKeyMessage,
  AnnoKeySavedFromUI,
  DeprecatedInternalId,
  isApiMachineryError,
  LabelKeyLifecycle,
  type ObjectMeta,
  type Resource,
  type ResourceClient,
  type ResourceClientRequestOptions,
  type ResourceClientWriteParams,
  type ResourceForCreate,
} from 'app/features/apiserver/types';
import { type DashboardDataDTO, type DashboardMeta } from 'app/types/dashboard';

import { type SaveDashboardCommand } from '../components/SaveDashboard/types';

import { type DashboardWithAccessInfo } from './types';

const PATCH_ATTEMPTS = 3;

/**
 * Prefer the `useDashboardNewLayouts` hook in React components - use this only where a hook can't be used
 */
export function isDashboardNewLayoutsEnabled(): boolean {
  return getFeatureFlagClient().getBooleanValue(FlagKeys.DashboardNewLayouts, true);
}

export function isV2StoredVersion(version: string | undefined): boolean {
  return version === 'v2alpha1' || version === 'v2beta1' || version === 'v2';
}

export function isV0V1StoredVersion(version: string | undefined): boolean {
  return version === 'v0alpha1' || version === 'v1alpha1' || version === 'v1beta1' || version === 'v1';
}

export function getDashboardsApiVersion(responseFormat?: 'v1' | 'v2') {
  if (responseFormat === 'v1') {
    return 'v1';
  }
  if (responseFormat === 'v2' || isDashboardNewLayoutsEnabled()) {
    return 'v2';
  }
  return 'unified';
}

// This function is used to determine if the dashboard is a k8s resource (v1 or v2 format)
export function isDashboardResource(
  value: unknown
): value is DashboardWithAccessInfo<DashboardV2Spec> | DashboardWithAccessInfo<DashboardDataDTO> {
  return (
    isRecord(value) && (value.kind === 'DashboardWithAccessInfo' || value.kind === 'Dashboard') && isRecord(value.spec)
  );
}

export function isDashboardV2Spec(obj: unknown): obj is DashboardV2Spec {
  return isRecord(obj) && 'elements' in obj;
}

export function isDashboardV1Spec(obj: unknown): obj is Dashboard {
  return isRecord(obj) && 'title' in obj && !isDashboardV2Spec(obj);
}

export function isDashboardV0Spec(obj: DashboardDataDTO | DashboardV2Spec): obj is DashboardDataDTO {
  return !isDashboardV2Spec(obj);
}

export function isDashboardV2Resource(value: unknown): value is DashboardWithAccessInfo<DashboardV2Spec> {
  return isDashboardResource(value) && isDashboardV2Spec(value.spec);
}

export function isV1DashboardCommand(
  cmd: SaveDashboardCommand<Dashboard | DashboardV2Spec>
): cmd is SaveDashboardCommand<Dashboard> {
  return !isDashboardV2Spec(cmd.dashboard);
}

export function isV1ClassicDashboard(obj: Dashboard | DashboardV2Spec): obj is Dashboard {
  return !isDashboardV2Spec(obj);
}

export function isDashboardV1Resource(value: unknown): value is DashboardWithAccessInfo<DashboardDataDTO> {
  return isDashboardResource(value) && !isDashboardV2Spec(value.spec);
}

export function isV2DashboardCommand(
  cmd: SaveDashboardCommand<Dashboard | DashboardV2Spec>
): cmd is SaveDashboardCommand<DashboardV2Spec> {
  return isDashboardV2Spec(cmd.dashboard);
}

function buildRestorePayload<T>(dashboard: Resource<T>): ResourceForCreate<T> {
  return {
    metadata: {
      ...dashboard.metadata,
      resourceVersion: '',
      annotations: {
        ...dashboard.metadata.annotations,
        [AnnoKeyGrantPermissions]: 'default',
      },
    },
    spec: dashboard.spec,
  };
}

// Cause the apiserver attaches to a write rejected because its folder tree is being deleted.
const FolderTerminatingCause = 'FolderTerminating';

/**
 * Re-create a deleted dashboard from its trash entry.
 *
 * Trash entries keep the legacy numeric ID the dashboard had when deleted. If a dashboard took
 * that ID meanwhile the apiserver answers `409 Conflict` and writes nothing, so retry once
 * without it: the backend then mints a new ID. `409 AlreadyExists` means the name is still
 * taken, and a conflict caused by the target folder being deleted fails again without the ID,
 * so neither is retried.
 */
export async function restoreDashboardResource<T>(
  client: Pick<ResourceClient<T>, 'create'>,
  dashboard: Resource<T>
): Promise<Resource<T>> {
  const payload = buildRestorePayload(dashboard);
  try {
    return await client.create(payload);
  } catch (error) {
    if (
      !isApiMachineryError(error) ||
      error.data.reason !== 'Conflict' ||
      error.data.details?.causes?.some((cause) => cause.reason === FolderTerminatingCause)
    ) {
      throw error;
    }
    // The retry owns this failure, so keep it out of the global error toast.
    error.isHandled = true;
    const restored = await client.create({
      ...payload,
      metadata: { ...payload.metadata, labels: omit(payload.metadata.labels, DeprecatedInternalId) },
    });
    // The restore reports plain success, so this is the only trace that the numeric ID changed.
    logWarning('Dashboard restored with a new legacy ID', {
      uid: restored.metadata.name,
      conflict: error.data.message,
    });
    return restored;
  }
}

/**
 * Helper function to extract the stored version from a dashboard resource if conversion failed
 * @param item - Dashboard resource item
 * @returns The stored version string if conversion failed, undefined otherwise
 */
export function getFailedVersion(
  item: Resource<Dashboard | DashboardV2Spec | DashboardDataDTO, Status>
): string | undefined {
  return item.status?.conversion?.failed ? item.status.conversion.storedVersion : undefined;
}

/**
 * Helper function to check if a dashboard resource has a failed conversion from specific versions
 * @param item - Dashboard resource item
 * @param versionPrefixes - Array of version prefixes to check (e.g., ['v1', 'v2'])
 * @returns True if conversion failed and stored version starts with any of the specified prefixes
 */
export function failedFromVersion(
  item: Resource<Dashboard | DashboardV2Spec | DashboardDataDTO, Status>,
  versionPrefixes: string[]
): boolean {
  const storedVersion = getFailedVersion(item);
  return !!storedVersion && versionPrefixes.some((prefix) => storedVersion.startsWith(prefix));
}

/**
 * Fetch a single soft-deleted dashboard through the recently-deleted listing.
 *
 * The `find` is load-bearing, not defensive: unified storage drops field selectors on
 * get-trash listings (only the label survives), so the name is pinned solely by the
 * apiserver registry collapsing `metadata.name=` into a single-object storage key. If
 * that ever regresses, this request silently degenerates into the full deleted-dashboards
 * listing (every item, full specs) — the find keeps the result correct regardless.
 */
export async function fetchDeletedDashboard<T>(
  client: Pick<ResourceClient<T>, 'list'>,
  name: string
): Promise<Resource<T> | undefined> {
  const list = await client.list({
    labelSelector: 'grafana.app/get-trash=true',
    fieldSelector: `metadata.name=${name}`,
  });
  return list.items.find((item) => item.metadata.name === name);
}

/**
 * Callers that render the save failure in their own UI (the save drawer) pass
 * `showErrorAlert: false` so the global error toast doesn't double-report it. Returns undefined
 * when the caller didn't ask, to keep the request options out of the payload entirely.
 */
export function getRequestOptions(
  command: Pick<SaveDashboardCommand<unknown>, 'showErrorAlert'>
): ResourceClientRequestOptions | undefined {
  if (command.showErrorAlert === undefined) {
    return undefined;
  }
  return { showErrorAlert: command.showErrorAlert };
}

function getChangedValues(initial: Record<string, unknown> = {}, current: Record<string, unknown> = {}) {
  const changedKeys = Object.keys({ ...initial, ...current }).filter((key) => initial[key] !== current[key]);
  return Object.fromEntries(changedKeys.map((key) => [key, current[key]]));
}

function toPatchOperations(path: string, values: Record<string, unknown>): Operation[] {
  return Object.entries(values).flatMap<Operation>(([key, value]) => {
    const target = `${path}/${escapePathComponent(key)}`;
    return value === undefined
      ? [
          { op: 'add', path: target, value: '' },
          { op: 'remove', path: target },
        ]
      : [{ op: 'add', path: target, value }];
  });
}

function getDashboardPatch(
  spec: object,
  command: SaveDashboardCommand<unknown>,
  initialMeta: DashboardMeta
): Operation[] {
  const { folderUid, message, publish } = command;
  const initialAnnotations = initialMeta.k8s?.annotations;
  const annotations = {
    ...getChangedValues(initialAnnotations, command.k8s?.annotations ?? initialAnnotations),
    ...(folderUid !== undefined && folderUid !== initialMeta.folderUid ? { [AnnoKeyFolder]: folderUid } : {}),
    [AnnoKeyMessage]: message || undefined,
    [AnnoKeySavedFromUI]: config.buildInfo.versionString,
  };

  return [
    // The uid is immutable, so the server rejects the save if the dashboard was deleted and created again meanwhile.
    ...toPatchOperations('/metadata', initialMeta.k8s?.uid ? { uid: initialMeta.k8s.uid } : {}),
    { op: 'add', path: '/spec', value: spec },
    ...toPatchOperations('/metadata/annotations', annotations),
    ...toPatchOperations('/metadata/labels', publish ? { [LabelKeyLifecycle]: undefined } : {}),
  ];
}

function getMissingMapOperations(
  operations: Operation[],
  { annotations, labels, resourceVersion }: ObjectMeta
): Operation[] {
  const missingPaths = Object.entries({ annotations, labels })
    .filter(([, map]) => !map)
    .map(([field]) => `/metadata/${field}`)
    .filter((path) => operations.some((operation) => operation.path.startsWith(`${path}/`)));
  if (missingPaths.length === 0) {
    return [];
  }
  return [
    { op: 'test', path: '/metadata/resourceVersion', value: resourceVersion },
    ...missingPaths.map<Operation>((path) => ({ op: 'add', path, value: {} })),
  ];
}

async function patchResource<T, S>(
  client: Pick<ResourceClient<T, S>, 'get' | 'patch'>,
  name: string,
  operations: Operation[],
  params?: ResourceClientWriteParams,
  requestOptions?: ResourceClientRequestOptions
): Promise<Resource<T, S>> {
  let missingMaps: Operation[] = [];
  for (let attempt = 1; ; attempt++) {
    try {
      return await client.patch(name, [...missingMaps, ...operations], params, requestOptions);
    } catch (error) {
      if (
        attempt === PATCH_ATTEMPTS ||
        !isApiMachineryError(error) ||
        error.status !== 422 ||
        error.data.details?.causes
      ) {
        throw error;
      }
      error.isHandled = true;
      missingMaps = getMissingMapOperations(operations, (await client.get(name)).metadata);
    }
  }
}

export async function patchDashboardResource<T extends object, S>(
  client: Pick<ResourceClient<T, S>, 'get' | 'patch'>,
  name: string,
  spec: T,
  command: SaveDashboardCommand<unknown>,
  params?: ResourceClientWriteParams
): Promise<Resource<T, S> | undefined> {
  const { initialMeta } = command;
  if (!initialMeta) {
    return undefined;
  }

  try {
    const operations = getDashboardPatch(spec, command, initialMeta);
    return await patchResource(client, name, operations, params, getRequestOptions(command));
  } catch (error) {
    if (!isApiMachineryError(error) || error.status !== 404) {
      throw error;
    }
    error.isHandled = true;
    return undefined;
  }
}
