import { HttpResponse, http } from 'msw';
import { act, getWrapper, render, screen, testWithFeatureToggles, waitFor } from 'test/test-utils';
import { byRole, byText } from 'testing-library-selector';

import { AppEvents } from '@grafana/data';
import { appEvents } from 'app/core/app_events';
import { configureStore } from 'app/store/configureStore';
import { AccessControlAction } from 'app/types/accessControl';

import { ALERTMANAGER_PROVIDED_ENTITY_TAGS, alertmanagerApi } from '../../api/alertmanagerApi';
import { setupMswServer } from '../../mockApi';
import { grantUserPermissions } from '../../mocks';
import { convertResponse } from '../../mocks/convertApi';
import {
  SYNC_SUCCEEDED_CONDITION,
  setupAutoSyncConfigWriteError,
  setupStatefulAutoSyncConfig,
} from '../../mocks/server/handlers/k8s/config.k8s';

import { PromoteConfirmModal, getPreviewState } from './PromoteConfirmModal';

const server = setupMswServer();

// Toasts render outside this tree, so assert on the notification calls instead.
const notify = { success: jest.fn(), warning: jest.fn(), error: jest.fn() };
jest.mock('app/core/copy/appNotification', () => ({
  useAppNotification: () => notify,
}));

// usePromoteStagedConfig reads the Config resource (for the ini-managed check) via the same
// flag-and-permission-gated query as the settings page. The flag alone isn't enough to read it —
// tests that need real data must also grantUserPermissions the config-read action themselves.
testWithFeatureToggles({ enable: ['alerting.syncExternalAlertmanager'] });

const stagedConfig = {
  identifier: 'config-min',
  alertmanager_config: 'route:\n  receiver: default\nreceivers:\n  - name: default\n',
  template_files: {},
};

const CONVERT_URL = '/api/convert/api/v1/alerts';
const PROMOTE_URL = '/api/convert/api/v1/alerts/:identifier/promote';

const ui = {
  mergeHeading: byText(/will merge into your live config/i),
  confirm: byRole('button', { name: /promote to live config/i }),
};

/** Dry-run response with a full merge preview and two renamed resources. */
function fullDryRunResponse() {
  return HttpResponse.json({
    status: 'success',
    stats: {
      added_receivers: ['a', 'b', 'c', 'd', 'e', 'f'],
      added_templates: ['t1', 't2', 't3', 't4'],
      added_time_intervals: ['i1', 'i2'],
      added_inhibition_rules: ['r1', 'r2', 'r3'],
      added_route: 'imported-prod',
    },
    rename_resources: {
      receivers: { 'pagerduty-critical': 'pagerduty-critical-1' },
      time_intervals: { weekends: 'weekends-1' },
    },
  });
}

describe('getPreviewState', () => {
  const validResult = { valid: true, renamedReceivers: [], renamedTimeIntervals: [] };
  const invalidResult = { valid: false, error: 'nope', renamedReceivers: [], renamedTimeIntervals: [] };

  it('reports loading while the dry-run is in flight, regardless of other fields', () => {
    expect(getPreviewState({ isLoading: true, isPreviewUnavailable: false })).toEqual({ kind: 'loading' });
  });

  it('reports unavailable for a dry-run error caused by a sync/permission gate', () => {
    expect(getPreviewState({ isLoading: false, error: 'blocked', isPreviewUnavailable: true })).toEqual({
      kind: 'unavailable',
    });
  });

  it('reports error for a dry-run failure unrelated to the preview gates', () => {
    expect(getPreviewState({ isLoading: false, error: 'server error', isPreviewUnavailable: false })).toEqual({
      kind: 'error',
      message: 'server error',
    });
  });

  it('reports invalid with the backend error when the dry-run succeeds but the config is invalid', () => {
    expect(getPreviewState({ isLoading: false, isPreviewUnavailable: false, result: invalidResult })).toEqual({
      kind: 'invalid',
      message: 'nope',
    });
  });

  it('reports valid with the result when the dry-run succeeds and the config can be promoted', () => {
    expect(getPreviewState({ isLoading: false, isPreviewUnavailable: false, result: validResult })).toEqual({
      kind: 'valid',
      result: validResult,
    });
  });

  it('reports idle before the dry-run has settled (no error, no result, not loading)', () => {
    expect(getPreviewState({ isLoading: false, isPreviewUnavailable: false })).toEqual({ kind: 'idle' });
  });
});

describe('PromoteConfirmModal', () => {
  let appEventsEmitSpy: jest.SpyInstance;

  beforeEach(() => {
    jest.clearAllMocks();
    appEventsEmitSpy = jest.spyOn(appEvents, 'emit').mockImplementation();
  });

  afterEach(() => {
    appEventsEmitSpy.mockRestore();
  });

  it('previews the merge impact and renamed resources from the dry-run, then promotes on confirm', async () => {
    let promoted = false;
    const importSources: Array<string | null> = [];
    server.use(
      http.post(CONVERT_URL, ({ request }) => {
        importSources.push(request.headers.get('X-Grafana-Alerting-Import-Source'));
        return fullDryRunResponse();
      }),
      http.post(PROMOTE_URL, ({ request }) => {
        importSources.push(request.headers.get('X-Grafana-Alerting-Import-Source'));
        promoted = true;
        return HttpResponse.json(convertResponse());
      })
    );

    const onDismiss = jest.fn();
    const { user } = render(<PromoteConfirmModal stagedConfig={stagedConfig} onDismiss={onDismiss} />);

    // Impact preview: a heading + one row per resource type present (only the types with a count).
    await ui.mergeHeading.find();
    const dialog = screen.getByRole('dialog');
    expect(dialog).toHaveTextContent('6 contact points added');
    expect(dialog).toHaveTextContent('4 templates added');
    expect(dialog).toHaveTextContent('2 time intervals added');
    expect(dialog).toHaveTextContent('3 inhibition rules added');
    expect(dialog).toHaveTextContent('1 route added');

    // Rename-to-avoid-conflicts list and the "rules already active" note.
    expect(dialog).toHaveTextContent('Renamed to avoid conflicts');
    expect(dialog).toHaveTextContent('pagerduty-critical-1');
    expect(dialog).toHaveTextContent('weekends-1');
    expect(dialog).toHaveTextContent(/already active as Grafana-managed rules/i);

    // Confirm merges via the dedicated promote endpoint and closes the modal.
    await waitFor(() => expect(ui.confirm.get()).toBeEnabled());
    await user.click(ui.confirm.get());

    await waitFor(() => expect(onDismiss).toHaveBeenCalled());
    expect(promoted).toBe(true);
    // Both the preview dry run and the promote come from the settings page.
    expect(importSources).toEqual(['import_settings', 'import_settings']);
  });

  it('clears the configured auto-sync datasource after promoting a sync-managed config', async () => {
    const { getStored } = setupStatefulAutoSyncConfig(server, { specUid: 'mimir-uid' });
    server.use(
      http.post(CONVERT_URL, fullDryRunResponse),
      http.post(PROMOTE_URL, () => HttpResponse.json(convertResponse()))
    );

    const onDismiss = jest.fn();
    const { user } = render(<PromoteConfirmModal stagedConfig={stagedConfig} isSyncManaged onDismiss={onDismiss} />);

    await waitFor(() => expect(ui.confirm.get()).toBeEnabled());
    await user.click(ui.confirm.get());

    // Empty spec is the "clear it" convention; without it auto-sync stays reported as active and
    // the convert API keeps rejecting notification imports.
    await waitFor(() => expect(getStored().spec.externalAlertmanagerSync).toEqual({}));
    expect(notify.success).toHaveBeenCalled();
    expect(onDismiss).toHaveBeenCalled();
  });

  it('refreshes the Alertmanager entity caches after clearing auto-sync', async () => {
    setupStatefulAutoSyncConfig(server, { specUid: 'mimir-uid' });
    server.use(
      http.post(CONVERT_URL, fullDryRunResponse),
      http.post(PROMOTE_URL, () => HttpResponse.json(convertResponse()))
    );
    const store = configureStore();
    const dispatchSpy = jest.spyOn(store, 'dispatch');

    const onDismiss = jest.fn();
    const { user } = render(<PromoteConfirmModal stagedConfig={stagedConfig} isSyncManaged onDismiss={onDismiss} />, {
      wrapper: getWrapper({ store, renderWithRouter: true }),
    });

    await waitFor(() => expect(ui.confirm.get()).toBeEnabled());
    await user.click(ui.confirm.get());
    await waitFor(() => expect(onDismiss).toHaveBeenCalled());

    const invalidatedTagSets = dispatchSpy.mock.calls
      .map(([action]) => action)
      .filter((action) => alertmanagerApi.util.invalidateTags.match(action))
      .map((action) => action.payload);
    expect(invalidatedTagSets).toEqual([[...ALERTMANAGER_PROVIDED_ENTITY_TAGS]]);
  });

  it('leaves the auto-sync configuration alone when the staged config is not sync-managed', async () => {
    const { patchSpy } = setupStatefulAutoSyncConfig(server, { specUid: 'mimir-uid' });
    server.use(
      http.post(CONVERT_URL, fullDryRunResponse),
      http.post(PROMOTE_URL, () => HttpResponse.json(convertResponse()))
    );

    const onDismiss = jest.fn();
    const { user } = render(<PromoteConfirmModal stagedConfig={stagedConfig} onDismiss={onDismiss} />);

    await waitFor(() => expect(ui.confirm.get()).toBeEnabled());
    await user.click(ui.confirm.get());

    await waitFor(() => expect(onDismiss).toHaveBeenCalled());
    expect(patchSpy).not.toHaveBeenCalled();
  });

  it('reports a promote that succeeded but could not clear auto-sync as a warning, not a failure', async () => {
    server.use(
      http.post(CONVERT_URL, fullDryRunResponse),
      http.post(PROMOTE_URL, () => HttpResponse.json(convertResponse()))
    );
    setupAutoSyncConfigWriteError(server, { code: 500, message: 'etcdserver: request timed out' });

    const onDismiss = jest.fn();
    const { user } = render(<PromoteConfirmModal stagedConfig={stagedConfig} isSyncManaged onDismiss={onDismiss} />);

    await waitFor(() => expect(ui.confirm.get()).toBeEnabled());
    await user.click(ui.confirm.get());

    await waitFor(() => expect(notify.warning).toHaveBeenCalled());
    expect(notify.error).not.toHaveBeenCalled();
    expect(notify.success).not.toHaveBeenCalled();
    expect(onDismiss).toHaveBeenCalled();
  });

  it('reports auto-sync as still active, not off, when grafana.ini stays authoritative despite a successful clear', async () => {
    // Needed for usePromoteStagedConfig's own read of the Config resource — without it the
    // query is skipped and the ini check can never see a status to read.
    grantUserPermissions([AccessControlAction.ActionAlertingNotificationsConfigRead]);
    // Ini-managed: spec is dormant, so admission lets the clear through, but status keeps
    // reporting the ini datasource as synced — clearing it never actually stops the sync.
    const { getStored } = setupStatefulAutoSyncConfig(server, {
      specUid: 'mimir-uid',
      statusUid: 'mimir-uid',
      origin: 'ini',
      condition: SYNC_SUCCEEDED_CONDITION,
    });
    server.use(
      http.post(CONVERT_URL, fullDryRunResponse),
      http.post(PROMOTE_URL, () => HttpResponse.json(convertResponse()))
    );

    const onDismiss = jest.fn();
    const { user } = render(<PromoteConfirmModal stagedConfig={stagedConfig} isSyncManaged onDismiss={onDismiss} />);

    await waitFor(() => expect(ui.confirm.get()).toBeEnabled());
    await user.click(ui.confirm.get());

    // The clear itself succeeds (spec goes empty) — it's still-ini-authoritative status that
    // makes this a warning, not the write failing.
    await waitFor(() => expect(getStored().spec.externalAlertmanagerSync).toEqual({}));
    expect(notify.warning).toHaveBeenCalled();
    expect(notify.error).not.toHaveBeenCalled();
    expect(notify.success).not.toHaveBeenCalled();
    expect(onDismiss).toHaveBeenCalled();
  });

  it('surfaces a validation error and keeps promote disabled when the dry-run is invalid', async () => {
    server.use(
      http.post(CONVERT_URL, () => HttpResponse.json(convertResponse({ status: 'error', error: 'invalid config' })))
    );

    const onDismiss = jest.fn();
    render(<PromoteConfirmModal stagedConfig={stagedConfig} onDismiss={onDismiss} />);

    expect(await screen.findByText(/can.t be promoted/i)).toBeInTheDocument();
    expect(screen.getByText('invalid config')).toBeInTheDocument();
    expect(ui.confirm.get()).toBeDisabled();
    expect(onDismiss).not.toHaveBeenCalled();
  });

  it.each([
    ['a sync gate', 409],
    ['a stricter preview-only permission check', 403],
  ])('allows promote when the dry-run preview is blocked by %s (%d)', async (_reason, status) => {
    server.use(
      http.post(CONVERT_URL, () => HttpResponse.json({ message: 'blocked' }, { status })),
      http.post(PROMOTE_URL, () => HttpResponse.json(convertResponse()))
    );

    const onDismiss = jest.fn();
    const { user } = render(<PromoteConfirmModal stagedConfig={stagedConfig} onDismiss={onDismiss} />);

    expect(await screen.findByText(/couldn.t preview the promotion impact/i)).toBeInTheDocument();
    expect(screen.queryByText(/couldn.t check the promotion impact/i)).not.toBeInTheDocument();
    await waitFor(() => expect(ui.confirm.get()).toBeEnabled());

    // backendSrv schedules its global toast 50ms after a failed request settles, so give it a
    // chance to fire before asserting it didn't.
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 100));
    });

    expect(appEventsEmitSpy).not.toHaveBeenCalledWith(AppEvents.alertWarning, expect.anything());
    expect(appEventsEmitSpy).not.toHaveBeenCalledWith(AppEvents.alertError, expect.anything());

    await user.click(ui.confirm.get());
    await waitFor(() => expect(onDismiss).toHaveBeenCalled());
  });

  it('keeps promote disabled and shows the error banner for a dry-run failure unrelated to the preview gates', async () => {
    server.use(http.post(CONVERT_URL, () => HttpResponse.json({ message: 'server error' }, { status: 500 })));

    const onDismiss = jest.fn();
    render(<PromoteConfirmModal stagedConfig={stagedConfig} onDismiss={onDismiss} />);

    expect(await screen.findByText(/couldn.t check the promotion impact/i)).toBeInTheDocument();
    expect(ui.confirm.get()).toBeDisabled();
    expect(onDismiss).not.toHaveBeenCalled();
  });
});
