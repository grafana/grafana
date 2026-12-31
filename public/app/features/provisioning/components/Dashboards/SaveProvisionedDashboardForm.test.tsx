import { HttpResponse, http } from 'msw';
import { act, render, screen, waitFor } from 'test/test-utils';

import { type GrafanaConfig, locationUtil } from '@grafana/data';
import { type Dashboard } from '@grafana/schema';
import {
  defaultSpec as defaultDashboardV2Spec,
  type Spec as DashboardV2Spec,
} from '@grafana/schema/apis/dashboard.grafana.app/v2';
import { mockComboboxRect } from '@grafana/test-utils';
import { PROVISIONING_API_BASE as BASE } from '@grafana/test-utils/handlers';
import server from '@grafana/test-utils/server';
import {
  AnnoKeyFolder,
  AnnoKeyManagerIdentity,
  AnnoKeyManagerKind,
  AnnoKeySourcePath,
  ManagerKind,
} from 'app/features/apiserver/types';
import {
  type CommittedPendingChanges,
  finishCommittingPendingChanges,
  getCommittedPendingChanges,
} from 'app/features/dashboard-scene/lifecycle/pendingChangesSave';
import { type SaveDashboardDrawer } from 'app/features/dashboard-scene/saving/SaveDashboardDrawer';
import { collapseRowsAfterSave } from 'app/features/dashboard-scene/saving/collapseRowsAfterSave';
import { type DashboardScene } from 'app/features/dashboard-scene/scene/DashboardScene';
import { dashboardWatcher } from 'app/features/live/dashboard/dashboardWatcher';
import { validationSrv } from 'app/features/manage-dashboards/services/ValidationSrv';

import { setupProvisioningMswServer } from '../../mocks/server';

import { type Props, SaveProvisionedDashboardForm } from './SaveProvisionedDashboardForm';

setupProvisioningMswServer();

jest.mock('@grafana/runtime', () => {
  const actual = jest.requireActual('@grafana/runtime');
  return {
    ...actual,
    config: {
      ...actual.config,
      panels: {
        debug: {
          state: 'alpha',
        },
      },
      provisioningEnabled: false,
    },
  };
});

jest.mock('app/features/live/dashboard/dashboardWatcher', () => ({
  dashboardWatcher: {
    ignoreSaveIndefinitely: jest.fn(),
    clearIgnoreSave: jest.fn(),
    ignoreNextSave: jest.fn(),
  },
}));

jest.mock('app/features/provisioning/components/Shared/ProvisioningAwareFolderPicker', () => {
  return {
    ProvisioningAwareFolderPicker: ({
      onChange,
      value,
    }: {
      onChange: (uid?: string, title?: string) => void;
      value?: string;
    }) => (
      <>
        <button
          type="button"
          data-testid="folder-picker"
          data-folder-uid={value}
          onClick={() => onChange('picked-folder', 'Picked Folder')}
        >
          Mocked Folder Picker
        </button>
        <button type="button" data-testid="folder-picker-root" onClick={() => onChange('', 'Dashboards')}>
          Mocked Root Pick
        </button>
      </>
    ),
  };
});

jest.mock('app/features/manage-dashboards/services/ValidationSrv', () => {
  const actual = jest.requireActual('app/features/manage-dashboards/services/ValidationSrv');
  return {
    ...actual,
    validationSrv: {
      validateNewDashboardName: jest.fn(),
    },
  };
});

jest.mock('app/features/dashboard-scene/lifecycle/pendingChangesSave', () => ({
  getCommittedPendingChanges: jest.fn(() => undefined),
  finishCommittingPendingChanges: jest.fn(async () => undefined),
}));

const mockNavigate = jest.fn();
jest.mock('react-router-dom-v5-compat', () => {
  const actual = jest.requireActual('react-router-dom-v5-compat');
  return {
    ...actual,
    useNavigate: () => mockNavigate,
  };
});

// Mock the new hooks that depend on router context
jest.mock('../../hooks/usePRBranch', () => ({
  usePRBranch: jest.fn().mockReturnValue(undefined),
}));

jest.mock('../../hooks/useLastBranch', () => ({
  useLastBranch: jest.fn().mockReturnValue({
    getLastBranch: jest.fn().mockReturnValue(undefined),
    setLastBranch: jest.fn(),
  }),
}));

jest.mock('../../hooks/useGetRepositoryFolders', () => ({
  useGetRepositoryFolders: jest.fn().mockReturnValue({ options: [], loading: false, error: null }),
}));

// The real helper walks a live scene; these tests render the form with dashboard stubs
jest.mock('app/features/dashboard-scene/saving/collapseRowsAfterSave', () => ({
  collapseRowsAfterSave: jest.fn(),
}));

jest.mock('app/features/dashboard-scene/saving/SaveDashboardForm', () => {
  const actual = jest.requireActual('app/features/dashboard-scene/saving/SaveDashboardForm');
  return {
    ...actual,
    SaveDashboardFormCommonOptions: () => <div data-testid="common-options">Common Options</div>,
  };
});

function setup(props: Partial<Props> = {}) {
  const mockDashboard: Dashboard = {
    title: 'Test Dashboard',
    panels: [],
    schemaVersion: 36,
  };

  const dashboardState = {
    meta: { folderUid: 'folder-uid', slug: 'test-dashboard' },
    title: 'Test Dashboard',
    description: 'Test Description',
    isDirty: true,
  };
  const defaultProps: Props = {
    dashboard: {
      state: dashboardState,
      useState: () => dashboardState,
      setState: jest.fn(),
      closeModal: jest.fn(),
      getSaveModel: jest.fn().mockReturnValue({}),
      saveCompleted: jest.fn(),
      getSaveAsModel: jest.fn().mockReturnValue(mockDashboard),
      setManager: jest.fn(),
      getRawJsonFromEditor: jest.fn().mockReturnValue(undefined),
    } as unknown as DashboardScene,
    drawer: {
      onClose: jest.fn(),
      state: {},
    } as unknown as SaveDashboardDrawer,
    changeInfo: {
      changedSaveModel: mockDashboard,
      initialSaveModel: mockDashboard,
      diffCount: 0,
      hasChanges: true,
      hasTimeChanges: false,
      hasVariableValueChanges: false,
      hasRefreshChange: false,
      diffs: {},
    },
    isNew: true,
    repository: {
      type: 'github',
      name: 'test-repo',
      title: 'Test Repo',
      workflows: ['branch', 'write'],
      branch: 'main',
      target: 'folder',
    },
    defaultValues: {
      ref: 'dashboard/2023-01-01-abcde',
      path: 'test-dashboard.json',
      repo: 'test-repo',
      comment: '',
      folder: { uid: 'folder-uid', title: '' },
      title: 'Test Dashboard',
      description: 'Test Description',
    },
    readOnly: false,
    canPushToConfiguredBranch: true,
    isHeld: false,
    ...props,
  };

  return {
    props: defaultProps,
    ...render(<SaveProvisionedDashboardForm {...defaultProps} />),
  };
}

function setupFolderless(
  overrides: {
    repository?: Partial<NonNullable<Props['repository']>>;
    defaultValues?: Partial<Props['defaultValues']>;
    isHeld?: boolean;
    canPushToConfiguredBranch?: boolean;
  } = {}
) {
  return setup({
    isHeld: overrides.isHeld ?? false,
    canPushToConfiguredBranch: overrides.canPushToConfiguredBranch ?? true,
    repository: {
      type: 'github',
      name: 'test-repo',
      title: 'Test Repo',
      workflows: ['write'],
      branch: 'main',
      target: 'folderless',
      ...overrides.repository,
    },
    defaultValues: {
      ref: 'main',
      path: 'test-dashboard.json',
      repo: 'test-repo',
      comment: '',
      folder: { uid: '', title: '' },
      title: 'Test Dashboard',
      description: '',
      ...overrides.defaultValues,
    },
  });
}

// An existing, unchanged dashboard scene — for tests where Save must be driven by something
// other than the dashboard being dirty (branch retarget, recoverToNewBranch recovery).
function makeNotDirtyDashboard(): DashboardScene {
  const state = {
    meta: { folderUid: 'folder-uid', slug: 'test-dashboard', k8s: { name: 'test-dashboard' } },
    title: 'Test Dashboard',
    description: 'Test Description',
    isDirty: false,
  };
  return {
    state,
    useState: () => state,
    setState: jest.fn(),
    closeModal: jest.fn(),
    getSaveModel: jest.fn().mockReturnValue({}),
    saveCompleted: jest.fn(),
    getSaveAsModel: jest.fn().mockReturnValue({}),
    setManager: jest.fn(),
    getRawJsonFromEditor: jest.fn().mockReturnValue(undefined),
  } as unknown as DashboardScene;
}

function requireCapturedRequest(capturedRequest: { url: URL; body: unknown } | null): { url: URL; body: unknown } {
  expect(capturedRequest).not.toBeNull();
  return capturedRequest as { url: URL; body: unknown };
}

// Minimal ResourceWrapper body the real useProvisionedRequestHandler can consume. Echoes the request's
// ref the way the backend does: present for a branch commit, absent for a direct write.
function saveSuccessResponse(request: Request, name: string, title: string) {
  return HttpResponse.json({
    ref: new URL(request.url).searchParams.get('ref') ?? undefined,
    path: 'test-dashboard.json',
    resource: {
      upsert: {
        apiVersion: 'v1',
        kind: 'Dashboard',
        metadata: { name, uid: name },
        spec: { title },
      },
    },
  });
}

describe('SaveProvisionedDashboardForm', () => {
  let capturedRequest: { url: URL; body: unknown } | null = null;
  const originalHref = window.location.href;

  beforeEach(() => {
    capturedRequest = null;
    jest.clearAllMocks();
    (validationSrv.validateNewDashboardName as jest.Mock).mockResolvedValue(true);
    // Serve from a sub path: the router basename carries it, so navigate() must get bare paths
    locationUtil.initialize({
      config: { appSubUrl: '/grafana' } as GrafanaConfig,
      getTimeRangeForUrl: jest.fn(),
      getVariablesUrlParams: jest.fn(),
    });
  });

  afterEach(() => {
    window.history.replaceState({}, '', originalHref);
  });

  it('should render the form with correct fields for a new dashboard', async () => {
    setup();

    // Wait for async RTK Query operations to settle
    expect(await screen.findByRole('form')).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: /title/i })).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: /description/i })).toBeInTheDocument();
    expect(screen.getByTestId('folder-picker')).toBeInTheDocument();
    expect(screen.getByRole('combobox', { name: /folder/i })).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: /filename/i })).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: /comment/i })).toBeInTheDocument();
    expect(screen.getByRole('combobox', { name: /branch/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /save/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /cancel/i })).toBeInTheDocument();
  });

  it('should render the form with correct fields for an existing dashboard', async () => {
    // existing dashboards show "Common Options" instead of the title/desc fields
    setup({ isNew: false });

    expect(await screen.findByTestId('common-options')).toBeInTheDocument();
    expect(screen.getByRole('combobox', { name: /folder/i })).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: /filename/i })).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: /comment/i })).toBeInTheDocument();
    expect(screen.getByRole('combobox', { name: /branch/i })).toBeInTheDocument();
    expect(screen.queryByRole('textbox', { name: /title/i })).not.toBeInTheDocument();
    expect(screen.queryByRole('textbox', { name: /description/i })).not.toBeInTheDocument();
  });

  it('should save a new dashboard successfully', async () => {
    server.use(
      http.post(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
        const url = new URL(request.url);
        capturedRequest = { url, body: await request.json() };
        return saveSuccessResponse(request, 'new-dashboard', 'New Dashboard');
      })
    );

    const newDashboard = {
      apiVersion: 'dashboard.grafana.app/v1alpha1',
      kind: 'Dashboard',
      metadata: {
        generateName: 'p',
        name: undefined,
      },
      spec: {
        title: 'New Dashboard',
        description: 'New Description',
        panels: [],
        schemaVersion: 36,
      },
    };

    const { user, props } = setup();
    props.dashboard.getSaveResource = jest.fn().mockReturnValue(newDashboard);

    const titleInput = screen.getByRole('textbox', { name: /title/i });
    const descriptionInput = screen.getByRole('textbox', { name: /description/i });
    const filenameInput = screen.getByRole('textbox', { name: /filename/i });
    const commentInput = screen.getByRole('textbox', { name: /comment/i });

    await user.clear(titleInput);
    await user.clear(descriptionInput);
    await user.clear(commentInput);

    await user.type(titleInput, 'New Dashboard');
    await user.type(descriptionInput, 'New Description');

    await user.clear(filenameInput);
    await user.type(filenameInput, 'custom-filename.json');
    await user.type(commentInput, 'Initial commit');

    const submitButton = screen.getByRole('button', { name: /save/i });
    await user.click(submitButton);

    await waitFor(() => {
      expect(capturedRequest).not.toBeNull();
    });

    const request = requireCapturedRequest(capturedRequest);
    expect(request.url.pathname).toContain('/repositories/test-repo/files/custom-filename.json');
    expect(request.url.searchParams.get('ref')).toBe('dashboard/2023-01-01-abcde');
    expect(request.url.searchParams.get('message')).toBe('Initial commit');
    expect(request.body).toEqual(newDashboard);

    // Success path completes the save and navigates to the newly created dashboard
    await waitFor(() => {
      expect(props.dashboard.saveCompleted).toHaveBeenCalled();
    });
    expect(mockNavigate).toHaveBeenCalledWith('/d/new-dashboard/new-dashboard');
    expect(dashboardWatcher.clearIgnoreSave).toHaveBeenCalled();
  });

  it('completes a new dashboard save with the scene state as the save as source', async () => {
    server.use(
      http.post(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
        const url = new URL(request.url);
        capturedRequest = { url, body: await request.json() };
        return saveSuccessResponse(request, 'new-dashboard', 'New Dashboard');
      })
    );

    const newDashboard = {
      apiVersion: 'dashboard.grafana.app/v1alpha1',
      kind: 'Dashboard',
      metadata: { generateName: 'p' },
      spec: { title: 'New Dashboard', panels: [], schemaVersion: 36 },
    };

    const { user, props } = setup();
    props.dashboard.getSaveResource = jest.fn().mockReturnValue(newDashboard);

    const titleInput = screen.getByRole('textbox', { name: /title/i });
    await user.clear(titleInput);
    await user.type(titleInput, 'New Dashboard');
    await user.click(screen.getByRole('button', { name: /save/i }));

    await waitFor(() => {
      expect(props.dashboard.saveCompleted).toHaveBeenCalledWith(
        newDashboard.spec,
        expect.anything(),
        'folder-uid',
        props.dashboard.state
      );
    });
  });

  it('uses the repository commit.singleResourceMessageTemplate when the comment is empty', async () => {
    server.use(
      http.post(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
        const url = new URL(request.url);
        capturedRequest = { url, body: await request.json() };
        return saveSuccessResponse(request, 'new-dashboard', 'Test Dashboard');
      })
    );

    const { user, props } = setup({
      repository: {
        type: 'github',
        name: 'test-repo',
        title: 'Test Repo',
        workflows: ['branch', 'write'],
        target: 'folder',
        commit: { singleResourceMessageTemplate: 'feat({{resourceKind}}s): {{action}} {{title}}' },
      },
    });
    props.dashboard.getSaveResource = jest.fn().mockReturnValue({
      apiVersion: 'dashboard.grafana.app/v1alpha1',
      kind: 'Dashboard',
      metadata: { generateName: 'p' },
      spec: { title: 'Test Dashboard', panels: [], schemaVersion: 36 },
    });

    const commentInput = screen.getByRole('textbox', { name: /comment/i });
    await user.clear(commentInput);

    await user.click(screen.getByRole('button', { name: /save/i }));

    await waitFor(() => {
      expect(capturedRequest).not.toBeNull();
    });
    const request = requireCapturedRequest(capturedRequest);
    expect(request.url.searchParams.get('message')).toBe('feat(dashboards): create Test Dashboard');
  });

  it('should update an existing dashboard successfully', async () => {
    server.use(
      http.put(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
        const url = new URL(request.url);
        capturedRequest = { url, body: await request.json() };
        return saveSuccessResponse(request, 'test-dashboard', 'Test Dashboard');
      })
    );

    const updatedDashboard = {
      apiVersion: 'dashboard.grafana.app/vXyz',
      metadata: {
        name: 'test-dashboard',
        annotations: {
          [AnnoKeyFolder]: 'folder-uid',
          [AnnoKeySourcePath]: 'path/to/file.json',
        },
      },
      spec: { title: 'Test Dashboard', description: 'Test Description' },
    };
    const { user } = setup({
      isNew: false,
      dashboard: {
        state: {
          meta: {
            folderUid: updatedDashboard.metadata.annotations[AnnoKeyFolder],
            slug: 'test-dashboard',
            uid: updatedDashboard.metadata.name,
            k8s: updatedDashboard.metadata,
          },
          title: 'Test Dashboard',
          description: 'Test Description',
          isDirty: true,
        },
        useState: () => ({
          meta: {
            folderUid: updatedDashboard.metadata.annotations[AnnoKeyFolder],
            slug: 'test-dashboard',
            uid: updatedDashboard.metadata.name,
            k8s: updatedDashboard.metadata,
          },
          title: 'Test Dashboard',
          description: 'Test Description',
          isDirty: true,
        }),
        setState: jest.fn(),
        closeModal: jest.fn(),
        getSaveModel: jest.fn().mockReturnValue({}),
        saveCompleted: jest.fn(),
        getSaveResource: jest.fn().mockReturnValue(updatedDashboard),
        getSaveResourceFromSpec: jest.fn().mockReturnValue(updatedDashboard),
        setManager: jest.fn(),
        getRawJsonFromEditor: jest.fn().mockReturnValue(undefined),
      } as unknown as DashboardScene,
    });

    expect(screen.getByRole('textbox', { name: /filename/i })).toBeInTheDocument();

    const commentInput = screen.getByRole('textbox', { name: /comment/i });
    await user.clear(commentInput);
    await user.type(commentInput, 'Update dashboard');
    const submitButton = screen.getByRole('button', { name: /save/i });
    await user.click(submitButton);

    await waitFor(() => {
      expect(capturedRequest).not.toBeNull();
    });

    const request = requireCapturedRequest(capturedRequest);
    expect(request.url.pathname).toContain('/repositories/test-repo/files/test-dashboard.json');
    expect(request.url.searchParams.get('ref')).toBe('dashboard/2023-01-01-abcde');
    expect(request.url.searchParams.get('message')).toBe('Update dashboard');
    expect(request.body).toEqual(updatedDashboard);
  });

  // Regression: when updating a git-synced dashboard the committed body must come
  // from the change-trimmed model (changeInfo.changedSaveModel), not the full scene
  // save model. Otherwise unsaved variable/time/refresh values leak into the PR even
  // when the user leaves "Change default variables" unchecked (see issue #127533).
  it('commits the change-trimmed model, not the full save model, when updating', async () => {
    server.use(
      http.put(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
        const url = new URL(request.url);
        capturedRequest = { url, body: await request.json() };
        return saveSuccessResponse(request, 'test-dashboard', 'Test Dashboard');
      })
    );

    // The trimmed model the drawer would produce with "Change default variables" off.
    const trimmedResource = {
      apiVersion: 'dashboard.grafana.app/vXyz',
      kind: 'Dashboard',
      metadata: { name: 'test-dashboard' },
      spec: { title: 'Test Dashboard', templating: { list: [{ name: 'v', current: { value: 'original' } }] } },
    };
    const trimmedSaveModel = trimmedResource.spec;

    // getSaveResource would serialize the full scene (current variable value) — the bug.
    const fullResource = {
      ...trimmedResource,
      spec: { title: 'Test Dashboard', templating: { list: [{ name: 'v', current: { value: 'changed' } }] } },
    };

    const getSaveResourceFromSpec = jest.fn().mockReturnValue(trimmedResource);
    const getSaveResource = jest.fn().mockReturnValue(fullResource);
    const saveCompleted = jest.fn();
    // Full, untrimmed scene model — must NOT be used to baseline after save.
    const fullSaveModel = {
      title: 'Test Dashboard',
      templating: { list: [{ name: 'v', current: { value: 'changed' } }] },
    };
    const getSaveModel = jest.fn().mockReturnValue(fullSaveModel);

    const { user } = setup({
      isNew: false,
      changeInfo: {
        // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
        changedSaveModel: trimmedSaveModel as unknown as Dashboard,
        // Distinct baseline (old title) so the fixture reads coherently: an existing
        // dashboard with a real, saved change.
        // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
        initialSaveModel: {
          title: 'Original Dashboard',
          templating: { list: [{ name: 'v', current: { value: 'original' } }] },
        } as unknown as Dashboard,
        diffCount: 1,
        hasChanges: true,
        hasTimeChanges: false,
        hasVariableValueChanges: false,
        hasRefreshChange: false,
        diffs: {},
      },
      dashboard: {
        state: { meta: { folderUid: 'folder-uid', slug: 'test-dashboard', uid: 'test-dashboard' }, isDirty: true },
        useState: () => ({
          meta: { folderUid: 'folder-uid', slug: 'test-dashboard', uid: 'test-dashboard' },
          isDirty: true,
        }),
        setState: jest.fn(),
        saveCompleted,
        getSaveModel,
        getSaveResource,
        getSaveResourceFromSpec,
        setManager: jest.fn(),
        getRawJsonFromEditor: jest.fn().mockReturnValue(undefined),
        // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
      } as unknown as DashboardScene,
    });

    await user.click(screen.getByRole('button', { name: /save/i }));

    await waitFor(() => {
      expect(capturedRequest).not.toBeNull();
    });

    // Body must be built from the trimmed changedSaveModel, and getSaveResource
    // (the full scene serializer) must not be used on the update path.
    expect(getSaveResourceFromSpec).toHaveBeenCalledWith(trimmedSaveModel);
    expect(getSaveResource).not.toHaveBeenCalled();
    const request = requireCapturedRequest(capturedRequest);
    expect(request.body).toEqual(trimmedResource);

    // saveCompleted must re-baseline against the same trimmed model, not the full
    // scene model — otherwise change detection treats the omitted values as saved.
    await waitFor(() => {
      expect(saveCompleted).toHaveBeenCalledWith(trimmedSaveModel, expect.anything(), expect.anything(), undefined);
    });
    expect(saveCompleted).not.toHaveBeenCalledWith(fullSaveModel, expect.anything(), expect.anything(), undefined);
  });

  it('shows the in-progress state on Save while new dashboard validation is pending', async () => {
    server.use(
      http.post(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
        const url = new URL(request.url);
        capturedRequest = { url, body: await request.json() };
        return HttpResponse.json({
          resource: { upsert: { metadata: { name: 'new-dashboard' }, spec: { title: 'New Dashboard' } } },
        });
      })
    );

    // Hold title validation open so the submit stays in its validation phase.
    let resolveValidation!: (value: unknown) => void;
    const validationPromise = new Promise((resolve) => {
      resolveValidation = resolve;
    });
    (validationSrv.validateNewDashboardName as jest.Mock).mockReturnValue(validationPromise);

    const newDashboard = {
      apiVersion: 'dashboard.grafana.app/v1alpha1',
      kind: 'Dashboard',
      metadata: { generateName: 'p', name: undefined },
      spec: { title: 'New Dashboard', panels: [], schemaVersion: 36 },
    };

    const { user, props } = setup();
    props.dashboard.getSaveResource = jest.fn().mockReturnValue(newDashboard);

    const titleInput = screen.getByRole('textbox', { name: /title/i });
    await user.clear(titleInput);
    await user.type(titleInput, 'New Dashboard');

    const filenameInput = screen.getByRole('textbox', { name: /filename/i });
    await user.clear(filenameInput);
    await user.type(filenameInput, 'custom-filename.json');

    await user.click(screen.getByRole('button', { name: /save/i }));

    // The button reflects the in-progress submit during validation, before the create POST fires.
    const savingButton = await screen.findByRole('button', { name: /saving/i });
    expect(savingButton).toBeDisabled();
    expect(capturedRequest).toBeNull();

    // Completing validation lets the create POST go out.
    await act(async () => {
      resolveValidation(true);
    });
    await waitFor(() => expect(capturedRequest).not.toBeNull());
  });

  it('re-enables Save and skips the write when new dashboard validation fails', async () => {
    server.use(
      http.post(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
        const url = new URL(request.url);
        capturedRequest = { url, body: await request.json() };
        return HttpResponse.json({
          resource: { upsert: { metadata: { name: 'new-dashboard' }, spec: { title: 'New Dashboard' } } },
        });
      })
    );

    (validationSrv.validateNewDashboardName as jest.Mock).mockRejectedValue(
      new Error('A dashboard or a folder with the same name already exists')
    );

    const { user, props } = setup();
    props.dashboard.getSaveResource = jest.fn().mockReturnValue({
      apiVersion: 'dashboard.grafana.app/v1alpha1',
      kind: 'Dashboard',
      metadata: { generateName: 'p' },
      spec: { title: 'New Dashboard', panels: [], schemaVersion: 36 },
    });

    const titleInput = screen.getByRole('textbox', { name: /title/i });
    await user.clear(titleInput);
    await user.type(titleInput, 'New Dashboard');

    await user.click(screen.getByRole('button', { name: /save/i }));

    // Failed validation re-enables the button and never fires the create POST.
    await waitFor(() => {
      expect(screen.getByRole('button', { name: /save/i })).not.toBeDisabled();
    });
    expect(capturedRequest).toBeNull();
  });

  it('shows the in-progress state on Save while an existing dashboard is being written', async () => {
    // Hold the write open so the in-progress state stays observable without a timing race.
    let resolveWrite: () => void;
    const writeInFlight = new Promise<void>((resolve) => {
      resolveWrite = resolve;
    });
    server.use(
      http.put(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
        await writeInFlight;
        const url = new URL(request.url);
        capturedRequest = { url, body: await request.json() };
        return HttpResponse.json({
          resource: { upsert: { metadata: { name: 'test-dashboard' }, spec: { title: 'Test Dashboard' } } },
        });
      })
    );

    const updatedDashboard = {
      apiVersion: 'dashboard.grafana.app/vXyz',
      metadata: {
        name: 'test-dashboard',
        annotations: {
          [AnnoKeyFolder]: 'folder-uid',
          [AnnoKeySourcePath]: 'path/to/file.json',
        },
      },
      spec: { title: 'Test Dashboard', description: 'Test Description' },
    };
    const { user } = setup({
      isNew: false,
      dashboard: {
        state: {
          meta: {
            folderUid: updatedDashboard.metadata.annotations[AnnoKeyFolder],
            slug: 'test-dashboard',
            uid: updatedDashboard.metadata.name,
            k8s: updatedDashboard.metadata,
          },
          title: 'Test Dashboard',
          description: 'Test Description',
          isDirty: true,
        },
        useState: () => ({
          meta: {
            folderUid: updatedDashboard.metadata.annotations[AnnoKeyFolder],
            slug: 'test-dashboard',
            uid: updatedDashboard.metadata.name,
            k8s: updatedDashboard.metadata,
          },
          title: 'Test Dashboard',
          description: 'Test Description',
          isDirty: true,
        }),
        setState: jest.fn(),
        closeModal: jest.fn(),
        getSaveModel: jest.fn().mockReturnValue({}),
        saveCompleted: jest.fn(),
        getSaveResource: jest.fn().mockReturnValue(updatedDashboard),
        getSaveResourceFromSpec: jest.fn().mockReturnValue(updatedDashboard),
        setManager: jest.fn(),
        getRawJsonFromEditor: jest.fn().mockReturnValue(undefined),
      } as unknown as DashboardScene,
    });

    const commentInput = screen.getByRole('textbox', { name: /comment/i });
    await user.clear(commentInput);
    await user.type(commentInput, 'Update dashboard');
    await user.click(screen.getByRole('button', { name: /save/i }));

    // The in-progress state shows for edits too, while the write is in flight.
    const savingButton = await screen.findByRole('button', { name: /saving/i });
    expect(savingButton).toBeDisabled();
    expect(capturedRequest).toBeNull();

    // Release the write and let it complete.
    await act(async () => {
      resolveWrite();
    });
    await waitFor(() => expect(capturedRequest).not.toBeNull());
  });

  it('should rename file when path changes on existing dashboard', async () => {
    server.use(
      http.post(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
        const url = new URL(request.url);
        capturedRequest = { url, body: await request.json() };
        return saveSuccessResponse(request, 'test-dashboard', 'Test Dashboard');
      })
    );

    const updatedDashboard = {
      apiVersion: 'dashboard.grafana.app/vXyz',
      metadata: {
        name: 'test-dashboard',
        annotations: {
          [AnnoKeyFolder]: 'folder-uid',
          [AnnoKeySourcePath]: 'old-path/dashboard.json',
        },
      },
      spec: { title: 'Test Dashboard', description: 'Test Description' },
    };

    const { user } = setup({
      isNew: false,
      defaultValues: {
        ref: 'main',
        path: 'old-path/dashboard.json',
        repo: 'test-repo',
        comment: '',
        folder: { uid: 'folder-uid', title: '' },
        title: 'Test Dashboard',
        description: 'Test Description',
      },
      dashboard: {
        state: {
          meta: {
            folderUid: 'folder-uid',
            slug: 'test-dashboard',
            uid: 'test-dashboard',
            k8s: updatedDashboard.metadata,
          },
          title: 'Test Dashboard',
          description: 'Test Description',
          isDirty: true,
        },
        useState: () => ({
          meta: {
            folderUid: 'folder-uid',
            slug: 'test-dashboard',
            uid: 'test-dashboard',
            k8s: updatedDashboard.metadata,
          },
          title: 'Test Dashboard',
          description: 'Test Description',
          isDirty: true,
        }),
        setState: jest.fn(),
        closeModal: jest.fn(),
        getSaveModel: jest.fn().mockReturnValue({}),
        saveCompleted: jest.fn(),
        getSaveResource: jest.fn().mockReturnValue(updatedDashboard),
        getSaveResourceFromSpec: jest.fn().mockReturnValue(updatedDashboard),
        setManager: jest.fn(),
        getRawJsonFromEditor: jest.fn().mockReturnValue(undefined),
      } as unknown as DashboardScene,
    });

    const filenameInput = screen.getByRole('textbox', { name: /filename/i });
    await user.clear(filenameInput);
    await user.type(filenameInput, 'renamed-dashboard.json');

    const commentInput = screen.getByRole('textbox', { name: /comment/i });
    await user.type(commentInput, 'Rename dashboard');

    const submitButton = screen.getByRole('button', { name: /save/i });
    await user.click(submitButton);

    await waitFor(() => {
      expect(capturedRequest).not.toBeNull();
    });

    const request = requireCapturedRequest(capturedRequest);
    // POST goes to the NEW path
    expect(request.url.pathname).toContain('/repositories/test-repo/files/old-path/renamed-dashboard.json');
    // originalPath contains the OLD path
    expect(request.url.searchParams.get('originalPath')).toBe('old-path/dashboard.json');
    expect(request.url.searchParams.get('message')).toBe('Rename dashboard');
  });

  it('should keep using PUT when path is unchanged on existing dashboard', async () => {
    server.use(
      http.put(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
        const url = new URL(request.url);
        capturedRequest = { url, body: await request.json() };
        return saveSuccessResponse(request, 'test-dashboard', 'Test Dashboard');
      })
    );

    const updatedDashboard = {
      apiVersion: 'dashboard.grafana.app/vXyz',
      metadata: {
        name: 'test-dashboard',
        annotations: {
          [AnnoKeyFolder]: 'folder-uid',
          [AnnoKeySourcePath]: 'existing-dashboard.json',
        },
      },
      spec: { title: 'Test Dashboard', description: 'Test Description' },
    };

    const { user } = setup({
      isNew: false,
      defaultValues: {
        ref: 'main',
        path: 'existing-dashboard.json',
        repo: 'test-repo',
        comment: '',
        folder: { uid: 'folder-uid', title: '' },
        title: 'Test Dashboard',
        description: 'Test Description',
      },
      dashboard: {
        state: {
          meta: {
            folderUid: 'folder-uid',
            slug: 'test-dashboard',
            uid: 'test-dashboard',
            k8s: updatedDashboard.metadata,
          },
          title: 'Test Dashboard',
          description: 'Test Description',
          isDirty: true,
        },
        useState: () => ({
          meta: {
            folderUid: 'folder-uid',
            slug: 'test-dashboard',
            uid: 'test-dashboard',
            k8s: updatedDashboard.metadata,
          },
          title: 'Test Dashboard',
          description: 'Test Description',
          isDirty: true,
        }),
        setState: jest.fn(),
        closeModal: jest.fn(),
        getSaveModel: jest.fn().mockReturnValue({}),
        saveCompleted: jest.fn(),
        getSaveResource: jest.fn().mockReturnValue(updatedDashboard),
        getSaveResourceFromSpec: jest.fn().mockReturnValue(updatedDashboard),
        setManager: jest.fn(),
        getRawJsonFromEditor: jest.fn().mockReturnValue(undefined),
      } as unknown as DashboardScene,
    });

    const commentInput = screen.getByRole('textbox', { name: /comment/i });
    await user.type(commentInput, 'Update dashboard');

    const submitButton = screen.getByRole('button', { name: /save/i });
    await user.click(submitButton);

    await waitFor(() => {
      expect(capturedRequest).not.toBeNull();
    });

    const request = requireCapturedRequest(capturedRequest);
    // PUT goes to the same path
    expect(request.url.pathname).toContain('/repositories/test-repo/files/existing-dashboard.json');
    // No originalPath param
    expect(request.url.searchParams.get('originalPath')).toBeNull();
  });

  it('should enable save button when only the path changes on existing dashboard', async () => {
    const { user } = setup({
      isNew: false,
      defaultValues: {
        ref: 'main',
        path: 'existing-dashboard.json',
        repo: 'test-repo',
        comment: '',
        folder: { uid: 'folder-uid', title: '' },
        title: 'Test Dashboard',
        description: 'Test Description',
      },
      dashboard: {
        state: {
          meta: {
            folderUid: 'folder-uid',
            slug: 'test-dashboard',
            uid: 'test-dashboard',
            k8s: { name: 'test-dashboard' },
          },
          title: 'Test Dashboard',
          description: 'Test Description',
          isDirty: false,
        },
        useState: () => ({
          meta: {
            folderUid: 'folder-uid',
            slug: 'test-dashboard',
            uid: 'test-dashboard',
            k8s: { name: 'test-dashboard' },
          },
          title: 'Test Dashboard',
          description: 'Test Description',
          isDirty: false,
        }),
        setState: jest.fn(),
        closeModal: jest.fn(),
        getSaveModel: jest.fn().mockReturnValue({}),
        saveCompleted: jest.fn(),
        getSaveAsModel: jest.fn().mockReturnValue({}),
        setManager: jest.fn(),
        getRawJsonFromEditor: jest.fn().mockReturnValue(undefined),
      } as unknown as DashboardScene,
    });

    const filenameInput = screen.getByRole('textbox', { name: /filename/i });
    const saveButton = screen.getByRole('button', { name: /save/i });

    expect(saveButton).toBeDisabled();

    await user.clear(filenameInput);
    await user.type(filenameInput, 'new-name.json');

    await waitFor(() => {
      expect(saveButton).toBeEnabled();
    });
  });

  it('should send correct request body when save returns an error', async () => {
    server.use(
      http.post(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
        const url = new URL(request.url);
        capturedRequest = { url, body: await request.json() };
        return HttpResponse.json({ message: 'Failed to save dashboard' }, { status: 500 });
      })
    );

    const newDashboard = {
      apiVersion: 'dashboard.grafana.app/v1alpha1',
      kind: 'Dashboard',
      metadata: {
        generateName: 'p',
        name: undefined,
      },
      spec: {
        title: 'New Dashboard',
        description: 'New Description',
        panels: [],
        schemaVersion: 36,
      },
    };

    const { user, props } = setup();
    props.dashboard.getSaveResource = jest.fn().mockReturnValue(newDashboard);

    const titleInput = screen.getByRole('textbox', { name: /title/i });
    const descriptionInput = screen.getByRole('textbox', { name: /description/i });
    const filenameInput = screen.getByRole('textbox', { name: /filename/i });
    const commentInput = screen.getByRole('textbox', { name: /comment/i });

    await user.clear(titleInput);
    await user.clear(descriptionInput);
    await user.clear(commentInput);

    await user.type(titleInput, 'New Dashboard');
    await user.type(descriptionInput, 'New Description');

    await user.clear(filenameInput);
    await user.type(filenameInput, 'error-dashboard.json');
    await user.type(commentInput, 'Error commit');

    const submitButton = screen.getByRole('button', { name: /save/i });
    await user.click(submitButton);

    await waitFor(() => {
      expect(capturedRequest).not.toBeNull();
    });

    const request = requireCapturedRequest(capturedRequest);
    expect(request.url.pathname).toContain('/repositories/test-repo/files/error-dashboard.json');
    expect(request.url.searchParams.get('ref')).toBe('dashboard/2023-01-01-abcde');
    expect(request.url.searchParams.get('message')).toBe('Error commit');
    expect(request.body).toEqual(newDashboard);
  });

  it('should disable save button when dashboard is not dirty', () => {
    setup({
      isNew: false,
      dashboard: {
        state: {
          meta: {
            folderUid: 'folder-uid',
            slug: 'test-dashboard',
            k8s: { name: 'test-dashboard' },
          },
          title: 'Test Dashboard',
          description: 'Test Description',
          isDirty: false,
        },
        useState: () => ({
          meta: {
            folderUid: 'folder-uid',
            slug: 'test-dashboard',
            k8s: { name: 'test-dashboard' },
          },
          title: 'Test Dashboard',
          description: 'Test Description',
          isDirty: false,
        }),
        setState: jest.fn(),
        closeModal: jest.fn(),
        getSaveModel: jest.fn().mockReturnValue({}),
        saveCompleted: jest.fn(),
        getSaveAsModel: jest.fn().mockReturnValue({}),
        setManager: jest.fn(),
        getRawJsonFromEditor: jest.fn().mockReturnValue(undefined),
      } as unknown as DashboardScene,
    });

    expect(screen.getByRole('button', { name: /save/i })).toBeDisabled();
  });

  it('should enable save when the target branch is changed even if the dashboard is not dirty', async () => {
    const { user } = setup({ dashboard: makeNotDirtyDashboard(), isNew: false });

    // Baseline: nothing changed yet, so Save is disabled.
    expect(screen.getByRole('button', { name: /save/i })).toBeDisabled();

    // Enter a new branch name (retargeting is a committable change on its own).
    const branchCombobox = screen.getByRole('combobox', { name: /branch/i });
    await user.type(branchCombobox, 'brand-new-branch{Enter}');

    expect(await screen.findByRole('button', { name: /save/i })).toBeEnabled();
  });

  describe('Collapse all rows on an unedited dashboard', () => {
    const setupUnedited = (collapseRows: boolean, hasExpandedRows: boolean, hasChanges = true) => {
      server.use(
        http.put(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
          capturedRequest = { url: new URL(request.url), body: await request.json() };
          return saveSuccessResponse(request, 'test-dashboard', 'Test Dashboard');
        })
      );
      const dashboard = makeNotDirtyDashboard();
      dashboard.getSaveResourceFromSpec = jest.fn((spec) => ({ metadata: { name: 'test-dashboard' }, spec }));
      const collapsedModel = { title: 'Test Dashboard', panels: [], schemaVersion: 36 };
      return setup({
        dashboard,
        isNew: false,
        // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
        drawer: { onClose: jest.fn(), state: { collapseRows } } as unknown as SaveDashboardDrawer,
        changeInfo: {
          changedSaveModel: collapsedModel,
          initialSaveModel: collapsedModel,
          diffCount: hasChanges ? 1 : 0,
          hasChanges,
          hasTimeChanges: false,
          hasVariableValueChanges: false,
          hasRefreshChange: false,
          hasExpandedRows,
          diffs: {},
        },
      });
    };

    it('enables Save and commits the collapsed model when Collapse all rows is ticked', async () => {
      const { user, props } = setupUnedited(true, true);

      const saveButton = screen.getByRole('button', { name: /save/i });
      await waitFor(() => expect(saveButton).toBeEnabled());
      await user.click(saveButton);

      await waitFor(() => expect(capturedRequest).not.toBeNull());
      expect(props.dashboard.getSaveResourceFromSpec).toHaveBeenCalledWith(props.changeInfo.changedSaveModel);
      await waitFor(() => expect(collapseRowsAfterSave).toHaveBeenCalledWith(props.dashboard));
    });

    it('keeps Save disabled when Collapse all rows is not ticked', async () => {
      setupUnedited(false, true);

      // Let the branch target settle, so Save is disabled for want of changes alone
      await screen.findByRole('form');
      await waitFor(() => expect(screen.getByRole('combobox', { name: /branch/i })).toBeEnabled());
      expect(screen.getByRole('button', { name: /save/i })).toBeDisabled();
    });

    it('keeps Save disabled when there are no expanded rows to collapse', async () => {
      setupUnedited(true, false);

      // Let the branch target settle, so Save is disabled for want of changes alone
      await screen.findByRole('form');
      await waitFor(() => expect(screen.getByRole('combobox', { name: /branch/i })).toBeEnabled());
      expect(screen.getByRole('button', { name: /save/i })).toBeDisabled();
    });

    it('keeps Save disabled when collapsing would commit the file unchanged', async () => {
      setupUnedited(true, true, false);

      // Let the branch target settle, so Save is disabled for want of changes alone
      await screen.findByRole('form');
      await waitFor(() => expect(screen.getByRole('combobox', { name: /branch/i })).toBeEnabled());
      expect(screen.getByRole('button', { name: /save/i })).toBeDisabled();
    });
  });

  it('should enable save for a copy of an unedited dashboard', async () => {
    setup({ dashboard: makeNotDirtyDashboard(), isNew: true, saveAsCopy: true });

    await waitFor(() => expect(screen.getByRole('button', { name: /save/i })).toBeEnabled());
  });

  it('should enable save in the deleted-branch recovery with no other changes', async () => {
    // Recovery installs the generated branch as a default (never marks ref dirty) on an
    // otherwise-unchanged preview, so Save must be enabled on the recovery flag alone once the
    // refs have classified that branch.
    setup({
      dashboard: makeNotDirtyDashboard(),
      isNew: false,
      recoverToNewBranch: { fileExistsOnConfiguredBranch: true },
    });

    await waitFor(() => expect(screen.getByRole('button', { name: /save/i })).toBeEnabled());
  });

  it('creates (not updates) in the deleted-branch recovery when the dashboard only existed on that branch', async () => {
    // The dashboard was born on the (now deleted) branch and never merged, so the recovery branch —
    // cut from the configured branch — doesn't have the file. An update (PUT) would fail with
    // file-not-found on the backend; the save must issue a create (POST) instead.
    let putCalled = false;
    server.use(
      http.put(`${BASE}/repositories/:name/files/*`, () => {
        putCalled = true;
        return HttpResponse.json({ message: 'file not found' }, { status: 404 });
      }),
      http.post(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
        const url = new URL(request.url);
        capturedRequest = { url, body: await request.json() };
        return saveSuccessResponse(request, 'test-dashboard', 'Test Dashboard');
      })
    );

    const savedResource = {
      apiVersion: 'dashboard.grafana.app/vXyz',
      metadata: { name: 'test-dashboard' },
      spec: { title: 'Test Dashboard' },
    };
    const dashboard = makeNotDirtyDashboard();
    // isNew is false (the preview scene has a k8s name), so the submit serializes via
    // getSaveResourceFromSpec — mock it like the other update-path tests do.
    dashboard.getSaveResourceFromSpec = jest.fn().mockReturnValue(savedResource);

    const { user } = setup({
      dashboard,
      isNew: false,
      recoverToNewBranch: { fileExistsOnConfiguredBranch: false },
      repository: {
        type: 'github',
        name: 'test-repo',
        title: 'Test Repo',
        workflows: ['branch', 'write'],
        target: 'folder',
        commit: { singleResourceMessageTemplate: 'feat({{resourceKind}}s): {{action}} {{title}}' },
      },
      defaultValues: {
        ref: 'dashboard/recovery-branch',
        path: 'test-dashboard.json',
        repo: 'test-repo',
        comment: '',
        folder: { uid: 'folder-uid', title: '' },
        title: 'Test Dashboard',
        description: 'Test Description',
      },
    });

    await user.click(screen.getByRole('button', { name: /save/i }));

    await waitFor(() => expect(capturedRequest).not.toBeNull());
    const request = requireCapturedRequest(capturedRequest);
    expect(request.url.pathname).toContain('/repositories/test-repo/files/test-dashboard.json');
    expect(request.url.searchParams.get('ref')).toBe('dashboard/recovery-branch');
    // A create has no original to point back at.
    expect(request.url.searchParams.get('originalPath')).toBeNull();
    expect(putCalled).toBe(false);
    // The commit template must describe the same operation the request performs.
    expect(request.url.searchParams.get('message')).toBe('feat(dashboards): create Test Dashboard');
  });

  it('keeps the original dashboard when a copy is written but not synced into Grafana', async () => {
    // With sync disabled the response has no upsert: the copy is only in the repository until the next pull
    server.use(
      http.post(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
        const url = new URL(request.url);
        capturedRequest = { url, body: await request.json() };
        return HttpResponse.json({
          path: 'test-dashboard-copy.json',
          resource: {
            dryRun: {
              apiVersion: 'v1',
              kind: 'Dashboard',
              metadata: { name: 'copy-uid' },
              spec: { title: 'Test Dashboard Copy' },
            },
          },
        });
      })
    );

    const dashboard = makeNotDirtyDashboard();
    dashboard.getSaveResource = jest.fn().mockReturnValue({
      apiVersion: 'dashboard.grafana.app/v1alpha1',
      kind: 'Dashboard',
      metadata: { generateName: 'p' },
      spec: { title: 'Test Dashboard Copy', panels: [], schemaVersion: 36 },
    });

    const { user, props } = setup({
      dashboard,
      isNew: true,
      saveAsCopy: true,
      defaultValues: {
        ref: 'main',
        path: 'test-dashboard-copy.json',
        repo: 'test-repo',
        comment: '',
        folder: { uid: 'folder-uid', title: '' },
        title: 'Test Dashboard Copy',
        description: 'Test Description',
      },
    });
    await user.click(screen.getByRole('button', { name: /save/i }));

    await waitFor(() => expect(capturedRequest).not.toBeNull());
    // Direct write to the configured branch, which is what the response without a ref stands for
    expect(requireCapturedRequest(capturedRequest).url.searchParams.get('ref')).toBeNull();
    await waitFor(() => expect(dashboardWatcher.clearIgnoreSave).toHaveBeenCalled());
    // The save drawer still closes, since saveCompleted is what would otherwise clear the overlay
    expect(props.drawer.onClose).toHaveBeenCalled();
    // Taking the copy's uid here would make the next save write it into the original's file
    expect(dashboard.saveCompleted).not.toHaveBeenCalled();
    expect(mockNavigate).not.toHaveBeenCalled();
  });

  it('lands on the copy when it is synced into Grafana right away', async () => {
    server.use(
      http.post(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
        const url = new URL(request.url);
        capturedRequest = { url, body: await request.json() };
        return saveSuccessResponse(request, 'copy-uid', 'Test Dashboard Copy');
      })
    );

    const dashboard = makeNotDirtyDashboard();
    dashboard.getSaveResource = jest.fn().mockReturnValue({
      apiVersion: 'dashboard.grafana.app/v1alpha1',
      kind: 'Dashboard',
      metadata: { generateName: 'p' },
      spec: { title: 'Test Dashboard Copy', panels: [], schemaVersion: 36 },
    });

    const { user } = setup({
      dashboard,
      isNew: true,
      saveAsCopy: true,
      defaultValues: {
        ref: 'main',
        path: 'test-dashboard-copy.json',
        repo: 'test-repo',
        comment: '',
        folder: { uid: 'folder-uid', title: '' },
        title: 'Test Dashboard Copy',
        description: 'Test Description',
      },
    });
    await user.click(screen.getByRole('button', { name: /save/i }));

    await waitFor(() => expect(capturedRequest).not.toBeNull());
    expect(requireCapturedRequest(capturedRequest).url.searchParams.get('ref')).toBeNull();
    await waitFor(() => expect(dashboard.saveCompleted).toHaveBeenCalled());
    expect(mockNavigate).toHaveBeenCalledWith('/d/copy-uid/test-dashboard-copy');
  });

  it('lands on the saved dashboard after a deleted-branch recovery that writes to the configured branch', async () => {
    // A write-only repo saves the draft straight to the configured branch. Staying on the preview
    // URL would keep showing the deleted branch (and its recovery banner) for a draft already saved.
    server.use(
      http.put(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
        const url = new URL(request.url);
        capturedRequest = { url, body: await request.json() };
        return saveSuccessResponse(request, 'test-dashboard', 'Test Dashboard');
      })
    );

    const dashboard = makeNotDirtyDashboard();
    dashboard.getSaveResourceFromSpec = jest.fn().mockReturnValue({
      apiVersion: 'dashboard.grafana.app/vXyz',
      metadata: { name: 'test-dashboard' },
      spec: { title: 'Test Dashboard' },
    });

    const { user } = setup({
      dashboard,
      isNew: false,
      recoverToNewBranch: { fileExistsOnConfiguredBranch: true },
      repository: {
        type: 'github',
        name: 'test-repo',
        title: 'Test Repo',
        workflows: ['write'],
        branch: 'main',
        target: 'folder',
      },
      defaultValues: {
        ref: 'main',
        path: 'test-dashboard.json',
        repo: 'test-repo',
        comment: '',
        folder: { uid: 'folder-uid', title: '' },
        title: 'Test Dashboard',
        description: 'Test Description',
      },
    });

    await user.click(screen.getByRole('button', { name: /save/i }));

    await waitFor(() => expect(capturedRequest).not.toBeNull());
    const request = requireCapturedRequest(capturedRequest);
    // Configured branch: no ref, and an update since the file exists there.
    expect(request.url.searchParams.get('ref')).toBeNull();
    expect(request.url.pathname).toContain('/repositories/test-repo/files/test-dashboard.json');

    await waitFor(() => expect(dashboard.saveCompleted).toHaveBeenCalled());
    expect(mockNavigate).toHaveBeenCalledWith('/d/test-dashboard');
  });

  describe('pending changes', () => {
    const committed = {
      uid: 'test-dashboard',
      preview: { id: 'chat-1', pending: { baseGeneration: 3 }, saved: { generation: 3 } },
    } as unknown as CommittedPendingChanges;
    const fullSaveModel = { title: 'Test Dashboard', annotations: [{ spec: { query: { spec: {} } } }] };

    beforeEach(() => {
      jest.mocked(getCommittedPendingChanges).mockReturnValue(committed);
      server.use(
        http.put(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
          capturedRequest = { url: new URL(request.url), body: await request.json() };
          return saveSuccessResponse(request, 'test-dashboard', 'Test Dashboard');
        })
      );
    });

    afterEach(() => {
      jest.mocked(getCommittedPendingChanges).mockReturnValue(undefined);
    });

    function setupPendingChanges(
      ref: string,
      { rawJson, collapseRows }: { rawJson?: Dashboard; collapseRows?: boolean } = {}
    ) {
      // Loaded as the dashboard, pending changes leave the scene clean.
      const dashboard = makeNotDirtyDashboard();
      dashboard.getSaveModel = jest.fn().mockReturnValue(fullSaveModel);
      dashboard.getSaveResourceFromSpec = jest.fn((spec) => ({ metadata: { name: 'test-dashboard' }, spec }));
      dashboard.getRawJsonFromEditor = jest.fn().mockReturnValue(rawJson);
      return setup({
        dashboard,
        // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
        drawer: { onClose: jest.fn(), state: { collapseRows } } as unknown as SaveDashboardDrawer,
        isNew: false,
        defaultValues: {
          ref,
          path: 'test-dashboard.json',
          repo: 'test-repo',
          comment: '',
          folder: { uid: 'folder-uid', title: '' },
          title: 'Test Dashboard',
          description: 'Test Description',
        },
      });
    }

    it('commits them whole to the configured branch, then has their plugin discard them', async () => {
      const { user, props } = setupPendingChanges('main');

      await user.click(screen.getByRole('button', { name: /save/i }));

      await waitFor(() => expect(finishCommittingPendingChanges).toHaveBeenCalled());
      // Not the diff's model, which leaves out the empty values the dashboard needs.
      expect(props.dashboard.getSaveResourceFromSpec).toHaveBeenCalledWith(fullSaveModel);
      expect(requireCapturedRequest(capturedRequest).url.searchParams.has('ref')).toBe(false);
      expect(finishCommittingPendingChanges).toHaveBeenCalledWith(props.dashboard, committed, { showSaved: true });
    });

    it('commits them to a new branch, then has their plugin discard them without showing the saved dashboard', async () => {
      const { user, props } = setupPendingChanges('dashboard/2023-01-01-abcde');

      await user.click(screen.getByRole('button', { name: /save/i }));

      await waitFor(() => expect(finishCommittingPendingChanges).toHaveBeenCalled());
      expect(requireCapturedRequest(capturedRequest).url.searchParams.get('ref')).toBe('dashboard/2023-01-01-abcde');
      expect(finishCommittingPendingChanges).toHaveBeenCalledWith(props.dashboard, committed, { showSaved: false });
    });

    it('commits the JSON Model editor edits, which their diff leaves out', async () => {
      // Same schema version as the change model, so only the pending changes decide what is committed
      const editedJson: Dashboard = { title: 'Edited in JSON Model', panels: [], schemaVersion: 36 };
      const { user, props } = setupPendingChanges('main', { rawJson: editedJson });

      await user.click(screen.getByRole('button', { name: /save/i }));

      await waitFor(() => expect(finishCommittingPendingChanges).toHaveBeenCalled());
      expect(props.dashboard.getSaveResourceFromSpec).toHaveBeenCalledTimes(1);
      expect(props.dashboard.getSaveResourceFromSpec).toHaveBeenCalledWith(editedJson);
      expect(requireCapturedRequest(capturedRequest).body).toEqual({
        metadata: { name: 'test-dashboard' },
        spec: editedJson,
      });
    });

    it('leaves the live rows alone when Collapse all rows is ticked, since they are committed whole', async () => {
      const { user, props } = setupPendingChanges('main', { collapseRows: true });

      await user.click(screen.getByRole('button', { name: /save/i }));

      await waitFor(() => expect(props.dashboard.saveCompleted).toHaveBeenCalled());
      expect(props.dashboard.getSaveResourceFromSpec).toHaveBeenCalledWith(fullSaveModel);
      expect(collapseRowsAfterSave).not.toHaveBeenCalled();
    });

    it('asks before committing them over a version someone saved since they started', async () => {
      const update = jest.fn();
      jest.mocked(getCommittedPendingChanges).mockReturnValue({
        uid: 'test-dashboard',
        preview: { id: 'chat-1', pending: { baseGeneration: 3, update }, saved: { generation: 5 } },
      } as unknown as CommittedPendingChanges);
      const { user, props } = setupPendingChanges('main');

      expect(screen.getByText('Someone else has updated this dashboard')).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Save and overwrite' })).toBeEnabled();

      await user.click(screen.getByRole('button', { name: 'Ask Assistant to update' }));

      expect(update).toHaveBeenCalledTimes(1);
      expect(props.drawer.onClose).toHaveBeenCalled();
      expect(capturedRequest).toBeNull();
    });
  });

  it('sends the ref and lands on the preview when saving to an existing non-configured branch', async () => {
    let savedUrl: URL | null = null;
    const handler = async ({ request }: { request: Request }) => {
      savedUrl = new URL(request.url);
      return HttpResponse.json({
        ref: 'develop',
        path: 'test-dashboard.json',
        resource: {
          upsert: {
            apiVersion: 'v1',
            kind: 'Dashboard',
            metadata: { name: 'test-dashboard', uid: 'test-dashboard' },
            spec: { title: 'Test Dashboard' },
          },
        },
      });
    };
    server.use(
      http.put(`${BASE}/repositories/:name/files/*`, handler),
      http.post(`${BASE}/repositories/:name/files/*`, handler)
    );

    const dashboard = makeNotDirtyDashboard();
    dashboard.getSaveResourceFromSpec = jest.fn().mockReturnValue({
      apiVersion: 'dashboard.grafana.app/vXyz',
      metadata: { name: 'test-dashboard' },
      spec: { title: 'Test Dashboard' },
    });

    const { user } = setup({
      dashboard,
      isNew: false,
      repository: {
        type: 'github',
        name: 'test-repo',
        title: 'Test Repo',
        workflows: ['branch', 'write'],
        branch: 'main',
        target: 'folder',
      },
      defaultValues: {
        ref: 'develop',
        path: 'test-dashboard.json',
        repo: 'test-repo',
        comment: '',
        folder: { uid: 'folder-uid', title: '' },
        title: 'Test Dashboard',
        description: 'Test Description',
      },
    });

    // The scene is not dirty, so a comment change is what enables Save.
    const commentInput = screen.getByRole('textbox', { name: /comment/i });
    await user.type(commentInput, 'Save to develop');

    await user.click(screen.getByRole('button', { name: /save/i }));

    await waitFor(() => expect(savedUrl).not.toBeNull());
    expect(savedUrl!.searchParams.get('ref')).toBe('develop');

    await waitFor(() => expect(mockNavigate).toHaveBeenCalled());
    const target = mockNavigate.mock.calls.at(-1)![0] as string;
    expect(target).toContain('/preview/');
    expect(target).toContain('ref=develop');
  });

  it('should properly handle read-only state for a repository without workflows', () => {
    setup({
      isNew: false,
      readOnly: true,
    });

    // Alert is shown
    expect(screen.getByRole('alert', { name: 'This repository is read only' })).toBeInTheDocument();

    // Save button is disabled
    const saveButton = screen.getByRole('button', { name: /save/i });
    expect(saveButton).toBeDisabled();

    // Common options are not shown for existing dashboards
    expect(screen.queryByTestId('common-options')).not.toBeInTheDocument();

    // Workflow options are not shown
    expect(screen.queryByRole('combobox', { name: /branch/i })).not.toBeInTheDocument();

    // Branch field is not shown
    expect(screen.queryByRole('combobox', { name: /branch/i })).not.toBeInTheDocument();
  });

  it('enables save button when only the comment changes', async () => {
    const { user } = setup({
      dashboard: {
        state: {
          meta: {
            folderUid: 'folder-uid',
            slug: 'test-dashboard',
            k8s: { name: 'test-dashboard' },
          },
          title: 'Test Dashboard',
          description: 'Test Description',
          isDirty: false,
        },
        useState: () => ({
          meta: {
            folderUid: 'folder-uid',
            slug: 'test-dashboard',
            k8s: { name: 'test-dashboard' },
          },
          title: 'Test Dashboard',
          description: 'Test Description',
          isDirty: false,
        }),
        setState: jest.fn(),
        closeModal: jest.fn(),
        getSaveModel: jest.fn().mockReturnValue({}),
        saveCompleted: jest.fn(),
        getSaveAsModel: jest.fn().mockReturnValue({}),
        setManager: jest.fn(),
        getRawJsonFromEditor: jest.fn().mockReturnValue(undefined),
      } as unknown as DashboardScene,
    });

    const commentInput = screen.getByRole('textbox', { name: /comment/i });
    const saveButton = screen.getByRole('button', { name: /save/i });

    expect(saveButton).toBeDisabled();

    await user.type(commentInput, 'Comment-only change');

    await waitFor(() => {
      expect(saveButton).toBeEnabled();
    });
  });

  describe('enforced branch name template', () => {
    const enforcedRepo: NonNullable<Props['repository']> = {
      type: 'github',
      name: 'test-repo',
      title: 'Test Repo',
      workflows: ['branch', 'write'],
      target: 'folder',
      branchOptions: { enforceTemplate: true, nameTemplate: 'grafana/{{action}}-{{title}}' },
    };

    const branchDefaults: Props['defaultValues'] = {
      ref: 'dashboard/2023-01-01-abcde',
      path: 'test-dashboard.json',
      repo: 'test-repo',
      comment: '',
      folder: { uid: 'folder-uid', title: '' },
      title: 'Test Dashboard',
      description: 'Test Description',
    };

    it('sends the enforced template branch as ref to the /files endpoint on save', async () => {
      // The whole point of the fix: the enforced branch must be sent as `ref` so the change lands
      // on the template branch instead of being dropped (forbidden / direct push to configured branch).
      server.use(
        http.post(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
          capturedRequest = { url: new URL(request.url), body: await request.json() };
          return saveSuccessResponse(request, 'new-dashboard', 'Test Dashboard');
        })
      );

      const { user, props } = setup({
        repository: { ...enforcedRepo, branch: 'main' },
        defaultValues: branchDefaults,
      });
      props.dashboard.getSaveResource = jest.fn().mockReturnValue({
        apiVersion: 'dashboard.grafana.app/v1alpha1',
        kind: 'Dashboard',
        metadata: { generateName: 'p' },
        spec: { title: 'Test Dashboard', panels: [], schemaVersion: 36 },
      });

      const branch = await screen.findByRole('textbox', { name: /branch/i });
      await waitFor(() => expect(branch).toHaveValue('grafana/create-test-dashboard'));

      await user.click(screen.getByRole('button', { name: /save/i }));

      await waitFor(() => expect(capturedRequest).not.toBeNull());
      const request = requireCapturedRequest(capturedRequest);
      expect(request.url.searchParams.get('ref')).toBe('grafana/create-test-dashboard');
    });
  });

  describe('title-to-filename auto-sync', () => {
    it('should auto-update filename when the title changes for a new dashboard', async () => {
      const { user } = setup({
        defaultValues: {
          ref: 'dashboard/2023-01-01-abcde',
          path: 'new-dashboard-2023-01-01-abcde.json',
          repo: 'test-repo',
          comment: '',
          folder: { uid: 'folder-uid', title: '' },
          title: '',
          description: '',
        },
      });

      const titleInput = screen.getByRole('textbox', { name: /title/i });
      await user.type(titleInput, 'My Cool Dashboard');

      const filenameInput = screen.getByRole('textbox', { name: /filename/i });
      await waitFor(() => {
        expect(filenameInput).toHaveValue('my-cool-dashboard.json');
      });
    });

    it('should keep directory in folder picker when auto-syncing filename', async () => {
      const { user } = setup({
        defaultValues: {
          ref: 'dashboard/2023-01-01-abcde',
          path: 'dashboards/new-dashboard-2023-01-01-abcde.json',
          repo: 'test-repo',
          comment: '',
          folder: { uid: 'folder-uid', title: '' },
          title: '',
          description: '',
        },
      });

      const titleInput = screen.getByRole('textbox', { name: /title/i });
      await user.type(titleInput, 'My Cool Dashboard');

      const filenameInput = screen.getByRole('textbox', { name: /filename/i });
      const folderCombobox = screen.getByRole('combobox', { name: /folder/i });
      await waitFor(() => {
        expect(filenameInput).toHaveValue('my-cool-dashboard.json');
        expect(folderCombobox).toHaveValue('dashboards');
      });
    });

    it('should stop auto-syncing once the user manually edits the filename', async () => {
      const { user } = setup({
        defaultValues: {
          ref: 'dashboard/2023-01-01-abcde',
          path: 'new-dashboard-2023-01-01-abcde.json',
          repo: 'test-repo',
          comment: '',
          folder: { uid: 'folder-uid', title: '' },
          title: '',
          description: '',
        },
      });

      const titleInput = screen.getByRole('textbox', { name: /title/i });
      const filenameInput = screen.getByRole('textbox', { name: /filename/i });

      // First verify auto-sync is working
      await user.type(titleInput, 'First Title');
      await waitFor(() => {
        expect(filenameInput).toHaveValue('first-title.json');
      });

      // Manually edit the filename to stop auto-sync
      await user.clear(filenameInput);
      await user.type(filenameInput, 'custom-name.json');

      // Change the title again — filename should NOT update
      await user.clear(titleInput);
      await user.type(titleInput, 'Second Title');

      await waitFor(() => {
        expect(filenameInput).toHaveValue('custom-name.json');
      });
    });

    it('should not auto-sync for special-character-only titles', async () => {
      const { user } = setup({
        defaultValues: {
          ref: 'dashboard/2023-01-01-abcde',
          path: 'new-dashboard-2023-01-01-abcde.json',
          repo: 'test-repo',
          comment: '',
          folder: { uid: 'folder-uid', title: '' },
          title: '',
          description: '',
        },
      });

      const titleInput = screen.getByRole('textbox', { name: /title/i });
      await user.type(titleInput, '!!!');

      const filenameInput = screen.getByRole('textbox', { name: /filename/i });
      expect(filenameInput).toHaveValue('new-dashboard-2023-01-01-abcde.json');
    });

    it('should not auto-sync for existing dashboards', async () => {
      setup({
        isNew: false,
        defaultValues: {
          ref: 'dashboard/2023-01-01-abcde',
          path: 'existing-dashboard.json',
          repo: 'test-repo',
          comment: '',
          folder: { uid: 'folder-uid', title: '' },
          title: 'Existing Dashboard',
          description: '',
        },
      });

      const filenameInput = screen.getByRole('textbox', { name: /filename/i });
      expect(filenameInput).toHaveValue('existing-dashboard.json');
    });
  });

  it('should save dashboard with raw JSON from editor', async () => {
    server.use(
      http.post(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
        const url = new URL(request.url);
        capturedRequest = { url, body: await request.json() };
        return saveSuccessResponse(request, 'test-dashboard', 'Raw JSON Dashboard');
      })
    );

    const rawJson = JSON.stringify({
      title: 'Raw JSON Dashboard',
      panels: [],
      schemaVersion: 36,
    });

    const dashboardFromRawJson = {
      apiVersion: 'dashboard.grafana.app/v1alpha1',
      kind: 'Dashboard',
      metadata: {
        generateName: 'p',
        name: undefined,
      },
      spec: {
        title: 'Raw JSON Dashboard',
        panels: [],
        schemaVersion: 36,
      },
    };

    const { user } = setup({
      dashboard: {
        state: {
          meta: {
            folderUid: 'folder-uid',
            slug: 'test-dashboard',
          },
          title: 'Test Dashboard',
          description: 'Test Description',
          isDirty: false,
        },
        useState: () => ({
          meta: {
            folderUid: 'folder-uid',
            slug: 'test-dashboard',
          },
          title: 'Test Dashboard',
          description: 'Test Description',
          isDirty: false,
        }),
        setState: jest.fn(),
        closeModal: jest.fn(),
        getSaveModel: jest.fn().mockReturnValue({}),
        saveCompleted: jest.fn(),
        getSaveAsModel: jest.fn().mockReturnValue({}),
        getSaveResource: jest.fn().mockReturnValue(dashboardFromRawJson),
        getSaveResourceFromSpec: jest.fn().mockReturnValue(dashboardFromRawJson),
        setManager: jest.fn(),
        getRawJsonFromEditor: jest.fn().mockReturnValue(rawJson),
      } as unknown as DashboardScene,
    });

    const saveButton = screen.getByRole('button', { name: /save/i });
    await waitFor(() => expect(saveButton).toBeEnabled());

    const commentInput = screen.getByRole('textbox', { name: /comment/i });
    await user.clear(commentInput);
    await user.type(commentInput, 'Save with raw JSON');

    await user.click(saveButton);

    await waitFor(() => {
      expect(capturedRequest).not.toBeNull();
    });

    const request = requireCapturedRequest(capturedRequest);
    expect(request.url.pathname).toContain('/repositories/test-repo/files/test-dashboard.json');
    expect(request.url.searchParams.get('ref')).toBe('dashboard/2023-01-01-abcde');
    expect(request.url.searchParams.get('message')).toBe('Save with raw JSON');
    expect(request.body).toEqual(dashboardFromRawJson);
  });

  describe('Collapse all rows', () => {
    const saveExisting = async (collapseRows: boolean | undefined, rawJson?: Dashboard | DashboardV2Spec) => {
      server.use(
        http.put(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
          capturedRequest = { url: new URL(request.url), body: await request.json() };
          return saveSuccessResponse(request, 'test-dashboard', 'Test Dashboard');
        })
      );
      const state = { meta: { folderUid: 'folder-uid', slug: 'test-dashboard', uid: 'test-dashboard' }, isDirty: true };
      const saveCompleted = jest.fn();
      const dashboard = {
        state,
        useState: () => state,
        setState: jest.fn(),
        saveCompleted,
        getSaveModel: jest.fn().mockReturnValue({}),
        getSaveResource: jest.fn(),
        getSaveResourceFromSpec: jest.fn().mockReturnValue({
          apiVersion: 'dashboard.grafana.app/v2beta1',
          kind: 'Dashboard',
          metadata: { name: 'test-dashboard' },
          spec: { title: 'Test Dashboard' },
        }),
        setManager: jest.fn(),
        getRawJsonFromEditor: jest.fn().mockReturnValue(rawJson),
        // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
      } as unknown as DashboardScene;
      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
      const drawer = { onClose: jest.fn(), state: { collapseRows } } as unknown as SaveDashboardDrawer;

      const { user } = setup({ isNew: false, dashboard, drawer });
      await user.click(screen.getByRole('button', { name: /save/i }));
      await waitFor(() => expect(saveCompleted).toHaveBeenCalled());
      return { dashboard, saveCompleted };
    };

    it('collapses the live rows before saveCompleted when ticked', async () => {
      const { dashboard, saveCompleted } = await saveExisting(true);

      expect(collapseRowsAfterSave).toHaveBeenCalledTimes(1);
      expect(collapseRowsAfterSave).toHaveBeenCalledWith(dashboard);
      expect(jest.mocked(collapseRowsAfterSave).mock.invocationCallOrder[0]).toBeLessThan(
        saveCompleted.mock.invocationCallOrder[0]
      );
    });

    it('leaves the live rows alone when not ticked', async () => {
      const { saveCompleted } = await saveExisting(undefined);

      expect(saveCompleted).toHaveBeenCalledTimes(1);
      expect(collapseRowsAfterSave).not.toHaveBeenCalled();
    });

    it('leaves the live rows alone when the editor JSON is committed as typed', async () => {
      // The editor holds v2 JSON while the dashboard's change model is v1, so the commit skips the collapse
      const { saveCompleted } = await saveExisting(true, defaultDashboardV2Spec());

      expect(saveCompleted).toHaveBeenCalledTimes(1);
      expect(collapseRowsAfterSave).not.toHaveBeenCalled();
    });
  });

  describe('existing dashboard with the JSON editor open', () => {
    const rowsSpec = (collapse: boolean): DashboardV2Spec => ({
      ...defaultDashboardV2Spec(),
      title: 'Test Dashboard',
      layout: {
        kind: 'RowsLayout',
        spec: {
          rows: [
            {
              kind: 'RowsLayoutRow',
              spec: { title: 'Row', collapse, layout: { kind: 'GridLayout', spec: { items: [] } } },
            },
          ],
        },
      },
    });

    const saveWithEditorJson = async (rawJson: Dashboard | DashboardV2Spec, changedSaveModel: DashboardV2Spec) => {
      server.use(
        http.put(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
          capturedRequest = { url: new URL(request.url), body: await request.json() };
          return saveSuccessResponse(request, 'test-dashboard', 'Test Dashboard');
        })
      );
      const state = { meta: { folderUid: 'folder-uid', slug: 'test-dashboard', uid: 'test-dashboard' }, isDirty: true };

      const { user } = setup({
        isNew: false,
        changeInfo: {
          changedSaveModel,
          initialSaveModel: rowsSpec(false),
          diffCount: 1,
          hasChanges: true,
          hasTimeChanges: false,
          hasVariableValueChanges: false,
          hasRefreshChange: false,
          diffs: {},
        },
        dashboard: {
          state,
          useState: () => state,
          setState: jest.fn(),
          saveCompleted: jest.fn(),
          getSaveModel: jest.fn().mockReturnValue({}),
          getSaveResource: jest.fn(),
          getSaveResourceFromSpec: (spec: Dashboard | DashboardV2Spec) => ({
            apiVersion: 'dashboard.grafana.app/v2beta1',
            kind: 'Dashboard',
            metadata: { name: 'test-dashboard' },
            spec,
          }),
          setManager: jest.fn(),
          getRawJsonFromEditor: jest.fn().mockReturnValue(rawJson),
          // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
        } as unknown as DashboardScene,
      });

      await user.click(screen.getByRole('button', { name: /save/i }));
      await waitFor(() => expect(capturedRequest).not.toBeNull());
      return requireCapturedRequest(capturedRequest).body;
    };

    it('commits the editor JSON with the save options applied', async () => {
      const body = await saveWithEditorJson(rowsSpec(false), rowsSpec(true));

      expect(body).toEqual({
        apiVersion: 'dashboard.grafana.app/v2beta1',
        kind: 'Dashboard',
        metadata: { name: 'test-dashboard' },
        spec: rowsSpec(true),
      });
    });

    it('commits the editor JSON as typed when its schema version does not match the dashboard', async () => {
      const classicJson: Dashboard = { title: 'Classic JSON', panels: [], schemaVersion: 36 };

      const body = await saveWithEditorJson(classicJson, rowsSpec(true));

      expect(body).toEqual({
        apiVersion: 'dashboard.grafana.app/v2beta1',
        kind: 'Dashboard',
        metadata: { name: 'test-dashboard' },
        spec: classicJson,
      });
    });
  });

  it('shows New folder button for folderless repos in write mode', async () => {
    setupFolderless();

    expect(await screen.findByRole('button', { name: /new folder/i })).toBeInTheDocument();
  });

  it('does not show New folder button for non-folderless repos', async () => {
    setup({
      repository: { type: 'github', name: 'test-repo', title: 'Test Repo', workflows: ['write'], target: 'folder' },
    });

    await screen.findByRole('form');
    expect(screen.queryByRole('button', { name: /new folder/i })).not.toBeInTheDocument();
  });

  it('does not show New folder button when the save targets a branch', async () => {
    setupFolderless({ repository: { workflows: ['branch'] }, defaultValues: { ref: 'dashboard/new-branch' } });

    await screen.findByRole('form');
    expect(screen.queryByRole('button', { name: /new folder/i })).not.toBeInTheDocument();
  });

  it('does not show New folder button for read-only repos (no workflow)', async () => {
    setupFolderless({ repository: { workflows: [] }, canPushToConfiguredBranch: false });

    await screen.findByRole('form');
    expect(screen.queryByRole('button', { name: /new folder/i })).not.toBeInTheDocument();
  });

  it('blocks folder creation while the view is held', async () => {
    let folderPosts = 0;
    server.use(
      http.post(`${BASE}/repositories/:name/files/*`, () => {
        folderPosts++;
        return HttpResponse.json({
          resource: { upsert: { metadata: { name: 'new-folder-uid' }, spec: { title: 'My Team' } } },
        });
      })
    );
    const { user, props, rerender } = setupFolderless();

    await user.click(await screen.findByRole('button', { name: /new folder/i }));
    await user.type(screen.getByRole('textbox', { name: /folder name/i }), 'My Team');

    // The pick that starts a hold can land after the inline form is already open
    rerender(<SaveProvisionedDashboardForm {...props} isHeld />);

    expect(screen.getByRole('button', { name: /^create$/i })).toBeDisabled();
    await user.type(screen.getByRole('textbox', { name: /folder name/i }), '{enter}');
    expect(folderPosts).toBe(0);
  });

  it('disables New folder while the view is held', async () => {
    setupFolderless({ isHeld: true });
    expect(await screen.findByRole('button', { name: /new folder/i })).toBeDisabled();
  });

  it('passes the root uid to the picker so root shows as selected', async () => {
    setupFolderless();

    expect(await screen.findByTestId('folder-picker')).toHaveAttribute('data-folder-uid', '');
  });

  it('moves the save to the repository root when the picker chooses root', async () => {
    let dashboardRequest: { url: URL; body: unknown } | null = null;
    server.use(
      http.post(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
        dashboardRequest = { url: new URL(request.url), body: await request.json() };
        return saveSuccessResponse(request, 'new-dashboard', 'Test Dashboard');
      })
    );

    // The navigation URL must stay untouched: the form only manages the scene meta
    window.history.replaceState({}, '', '/?folderUid=my-team-uid');
    const { user, props, rerender } = setupFolderless({
      defaultValues: {
        folder: { uid: 'my-team-uid', title: 'My Team' },
        path: 'My Team/test-dashboard.json',
      },
    });
    props.dashboard.getSaveResource = jest.fn().mockReturnValue({
      apiVersion: 'dashboard.grafana.app/v1alpha1',
      kind: 'Dashboard',
      metadata: { generateName: 'p' },
      spec: { title: 'Test Dashboard', panels: [], schemaVersion: 36 },
    });

    await user.click(await screen.findByTestId('folder-picker-root'));

    // Only the folder fields move; no manager annotation is minted for the pick
    expect(props.dashboard.setState).toHaveBeenCalledWith({
      meta: { folderUid: '', folderTitle: 'Dashboards', slug: 'test-dashboard', k8s: undefined },
    });
    expect(new URL(window.location.href).searchParams.get('folderUid')).toBe('my-team-uid');

    // The meta change recomputes the defaults upstream against the root
    rerender(
      <SaveProvisionedDashboardForm
        {...props}
        defaultValues={{ ...props.defaultValues, folder: { uid: '', title: '' }, path: 'test-dashboard.json' }}
      />
    );

    const folderCombobox = screen.getByRole('combobox', { name: /repository folder/i });
    await waitFor(() => expect(folderCombobox).toHaveValue(''));

    await user.click(screen.getByRole('button', { name: /save/i }));

    await waitFor(() => expect(dashboardRequest).not.toBeNull());
    expect(decodeURIComponent(dashboardRequest!.url.pathname)).toContain(
      '/repositories/test-repo/files/test-dashboard.json'
    );
    expect(decodeURIComponent(dashboardRequest!.url.pathname)).not.toContain('My Team');
  });

  it('strips the old folder prefix when the picker chooses root with a customised filename', async () => {
    let dashboardRequest: { url: URL; body: unknown } | null = null;
    server.use(
      http.post(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
        dashboardRequest = { url: new URL(request.url), body: await request.json() };
        return saveSuccessResponse(request, 'new-dashboard', 'Test Dashboard');
      })
    );

    const { user, props, rerender } = setupFolderless({
      defaultValues: {
        folder: { uid: 'my-team-uid', title: 'My Team' },
        path: 'My Team/test-dashboard.json',
      },
    });
    props.dashboard.getSaveResource = jest.fn().mockReturnValue({
      apiVersion: 'dashboard.grafana.app/v1alpha1',
      kind: 'Dashboard',
      metadata: { generateName: 'p' },
      spec: { title: 'Test Dashboard', panels: [], schemaVersion: 36 },
    });

    // A customised filename makes the path dirty, so the defaults reset alone can no longer fix it
    const filenameInput = await screen.findByRole('textbox', { name: /filename/i });
    await user.clear(filenameInput);
    await user.type(filenameInput, 'custom-name.json');

    await user.click(screen.getByTestId('folder-picker-root'));
    rerender(
      <SaveProvisionedDashboardForm
        {...props}
        defaultValues={{ ...props.defaultValues, folder: { uid: '', title: '' }, path: 'test-dashboard.json' }}
      />
    );

    const folderCombobox = screen.getByRole('combobox', { name: /repository folder/i });
    await waitFor(() => expect(folderCombobox).toHaveValue(''));
    expect(filenameInput).toHaveValue('custom-name.json');

    await user.click(screen.getByRole('button', { name: /save/i }));

    // The save must land at the repository root, not under the folder meta no longer points at
    await waitFor(() => expect(dashboardRequest).not.toBeNull());
    expect(decodeURIComponent(dashboardRequest!.url.pathname)).toContain(
      '/repositories/test-repo/files/custom-name.json'
    );
    expect(decodeURIComponent(dashboardRequest!.url.pathname)).not.toContain('My Team');
  });

  it('targets the configured branch when a copy moves to a repository without the branch workflow', async () => {
    const refsRequestedFor: string[] = [];
    server.use(
      http.get(`${BASE}/repositories/:name/refs`, ({ params }) => {
        refsRequestedFor.push(String(params.name));
        return HttpResponse.json({ items: [{ name: 'main' }, { name: 'develop' }] });
      }),
      http.post(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
        capturedRequest = { url: new URL(request.url), body: await request.json() };
        return saveSuccessResponse(request, 'new-dashboard', 'Test Dashboard');
      })
    );
    const { user, props, rerender } = setup();
    props.dashboard.getSaveResource = jest.fn().mockReturnValue({
      apiVersion: 'dashboard.grafana.app/v1alpha1',
      kind: 'Dashboard',
      metadata: { generateName: 'p' },
      spec: { title: 'Test Dashboard', panels: [], schemaVersion: 36 },
    });

    // The picked branch is a user edit, so the defaults reset alone keeps it
    mockComboboxRect();
    const branch = screen.getByRole('combobox', { name: /branch/i });
    await user.click(branch);
    await user.click(await screen.findByRole('option', { name: /develop/ }));
    expect(branch).toHaveValue('develop');
    rerender(
      <SaveProvisionedDashboardForm
        {...props}
        repository={{ ...props.repository!, name: 'write-only-repo', workflows: ['write'] }}
        defaultValues={{ ...props.defaultValues, repo: 'write-only-repo', ref: 'main' }}
      />
    );

    expect(await screen.findByRole('textbox', { name: /branch/i })).toHaveValue('main');
    await user.click(screen.getByRole('button', { name: /save/i }));

    const request = await waitFor(() => requireCapturedRequest(capturedRequest));
    expect(request.url.pathname).toContain('/repositories/write-only-repo/files/');
    expect(request.url.searchParams.get('ref')).toBeNull();
    // Not even for the render that still holds the previous repository's branch
    expect(refsRequestedFor).not.toContain('write-only-repo');
  });

  it('moves a customised filename into the repository path of a picked folder', async () => {
    const { user, props, rerender } = setupFolderless();

    const filenameInput = await screen.findByRole('textbox', { name: /filename/i });
    await user.clear(filenameInput);
    await user.type(filenameInput, 'custom-name.json');

    await user.click(screen.getByTestId('folder-picker'));
    rerender(
      <SaveProvisionedDashboardForm
        {...props}
        defaultValues={{
          ...props.defaultValues,
          folder: { uid: 'picked-folder', title: 'Picked Folder' },
          path: 'Picked Folder/test-dashboard.json',
        }}
      />
    );

    // The dirty filename survives, but its directory follows the pick instead of pinning the old one
    const folderCombobox = screen.getByRole('combobox', { name: /repository folder/i });
    await waitFor(() => expect(folderCombobox).toHaveValue('Picked Folder'));
    expect(filenameInput).toHaveValue('custom-name.json');
  });

  it('keeps the k8s identity but drops the old folder annotations when a copy changes folder', async () => {
    const dashboardState = {
      meta: {
        folderUid: 'my-team-uid',
        slug: 'test-dashboard',
        k8s: {
          name: 'existing-uid',
          resourceVersion: '42',
          annotations: {
            [AnnoKeyManagerIdentity]: 'test-repo',
            [AnnoKeyManagerKind]: ManagerKind.Repo,
            [AnnoKeySourcePath]: 'My Team/test-dashboard.json',
          },
        },
      },
      title: 'Test Dashboard',
      description: '',
      isDirty: true,
    };
    const dashboard = {
      state: dashboardState,
      useState: () => dashboardState,
      setState: jest.fn(),
      closeModal: jest.fn(),
      getSaveModel: jest.fn().mockReturnValue({}),
      saveCompleted: jest.fn(),
      getSaveAsModel: jest.fn().mockReturnValue({}),
      setManager: jest.fn(),
      getRawJsonFromEditor: jest.fn().mockReturnValue(undefined),
    } as unknown as DashboardScene;

    const { user } = setup({
      dashboard,
      // A copy of an existing dashboard is the one flow where the folder picker meets a saved k8s identity
      isNew: true,
      saveAsCopy: true,
      repository: { type: 'github', name: 'test-repo', title: 'Test Repo', workflows: ['write'], target: 'folderless' },
      defaultValues: {
        ref: 'main',
        path: 'My Team/test-dashboard.json',
        repo: 'test-repo',
        comment: '',
        folder: { uid: 'my-team-uid', title: 'My Team' },
        title: 'Test Dashboard',
        description: '',
      },
    });

    await user.click(await screen.findByTestId('folder-picker'));

    // The dashboard still resolves as an update; the old folder's manager annotation goes, and the
    // source path with it, or the recomputed defaults would keep pointing at the old repository path
    expect(dashboard.setState).toHaveBeenCalledWith({
      meta: {
        folderUid: 'picked-folder',
        folderTitle: 'Picked Folder',
        slug: 'test-dashboard',
        k8s: { name: 'existing-uid', resourceVersion: '42', annotations: {} },
      },
    });
  });

  it('creates a folder when New folder is used in folderless mode', async () => {
    let folderRequest: { url: URL; body: unknown } | null = null;
    let dashboardRequest: { url: URL; body: unknown } | null = null;
    server.use(
      http.post(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
        const url = new URL(request.url);
        const body = await request.json();
        if ((body as Record<string, unknown>).type === 'folder') {
          folderRequest = { url, body };
          return HttpResponse.json({
            resource: {
              upsert: {
                metadata: { name: 'new-folder-uid' },
                spec: { title: 'My Team' },
              },
            },
          });
        }
        dashboardRequest = { url, body };
        return saveSuccessResponse(request, 'new-dashboard', 'Test Dashboard');
      })
    );

    const { user, props } = setupFolderless();
    props.dashboard.getSaveResource = jest.fn().mockReturnValue({
      apiVersion: 'dashboard.grafana.app/v1alpha1',
      kind: 'Dashboard',
      metadata: { generateName: 'p' },
      spec: { title: 'Test Dashboard', panels: [], schemaVersion: 36 },
    });

    await user.click(await screen.findByRole('button', { name: /new folder/i }));
    await user.type(screen.getByRole('textbox', { name: /folder name/i }), 'My Team');
    await user.click(screen.getByRole('button', { name: /^create$/i }));

    await waitFor(() => expect(folderRequest).not.toBeNull());
    // raw title is used for the path (no slugification)
    expect(decodeURIComponent(folderRequest!.url.pathname)).toContain('/repositories/test-repo/files/My Team/');

    // saving the dashboard after folder creation should place it inside the new folder
    await user.click(screen.getByRole('button', { name: /save/i }));
    await waitFor(() => expect(dashboardRequest).not.toBeNull());
    expect(decodeURIComponent(dashboardRequest!.url.pathname)).toContain(
      '/repositories/test-repo/files/My Team/test-dashboard.json'
    );
  });

  it('creates the folder once on Enter without submitting the dashboard form', async () => {
    let folderPostCount = 0;
    let releaseFolderPost: () => void = () => {};
    let dashboardRequest: { url: URL; body: unknown } | null = null;
    server.use(
      http.post(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
        const body = await request.json();
        if ((body as Record<string, unknown>).type === 'folder') {
          folderPostCount++;
          // hold the request in flight so a second Enter hits the guard deterministically
          await new Promise<void>((resolve) => {
            releaseFolderPost = resolve;
          });
          return HttpResponse.json({
            resource: { upsert: { metadata: { name: 'new-folder-uid' }, spec: { title: 'My Team' } } },
          });
        }
        dashboardRequest = { url: new URL(request.url), body };
        return saveSuccessResponse(request, 'new-dashboard', 'Test Dashboard');
      })
    );

    const { user } = setupFolderless();

    await user.click(await screen.findByRole('button', { name: /new folder/i }));
    await user.type(screen.getByRole('textbox', { name: /folder name/i }), 'My Team{Enter}{Enter}');

    // while the folder POST is in flight, a dashboard save must not race the path update
    expect(screen.getByRole('button', { name: /save/i })).toBeDisabled();
    releaseFolderPost();

    await waitFor(() => expect(screen.queryByRole('textbox', { name: /folder name/i })).not.toBeInTheDocument());
    expect(folderPostCount).toBe(1);
    expect(dashboardRequest).toBeNull();
  });

  it('shows a required error for whitespace-only folder names without sending a request', async () => {
    let folderRequest = false;
    server.use(
      http.post(`${BASE}/repositories/:name/files/*`, () => {
        folderRequest = true;
        return HttpResponse.json({});
      })
    );

    const { user } = setupFolderless();

    await user.click(await screen.findByRole('button', { name: /new folder/i }));
    await user.type(screen.getByRole('textbox', { name: /folder name/i }), '   ');
    await user.click(screen.getByRole('button', { name: /^create$/i }));

    expect(await screen.findByText(/folder name is required/i)).toBeInTheDocument();
    expect(folderRequest).toBe(false);
  });

  it('nests the new folder under the selected target folder', async () => {
    let folderRequest: { url: URL; body: unknown } | null = null;
    let dashboardRequest: { url: URL; body: unknown } | null = null;
    server.use(
      http.post(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
        const url = new URL(request.url);
        const body = await request.json();
        if ((body as Record<string, unknown>).type === 'folder') {
          folderRequest = { url, body };
          return HttpResponse.json({
            resource: {
              upsert: {
                metadata: { name: 'new-folder-uid' },
                spec: { title: 'My Team' },
              },
            },
          });
        }
        dashboardRequest = { url, body };
        return saveSuccessResponse(request, 'new-dashboard', 'Test Dashboard');
      })
    );

    const { user, props } = setupFolderless({
      defaultValues: { path: 'dashboards/test-dashboard.json', folder: { uid: 'dashboards-uid', title: 'dashboards' } },
    });
    props.dashboard.getSaveResource = jest.fn().mockReturnValue({
      apiVersion: 'dashboard.grafana.app/v1alpha1',
      kind: 'Dashboard',
      metadata: { generateName: 'p' },
      spec: { title: 'Test Dashboard', panels: [], schemaVersion: 36 },
    });

    await user.click(await screen.findByRole('button', { name: /new folder/i }));
    await user.type(screen.getByRole('textbox', { name: /folder name/i }), 'My Team');
    await user.click(screen.getByRole('button', { name: /^create$/i }));

    await waitFor(() => expect(folderRequest).not.toBeNull());
    expect(decodeURIComponent(folderRequest!.url.pathname)).toContain(
      '/repositories/test-repo/files/dashboards/My Team/'
    );

    // the dashboard path should follow the folder into its nested location
    await user.click(screen.getByRole('button', { name: /save/i }));
    await waitFor(() => expect(dashboardRequest).not.toBeNull());
    expect(decodeURIComponent(dashboardRequest!.url.pathname)).toContain(
      '/repositories/test-repo/files/dashboards/My Team/test-dashboard.json'
    );
  });

  it('syncs dashboard meta with the created folder so defaults recompute against it', async () => {
    let dashboardRequest: { url: URL; body: unknown } | null = null;
    server.use(
      http.post(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
        const url = new URL(request.url);
        const body = await request.json();
        if ((body as Record<string, unknown>).type === 'folder') {
          return HttpResponse.json({
            resource: { upsert: { metadata: { name: 'new-folder-uid' }, spec: { title: 'My Team' } } },
          });
        }
        dashboardRequest = { url, body };
        return saveSuccessResponse(request, 'new-dashboard', 'Test Dashboard');
      })
    );

    const { user, props, rerender } = setupFolderless({
      defaultValues: { path: 'dashboards/test-dashboard.json', folder: { uid: 'dashboards-uid', title: 'dashboards' } },
    });
    props.dashboard.getSaveResource = jest.fn().mockReturnValue({
      apiVersion: 'dashboard.grafana.app/v1alpha1',
      kind: 'Dashboard',
      metadata: { generateName: 'p' },
      spec: { title: 'Test Dashboard', panels: [], schemaVersion: 36 },
    });

    await user.click(await screen.findByRole('button', { name: /new folder/i }));
    await user.type(screen.getByRole('textbox', { name: /folder name/i }), 'My Team');
    await user.click(screen.getByRole('button', { name: /^create$/i }));
    await waitFor(() => expect(screen.queryByRole('textbox', { name: /folder name/i })).not.toBeInTheDocument());

    // the dashboard meta drives the upstream defaultValues recompute, mirroring the
    // folder picker's onChange, so downstream consumers see the created folder
    await waitFor(() =>
      expect(props.dashboard.setState).toHaveBeenCalledWith({
        meta: expect.objectContaining({
          folderUid: 'new-folder-uid',
          folderTitle: 'My Team',
          // identity fields survive the folder change
          slug: 'test-dashboard',
        }),
      })
    );

    // defaults recompute with a generic timestamped filename; the form must resync it from the title
    rerender(
      <SaveProvisionedDashboardForm
        {...props}
        defaultValues={{
          ...props.defaultValues,
          folder: { uid: 'new-folder-uid', title: '' },
          path: 'My Team/new-dashboard-2023-01-01-abcde.json',
        }}
      />
    );

    await user.click(screen.getByRole('button', { name: /save/i }));
    await waitFor(() => expect(dashboardRequest).not.toBeNull());
    expect(decodeURIComponent(dashboardRequest!.url.pathname)).toContain(
      '/repositories/test-repo/files/My Team/test-dashboard.json'
    );
  });

  it('keeps the form usable when sync is disabled and no folder resource is returned', async () => {
    let dashboardRequest: { url: URL; body: unknown } | null = null;
    server.use(
      http.post(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
        const url = new URL(request.url);
        const body = await request.json();
        if ((body as Record<string, unknown>).type === 'folder') {
          // sync disabled: the folder is committed to git but no Grafana resource is created
          return HttpResponse.json({ resource: { upsert: null } });
        }
        dashboardRequest = { url, body };
        return saveSuccessResponse(request, 'new-dashboard', 'Test Dashboard');
      })
    );

    const { user, props } = setupFolderless();
    props.dashboard.getSaveResource = jest.fn().mockReturnValue({
      apiVersion: 'dashboard.grafana.app/v1alpha1',
      kind: 'Dashboard',
      metadata: { generateName: 'p' },
      spec: { title: 'Test Dashboard', panels: [], schemaVersion: 36 },
    });

    await user.click(await screen.findByRole('button', { name: /new folder/i }));
    await user.type(screen.getByRole('textbox', { name: /folder name/i }), 'My Team');
    await user.click(screen.getByRole('button', { name: /^create$/i }));

    // the mini-form closes without error and the dashboard meta stays untouched
    await waitFor(() => expect(screen.queryByRole('textbox', { name: /folder name/i })).not.toBeInTheDocument());
    expect(props.dashboard.setState).not.toHaveBeenCalled();

    // the dashboard still saves into the folder created in git
    await user.click(screen.getByRole('button', { name: /save/i }));
    await waitFor(() => expect(dashboardRequest).not.toBeNull());
    expect(decodeURIComponent(dashboardRequest!.url.pathname)).toContain(
      '/repositories/test-repo/files/My Team/test-dashboard.json'
    );
  });

  it('rejects invalid folder names without sending a request', async () => {
    let folderRequest = false;
    server.use(
      http.post(`${BASE}/repositories/:name/files/*`, () => {
        folderRequest = true;
        return HttpResponse.json({});
      })
    );

    const { user } = setupFolderless();

    await user.click(await screen.findByRole('button', { name: /new folder/i }));
    await user.type(screen.getByRole('textbox', { name: /folder name/i }), 'team/a');
    await user.click(screen.getByRole('button', { name: /^create$/i }));

    expect(await screen.findByText(/invalid characters/i)).toBeInTheDocument();
    expect(folderRequest).toBe(false);
  });

  it('sends message and omits ref when creating a folder in write workflow', async () => {
    let folderRequest: { url: URL; body: unknown } | null = null;
    server.use(
      http.post(`${BASE}/repositories/:name/files/*`, async ({ request }) => {
        const url = new URL(request.url);
        const body = await request.json();
        folderRequest = { url, body };
        return HttpResponse.json({
          resource: { upsert: { metadata: { name: 'new-folder-uid' }, spec: { title: 'Team A' } } },
        });
      })
    );

    const { user } = setupFolderless({ defaultValues: { comment: 'my commit' } });

    await user.click(await screen.findByRole('button', { name: /new folder/i }));
    await user.type(screen.getByRole('textbox', { name: /folder name/i }), 'Team A');
    await user.click(screen.getByRole('button', { name: /^create$/i }));

    await waitFor(() => expect(folderRequest).not.toBeNull());
    // a dedicated folder commit message is sent; ref is omitted for write workflow
    expect(folderRequest!.url.searchParams.get('message')).toContain('Create folder: Team A');
    expect(folderRequest!.url.searchParams.get('ref')).toBeNull();
  });

  it('clears dashboardWatcher suppression on error and surfaces the error message', async () => {
    server.use(
      http.put(`${BASE}/repositories/:name/files/*`, () => HttpResponse.json({ message: 'boom' }, { status: 500 }))
    );

    const updatedDashboard = {
      apiVersion: 'dashboard.grafana.app/vXyz',
      metadata: {
        name: 'test-dashboard',
        annotations: {
          [AnnoKeyFolder]: 'folder-uid',
          [AnnoKeySourcePath]: 'path/to/file.json',
        },
      },
      spec: { title: 'Test Dashboard', description: 'Test Description' },
    };

    const { user } = setup({
      isNew: false,
      dashboard: {
        state: {
          meta: {
            folderUid: updatedDashboard.metadata.annotations[AnnoKeyFolder],
            slug: 'test-dashboard',
            uid: updatedDashboard.metadata.name,
            k8s: updatedDashboard.metadata,
          },
          title: 'Test Dashboard',
          description: 'Test Description',
          isDirty: true,
        },
        useState: () => ({
          meta: {
            folderUid: updatedDashboard.metadata.annotations[AnnoKeyFolder],
            slug: 'test-dashboard',
            uid: updatedDashboard.metadata.name,
            k8s: updatedDashboard.metadata,
          },
          title: 'Test Dashboard',
          description: 'Test Description',
          isDirty: true,
        }),
        setState: jest.fn(),
        closeModal: jest.fn(),
        getSaveModel: jest.fn().mockReturnValue({}),
        saveCompleted: jest.fn(),
        getSaveResource: jest.fn().mockReturnValue(updatedDashboard),
        getSaveResourceFromSpec: jest.fn().mockReturnValue(updatedDashboard),
        setManager: jest.fn(),
        getRawJsonFromEditor: jest.fn().mockReturnValue(undefined),
      } as unknown as DashboardScene,
    });

    // Populate the commit comment so the committed message is deterministic ('Retry save') rather
    // than the template/default rendered from the form title.
    const commentInput = screen.getByRole('textbox', { name: /comment/i });
    await user.type(commentInput, 'Retry save');

    await user.click(screen.getByRole('button', { name: /save/i }));

    // Submit must enter the suppressed state before the error path is exercised;
    // the whole point of the regression is that a *subsequent* error still clears it.
    await waitFor(() => {
      expect(dashboardWatcher.ignoreSaveIndefinitely).toHaveBeenCalled();
    });

    // getProvisionedRequestError -> extractErrorMessage surfaces the API error message
    // verbatim as the ProvisioningAlert title.
    expect(await screen.findByText('boom')).toBeInTheDocument();
    expect(dashboardWatcher.clearIgnoreSave).toHaveBeenCalled();
  });
});

describe('SaveProvisionedDashboardForm commit message template', () => {
  it('pre-fills Comment from the repository template', async () => {
    setup({
      repository: {
        type: 'github',
        name: 'test-repo',
        title: 'Test Repo',
        workflows: ['branch', 'write'],
        target: 'folder',
        commit: { singleResourceMessageTemplate: 'feat({{resourceKind}}s): {{action}} {{title}}' },
      },
    });

    const comment = await screen.findByRole('textbox', { name: /comment/i });
    await waitFor(() => expect(comment).toHaveValue('feat(dashboards): create Test Dashboard'));
    expect(comment).not.toHaveAttribute('readonly');
  });
});

describe('SaveProvisionedDashboardForm branch name template', () => {
  const branchDefaultValues = {
    ref: 'dashboard/2023-01-01-abcde',
    path: 'test-dashboard.json',
    repo: 'test-repo',
    comment: '',
    folder: { uid: 'folder-uid', title: '' },
    title: 'Test Dashboard',
    description: 'Test Description',
  };

  it('pre-fills the branch name from the repository template for a new branch', async () => {
    setup({
      repository: {
        type: 'github',
        name: 'test-repo',
        title: 'Test Repo',
        workflows: ['branch', 'write'],
        target: 'folder',
        branchOptions: { nameTemplate: 'grafana/{{action}}-{{title}}' },
      },
      defaultValues: branchDefaultValues,
    });

    const branch = await screen.findByRole('combobox', { name: /branch/i });
    await waitFor(() => expect(branch).toHaveValue('grafana/create-test-dashboard'));
    expect(branch).not.toHaveAttribute('readonly');
  });

  it('renders the branch field read-only when the template is enforced', async () => {
    setup({
      repository: {
        type: 'github',
        name: 'test-repo',
        title: 'Test Repo',
        workflows: ['branch', 'write'],
        target: 'folder',
        branchOptions: { nameTemplate: 'grafana/{{action}}-{{title}}', enforceTemplate: true },
      },
      defaultValues: branchDefaultValues,
    });

    const branch = await screen.findByRole('textbox', { name: /branch/i });
    await waitFor(() => expect(branch).toHaveValue('grafana/create-test-dashboard'));
    expect(branch).toHaveAttribute('readonly');
  });

  describe('save form draft', () => {
    it('parks what is typed on the drawer while still mounted, so a form swap can read it', async () => {
      const { user, props } = setup();

      const titleInput = await screen.findByRole('textbox', { name: /title/i });
      await user.clear(titleInput);
      await user.type(titleInput, 'Typed title');

      await waitFor(() =>
        expect(props.drawer.saveFormDraft).toEqual({ title: 'Typed title', description: 'Test Description' })
      );
    });
  });
});
