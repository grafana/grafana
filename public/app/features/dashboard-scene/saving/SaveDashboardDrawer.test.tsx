import { act, cleanup, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { isEqual } from 'lodash';
import { TestProvider } from 'test/helpers/TestProvider';
import { byTestId, byText } from 'testing-library-selector';

import { selectors } from '@grafana/e2e-selectors';
import { config, type FetchError, locationService, reportInteraction } from '@grafana/runtime';
import { ConstantVariable, sceneGraph, SceneRefreshPicker, VizPanel } from '@grafana/scenes';
import { defaultSpec, type Spec as DashboardV2Spec } from '@grafana/schema/apis/dashboard.grafana.app/v2';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { type RepositoryView } from 'app/api/clients/provisioning/v0alpha1';
import { type CorsWorker } from 'app/core/utils/CorsWorker';
import {
  AnnoKeyManagerKind,
  AnnoKeyUseCrossDashboardVariables,
  ManagerKind,
  type MetaStatus,
  LabelKeyLifecycle,
  LifecycleDraft,
} from 'app/features/apiserver/types';
import {
  type DashboardRepositoryView,
  useDashboardRepositoryView,
} from 'app/features/provisioning/hooks/useDashboardRepositoryView';
import { RepoViewStatus } from 'app/features/provisioning/hooks/useGetResourceRepositoryView';
import { type SaveDashboardResponseDTO } from 'app/types/dashboard';

import { savesPendingChanges } from '../lifecycle/pendingChangesSave';
import { DashboardOverlay } from '../scene/DashboardOverlay';
import { type DashboardScene } from '../scene/DashboardScene';
import { AutoGridLayoutManager } from '../scene/layout-auto-grid/AutoGridLayoutManager';
import { type DashboardSceneState } from '../scene/types/dashboard';
import { transformSaveModelSchemaV2ToScene } from '../serialization/transformSaveModelSchemaV2ToScene';
import { transformSaveModelToScene } from '../serialization/transformSaveModelToScene';
import { transformSceneToSaveModel } from '../serialization/transformSceneToSaveModel';
import { transformSceneToSaveModelSchemaV2 } from '../serialization/transformSceneToSaveModelSchemaV2';
import { JsonModelEditView } from '../settings/JsonModelEditView';
import { createDeferred } from '../utils/test-utils';

import { type SaveDashboardDrawer } from './SaveDashboardDrawer';
import { createWorker } from './createDetectChangesWorker';
import { registerDraftDashboardExtension } from './enterprise-components/DraftDashboardExtension';
import {
  registerSaveAsTemplateForm,
  type SaveAsTemplateFormProps,
} from './enterprise-components/SaveAsTemplateFormExtension';
import {
  registerSaveDashboardTemplateForm,
  type SaveDashboardTemplateFormProps,
} from './enterprise-components/SaveDashboardTemplateFormExtension';
import { type DashboardChangesRequest, type DashboardChangesResponse } from './shared';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  reportInteraction: jest.fn(),
}));

jest.mock('./createDetectChangesWorker', () => ({
  createWorker: jest.fn(() => jest.requireActual('./__mocks__/createDetectChangesWorker').createWorker()),
}));

afterEach(() => {
  jest
    .mocked(createWorker)
    .mockReset()
    .mockImplementation(jest.requireActual('./__mocks__/createDetectChangesWorker').createWorker);
});

jest.mock('app/features/manage-dashboards/services/ValidationSrv', () => ({
  validationSrv: {
    validateNewDashboardName: () => true,
  },
}));

// Stub the diff so tests can read the modified JSON directly
jest.mock('app/core/components/DiffViewer/DiffViewer', () => ({
  DiffViewer: ({ modified }: { modified: string }) => <div data-testid="schema-diff-editor" data-modified={modified} />,
}));

const saveDashboardMutationMock = jest.fn();

jest.mock('app/features/browse-dashboards/api/browseDashboardsAPI', () => ({
  ...jest.requireActual('app/features/browse-dashboards/api/browseDashboardsAPI'),
  useSaveDashboardMutation: () => [saveDashboardMutationMock],
}));

jest.mock('app/features/provisioning/hooks/useDashboardRepositoryView', () => {
  const actual = jest.requireActual('app/features/provisioning/hooks/useDashboardRepositoryView');
  return { ...actual, useDashboardRepositoryView: jest.fn(actual.useDashboardRepositoryView) };
});

jest.mock('app/features/provisioning/components/Dashboards/SaveProvisionedDashboard', () => ({
  SaveProvisionedDashboard: ({ view }: { view: DashboardRepositoryView }) => (
    <div data-testid="provisioned-form" data-held={String(view.isHeld)} />
  ),
}));

jest.mock('../lifecycle/pendingChangesSave', () => ({
  ...jest.requireActual('../lifecycle/pendingChangesSave'),
  savesPendingChanges: jest.fn(() => false),
}));

jest.mock('../lifecycle/SavePendingChangesForm', () => ({
  SavePendingChangesForm: () => <div data-testid="pending-changes-form" />,
}));

jest.mock('app/features/dashboard/api/dashboard_api', () => ({
  ...jest.requireActual('app/features/dashboard/api/dashboard_api'),
  getDashboardAPI: jest.fn().mockResolvedValue({
    getDashboardDTO: jest.fn().mockResolvedValue({
      apiVersion: 'dashboard.grafana.app/v2beta1',
      kind: 'Dashboard',
      metadata: {},
      spec: {},
    }),
  }),
}));

const ui = {
  saveDashbordText: byText('Save dashboard'),
  saveVariablesCheckbox: byTestId(selectors.pages.SaveDashboardModal.saveVariables),
  variablesWarningAlert: byTestId(selectors.pages.SaveDashboardModal.variablesWarningAlert),
};

describe('SaveDashboardDrawer', () => {
  beforeEach(() => {
    const worker = createWorker();
    jest.mocked(worker.postMessage).mockImplementation(({ initial, changed, generation }: DashboardChangesRequest) => {
      worker.onmessage?.(new MessageEvent('message', { data: { generation, hasChanges: !isEqual(initial, changed) } }));
    });
  });

  describe('when background checks are pending', () => {
    let provisioningEnabled = config.provisioningEnabled;

    beforeEach(() => {
      provisioningEnabled = config.provisioningEnabled;
      config.provisioningEnabled = false;
      saveDashboardMutationMock.mockReset();
    });

    afterEach(() => {
      cleanup();
      cleanUp();
      cleanUp = () => {};
      config.provisioningEnabled = provisioningEnabled;
      jest.restoreAllMocks();
    });

    it.each(
      [
        { isNew: false, isV2: false },
        { isNew: true, isV2: false },
        { isNew: false, isV2: true },
        { isNew: true, isV2: true },
      ].flatMap((scenario) => ['', 'Saved description'].map((description) => ({ ...scenario, description })))
    )(
      'when an old check replies after saving (first save: $isNew, schema v2: $isV2, description: "$description"), the dashboard stays clean',
      async ({ isNew, isV2, description }) => {
        const worker = buildControlledWorker();
        const { dashboard, openAndRender } = setup(undefined, isV2);
        const user = userEvent.setup();

        dashboard.setState({
          uid: isNew ? '' : dashboard.state.uid,
          title: 'Original title',
          tags: ['source-tag'],
          meta: isNew ? { ...dashboard.state.meta, k8s: undefined } : dashboard.state.meta,
        });
        const oldRequest = worker.postMessage.mock.calls.at(-1)![0];

        await openAndRender({ saveAsCopy: !isNew });
        await user.clear(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveAsTitleInput));
        await user.type(
          screen.getByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveAsTitleInput),
          'Saved title'
        );
        const descriptionInput = screen.getByRole('textbox', { name: 'Save dashboard description field' });
        await user.clear(descriptionInput);
        if (description) {
          await user.type(descriptionInput, description);
        }
        mockSaveDashboard();

        await waitFor(() =>
          expect(screen.getByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton)).toBeEnabled()
        );

        await user.click(screen.getByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));
        await waitFor(() => expect(dashboard.state.overlay).toBeUndefined());
        expect(dashboard.state.isDirty).toBe(false);
        expect(dashboard.getInitialSaveModel()?.title).toBe('Saved title');

        act(() => {
          worker.onmessage!(
            new MessageEvent('message', { data: { generation: oldRequest.generation, hasChanges: true } })
          );
        });

        expect(dashboard.state.isDirty).toBe(false);
        expect(dashboard.state.title).toBe('Saved title');
        expect(dashboard.state.description).toBe(description || undefined);
        expect(dashboard.state.tags).toEqual(isNew ? ['source-tag'] : []);
        expect(dashboard.getInitialSaveModel()?.title).toBe('Saved title');
        expect(dashboard.getDashboardChanges().hasChanges).toBe(false);
      }
    );

    it('when edited while the drawer is open, changes are detected before cancellation', async () => {
      const worker = buildControlledWorker();
      const { dashboard, openAndRender } = setup();
      const user = userEvent.setup();

      dashboard.setState({ title: 'Before drawer' });
      const oldRequest = worker.postMessage.mock.calls.at(-1)![0];

      await openAndRender();
      const requestsBeforeEdit = worker.postMessage.mock.calls.length;

      act(() => {
        dashboard.setState({ title: 'Edited while open' });
        worker.onmessage?.(
          new MessageEvent('message', { data: { generation: oldRequest.generation, hasChanges: true } })
        );
      });

      expect(dashboard.state.isDirty).toBe(true);
      expect(worker.postMessage).toHaveBeenCalledTimes(requestsBeforeEdit + 1);

      await user.click(await screen.findByRole('button', { name: /^Cancel$/ }));
      const freshRequest = worker.postMessage.mock.calls.at(-1)![0];
      act(() => {
        worker.onmessage?.(
          new MessageEvent('message', { data: { generation: freshRequest.generation, hasChanges: true } })
        );
      });

      expect(dashboard.state.overlay).toBeUndefined();
      expect(dashboard.state.title).toBe('Edited while open');
      expect(dashboard.state.isDirty).toBe(true);
    });

    it('when saving fails, unsaved edits remain tracked while the drawer is open', async () => {
      const worker = buildControlledWorker();
      const { dashboard, openAndRender } = setup();
      const user = userEvent.setup();
      dashboard.setState({ title: 'Unsaved edit', isDirty: true });

      const drawer = await openAndRender();
      mockSaveDashboard({ saveError: 'version-mismatch' });

      await user.click(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));

      expect(await screen.findByText('Someone else has updated this dashboard')).toBeInTheDocument();
      expect(dashboard.state.overlay).toBe(drawer);
      expect(dashboard.state.isDirty).toBe(true);

      act(() => {
        dashboard.setState({ title: 'hello' });
      });

      const request = worker.postMessage.mock.calls.at(-1)![0];
      act(() => {
        worker.onmessage?.(
          new MessageEvent('message', { data: { generation: request.generation, hasChanges: false } })
        );
      });

      expect(dashboard.state.isDirty).toBe(false);
      await user.click(screen.getByRole('button', { name: /^Cancel$/ }));
      expect(dashboard.state.overlay).toBeUndefined();
    });

    it('when a panel changes during saving, the newer edit remains unsaved', async () => {
      buildControlledWorker();
      const { dashboard, openAndRender } = setup();
      const panel = new VizPanel({ key: 'panel-1', pluginId: 'text', title: 'Submitted title' });
      dashboard.activateSidebar();
      dashboard.addPanel(panel);

      const user = userEvent.setup();
      await openAndRender();
      const save = createDeferred<{ data: SaveDashboardResponseDTO }>();
      saveDashboardMutationMock.mockReturnValue(save.promise);

      await user.click(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));
      await waitFor(() => expect(saveDashboardMutationMock).toHaveBeenCalled());

      await act(async () => {
        panel.setState({ title: 'Edited during save' });
        save.resolve({
          data: { uid: 'my-uid', version: 11, url: '/d/my-uid', slug: 'hello', status: 'success' },
        });
        await save.promise;
      });

      expect(dashboard.state.overlay).toBeUndefined();
      expect(panel.state.title).toBe('Edited during save');
      expect(dashboard.state.isDirty).toBe(true);
      expect(dashboard.getDashboardChanges().hasChanges).toBe(true);
    });

    it('when the title changes during Save As, saving preserves the newer edit', async () => {
      buildControlledWorker();
      const { dashboard, openAndRender } = setup();
      const user = userEvent.setup();

      await openAndRender({ saveAsCopy: true });
      const save = createDeferred<{ data: SaveDashboardResponseDTO }>();
      saveDashboardMutationMock.mockReturnValue(save.promise);
      await waitFor(() =>
        expect(screen.getByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton)).toBeEnabled()
      );

      await user.click(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));
      await waitFor(() => expect(saveDashboardMutationMock).toHaveBeenCalled());

      await act(async () => {
        dashboard.setState({ title: 'Edited during save' });
        save.resolve({
          data: { uid: 'saved-copy', version: 1, url: '/d/saved-copy', slug: 'saved-copy', status: 'success' },
        });
        await save.promise;
      });

      expect(dashboard.state.title).toBe('Edited during save');
      expect(dashboard.state.isDirty).toBe(true);
      expect(dashboard.getInitialSaveModel()?.title).toBe('hello Copy');
      expect(dashboard.getInitialState()?.title).toBe('hello Copy');
      expect(dashboard.getDashboardChanges().hasChanges).toBe(true);
    });
  });

  it('updates an open Changes tab after successive panel edits while the dashboard stays dirty', async () => {
    const { dashboard, openAndRender } = setup();
    const panel = new VizPanel({ key: 'panel-1', pluginId: 'text', title: 'First title' });
    dashboard.activateSidebar();
    dashboard.addPanel(panel);
    dashboard.setState({ isDirty: true });
    await act(async () => {
      await openAndRender({ showDiff: true });
    });

    const readPanelTitle = () => {
      const json = screen.getByTestId('schema-diff-editor').getAttribute('data-modified')!;
      return JSON.parse(json).panels[0].title;
    };
    await waitFor(() => expect(readPanelTitle()).toBe('First title'));
    act(() => panel.setState({ title: 'Second title' }));
    await waitFor(() => expect(readPanelTitle()).toBe('Second title'));
    act(() => panel.setState({ title: 'Third title' }));
    await waitFor(() => expect(readPanelTitle()).toBe('Third title'));
    expect(dashboard.state.isDirty).toBe(true);
  });

  it('updates Changes when an auto-grid panel is removed from an already dirty dashboard', async () => {
    const { dashboard, openAndRender } = setup();
    const layout = AutoGridLayoutManager.createEmpty();
    dashboard.setState({ body: layout });
    dashboard.activateSidebar();
    const first = new VizPanel({ pluginId: 'text', title: 'Keep this panel' });
    const second = new VizPanel({ pluginId: 'text', title: 'Remove this panel' });
    layout.addPanel(first);
    layout.addPanel(second);
    dashboard.setState({ isDirty: true });
    await act(async () => {
      await openAndRender({ showDiff: true });
    });
    await waitFor(() =>
      expect(screen.getByTestId('schema-diff-editor').getAttribute('data-modified')).toContain('Remove this panel')
    );

    act(() => layout.removePanel(second));
    await waitFor(() => {
      const current = screen.getByTestId('schema-diff-editor').getAttribute('data-modified');
      expect(current).toContain('Keep this panel');
      expect(current).not.toContain('Remove this panel');
    });
  });

  it('opens Changes for a clean dashboard and keeps the empty state selected', async () => {
    const { openAndRender } = setup();
    await act(async () => {
      await openAndRender({ showDiff: true });
    });
    expect(await screen.findByRole('tab', { name: 'Changes 0' })).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByText('No changes to save', { selector: 'span' })).toBeVisible();
  });

  describe('Given an already saved dashboard', () => {
    it('should render save drawer with only message textarea', async () => {
      await setup().openAndRender();

      expect(await ui.saveDashbordText.find()).toBeInTheDocument();
      expect(screen.queryByTestId(selectors.pages.SaveDashboardModal.saveTimerange)).not.toBeInTheDocument();
      expect(screen.getByText('No changes to save')).toBeInTheDocument();
      expect(screen.queryByRole('tab', { name: /Changes/ })).not.toBeInTheDocument();
    });

    it('When there are no changes', async () => {
      await setup().openAndRender();
      expect(screen.getByText('No changes to save')).toBeInTheDocument();
    });

    it('When time range changed show save time range option', async () => {
      const { dashboard, openAndRender } = setup();

      sceneGraph.getTimeRange(dashboard).setState({ from: 'now-1h', to: 'now' });

      await openAndRender();

      expect(await ui.saveDashbordText.find()).toBeInTheDocument();
      expect(screen.queryByTestId(selectors.pages.SaveDashboardModal.saveTimerange)).toBeInTheDocument();
    });

    it('When variable changed show save variables option', async () => {
      const { dashboard, openAndRender } = setup();

      sceneGraph
        .getVariables(dashboard)
        .setState({ variables: [new ConstantVariable({ name: 'constant', type: 'constant', value: 'new value' })] });

      await openAndRender();

      expect(await ui.saveDashbordText.find()).toBeInTheDocument();
      expect(ui.saveVariablesCheckbox.get()).toBeInTheDocument();
      expect(ui.variablesWarningAlert.query()).not.toBeInTheDocument(); // the alert shouldn't show as default

      // checking the checkbox shouldn't show the alert because there are no variables with errors
      await userEvent.click(ui.saveVariablesCheckbox.get());
      expect(ui.variablesWarningAlert.query()).not.toBeInTheDocument();
    });

    it('When variable has error show save variables warning', async () => {
      const warn = jest.spyOn(console, 'warn').mockImplementation(() => {});
      const { dashboard, openAndRender } = setup();

      // Scenes reports a constant that references itself as a variable error
      sceneGraph.getVariables(dashboard).setState({
        variables: [
          new ConstantVariable({
            name: 'constant',
            type: 'constant',
            value: 'new value $constant',
          }),
        ],
      });

      await openAndRender();

      expect(await ui.saveDashbordText.find()).toBeInTheDocument();
      expect(ui.saveVariablesCheckbox.get()).toBeInTheDocument();
      expect(ui.variablesWarningAlert.query()).not.toBeInTheDocument(); // the alert shouldn't show as default

      // checking the save variables checkbox should show the alert
      await userEvent.click(ui.saveVariablesCheckbox.get());
      await waitFor(() => expect(ui.variablesWarningAlert.query()).toBeInTheDocument());

      // unchecking the save variables checkbox should hide the alert
      await userEvent.click(ui.saveVariablesCheckbox.get());
      expect(ui.variablesWarningAlert.query()).not.toBeInTheDocument();
      warn.mockRestore();
    });

    it('Should update diff when including time range is', async () => {
      const { dashboard, openAndRender } = setup();

      sceneGraph.getTimeRange(dashboard).setState({ from: 'now-1h', to: 'now' });

      await openAndRender();

      expect(await ui.saveDashbordText.find()).toBeInTheDocument();
      expect(screen.queryByTestId(selectors.pages.SaveDashboardModal.saveTimerange)).toBeInTheDocument();
      expect(screen.queryByRole('tab', { name: /Changes/ })).not.toBeInTheDocument();

      await userEvent.click(screen.getByTestId(selectors.pages.SaveDashboardModal.saveTimerange));

      expect(await screen.findByRole('tab', { name: /Changes/ })).toBeInTheDocument();
    });

    it('Should keep form state when switching between Details and Changes tabs', async () => {
      const { dashboard, openAndRender } = setup();

      sceneGraph.getTimeRange(dashboard).setState({ from: 'now-1h', to: 'now' });

      await openAndRender();

      await userEvent.click(screen.getByTestId(selectors.pages.SaveDashboardModal.saveTimerange));
      const message = await screen.findByLabelText('message');
      await userEvent.type(message, 'my save note');

      await userEvent.click(await screen.findByRole('tab', { name: /Changes/ }));
      expect(screen.getByLabelText('message')).not.toBeVisible();

      await userEvent.click(screen.getByRole('tab', { name: /Details/ }));
      expect(screen.getByLabelText('message')).toBeVisible();
      expect(screen.getByLabelText('message')).toHaveValue('my save note');
    });

    it('When refresh changed show save refresh option', async () => {
      const { dashboard, openAndRender } = setup();

      const refreshPicker = sceneGraph.findObject(dashboard, (obj) => obj instanceof SceneRefreshPicker);
      if (refreshPicker instanceof SceneRefreshPicker) {
        refreshPicker.setState({ refresh: '5s' });
      }

      await openAndRender();

      expect(await ui.saveDashbordText.find()).toBeInTheDocument();
      expect(screen.queryByTestId(selectors.pages.SaveDashboardModal.saveRefresh)).toBeInTheDocument();
    });

    it('Should update diff when including time range is', async () => {
      const { dashboard, openAndRender } = setup();

      const refreshPicker = sceneGraph.findObject(dashboard, (obj) => obj instanceof SceneRefreshPicker);
      if (refreshPicker instanceof SceneRefreshPicker) {
        refreshPicker.setState({ refresh: '5s' });
      }

      await openAndRender();

      expect(await ui.saveDashbordText.find()).toBeInTheDocument();
      expect(screen.getByTestId(selectors.pages.SaveDashboardModal.saveRefresh)).toBeInTheDocument();
      expect(screen.queryByRole('tab', { name: /Changes/ })).not.toBeInTheDocument();

      await userEvent.click(screen.getByTestId(selectors.pages.SaveDashboardModal.saveRefresh));

      expect(await screen.findByRole('tab', { name: /Changes/ })).toBeInTheDocument();
    });

    it('Can show changes', async () => {
      const { dashboard, openAndRender } = setup();

      dashboard.setState({ title: 'New title' });

      await openAndRender();

      await userEvent.click(await screen.findByRole('tab', { name: /Changes/ }));

      expect(await screen.findByTestId('schema-diff-editor')).toBeInTheDocument();
    });

    it('Can save', async () => {
      const { dashboard, openAndRender } = setup();

      dashboard.setState({ title: 'New title' });

      await openAndRender();

      mockSaveDashboard();

      await userEvent.click(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));

      const dataSent = saveDashboardMutationMock.mock.calls[0][0];
      expect(dataSent.dashboard.title).toEqual('New title');
      expect(dashboard.state.version).toEqual(11);
      expect(dashboard.state.uid).toEqual('my-uid-from-resp');
      expect(dashboard.state.isDirty).toEqual(false);
    });

    it('Can handle save errors and overwrite', async () => {
      const { dashboard, openAndRender } = setup();

      dashboard.setState({ title: 'New title' });

      await openAndRender();

      mockSaveDashboard({ saveError: 'version-mismatch' });

      await userEvent.click(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));

      expect(await screen.findByText('Someone else has updated this dashboard')).toBeInTheDocument();
      expect(await screen.findByText('Save and overwrite')).toBeInTheDocument();

      // Now save and overwrite
      await userEvent.click(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));

      const dataSent = saveDashboardMutationMock.mock.calls[1][0];
      expect(dataSent.overwrite).toEqual(true);
    });

    it('Does not offer overwrite when the apiserver rejects the save with reason Conflict', async () => {
      const { dashboard, openAndRender } = setup();

      dashboard.setState({ title: 'New title' });
      await openAndRender();

      mockSaveDashboard({
        rawError: k8sStatusError(409, {
          reason: 'Conflict',
          message: 'deprecatedInternalID=5 is already in use',
        }),
      });

      await userEvent.click(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));

      // Overwrite would resend the identical request, so the user gets the server's reason and a
      // plain retry instead of a misleading "someone else edited this" prompt.
      expect(await screen.findByText('deprecatedInternalID=5 is already in use')).toBeInTheDocument();
      expect(screen.queryByText('Someone else has updated this dashboard')).not.toBeInTheDocument();
      expect(screen.queryByText('Save and overwrite')).not.toBeInTheDocument();
      expect(screen.getByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton)).toBeInTheDocument();
    });

    it('Keeps Save and Cancel available when the apiserver rejects the save with reason AlreadyExists', async () => {
      const { dashboard, openAndRender } = setup();

      dashboard.setState({ title: 'New title' });
      await openAndRender();

      mockSaveDashboard({
        rawError: k8sStatusError(409, { reason: 'AlreadyExists', message: 'the resource already exists' }),
      });

      await userEvent.click(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));

      // This form has no title or folder field, so the "pick a different name or folder" alert
      // would strand the user with no way to retry.
      expect(await screen.findByText('the resource already exists')).toBeInTheDocument();
      expect(screen.queryByText('Dashboard name already exists')).not.toBeInTheDocument();
      expect(screen.getByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton)).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Cancel' })).toBeInTheDocument();
    });

    it('Lists each field level cause when the apiserver rejects the save as Invalid', async () => {
      const { dashboard, openAndRender } = setup();

      dashboard.setState({ title: 'New title' });
      openAndRender();

      mockSaveDashboard({
        rawError: k8sStatusError(422, {
          reason: 'Invalid',
          message: 'Dashboard.dashboard.grafana.app "my-uid" is invalid',
          details: {
            causes: [
              { field: 'spec.title', message: 'title cannot be empty' },
              { field: 'spec.panels[0].id', message: 'must be unique' },
            ],
          },
        }),
      });

      await userEvent.click(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));

      expect(await screen.findByText('spec.title: title cannot be empty')).toBeInTheDocument();
      expect(await screen.findByText('spec.panels[0].id: must be unique')).toBeInTheDocument();
    });

    it('Shows the server message rather than a blank alert for an unrecognised apiserver error', async () => {
      const { dashboard, openAndRender } = setup();

      dashboard.setState({ title: 'New title' });
      openAndRender();

      mockSaveDashboard({
        rawError: k8sStatusError(500, {
          reason: 'InternalError',
          message: 'failed to write to unified storage',
        }),
      });

      await userEvent.click(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));

      expect(await screen.findByText('Failed to save dashboard')).toBeInTheDocument();
      expect(await screen.findByText('failed to write to unified storage')).toBeInTheDocument();
    });

    it('Explains the failure when the apiserver denies permission to save', async () => {
      const { dashboard, openAndRender } = setup();

      dashboard.setState({ title: 'New title' });
      openAndRender();

      mockSaveDashboard({
        rawError: k8sStatusError(403, {
          reason: 'Forbidden',
          message: 'dashboards.dashboard.grafana.app is forbidden',
        }),
      });

      await userEvent.click(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));

      expect(await screen.findByText('You do not have permission to save this dashboard')).toBeInTheDocument();
      expect(await screen.findByText('dashboards.dashboard.grafana.app is forbidden')).toBeInTheDocument();
    });
  });

  describe('When a dashboard is managed by an external system', () => {
    beforeEach(() => {
      config.provisioningEnabled = true;
    });

    afterEach(() => {
      config.provisioningEnabled = false;
    });

    it('It should show the changes tab if the resource can be edited', async () => {
      const { dashboard, openAndRender } = setup({
        meta: {
          k8s: {
            annotations: {
              [AnnoKeyManagerKind]: ManagerKind.Repo,
            },
          },
        },
      });

      // just changing the title here, in real case scenario changes are reflected through migrations
      // eg. panel version - same for other manager tests below
      dashboard.setState({ title: 'updated title' });
      await openAndRender();

      expect(screen.queryByRole('tab', { name: /Changes/ })).toBeInTheDocument();
    });

    describe('with pending changes', () => {
      beforeEach(() => {
        jest.mocked(savesPendingChanges).mockReturnValue(true);
      });

      afterEach(() => {
        jest.mocked(savesPendingChanges).mockReturnValue(false);
      });

      it('commits them to the repository that keeps the dashboard', async () => {
        const { openAndRender } = setup({
          meta: { k8s: { annotations: { [AnnoKeyManagerKind]: ManagerKind.Repo } } },
        });

        await openAndRender();

        expect(await screen.findByTestId('provisioned-form')).toBeInTheDocument();
        expect(screen.queryByTestId('pending-changes-form')).not.toBeInTheDocument();
      });

      it('saves them through their plugin when no repository keeps the dashboard', async () => {
        const { openAndRender } = setup();

        await openAndRender();

        expect(await screen.findByTestId('pending-changes-form')).toBeInTheDocument();
        expect(screen.queryByTestId('provisioned-form')).not.toBeInTheDocument();
      });
    });

    it('It should not show the changes tab if the resource cannot be edited; kubectl', async () => {
      const { dashboard, openAndRender } = setup({
        meta: { k8s: { annotations: { [AnnoKeyManagerKind]: ManagerKind.Kubectl } } },
      });

      dashboard.setState({ title: 'updated title' });
      await openAndRender();

      expect(await ui.saveDashbordText.find()).toBeInTheDocument();
      expect(screen.queryByRole('tab', { name: /Changes/ })).not.toBeInTheDocument();
    });

    it('It should not show the changes tab if the resource cannot be edited; terraform', async () => {
      const { dashboard, openAndRender } = setup({
        meta: { k8s: { annotations: { [AnnoKeyManagerKind]: ManagerKind.Terraform } } },
      });

      dashboard.setState({ title: 'updated title' });
      await openAndRender();

      expect(await ui.saveDashbordText.find()).toBeInTheDocument();
      expect(screen.queryByRole('tab', { name: /Changes/ })).not.toBeInTheDocument();
    });

    it('It should not show the changes tab if the resource cannot be edited; plugin', async () => {
      const { dashboard, openAndRender } = setup({
        meta: {
          k8s: { annotations: { [AnnoKeyManagerKind]: ManagerKind.Plugin } },
        },
      });

      dashboard.setState({ title: 'updated title' });
      await openAndRender();

      expect(await ui.saveDashbordText.find()).toBeInTheDocument();
      expect(screen.queryByRole('tab', { name: /Changes/ })).not.toBeInTheDocument();
    });
  });

  describe('Draft dashboards', () => {
    const draftMeta = { k8s: { labels: { [LabelKeyLifecycle]: LifecycleDraft } } };

    const registerDraftMode = (enabled: boolean) =>
      registerDraftDashboardExtension({
        isEnabled: () => enabled,
        getCreateLabels: async () => ({}),
        DraftBadge: () => null,
        SaveAndPublishButton: ({ disabled, onClick }) => (
          <button type="button" disabled={disabled} onClick={onClick}>
            Save and publish
          </button>
        ),
      });

    afterEach(() => {
      registerDraftDashboardExtension(null);
    });

    it('saves a draft published and clears its draft label', async () => {
      registerDraftMode(true);
      const { dashboard, openAndRender } = setup({ meta: draftMeta });
      dashboard.setState({ title: 'New title' });
      await openAndRender();
      mockSaveDashboard();

      await userEvent.click(await screen.findByRole('button', { name: 'Save and publish' }));

      await waitFor(() => expect(saveDashboardMutationMock).toHaveBeenCalledTimes(1));
      expect(saveDashboardMutationMock.mock.calls[0][0].publish).toBe(true);
      expect(dashboard.isDraft()).toBe(false);
    });

    it('keeps a draft a draft when it is saved with Save as draft', async () => {
      registerDraftMode(true);
      const { dashboard, openAndRender } = setup({ meta: draftMeta });
      dashboard.setState({ title: 'New title' });
      await openAndRender();
      mockSaveDashboard();

      await userEvent.click(await screen.findByRole('button', { name: 'Save as draft' }));

      await waitFor(() => expect(saveDashboardMutationMock).toHaveBeenCalledTimes(1));
      expect(saveDashboardMutationMock.mock.calls[0][0].publish).toBe(false);
      expect(dashboard.isDraft()).toBe(true);
    });

    it('keeps publishing when Save and publish is overwritten after a version mismatch', async () => {
      registerDraftMode(true);
      const { dashboard, openAndRender } = setup({ meta: draftMeta });
      dashboard.setState({ title: 'New title' });
      await openAndRender();
      mockSaveDashboard({ saveError: 'version-mismatch' });

      await userEvent.click(await screen.findByRole('button', { name: 'Save and publish' }));
      expect(await screen.findByText('Someone else has updated this dashboard')).toBeInTheDocument();

      mockSaveDashboard();
      await userEvent.click(await screen.findByRole('button', { name: 'Save and overwrite' }));

      await waitFor(() => expect(saveDashboardMutationMock).toHaveBeenCalledTimes(1));
      expect(saveDashboardMutationMock.mock.calls[0][0]).toMatchObject({ overwrite: true, publish: true });
      expect(dashboard.isDraft()).toBe(false);
    });

    it('keeps a draft a draft when Save as draft is overwritten after a version mismatch', async () => {
      registerDraftMode(true);
      const { dashboard, openAndRender } = setup({ meta: draftMeta });
      dashboard.setState({ title: 'New title' });
      await openAndRender();
      mockSaveDashboard({ saveError: 'version-mismatch' });

      await userEvent.click(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));
      expect(await screen.findByText('Someone else has updated this dashboard')).toBeInTheDocument();

      mockSaveDashboard();
      await userEvent.click(await screen.findByRole('button', { name: 'Save and overwrite' }));

      await waitFor(() => expect(saveDashboardMutationMock).toHaveBeenCalledTimes(1));
      expect(saveDashboardMutationMock.mock.calls[0][0]).toMatchObject({ overwrite: true, publish: false });
      expect(dashboard.isDraft()).toBe(true);
    });

    describe('draft published event', () => {
      const draftPublishedCalls = () =>
        jest.mocked(reportInteraction).mock.calls.filter(([name]) => name === 'dashboards_draft_published');

      beforeEach(() => {
        jest.mocked(reportInteraction).mockClear();
      });

      it('reports the publish once after Save and publish succeeds', async () => {
        registerDraftMode(true);
        const { dashboard, openAndRender } = setup({ meta: draftMeta });
        dashboard.setState({ title: 'New title' });
        await openAndRender();
        mockSaveDashboard();

        await userEvent.click(await screen.findByRole('button', { name: 'Save and publish' }));

        await waitFor(() => expect(draftPublishedCalls()).toHaveLength(1));
        expect(draftPublishedCalls()[0][1]).toEqual(
          expect.objectContaining({ dashboardUid: 'my-uid-from-resp', publishedFrom: 'save_drawer' })
        );
      });

      it('reports the publish once when Save and publish succeeds after overwriting', async () => {
        registerDraftMode(true);
        const { dashboard, openAndRender } = setup({ meta: draftMeta });
        dashboard.setState({ title: 'New title' });
        await openAndRender();
        mockSaveDashboard({ saveError: 'version-mismatch' });

        await userEvent.click(await screen.findByRole('button', { name: 'Save and publish' }));
        expect(await screen.findByText('Someone else has updated this dashboard')).toBeInTheDocument();
        expect(draftPublishedCalls()).toHaveLength(0);

        mockSaveDashboard();
        await userEvent.click(await screen.findByRole('button', { name: 'Save and overwrite' }));

        await waitFor(() => expect(draftPublishedCalls()).toHaveLength(1));
        expect(draftPublishedCalls()[0][1]).toEqual(expect.objectContaining({ publishedFrom: 'save_drawer' }));
      });

      it('closes the drawer after Save and publish succeeds even if reporting throws', async () => {
        registerDraftMode(true);
        jest.mocked(reportInteraction).mockImplementation((name) => {
          if (name === 'dashboards_draft_published') {
            throw new Error('tracking failed');
          }
        });
        const { dashboard, openAndRender } = setup({ meta: draftMeta });
        dashboard.setState({ title: 'New title' });
        await openAndRender();
        mockSaveDashboard();

        await userEvent.click(await screen.findByRole('button', { name: 'Save and publish' }));

        await waitFor(() => expect(dashboard.state.overlay).toBeUndefined());
        expect(draftPublishedCalls()).toHaveLength(1);
        expect(dashboard.isDraft()).toBe(false);
        jest.mocked(reportInteraction).mockReset();
      });

      it('does not report a publish when Save and publish fails', async () => {
        registerDraftMode(true);
        const { dashboard, openAndRender } = setup({ meta: draftMeta });
        dashboard.setState({ title: 'New title' });
        await openAndRender();
        mockSaveDashboard({ saveError: 'version-mismatch' });

        await userEvent.click(await screen.findByRole('button', { name: 'Save and publish' }));

        expect(await screen.findByText('Someone else has updated this dashboard')).toBeInTheDocument();
        expect(draftPublishedCalls()).toHaveLength(0);
        expect(dashboard.isDraft()).toBe(true);
      });

      it('does not report a publish when a draft is saved as a draft', async () => {
        registerDraftMode(true);
        const { dashboard, openAndRender } = setup({ meta: draftMeta });
        dashboard.setState({ title: 'New title' });
        await openAndRender();
        mockSaveDashboard();

        await userEvent.click(await screen.findByRole('button', { name: 'Save as draft' }));

        await waitFor(() => expect(saveDashboardMutationMock).toHaveBeenCalledTimes(1));
        expect(draftPublishedCalls()).toHaveLength(0);
      });

      it('does not report a publish when a published dashboard is saved', async () => {
        registerDraftMode(true);
        const { dashboard, openAndRender } = setup();
        dashboard.setState({ title: 'New title' });
        await openAndRender();
        mockSaveDashboard();

        await userEvent.click(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));

        await waitFor(() => expect(saveDashboardMutationMock).toHaveBeenCalledTimes(1));
        expect(draftPublishedCalls()).toHaveLength(0);
      });
    });

    it('does not offer Save and publish for a published dashboard', async () => {
      registerDraftMode(true);
      const { dashboard, openAndRender } = setup();
      dashboard.setState({ title: 'New title' });
      await openAndRender();

      expect(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton)).toHaveTextContent(
        /^Save$/
      );
      expect(screen.queryByRole('button', { name: 'Save and publish' })).not.toBeInTheDocument();
    });

    it('creates a copy published with Save and publish when draft mode is on', async () => {
      registerDraftMode(true);
      const { openAndRender } = setup();
      await openAndRender({ saveAsCopy: true });
      mockSaveDashboard();

      expect(await screen.findByRole('button', { name: 'Save as draft' })).toBeInTheDocument();
      await userEvent.click(screen.getByRole('button', { name: 'Save and publish' }));

      await waitFor(() => expect(saveDashboardMutationMock).toHaveBeenCalledTimes(1));
      expect(saveDashboardMutationMock.mock.calls[0][0].publish).toBe(true);
    });

    it('does not offer Save and publish for a copy when draft mode is off', async () => {
      registerDraftMode(false);
      const { openAndRender } = setup();
      await openAndRender({ saveAsCopy: true });

      expect(await screen.findByText('Save dashboard copy')).toBeInTheDocument();
      expect(screen.getByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton)).toHaveTextContent(
        /^Save$/
      );
      expect(screen.queryByRole('button', { name: 'Save and publish' })).not.toBeInTheDocument();
    });
  });

  describe('createdFrom for a new dashboard', () => {
    afterEach(() => {
      setTestFlags({});
      act(() => locationService.push('/'));
    });

    const saveNewDashboard = async (location: string, { pendingChanges = true } = {}) => {
      locationService.push(location);
      const { dashboard, openAndRender } = setup();
      dashboard.setState({
        uid: '',
        title: 'New dashboard',
        meta: { ...dashboard.state.meta, k8s: undefined, newDashboardUid: pendingChanges ? 'new-uid' : undefined },
      });
      await openAndRender();
      const user = userEvent.setup();
      await user.clear(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveAsTitleInput));
      await user.type(screen.getByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveAsTitleInput), 'Saved');
      mockSaveDashboard();

      await waitFor(() =>
        expect(screen.getByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton)).toBeEnabled()
      );
      await user.click(screen.getByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));
      await waitFor(() => expect(saveDashboardMutationMock).toHaveBeenCalledTimes(1));
      return saveDashboardMutationMock.mock.calls[0][0];
    };

    it('reports a pending-changes save of a custom template as template', async () => {
      setTestFlags({ 'grafana.customDashboardTemplates': true });

      const dataSent = await saveNewDashboard('/d/new-uid?pendingChanges=chat-1&dashboardTemplateUid=tpl-42');

      expect(dataSent.create).toBe(true);
      expect(dataSent.createdFrom).toBe('template');
    });

    it('reports a pending-changes save without a template as pending_changes', async () => {
      setTestFlags({ 'grafana.customDashboardTemplates': true });

      const dataSent = await saveNewDashboard('/d/new-uid?pendingChanges=chat-1');

      expect(dataSent.create).toBe(true);
      expect(dataSent.createdFrom).toBe('pending_changes');
    });

    it('reports a save on the custom template route as template', async () => {
      setTestFlags({ 'grafana.customDashboardTemplates': true });

      const dataSent = await saveNewDashboard('/dashboard/template?dashboardTemplateUid=tpl-42', {
        pendingChanges: false,
      });

      expect(dataSent.createdFrom).toBe('template');
    });

    it('reports a plain new dashboard save as new_dashboard', async () => {
      const dataSent = await saveNewDashboard('/dashboard/new', { pendingChanges: false });

      expect(dataSent.create).toBeUndefined();
      expect(dataSent.createdFrom).toBe('new_dashboard');
    });
  });

  describe('Save as copy', () => {
    it('Should show save as form', async () => {
      const { openAndRender } = setup();
      await openAndRender({ saveAsCopy: true });

      expect(await screen.findByText('Save dashboard copy')).toBeInTheDocument();

      mockSaveDashboard();

      await userEvent.click(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));

      const dataSent = saveDashboardMutationMock.mock.calls[0][0];
      expect(dataSent.dashboard.uid).toEqual('');
      expect(dataSent.k8s).toBeUndefined();
      expect(dataSent.createdFrom).toBe('save_as_copy');
    });

    it('Shows the server message rather than a blank alert when the copy cannot be saved', async () => {
      const { openAndRender } = setup();
      openAndRender({ saveAsCopy: true });

      expect(await screen.findByText('Save dashboard copy')).toBeInTheDocument();

      mockSaveDashboard({
        rawError: k8sStatusError(429, { reason: 'TooManyRequests', message: 'dashboard quota reached' }),
      });

      await userEvent.click(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));

      expect(await screen.findByText('Failed to save dashboard')).toBeInTheDocument();
      expect(await screen.findByText('dashboard quota reached')).toBeInTheDocument();
    });

    it('Shows the server message for an apiserver AlreadyExists rather than the title-collision alert', async () => {
      const { openAndRender } = setup();
      await openAndRender({ saveAsCopy: true });

      expect(await screen.findByText('Save dashboard copy')).toBeInTheDocument();

      mockSaveDashboard({
        rawError: k8sStatusError(409, { reason: 'AlreadyExists', message: 'the resource already exists' }),
      });

      await userEvent.click(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));

      // AlreadyExists is a uid collision, so advising a different name or folder is wrong even
      // though this form has both fields, and that alert replaces the footer.
      expect(await screen.findByText('the resource already exists')).toBeInTheDocument();
      expect(screen.queryByText('Dashboard name already exists')).not.toBeInTheDocument();
      expect(screen.getByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton)).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Cancel' })).toBeInTheDocument();
    });

    it('Shows save failures when the copy title has surrounding whitespace', async () => {
      const { openAndRender } = setup();
      await openAndRender({ saveAsCopy: true });
      const titleInput = await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveAsTitleInput);
      await userEvent.clear(titleInput);
      await userEvent.type(titleInput, ' Copy title ');
      await userEvent.tab();
      mockSaveDashboard({
        rawError: k8sStatusError(429, { reason: 'TooManyRequests', message: 'dashboard quota reached' }),
      });

      const saveButton = screen.getByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton);
      await waitFor(() => expect(saveButton).toHaveAttribute('aria-disabled', 'false'));
      await userEvent.click(saveButton);

      expect(saveDashboardMutationMock).toHaveBeenCalledTimes(1);
      expect(await screen.findByText('dashboard quota reached')).toBeInTheDocument();

      await userEvent.clear(titleInput);
      await userEvent.type(titleInput, 'Different title');

      expect(titleInput).toHaveValue('Different title');
      expect(screen.queryByText('dashboard quota reached')).not.toBeInTheDocument();
    });

    it('Lists each field level cause when the apiserver rejects the copy as Invalid', async () => {
      const { openAndRender } = setup();
      openAndRender({ saveAsCopy: true });

      expect(await screen.findByText('Save dashboard copy')).toBeInTheDocument();

      mockSaveDashboard({
        rawError: k8sStatusError(422, {
          reason: 'Invalid',
          message: 'Dashboard.dashboard.grafana.app "hello-copy" is invalid',
          details: { causes: [{ field: 'metadata.name', message: 'uid too long, max 40 characters' }] },
        }),
      });

      await userEvent.click(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));

      expect(await screen.findByText('metadata.name: uid too long, max 40 characters')).toBeInTheDocument();
    });

    it('restores meta on cancel after a Save As folder change', async () => {
      const { dashboard, openAndRender } = setup({
        meta: { folderUid: 'original-folder', folderTitle: 'Original' },
      });
      const initialFolderUid = dashboard.getInitialState()?.meta.folderUid;

      const drawer = await openAndRender({ saveAsCopy: true });
      expect(await screen.findByText('Save dashboard copy')).toBeInTheDocument();

      act(() => {
        dashboard.setState({
          meta: {
            ...dashboard.state.meta,
            folderUid: 'other-folder',
            folderTitle: 'Other',
          },
        });
      });
      expect(dashboard.state.meta.folderUid).toBe('other-folder');

      act(() => {
        drawer.onClose();
      });

      expect(dashboard.state.overlay).toBeUndefined();
      expect(dashboard.state.meta.folderUid).toBe(initialFolderUid);
    });

    it('Should persist cross-dashboard variable selection annotations', async () => {
      const selection = '{"global":"all","folder":"all"}';
      const { dashboard, openAndRender } = setup();
      dashboard.setState({
        meta: {
          ...dashboard.state.meta,
          k8s: {
            ...dashboard.state.meta.k8s,
            annotations: {
              ...dashboard.state.meta.k8s?.annotations,
              [AnnoKeyUseCrossDashboardVariables]: selection,
            },
          },
        },
      });

      await openAndRender({ saveAsCopy: true });
      expect(await screen.findByText('Save dashboard copy')).toBeInTheDocument();

      mockSaveDashboard();
      await userEvent.click(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));

      const dataSent = saveDashboardMutationMock.mock.calls[0][0];
      expect(dataSent.k8s).toEqual({
        annotations: { [AnnoKeyUseCrossDashboardVariables]: selection },
      });
      expect(dataSent.k8s?.name).toBeUndefined();
    });
  });

  describe('Routing a new save by its repository lookup', () => {
    const folderlessRepo: RepositoryView = {
      name: 'root-repo',
      title: 'Root repo',
      type: 'github',
      target: 'folderless',
      workflows: ['write'],
    };

    function view(overrides: Partial<DashboardRepositoryView> = {}): DashboardRepositoryView {
      const status = overrides.status ?? RepoViewStatus.Ready;
      return {
        status,
        isNewSave: true,
        isProvisioned: false,
        canChooseTarget: false,
        isInstanceManaged: false,
        isReadOnlyRepo: false,
        isMissingRepo: false,
        isHeld: false,
        lookup: { status, error: overrides.error },
        ...overrides,
      };
    }

    afterEach(() => {
      const { useDashboardRepositoryView: actual } = jest.requireActual(
        'app/features/provisioning/hooks/useDashboardRepositoryView'
      );
      jest.mocked(useDashboardRepositoryView).mockImplementation(actual);
    });

    it("shows a spinner until a new dashboard's first lookup settles, then the save-as form", async () => {
      let repoState = view({ status: RepoViewStatus.Loading });
      jest.mocked(useDashboardRepositoryView).mockImplementation(() => repoState);

      const { dashboard, openAndRender } = setup();
      await openAndRender({ saveAsCopy: true });

      // Mounting a form here would swap it out once the repository resolves, dropping typed input
      expect(await screen.findByTestId('Spinner')).toBeInTheDocument();
      expect(
        screen.queryByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveAsTitleInput)
      ).not.toBeInTheDocument();

      repoState = view();
      act(() => {
        dashboard.setState({ meta: { ...dashboard.state.meta } });
      });

      expect(
        await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveAsTitleInput)
      ).toBeInTheDocument();
      expect(screen.queryByTestId('Spinner')).not.toBeInTheDocument();
    });

    it('swaps to the provisioned form once the pick settles on a repository', async () => {
      let repoState = view();
      jest.mocked(useDashboardRepositoryView).mockImplementation(() => repoState);

      const { dashboard, openAndRender } = setup();
      await openAndRender({ saveAsCopy: true });
      expect(
        await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveAsTitleInput)
      ).toBeInTheDocument();

      repoState = view({ isProvisioned: true, repository: { ...folderlessRepo, target: 'folder' } });
      act(() => {
        dashboard.setState({ meta: { ...dashboard.state.meta, folderUid: 'provisioned-folder' } });
      });

      expect(screen.getByTestId('provisioned-form')).toHaveAttribute('data-held', 'false');
    });

    it('holds the provisioned form with saving blocked while it re-resolves', async () => {
      let repoState = view({ isProvisioned: true, repository: { ...folderlessRepo, target: 'folder' } });
      jest.mocked(useDashboardRepositoryView).mockImplementation(() => repoState);

      const { dashboard, openAndRender } = setup();
      await openAndRender({ saveAsCopy: true });
      expect(await screen.findByTestId('provisioned-form')).toHaveAttribute('data-held', 'false');

      repoState = view({
        isProvisioned: true,
        repository: { ...folderlessRepo, target: 'folder' },
        isHeld: true,
        lookup: { status: RepoViewStatus.Loading },
      });
      act(() => {
        dashboard.setState({ meta: { ...dashboard.state.meta, folderUid: 'some-folder' } });
      });

      expect(screen.getByTestId('provisioned-form')).toHaveAttribute('data-held', 'true');
      expect(screen.queryByTestId('Spinner')).not.toBeInTheDocument();
    });

    it('offers the database save only at the root of a folderless repository', async () => {
      jest
        .mocked(useDashboardRepositoryView)
        .mockReturnValue(view({ isProvisioned: true, repository: folderlessRepo, canChooseTarget: true }));

      const { dashboard, openAndRender } = setup();
      dashboard.setState({ uid: '', version: 0 });
      await openAndRender();

      expect(await screen.findByTestId('provisioned-form')).toBeInTheDocument();
      await userEvent.click(screen.getByRole('button', { name: 'Save to Grafana database instead' }));

      expect(
        await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveAsTitleInput)
      ).toBeInTheDocument();
      expect(screen.queryByTestId('provisioned-form')).not.toBeInTheDocument();
      await userEvent.click(screen.getByRole('button', { name: 'Save to Git repository instead' }));

      expect(await screen.findByTestId('provisioned-form')).toBeInTheDocument();

      // Inside a folder the folder decides, so there is nothing to choose
      jest
        .mocked(useDashboardRepositoryView)
        .mockReturnValue(view({ isProvisioned: true, repository: folderlessRepo, canChooseTarget: false }));
      act(() => {
        dashboard.setState({ meta: { ...dashboard.state.meta, folderUid: 'f1' } });
      });
      expect(screen.queryByRole('button', { name: /instead$/ })).not.toBeInTheDocument();
    });

    it('does not offer the database save at the root of a folder-target repository', async () => {
      jest
        .mocked(useDashboardRepositoryView)
        .mockReturnValue(view({ isProvisioned: true, repository: { ...folderlessRepo, target: 'folder' } }));

      const { dashboard, openAndRender } = setup();
      dashboard.setState({ uid: '', version: 0 });
      await openAndRender();

      expect(await screen.findByTestId('provisioned-form')).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /instead$/ })).not.toBeInTheDocument();
    });

    it('holds the form through a dead-end pick and names the missing repository', async () => {
      let repoState = view({ isProvisioned: true, repository: folderlessRepo });
      jest.mocked(useDashboardRepositoryView).mockImplementation(() => repoState);

      const { dashboard, openAndRender } = setup();
      dashboard.setState({ uid: '', version: 0 });
      await openAndRender();
      expect(await screen.findByTestId('provisioned-form')).toBeInTheDocument();

      // The picked folder is annotated with a repository that no longer exists
      repoState = view({
        isProvisioned: true,
        repository: folderlessRepo,
        isHeld: true,
        lookup: { status: RepoViewStatus.Orphaned },
      });
      act(() => {
        dashboard.setState({ meta: { ...dashboard.state.meta, folderUid: 'f2' } });
      });

      expect(screen.getByTestId('provisioned-form')).toHaveAttribute('data-held', 'true');
      expect(screen.getByText('The selected folder cannot be saved to')).toBeInTheDocument();

      // ...or its lookup failed outright
      repoState = view({
        isProvisioned: true,
        repository: folderlessRepo,
        isHeld: true,
        lookup: { status: RepoViewStatus.Error, error: new Error('boom') },
      });
      act(() => {
        dashboard.setState({ meta: { ...dashboard.state.meta, folderUid: 'f3' } });
      });

      expect(screen.getByTestId('provisioned-form')).toHaveAttribute('data-held', 'true');
      expect(screen.getByText('Error loading form')).toBeInTheDocument();
      expect(screen.queryByText('The selected folder cannot be saved to')).not.toBeInTheDocument();
    });

    it('keeps the database form up while a folder picked in it resolves', async () => {
      let repoState = view({ isProvisioned: true, repository: folderlessRepo, canChooseTarget: true });
      jest.mocked(useDashboardRepositoryView).mockImplementation(() => repoState);

      const { dashboard, openAndRender } = setup();
      dashboard.setState({ uid: '', version: 0 });
      await openAndRender();

      expect(await screen.findByTestId('provisioned-form')).toBeInTheDocument();
      await userEvent.click(screen.getByRole('button', { name: 'Save to Grafana database instead' }));
      const titleInput = await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveAsTitleInput);
      await userEvent.clear(titleInput);
      await userEvent.type(titleInput, 'Typed');

      // The pick lands in live meta before the lookup settles; the held root view must still decide
      repoState = view({
        isProvisioned: true,
        repository: folderlessRepo,
        canChooseTarget: true,
        isHeld: true,
        lookup: { status: RepoViewStatus.Loading },
      });
      act(() => {
        dashboard.setState({ meta: { ...dashboard.state.meta, folderUid: 'f1' } });
      });

      expect(screen.getByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveAsTitleInput)).toHaveValue('Typed');
      expect(screen.queryByTestId('provisioned-form')).not.toBeInTheDocument();
      expect(screen.queryByTestId('Spinner')).not.toBeInTheDocument();
      expect(screen.getByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton)).toBeDisabled();
      // Enter in the title field submits through the form's onSubmit, not the button; the hold must block that path too
      mockSaveDashboard();
      await userEvent.type(titleInput, '{enter}');
      await act(() => new Promise((resolve) => setTimeout(resolve, 0)));
      expect(saveDashboardMutationMock).not.toHaveBeenCalled();
      expect(screen.getByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveAsTitleInput)).toHaveValue('Typed');

      repoState = view({ isProvisioned: false, canChooseTarget: false });
      act(() => {
        dashboard.setState({ meta: { ...dashboard.state.meta } });
      });

      expect(screen.getByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveAsTitleInput)).toHaveValue('Typed');
      expect(screen.queryByTestId('provisioned-form')).not.toBeInTheDocument();
      expect(screen.queryByTestId('Spinner')).not.toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /instead$/ })).not.toBeInTheDocument();
      await waitFor(() =>
        expect(screen.getByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton)).toBeEnabled()
      );
    });

    it("warns when a new save's first lookup already dead-ends, and still offers the database form", async () => {
      jest
        .mocked(useDashboardRepositoryView)
        .mockReturnValue(view({ status: RepoViewStatus.Orphaned, orphanedRepoName: 'ghost', isMissingRepo: true }));

      const { dashboard, openAndRender } = setup();
      dashboard.setState({ uid: '', version: 0 });
      await openAndRender();

      expect(
        await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveAsTitleInput)
      ).toBeInTheDocument();
      expect(screen.getByText('The selected folder cannot be saved to')).toBeInTheDocument();
      expect(screen.queryByTestId('provisioned-form')).not.toBeInTheDocument();
    });

    it('titles a stored provisioned dashboard as provisioned, but never a new save', async () => {
      jest
        .mocked(useDashboardRepositoryView)
        .mockReturnValue(view({ isNewSave: false, isProvisioned: true, repository: folderlessRepo }));

      const stored = setup();
      await stored.openAndRender();
      expect(await screen.findByRole('heading', { name: 'Provisioned dashboard' })).toBeInTheDocument();
      cleanup();

      jest
        .mocked(useDashboardRepositoryView)
        .mockReturnValue(view({ isProvisioned: true, repository: folderlessRepo, canChooseTarget: true }));

      const fresh = setup();
      fresh.dashboard.setState({ uid: '', version: 0 });
      await fresh.openAndRender();
      expect(await screen.findByRole('heading', { name: 'Save dashboard' })).toBeInTheDocument();

      await userEvent.click(screen.getByRole('button', { name: 'Save to Grafana database instead' }));
      expect(await screen.findByRole('heading', { name: 'Save dashboard' })).toBeInTheDocument();
    });
  });

  it.each([false, true])('continues the pending action after saving (new dashboard: %s)', async (isNew) => {
    const { dashboard, openAndRender } = setup();
    if (isNew) {
      dashboard.setState({ uid: '', version: 0 });
    }
    dashboard.setState({ title: 'Updated title' });
    const onSaveSuccess = jest.fn();
    await openAndRender({ onSaveSuccess });
    mockSaveDashboard();
    await userEvent.click(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));
    await waitFor(() => expect(onSaveSuccess).toHaveBeenCalledTimes(1));
    expect(dashboard.state.isDirty).toBe(false);
  });

  describe('Tags', () => {
    it('Should send the tags set on a new dashboard before its first save', async () => {
      const { dashboard, openAndRender } = setup();

      act(() => {
        dashboard.setState({ uid: '', version: 0, tags: ['my-tag'] });
      });

      await openAndRender();
      expect(await screen.findByText('Save dashboard')).toBeInTheDocument();
      expect(screen.queryByLabelText('Copy tags')).not.toBeInTheDocument();

      mockSaveDashboard();
      await userEvent.click(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));

      const dataSent = saveDashboardMutationMock.mock.calls[0][0];
      expect(dataSent.dashboard.tags).toEqual(['my-tag']);
    });

    it('Should drop the source tags when saving a copy with Copy tags off', async () => {
      const { dashboard, openAndRender } = setup();

      act(() => {
        dashboard.setState({ tags: ['my-tag'] });
      });

      await openAndRender({ saveAsCopy: true });
      expect(await screen.findByText('Save dashboard copy')).toBeInTheDocument();

      mockSaveDashboard();
      await userEvent.click(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));

      const dataSent = saveDashboardMutationMock.mock.calls[0][0];
      expect(dataSent.dashboard.tags).toEqual([]);
    });

    it('Should add the source tags when saving a copy with Copy tags on', async () => {
      const { dashboard, openAndRender } = setup();

      act(() => {
        dashboard.setState({ tags: ['my-tag'] });
      });

      await openAndRender({ saveAsCopy: true });
      expect(await screen.findByText('Save dashboard copy')).toBeInTheDocument();

      await userEvent.click(screen.getByLabelText('Copy tags'));

      mockSaveDashboard();
      await userEvent.click(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));

      const dataSent = saveDashboardMutationMock.mock.calls[0][0];
      expect(dataSent.dashboard.tags).toEqual(['my-tag']);
    });
  });

  describe('Collapse all rows', () => {
    const rowsDashboard = (collapse: boolean[]): DashboardV2Spec => ({
      ...defaultSpec(),
      title: 'hello',
      layout: {
        kind: 'RowsLayout',
        spec: {
          rows: collapse.map((rowCollapse, i) => ({
            kind: 'RowsLayoutRow',
            spec: { title: `Row ${i}`, collapse: rowCollapse, layout: { kind: 'GridLayout', spec: { items: [] } } },
          })),
        },
      },
    });

    const setupV2 = (spec: DashboardV2Spec) => {
      const metadata = {
        name: 'my-uid',
        generation: 10,
        resourceVersion: '10',
        creationTimestamp: '2026-10-21T00:00:00Z',
      };
      const dashboard = transformSaveModelSchemaV2ToScene({
        apiVersion: 'dashboard.grafana.app/v2',
        kind: 'DashboardWithAccessInfo',
        spec,
        metadata,
        access: { canSave: true },
      });
      dashboard.setState({ $data: undefined });
      dashboard.setInitialSaveModel(transformSceneToSaveModelSchemaV2(dashboard), metadata);
      cleanUp();
      cleanUp = dashboard.activate();
      dashboard.onEnterEditMode();
      // An unrelated change, so Save is enabled
      dashboard.setState({ title: 'New title' });
      return dashboard;
    };

    const openAndRenderV2 = async (spec: DashboardV2Spec) => {
      const dashboard = setupV2(spec);
      await dashboard.openSaveDrawer({});
      render(
        <TestProvider>
          <DashboardOverlay dashboard={dashboard} />
        </TestProvider>
      );
      return dashboard;
    };

    const liveRowsCollapse = (dashboard: DashboardScene) => {
      const live = transformSceneToSaveModelSchemaV2(dashboard);
      return live.layout.kind === 'RowsLayout' ? live.layout.spec.rows.map((row) => row.spec.collapse) : undefined;
    };

    const savedRowsCollapse = () => {
      const saved: DashboardV2Spec = saveDashboardMutationMock.mock.calls[0][0].dashboard;
      return saved.layout.kind === 'RowsLayout' ? saved.layout.spec.rows.map((row) => row.spec.collapse) : undefined;
    };

    it('saves every row collapsed when Collapse all rows is ticked', async () => {
      await openAndRenderV2(rowsDashboard([false, true]));
      mockSaveDashboard();

      await userEvent.click(await screen.findByRole('checkbox', { name: /Collapse all rows/ }));
      await userEvent.click(screen.getByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));

      expect(savedRowsCollapse()).toEqual([true, true]);
    });

    it('collapses the live rows after saving and keeps them collapsed on discard', async () => {
      const dashboard = await openAndRenderV2(rowsDashboard([false, true]));
      mockSaveDashboard();

      await userEvent.click(await screen.findByRole('checkbox', { name: /Collapse all rows/ }));
      await userEvent.click(screen.getByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));

      await waitFor(() => expect(liveRowsCollapse(dashboard)).toEqual([true, true]));
      expect(dashboard.state.isDirty).toBe(false);

      act(() => dashboard.exitEditMode({ skipConfirm: true, restoreInitialState: true }));
      expect(liveRowsCollapse(dashboard)).toEqual([true, true]);
    });

    it('collapses the rows in an open JSON Model editor after saving', async () => {
      const dashboard = setupV2(rowsDashboard([false, true]));
      const view = new JsonModelEditView({});
      dashboard.setState({ editview: view });
      view.setState({ jsonText: view.getJsonText() });
      await dashboard.openSaveDrawer({});
      render(
        <TestProvider>
          <DashboardOverlay dashboard={dashboard} />
        </TestProvider>
      );
      mockSaveDashboard();

      await userEvent.click(await screen.findByRole('checkbox', { name: /Collapse all rows/ }));
      await userEvent.click(screen.getByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));

      await waitFor(() => expect(savedRowsCollapse()).toEqual([true, true]));
      const edited = dashboard.getRawJsonFromEditor();
      expect(
        edited && 'layout' in edited && edited.layout.kind === 'RowsLayout'
          ? edited.layout.spec.rows.map((row) => row.spec.collapse)
          : undefined
      ).toEqual([true, true]);
      expect(dashboard.state.isDirty).toBe(false);
    });

    it('saves rows as they are when Collapse all rows is left unticked', async () => {
      const dashboard = await openAndRenderV2(rowsDashboard([false, true]));
      mockSaveDashboard();

      expect(await screen.findByRole('checkbox', { name: /Collapse all rows/ })).not.toBeChecked();
      await userEvent.click(screen.getByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));

      expect(savedRowsCollapse()).toEqual([false, true]);
      expect(liveRowsCollapse(dashboard)).toEqual([false, true]);
    });

    it('does not offer Collapse all rows when every row is already collapsed', async () => {
      await openAndRenderV2(rowsDashboard([true, true]));

      expect(await ui.saveDashbordText.find()).toBeInTheDocument();
      expect(screen.queryByRole('checkbox', { name: /Collapse all rows/ })).not.toBeInTheDocument();
    });

    it('does not offer Collapse all rows for a classic dashboard with an expanded row', async () => {
      const dashboard = transformSaveModelToScene({
        dashboard: {
          title: 'hello',
          uid: 'my-uid',
          schemaVersion: 30,
          version: 10,
          panels: [
            { id: 1, type: 'row', title: 'Row', collapsed: false, gridPos: { x: 0, y: 0, w: 24, h: 1 }, panels: [] },
          ],
        },
        meta: {},
      });
      dashboard.setState({ $data: undefined });
      dashboard.setInitialSaveModel(transformSceneToSaveModel(dashboard));
      cleanUp();
      cleanUp = dashboard.activate();
      dashboard.onEnterEditMode();
      dashboard.setState({ title: 'New title' });
      await dashboard.openSaveDrawer({});
      render(
        <TestProvider>
          <DashboardOverlay dashboard={dashboard} />
        </TestProvider>
      );

      expect(await ui.saveDashbordText.find()).toBeInTheDocument();
      expect(screen.queryByRole('checkbox', { name: /Collapse all rows/ })).not.toBeInTheDocument();
    });
  });

  describe('Save tracking', () => {
    let provisioningEnabled = config.provisioningEnabled;

    const events = (name: string) =>
      jest
        .mocked(reportInteraction)
        .mock.calls.filter(([event]) => event === name)
        .map(([, properties]) => properties);

    const editPeriodsEnded = (dashboard: DashboardScene) => {
      const { edit_session_id } = dashboard.getEditSessionTracking();
      return () => events('dashboards_edit_period_ended').filter((p) => p?.edit_session_id === edit_session_id);
    };

    beforeEach(() => {
      provisioningEnabled = config.provisioningEnabled;
      config.provisioningEnabled = false;
      jest.mocked(reportInteraction).mockClear();
    });

    afterEach(() => {
      config.provisioningEnabled = provisioningEnabled;
    });

    it('reports a saved copy of an existing dashboard as copied, with a saved_as_copy edit period', async () => {
      const { dashboard, openAndRender } = setup();
      const periodsEnded = editPeriodsEnded(dashboard);
      await openAndRender({ saveAsCopy: true });
      expect(await screen.findByText('Save dashboard copy')).toBeInTheDocument();

      mockSaveDashboard();
      await userEvent.click(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));

      await waitFor(() =>
        expect(events('grafana_dashboard_copied')).toEqual([
          expect.objectContaining({ name: 'hello Copy', url: 'my-url', edit_session_id: expect.any(String) }),
        ])
      );
      expect(periodsEnded()).toEqual([expect.objectContaining({ outcome: 'saved_as_copy' })]);
      expect(events('grafana_dashboard_saved')).toEqual([]);
      expect(events('grafana_dashboard_created')).toEqual([]);
    });

    it('does not report a copy or end the edit period when the copy fails to save', async () => {
      const { dashboard, openAndRender } = setup();
      const periodsEnded = editPeriodsEnded(dashboard);
      await openAndRender({ saveAsCopy: true });
      expect(await screen.findByText('Save dashboard copy')).toBeInTheDocument();

      mockSaveDashboard({
        rawError: k8sStatusError(429, { reason: 'TooManyRequests', message: 'dashboard quota reached' }),
      });
      await userEvent.click(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));

      expect(await screen.findByText('dashboard quota reached')).toBeInTheDocument();
      expect(events('grafana_dashboard_copied')).toEqual([]);
      expect(periodsEnded()).toEqual([]);
    });

    it('reports the first save of a new dashboard as created, not copied', async () => {
      const { dashboard, openAndRender } = setup();
      act(() => {
        dashboard.setState({ uid: '', version: 0 });
      });
      const periodsEnded = editPeriodsEnded(dashboard);
      await openAndRender();
      expect(await screen.findByText('Save dashboard')).toBeInTheDocument();

      mockSaveDashboard();
      await userEvent.click(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));

      await waitFor(() =>
        expect(events('grafana_dashboard_created')).toEqual([expect.objectContaining({ name: 'hello' })])
      );
      expect(periodsEnded()).toEqual([expect.objectContaining({ outcome: 'saved' })]);
      expect(events('grafana_dashboard_copied')).toEqual([]);
    });

    it('reports an ordinary save as saved, not copied', async () => {
      const { dashboard, openAndRender } = setup();
      dashboard.setState({ title: 'New title' });
      const periodsEnded = editPeriodsEnded(dashboard);
      await openAndRender();

      mockSaveDashboard();
      await userEvent.click(await screen.findByTestId(selectors.components.Drawer.DashboardSaveDrawer.saveButton));

      await waitFor(() =>
        expect(events('grafana_dashboard_saved')).toEqual([expect.objectContaining({ name: 'New title' })])
      );
      expect(periodsEnded()).toEqual([expect.objectContaining({ outcome: 'saved' })]);
      expect(events('grafana_dashboard_copied')).toEqual([]);
    });
  });

  describe('Template save flows', () => {
    afterEach(() => {
      registerSaveAsTemplateForm(null as unknown as Parameters<typeof registerSaveAsTemplateForm>[0]);
      registerSaveDashboardTemplateForm(null as unknown as Parameters<typeof registerSaveDashboardTemplateForm>[0]);
    });

    it('renders the registered SaveAsTemplateForm when saveAsDashboardTemplate is true', async () => {
      const StubForm = (_: SaveAsTemplateFormProps) => (
        <div data-testid="stub-save-as-template-form">SaveAsTemplateForm stub</div>
      );
      registerSaveAsTemplateForm(StubForm);

      const { openAndRender } = setup();
      await openAndRender({ saveAsDashboardTemplate: true });

      expect(await screen.findByTestId('stub-save-as-template-form')).toBeInTheDocument();
      expect(await screen.findByText('Save as template')).toBeInTheDocument();
      expect(screen.queryByRole('tab', { name: /Details/i })).toBeInTheDocument();
    });

    it('renders the registered SaveDashboardTemplateForm when saveDashboardTemplate is true', async () => {
      const StubForm = (_: SaveDashboardTemplateFormProps) => (
        <div data-testid="stub-update-template-form">SaveDashboardTemplateForm stub</div>
      );
      registerSaveDashboardTemplateForm(StubForm);

      const { openAndRender } = setup();
      await openAndRender({ saveDashboardTemplate: true });

      expect(await screen.findByTestId('stub-update-template-form')).toBeInTheDocument();
      expect(await screen.findByText('Save template')).toBeInTheDocument();
      expect(screen.queryByRole('tab', { name: /Details/i })).toBeInTheDocument();
    });

    it('falls back to the standard save form when saveAsDashboardTemplate is true but no form is registered', async () => {
      const { openAndRender } = setup();
      await openAndRender({ saveAsDashboardTemplate: true });

      // No crash, drawer still mounts with the save-as-template title even without the extension form
      expect(await screen.findByText('Save as template')).toBeInTheDocument();
      // The standard save form should be rendered as the fallback
      expect(screen.queryByTestId('stub-save-as-template-form')).not.toBeInTheDocument();
    });
  });
});

interface MockBackendApiOptions {
  saveError: 'version-mismatch' | 'name-exists' | 'plugin-dashboard';
  /** A verbatim rejection, so tests can use the real apiserver Status shape. */
  rawError: FetchError;
}

/** Mirrors what the apiserver actually rejects a failed write with. */
function k8sStatusError(status: number, overrides: Partial<MetaStatus>): FetchError<MetaStatus> {
  return {
    status,
    statusText: 'Error',
    config: { url: '/apis/dashboard.grafana.app/v1beta1/namespaces/default/dashboards/my-uid' },
    data: {
      kind: 'Status',
      apiVersion: 'v1',
      status: 'Failure',
      code: status,
      message: '',
      ...overrides,
    },
  };
}

function mockSaveDashboard(options: Partial<MockBackendApiOptions> = {}) {
  saveDashboardMutationMock.mockClear();

  if (options.rawError) {
    saveDashboardMutationMock.mockResolvedValue({ error: options.rawError });

    return;
  }

  if (options.saveError) {
    saveDashboardMutationMock.mockResolvedValue({
      error: { status: 412, data: { status: 'version-mismatch', message: 'sad face' } },
    });

    return;
  }

  saveDashboardMutationMock.mockResolvedValue({
    data: {
      id: 10,
      uid: 'my-uid-from-resp',
      slug: 'my-slug-from-resp',
      status: 'success',
      url: 'my-url',
      version: 11,
      ...options,
    } as SaveDashboardResponseDTO,
  });
}

let cleanUp = () => {};

function buildControlledWorker() {
  const worker = {
    postMessage: jest.fn<void, [DashboardChangesRequest]>(),
    onmessage: null as ((event: MessageEvent<DashboardChangesResponse>) => void) | null,
    terminate: jest.fn(),
  };
  jest.mocked(createWorker).mockReturnValue(worker as unknown as CorsWorker);
  return worker;
}

function setup(overrides?: Partial<DashboardSceneState>, isV2 = false) {
  const metadata = {
    name: 'my-uid',
    generation: 10,
    resourceVersion: '10',
    creationTimestamp: '2026-10-21T00:00:00Z',
  };
  const dashboard = isV2
    ? transformSaveModelSchemaV2ToScene({
        apiVersion: 'dashboard.grafana.app/v2',
        kind: 'DashboardWithAccessInfo',
        metadata,
        spec: { ...defaultSpec(), title: 'hello' },
        access: { canSave: true },
      })
    : transformSaveModelToScene({
        dashboard: {
          title: 'hello',
          uid: 'my-uid',
          schemaVersion: 30,
          panels: [],
          version: 10,
          templating: {
            list: [
              {
                name: 'constant',
                query: 'a constant value',
                type: 'constant',
              },
            ],
          },
        },
        meta: {},
        ...overrides,
      });

  // Clear any data layers
  dashboard.setState({ $data: undefined });

  if (isV2) {
    dashboard.setInitialSaveModel(transformSceneToSaveModelSchemaV2(dashboard), metadata);
  } else {
    dashboard.setInitialSaveModel(transformSceneToSaveModel(dashboard));
  }

  cleanUp();
  cleanUp = dashboard.activate();

  dashboard.onEnterEditMode();

  const openAndRender = async (
    opts: {
      showDiff?: boolean;
      saveAsCopy?: boolean;
      saveAsDashboardTemplate?: boolean;
      saveDashboardTemplate?: boolean;
      onSaveSuccess?: () => void;
    } = {}
  ) => {
    await dashboard.openSaveDrawer(opts);
    const drawer = dashboard.state.overlay as SaveDashboardDrawer;
    render(
      <TestProvider>
        <DashboardOverlay dashboard={dashboard} />
      </TestProvider>
    );

    return drawer;
  };

  //  await act(() => Promise.resolve());
  return { dashboard, openAndRender };
}
