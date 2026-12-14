import { render, screen } from 'test/test-utils';

import { CustomVariable, SceneVariableSet } from '@grafana/scenes';
import { contextSrv } from 'app/core/services/context_srv';
import { useVariableNameCollisionCheck } from 'app/features/variables-management/useVariableNameCollisionCheck';
import { AccessControlAction } from 'app/types/accessControl';

import { DashboardScene } from '../../../scene/DashboardScene';
import { RowItem } from '../../../scene/layout-rows/RowItem';
import { RowsLayoutManager } from '../../../scene/layout-rows/RowsLayoutManager';
import { toControlSourceRef } from '../../../utils/predefinedVariables';
import { activateFullSceneTree } from '../../../utils/test-utils';

import { CreateScopedVariableFooter, VariableScopeField, canCreateScopedVariable } from './VariableScopeField';
import { createScopedVariable } from './createScopedVariable';
import { setCreatingScopedVariable, setVariableCreateScope } from './variableCreateScope';

jest.mock('app/api/clients/folder/v1beta1/hooks', () => ({
  useGetCombinedFolderQuery: (uid?: string) => ({
    data: uid ? { uid, title: 'Production', canEdit: true } : undefined,
  }),
}));

jest.mock('app/features/variables-management/useVariableNameCollisionCheck', () => ({
  useVariableNameCollisionCheck: jest.fn(),
}));

jest.mock('./createScopedVariable', () => ({
  ...jest.requireActual('./createScopedVariable'),
  createScopedVariable: jest.fn(),
}));

const collisionCheckMock = jest.mocked(useVariableNameCollisionCheck);
const createScopedVariableMock = jest.mocked(createScopedVariable);

interface SetupOptions {
  isAdmin?: boolean;
  canCreate?: boolean;
  folderUid?: string;
  isNew?: boolean;
  canSave?: boolean;
}

function setup({ isAdmin = true, canCreate = true, folderUid = 'folder-a', isNew, canSave = true }: SetupOptions = {}) {
  jest.spyOn(contextSrv, 'hasRole').mockImplementation((role) => isAdmin && role === 'Admin');
  jest
    .spyOn(contextSrv, 'hasPermission')
    .mockImplementation((action) => canCreate && action === AccessControlAction.VariablesCreate);

  const env = new CustomVariable({ name: 'env', query: 'dev,prod' });
  const dashboard = new DashboardScene({
    $variables: new SceneVariableSet({ variables: [env] }),
    uid: isNew ? undefined : 'dashboard-uid',
    isEditing: true,
    meta: { canSave, folderUid },
  });
  activateFullSceneTree(dashboard);
  return { env, dashboard };
}

beforeEach(() => {
  jest.clearAllMocks();
  collisionCheckMock.mockReturnValue({ isChecking: false, collisionError: undefined });
  createScopedVariableMock.mockResolvedValue(true);
});

afterEach(() => {
  jest.restoreAllMocks();
});

describe('canCreateScopedVariable', () => {
  it.each`
    desc                                                      | options                                     | expected
    ${'an admin in a folder'}                                 | ${{}}                                       | ${true}
    ${'a non-admin who can create variables in a folder'}     | ${{ isAdmin: false }}                       | ${true}
    ${'an admin on a dashboard in the root folder'}           | ${{ folderUid: '' }}                        | ${true}
    ${'a non-admin on a dashboard in the root folder'}        | ${{ isAdmin: false, folderUid: '' }}        | ${false}
    ${'a non-admin on a dashboard in the general folder'}     | ${{ isAdmin: false, folderUid: 'general' }} | ${false}
    ${'a non-admin on a dashboard that has never been saved'} | ${{ isAdmin: false, isNew: true }}          | ${false}
    ${'someone without variables:create'}                     | ${{ canCreate: false }}                     | ${false}
    ${'a dashboard the user cannot save'}                     | ${{ canSave: false }}                       | ${false}
  `('returns $expected for $desc', ({ options, expected }) => {
    const { env } = setup(options);
    expect(canCreateScopedVariable(env)).toBe(expected);
  });

  it('returns false for a row variable', () => {
    setup();
    const rowVariable = new CustomVariable({ name: 'section', query: 'a' });
    const dashboard = new DashboardScene({
      meta: { canSave: true, folderUid: 'folder-a' },
      body: new RowsLayoutManager({
        rows: [new RowItem({ $variables: new SceneVariableSet({ variables: [rowVariable] }) })],
      }),
    });
    activateFullSceneTree(dashboard);

    expect(canCreateScopedVariable(rowVariable)).toBe(false);
  });

  it('returns false for an opted-in global variable', () => {
    setup();
    const shared = new CustomVariable({ name: 'region', query: 'eu', origin: toControlSourceRef({ type: 'global' }) });
    new DashboardScene({
      $variables: new SceneVariableSet({ variables: [shared] }),
      meta: { canSave: true, folderUid: 'folder-a' },
    });

    expect(canCreateScopedVariable(shared)).toBe(false);
  });
});

describe('VariableScopeField', () => {
  it('offers dashboard, folder and global to an admin', () => {
    const { env } = setup();
    render(<VariableScopeField variable={env} />);

    expect(screen.getByRole('radio', { name: 'Dashboard' })).toBeChecked();
    expect(screen.getByRole('radio', { name: 'Folder' })).toBeInTheDocument();
    expect(screen.getByRole('radio', { name: 'Global' })).toBeInTheDocument();
  });

  it('leaves out global for someone who is not an admin', () => {
    const { env } = setup({ isAdmin: false });
    render(<VariableScopeField variable={env} />);

    expect(screen.getByRole('radio', { name: 'Folder' })).toBeInTheDocument();
    expect(screen.queryByRole('radio', { name: 'Global' })).not.toBeInTheDocument();
  });

  it('names the folder and checks the name in it when the folder scope is chosen', async () => {
    const { env } = setup();
    const { user } = render(<VariableScopeField variable={env} />);

    await user.click(screen.getByRole('radio', { name: 'Folder' }));

    expect(screen.getByText('Saved to Production.')).toBeInTheDocument();
    expect(collisionCheckMock).toHaveBeenCalledWith('env', 'folder-a');
  });

  it('checks the name among global variables when the global scope is chosen', async () => {
    const { env } = setup();
    const { user } = render(<VariableScopeField variable={env} />);

    await user.click(screen.getByRole('radio', { name: 'Global' }));

    expect(collisionCheckMock).toHaveBeenCalledWith('env', '');
  });

  it('shows that the name is taken in the chosen folder', () => {
    collisionCheckMock.mockReturnValue({ isChecking: false, collisionError: 'taken' });
    const { env } = setup();
    setVariableCreateScope(env.state.key, 'folder');
    render(<VariableScopeField variable={env} />);

    expect(screen.getByText('Production already has a variable named env')).toBeInTheDocument();
  });
  it('blocks a global name that a variable in the dashboard folder already uses', () => {
    collisionCheckMock.mockImplementation((_name, folderUid) => ({
      isChecking: false,
      collisionError: folderUid === 'folder-a' ? 'taken' : undefined,
    }));
    const { env } = setup();
    setVariableCreateScope(env.state.key, 'global');
    render(<VariableScopeField variable={env} />);

    expect(
      screen.getByText(
        'This folder already has a variable named env, which this dashboard would use instead of a global one'
      )
    ).toBeInTheDocument();
  });

  it('locks the scope while the variable is being created', () => {
    const { env } = setup();
    setVariableCreateScope(env.state.key, 'folder');
    setCreatingScopedVariable(env.state.key, true);
    render(<VariableScopeField variable={env} />);

    expect(screen.getByRole('radio', { name: 'Dashboard' })).toBeDisabled();
    expect(screen.getByRole('radio', { name: 'Global' })).toBeDisabled();
  });
});

describe('CreateScopedVariableFooter', () => {
  it('creates a folder variable from the current variable', async () => {
    const { env } = setup();
    setVariableCreateScope(env.state.key, 'folder');
    const { user } = render(<CreateScopedVariableFooter variable={env} />);

    await user.click(screen.getByRole('button', { name: 'Create folder variable' }));

    expect(createScopedVariableMock).toHaveBeenCalledWith(env, 'folder');
  });

  it('disables create while the name is taken', () => {
    collisionCheckMock.mockReturnValue({ isChecking: false, collisionError: 'taken' });
    const { env } = setup();
    setVariableCreateScope(env.state.key, 'global');
    render(<CreateScopedVariableFooter variable={env} />);

    expect(screen.getByRole('button', { name: 'Create global variable' })).toBeDisabled();
  });

  it('goes back to a dashboard variable with Keep on this dashboard', async () => {
    const { env } = setup();
    setVariableCreateScope(env.state.key, 'folder');
    const { user } = render(<CreateScopedVariableFooter variable={env} />);

    await user.click(screen.getByRole('button', { name: 'Keep on this dashboard' }));

    expect(screen.queryByRole('button', { name: 'Create folder variable' })).not.toBeInTheDocument();
    expect(createScopedVariableMock).not.toHaveBeenCalled();
  });

  it('lets the user try again when creating throws', async () => {
    createScopedVariableMock.mockRejectedValue(new Error('boom'));
    jest.spyOn(console, 'error').mockImplementation(() => {});
    const { env } = setup();
    setVariableCreateScope(env.state.key, 'folder');
    const { user } = render(<CreateScopedVariableFooter variable={env} />);

    await user.click(screen.getByRole('button', { name: 'Create folder variable' }));

    expect(await screen.findByRole('button', { name: 'Create folder variable' })).toBeEnabled();
  });
});
