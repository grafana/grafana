import { applyPatch, type Operation } from 'fast-json-patch';

import { config } from '@grafana/runtime';
import { type Dashboard } from '@grafana/schema';
import { type Spec as DashboardV2Spec, type Status } from '@grafana/schema/apis/dashboard.grafana.app/v2';
import { setTestFlags } from '@grafana/test-utils/unstable';
import {
  AnnoKeyFolder,
  AnnoKeyMessage,
  AnnoKeySavedFromUI,
  DeprecatedInternalId,
  LabelKeyLifecycle,
  LifecycleDraft,
  type Resource,
} from 'app/features/apiserver/types';
import { type DashboardDataDTO, type DashboardMeta } from 'app/types/dashboard';

import {
  failedFromVersion,
  getDashboardsApiVersion,
  getFailedVersion,
  isDashboardResource,
  isDashboardV0Spec,
  isDashboardV1Resource,
  isDashboardV1Spec,
  isDashboardV2Resource,
  isDashboardV2Spec,
  isV1ClassicDashboard,
  isV1DashboardCommand,
  isV2DashboardCommand,
  patchDashboardResource,
  restoreDashboardResource,
} from './utils';

// Test data constants
const v1Spec: Dashboard = { title: 'Test', panels: [], schemaVersion: 1 };
const v2Spec = { elements: {}, layout: {} };
const v1Resource = { kind: 'DashboardWithAccessInfo', spec: v1Spec, metadata: { name: 'test' } };
const v2Resource = { kind: 'DashboardWithAccessInfo', spec: v2Spec, metadata: { name: 'test' } };

function createTestResource(
  spec: Dashboard | DashboardV2Spec | DashboardDataDTO,
  status?: Status
): Resource<Dashboard | DashboardV2Spec | DashboardDataDTO, Status> {
  return {
    apiVersion: 'v1',
    kind: 'Dashboard',
    metadata: { name: 'test', namespace: 'default', resourceVersion: '1', creationTimestamp: '2024-01-01T00:00:00Z' },
    spec,
    status,
  };
}

describe('spec type guards handle unknown inputs safely', () => {
  describe('isDashboardV2Spec', () => {
    it.each([
      ['v2 spec', v2Spec, true],
      ['v1 spec', v1Spec, false],
      ['null', null, false],
      ['undefined', undefined, false],
      ['string', 'string', false],
      ['number', 123, false],
      ['array', [], false],
    ])('%s returns %s', (_name, input, expected) => {
      expect(isDashboardV2Spec(input)).toBe(expected);
    });
  });

  describe('isDashboardV1Spec', () => {
    it.each([
      ['v1 spec', v1Spec, true],
      ['v2 spec', v2Spec, false],
      ['object without title', { panels: [] }, false],
      ['null', null, false],
    ])('%s returns %s', (_name, input, expected) => {
      expect(isDashboardV1Spec(input)).toBe(expected);
    });
  });

  it('isDashboardV0Spec distinguishes v0/v1 from v2', () => {
    expect(isDashboardV0Spec({ title: 'Test' } as DashboardDataDTO)).toBe(true);
    expect(isDashboardV0Spec({ elements: {} } as DashboardV2Spec)).toBe(false);
  });
});

describe('resource type guards handle unknown inputs safely', () => {
  describe('isDashboardResource', () => {
    it.each([
      ['valid k8s resource', v1Resource, true],
      ['valid k8s resource with kind Dashboard', { kind: 'Dashboard', spec: v1Spec }, true],
      ['missing spec', { kind: 'DashboardWithAccessInfo' }, false],
      ['plain dashboard', v1Spec, false],
      ['null', null, false],
      ['undefined', undefined, false],
    ])('%s returns %s', (_name, input, expected) => {
      expect(isDashboardResource(input)).toBe(expected);
    });
  });

  it.each([
    ['isDashboardV2Resource', isDashboardV2Resource, v2Resource, v1Resource],
    ['isDashboardV1Resource', isDashboardV1Resource, v1Resource, v2Resource],
  ])('%s correctly identifies resources', (_name, guard, matching, nonMatching) => {
    expect(guard(matching)).toBe(true);
    expect(guard(nonMatching)).toBe(false);
    expect(guard({ elements: {} })).toBe(false); // plain objects are not resources
  });
});

describe('command type guards', () => {
  it.each([
    ['v1 command', { dashboard: v1Spec as Dashboard }, true, false],
    ['v2 command', { dashboard: v2Spec as DashboardV2Spec }, false, true],
  ])('%s: isV1=%s, isV2=%s', (_name, cmd, isV1, isV2) => {
    expect(isV1DashboardCommand(cmd)).toBe(isV1);
    expect(isV2DashboardCommand(cmd)).toBe(isV2);
  });

  it('isV1ClassicDashboard distinguishes dashboard types', () => {
    expect(isV1ClassicDashboard(v1Spec)).toBe(true);
    expect(isV1ClassicDashboard(v2Spec as DashboardV2Spec)).toBe(false);
  });
});

describe('conversion status helpers', () => {
  it('getFailedVersion returns storedVersion only when failed', () => {
    const failed = createTestResource(v1Spec, { conversion: { failed: true, storedVersion: 'v1alpha1' } });
    const success = createTestResource(v1Spec, { conversion: { failed: false, storedVersion: 'v1alpha1' } });
    const noStatus = createTestResource(v1Spec);

    expect(getFailedVersion(failed)).toBe('v1alpha1');
    expect(getFailedVersion(success)).toBeUndefined();
    expect(getFailedVersion(noStatus)).toBeUndefined();
  });

  it.each([
    [['v1'], 'v1alpha1', true],
    [['v1', 'v2'], 'v2beta1', true],
    [['v1'], 'v2alpha1', false],
  ])('failedFromVersion with prefixes %s and version %s returns %s', (prefixes, version, expected) => {
    const item = createTestResource(v1Spec, { conversion: { failed: true, storedVersion: version } });
    expect(failedFromVersion(item, prefixes)).toBe(expected);
  });

  it('failedFromVersion returns false when conversion did not fail', () => {
    const item = createTestResource(v1Spec, { conversion: { failed: false, storedVersion: 'v1alpha1' } });
    expect(failedFromVersion(item, ['v1'])).toBe(false);
  });
});

describe('getDashboardsApiVersion', () => {
  afterEach(() => {
    setTestFlags({});
  });

  it.each([
    [{ dashboardNewLayouts: false }, undefined, 'unified'],
    [{}, 'v1', 'v1'],
    [{}, 'v2', 'v2'],
    [{ dashboardNewLayouts: true }, undefined, 'v2'],
  ])('with toggles %j and responseFormat %s returns %s', (toggles, responseFormat, expected) => {
    setTestFlags(toggles);
    expect(getDashboardsApiVersion(responseFormat as 'v1' | 'v2' | undefined)).toBe(expected);
  });
});

describe('restoreDashboardResource', () => {
  const resource = {
    apiVersion: 'dashboard.grafana.app/v2',
    kind: 'Dashboard',
    metadata: {
      name: 'dash-uid',
      resourceVersion: '7',
      creationTimestamp: '1',
      labels: { [DeprecatedInternalId]: '42' },
    },
    spec: v2Spec,
  } as Resource<DashboardV2Spec>;

  // Shape the apiserver uses for a rejected write: a Status body on an HTTP error.
  function statusError(reason: string, message: string) {
    return { status: 409, data: { kind: 'Status', status: 'Failure', reason, message } };
  }

  it('keeps the legacy ID when the restore succeeds', async () => {
    const created = { ...resource };
    const create = jest.fn().mockResolvedValue(created);

    await expect(restoreDashboardResource({ create }, resource)).resolves.toBe(created);
    expect(create).toHaveBeenCalledTimes(1);
    expect(create.mock.calls[0][0].metadata.labels).toEqual({ [DeprecatedInternalId]: '42' });
  });

  it('retries without the legacy ID when another dashboard holds it', async () => {
    const created = { ...resource };
    const conflict = statusError('Conflict', 'deprecatedInternalID=42 is already in use');
    const create = jest.fn().mockRejectedValueOnce(conflict).mockResolvedValueOnce(created);

    await expect(restoreDashboardResource({ create }, resource)).resolves.toBe(created);

    expect(create).toHaveBeenCalledTimes(2);
    const retryPayload = create.mock.calls[1][0];
    expect(retryPayload.metadata.labels).toEqual({});
    expect(retryPayload.metadata.resourceVersion).toBe('');
    // The caller's resource must not be mutated by the retry.
    expect(resource.metadata.labels).toEqual({ [DeprecatedInternalId]: '42' });
    // BackendSrv raises a toast for any rejection that is not marked handled.
    expect(conflict).toHaveProperty('isHandled', true);
  });

  it('does not retry when the target folder is being deleted', async () => {
    const terminating = {
      status: 409,
      data: {
        kind: 'Status',
        status: 'Failure',
        reason: 'Conflict',
        message: 'folder "f" is being deleted, so its folder tree cannot change',
        details: {
          causes: [
            { reason: 'FolderTerminating', message: 'folder "f" is being deleted, so its folder tree cannot change' },
          ],
        },
      },
    };
    const create = jest.fn().mockRejectedValue(terminating);

    await expect(restoreDashboardResource({ create }, resource)).rejects.toBe(terminating);
    expect(create).toHaveBeenCalledTimes(1);
  });

  it('does not retry when the name is still taken', async () => {
    const alreadyExists = statusError('AlreadyExists', 'dashboards.dashboard.grafana.app "dash-uid" already exists');
    const create = jest.fn().mockRejectedValue(alreadyExists);

    await expect(restoreDashboardResource({ create }, resource)).rejects.toBe(alreadyExists);
    expect(create).toHaveBeenCalledTimes(1);
  });
});

describe('patchDashboardResource', () => {
  const { versionString } = config.buildInfo;
  const spec: Dashboard = { title: 'Edited', panels: [], schemaVersion: 1 };

  beforeEach(() => {
    config.buildInfo.versionString = 'Grafana v13';
  });

  afterEach(() => {
    config.buildInfo.versionString = versionString;
  });

  function createError(status: number, details = {}): { status: number; data: object; isHandled?: boolean } {
    return { status, data: { kind: 'Status', status: 'Failure', details } };
  }

  function setup(metadata: { annotations?: Record<string, string>; labels?: Record<string, string> }) {
    let stored: Resource<Dashboard> = {
      apiVersion: 'dashboard.grafana.app/v1',
      kind: 'Dashboard',
      metadata: { name: 'dash-uid', resourceVersion: '1', creationTimestamp: '1', ...metadata },
      spec: { title: 'Original', panels: [{ type: 'text' }], schemaVersion: 1, tags: ['old'] },
    };
    return {
      get: jest.fn(async () => stored),
      patch: jest.fn(async (_name: string, operations: Operation[]) => {
        try {
          stored = applyPatch(stored, operations, true, false).newDocument;
        } catch {
          throw createError(422);
        }
        return stored;
      }),
      updateAnnotations: (annotations: Record<string, string>) => {
        stored = { ...stored, metadata: { ...stored.metadata, annotations, resourceVersion: '2' } };
      },
    };
  }

  function createMeta(
    folderUid?: string,
    annotations?: Record<string, string>,
    labels?: Record<string, string>
  ): DashboardMeta {
    return { folderUid, k8s: { name: 'dash-uid', annotations, labels } };
  }

  it('replaces the spec and keeps metadata that changed elsewhere after the edit started', async () => {
    const initialMeta = createMeta(
      'folder-a',
      { [AnnoKeyFolder]: 'folder-a', 'example.com/state': 'pending', 'example.com/removed': 'yes' },
      { team: 'a' }
    );
    const client = setup({
      annotations: { [AnnoKeyFolder]: 'folder-b', 'example.com/state': 'completed', 'example.com/added': 'yes' },
      labels: { team: 'b', env: 'prod' },
    });

    const saved = await patchDashboardResource(client, 'dash-uid', spec, {
      dashboard: spec,
      folderUid: 'folder-a',
      k8s: initialMeta.k8s,
      initialMeta,
    });

    expect(saved?.spec).toEqual({ title: 'Edited', panels: [], schemaVersion: 1 });
    expect(saved?.metadata).toEqual({
      name: 'dash-uid',
      resourceVersion: '1',
      creationTimestamp: '1',
      annotations: {
        [AnnoKeyFolder]: 'folder-b',
        'example.com/state': 'completed',
        'example.com/added': 'yes',
        [AnnoKeySavedFromUI]: 'Grafana v13',
      },
      labels: { team: 'b', env: 'prod' },
    });
  });

  it('writes the metadata that was changed in the editor', async () => {
    const annotations = { [AnnoKeyFolder]: 'folder-a', 'example.com/changed': '1', 'example.com/removed': '1' };
    const labels = { [LabelKeyLifecycle]: LifecycleDraft, team: 'a' };
    const client = setup({ annotations, labels });

    const saved = await patchDashboardResource(client, 'dash-uid', spec, {
      dashboard: spec,
      folderUid: 'folder-b',
      message: 'Move and publish',
      publish: true,
      k8s: createMeta('folder-a', { [AnnoKeyFolder]: 'folder-a', 'example.com/changed': '2' }, labels).k8s,
      initialMeta: createMeta('folder-a', annotations, labels),
    });

    expect(saved?.metadata.annotations).toEqual({
      [AnnoKeyFolder]: 'folder-b',
      'example.com/changed': '2',
      [AnnoKeyMessage]: 'Move and publish',
      [AnnoKeySavedFromUI]: 'Grafana v13',
    });
    expect(saved?.metadata.labels).toEqual({ team: 'a' });
  });

  it('removes an annotation in the editor that is already gone from the server', async () => {
    const client = setup({ annotations: { 'example.com/kept': '1' } });

    const saved = await patchDashboardResource(client, 'dash-uid', spec, {
      dashboard: spec,
      k8s: createMeta(undefined, { 'example.com/kept': '1' }).k8s,
      initialMeta: createMeta(undefined, { 'example.com/kept': '1', 'example.com/removed': '1' }),
    });

    expect(saved?.metadata.annotations).toEqual({
      'example.com/kept': '1',
      [AnnoKeySavedFromUI]: 'Grafana v13',
    });
  });

  it('clears the message of the previous save when saving without one', async () => {
    const initialMeta = createMeta(undefined, {});
    const client = setup({ annotations: { [AnnoKeyMessage]: 'Previous save' } });

    const saved = await patchDashboardResource(client, 'dash-uid', spec, {
      dashboard: spec,
      message: '',
      k8s: initialMeta.k8s,
      initialMeta,
    });

    expect(saved?.metadata.annotations).toEqual({ [AnnoKeySavedFromUI]: 'Grafana v13' });
  });

  it.each([
    { passed: 'no metadata', k8s: undefined },
    { passed: 'only the name', k8s: { name: 'dash-uid' } },
  ])('keeps annotations and labels when the caller passes $passed', async ({ k8s }) => {
    const annotations = { 'example.com/state': 'completed' };
    const client = setup({ annotations, labels: { team: 'a' } });

    const saved = await patchDashboardResource(client, 'dash-uid', spec, {
      dashboard: spec,
      k8s,
      initialMeta: createMeta(undefined, annotations, { team: 'a' }),
    });

    expect(saved?.metadata.annotations).toEqual({ ...annotations, [AnnoKeySavedFromUI]: 'Grafana v13' });
    expect(saved?.metadata.labels).toEqual({ team: 'a' });
  });

  it('needs a single request when a dashboard loaded without annotations gained some since', async () => {
    const client = setup({ annotations: { 'example.com/state': 'completed' } });

    const saved = await patchDashboardResource(client, 'dash-uid', spec, { dashboard: spec, initialMeta: {} });

    expect(saved?.metadata.annotations).toEqual({
      'example.com/state': 'completed',
      [AnnoKeySavedFromUI]: 'Grafana v13',
    });
    expect(client.patch).toHaveBeenCalledTimes(1);
    expect(client.get).not.toHaveBeenCalled();
  });

  it.each([
    { scenario: 'never had any', loaded: undefined },
    { scenario: 'lost them after the edit started', loaded: { 'example.com/state': 'pending' } },
  ])('saves a dashboard that has no annotations on the server because it $scenario', async ({ loaded }) => {
    const initialMeta = createMeta(undefined, loaded);
    const client = setup({});

    const saved = await patchDashboardResource(client, 'dash-uid', spec, {
      dashboard: spec,
      k8s: initialMeta.k8s,
      initialMeta,
    });

    expect(saved?.spec).toEqual({ title: 'Edited', panels: [], schemaVersion: 1 });
    expect(saved?.metadata).toEqual({
      name: 'dash-uid',
      resourceVersion: '1',
      creationTimestamp: '1',
      annotations: { [AnnoKeySavedFromUI]: 'Grafana v13' },
    });
  });

  it('publishes a draft that has no labels on the server anymore', async () => {
    const annotations = { 'example.com/state': 'completed' };
    const initialMeta = createMeta(undefined, annotations, { [LabelKeyLifecycle]: LifecycleDraft });
    const client = setup({ annotations });

    const saved = await patchDashboardResource(client, 'dash-uid', spec, {
      dashboard: spec,
      publish: true,
      k8s: initialMeta.k8s,
      initialMeta,
    });

    expect(saved?.metadata.annotations).toEqual({ ...annotations, [AnnoKeySavedFromUI]: 'Grafana v13' });
    expect(saved?.metadata.labels).toEqual({});
  });

  it('leaves a draft label alone that another client restored after the dashboard was published', async () => {
    const labels = { [LabelKeyLifecycle]: LifecycleDraft };
    const client = setup({ annotations: {}, labels });

    const saved = await patchDashboardResource(client, 'dash-uid', spec, {
      dashboard: spec,
      k8s: createMeta(undefined, {}, {}).k8s,
      initialMeta: createMeta(undefined, {}, labels),
    });

    expect(saved?.metadata.labels).toEqual(labels);
  });

  it('keeps annotations that another client adds while the save adds the missing map', async () => {
    const client = setup({});
    const stored = await client.get();
    client.get.mockImplementationOnce(async () => {
      client.updateAnnotations({ 'example.com/state': 'completed' });
      return stored;
    });

    const saved = await patchDashboardResource(client, 'dash-uid', spec, { dashboard: spec, initialMeta: {} });

    expect(saved?.metadata.annotations).toEqual({
      'example.com/state': 'completed',
      [AnnoKeySavedFromUI]: 'Grafana v13',
    });
  });

  it('gives up after three attempts when the dashboard changes before each of them', async () => {
    const client = setup({});
    client.patch.mockRejectedValue(createError(422));

    await expect(
      patchDashboardResource(client, 'dash-uid', spec, { dashboard: spec, initialMeta: {} })
    ).rejects.toMatchObject({ status: 422 });
    expect(client.patch).toHaveBeenCalledTimes(3);
  });

  it('sends the uid of the opened dashboard so a recreated one is not overwritten', async () => {
    const client = setup({ annotations: {} });
    const k8s = { name: 'dash-uid', uid: 'opened-uid' };

    await patchDashboardResource(client, 'dash-uid', spec, { dashboard: spec, k8s, initialMeta: { k8s } });

    expect(client.patch.mock.calls[0][1]).toContainEqual({ op: 'add', path: '/metadata/uid', value: 'opened-uid' });
  });

  it('sends the uid from the last save when that save created the dashboard again', async () => {
    const client = setup({ annotations: {} });

    await patchDashboardResource(client, 'dash-uid', spec, {
      dashboard: spec,
      k8s: { name: 'dash-uid', uid: 'opened-uid' },
      initialMeta: { k8s: { name: 'dash-uid', uid: 'created-uid' } },
    });

    expect(client.patch.mock.calls[0][1]).toContainEqual({ op: 'add', path: '/metadata/uid', value: 'created-uid' });
  });

  it('reports a dashboard that the server finds invalid without another attempt', async () => {
    const invalid = createError(422, { causes: [{ field: 'spec.title', message: 'Required value' }] });
    const client = { get: jest.fn(), patch: jest.fn().mockRejectedValue(invalid) };

    await expect(patchDashboardResource(client, 'dash-uid', spec, { dashboard: spec, initialMeta: {} })).rejects.toBe(
      invalid
    );
    expect(client.patch).toHaveBeenCalledTimes(1);
    expect(client.get).not.toHaveBeenCalled();
    expect(invalid).not.toHaveProperty('isHandled');
  });

  it.each([
    { scenario: 'no longer exists', patchStatus: 404, handled: [true, undefined] },
    { scenario: 'is deleted before another attempt', patchStatus: 422, handled: [true, true] },
  ])('leaves the save to the caller when the dashboard $scenario', async ({ patchStatus, handled }) => {
    const errors = [createError(patchStatus), createError(404)];
    const client = {
      patch: jest.fn().mockRejectedValue(errors[0]),
      get: jest.fn().mockRejectedValue(errors[1]),
    };

    await expect(
      patchDashboardResource(client, 'dash-uid', spec, { dashboard: spec, initialMeta: {} })
    ).resolves.toBeUndefined();
    expect(errors.map((error) => error.isHandled)).toEqual(handled);
  });

  it('leaves the save to the caller when the metadata the edit started from is unknown', async () => {
    const client = setup({ annotations: { 'example.com/state': 'completed' } });

    await expect(patchDashboardResource(client, 'dash-uid', spec, { dashboard: spec })).resolves.toBeUndefined();
    expect(client.patch).not.toHaveBeenCalled();
  });
});
