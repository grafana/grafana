import { render, screen, userEvent } from 'test/test-utils';

import { AppEvents } from '@grafana/data';
import { locationService, reportInteraction } from '@grafana/runtime';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { type RepositoryView } from 'app/api/clients/provisioning/v0alpha1';
import { appEvents } from 'app/core/app_events';
import { contextSrv } from 'app/core/services/context_srv';
import { ManagerKind } from 'app/features/apiserver/types';
import { ShowModalReactEvent } from 'app/types/events';

import { useDeleteFolderMutation } from '../api/browseDashboardsAPI';
import { mockFolderDTO } from '../fixtures/folder.fixture';
import * as permissions from '../permissions';

import { DeleteModal } from './BrowseActions/DeleteModal';
import { MoveModal } from './BrowseActions/MoveModal';
import { FolderActionsButton } from './FolderActionsButton';

jest.mock('../permissions', () => makeSpyable('../permissions'));

// Mock out the Permissions component for now
jest.mock('app/core/components/AccessControl/Permissions', () => ({
  Permissions: () => <div>Hello!</div>,
}));

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  reportInteraction: jest.fn(),
}));

jest.mock('../api/browseDashboardsAPI', () => ({
  ...jest.requireActual('../api/browseDashboardsAPI'),
  useDeleteFolderMutation: jest.fn(),
}));

const managePermissionsLabel = /Manage permissions/i;
const moveMenuItemLabel = /Move this folder/i;
const deleteMenuItemLabel = /Delete this folder/i;

describe('browse-dashboards FolderActionsButton', () => {
  const mockFolder = mockFolderDTO();
  const repo = (target: RepositoryView['target'], name: string): RepositoryView => ({
    name,
    target,
    title: name,
    type: 'github',
    workflows: ['write'],
  });
  const mockPermissions = {
    canCreateDashboards: true,
    canEditDashboards: true,
    canCreateFolders: true,
    canDeleteFolders: true,
    canEditFolders: true,
    canViewPermissions: true,
    canSetPermissions: true,
    canDeleteDashboards: true,
  };

  beforeEach(() => {
    jest.spyOn(permissions, 'getFolderPermissions').mockImplementation(() => mockPermissions);
    (useDeleteFolderMutation as jest.Mock).mockReturnValue([jest.fn(), {}]);
  });

  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('does not render anything when the user has no permissions to do anything', () => {
    jest.spyOn(permissions, 'getFolderPermissions').mockImplementation(() => {
      return {
        ...mockPermissions,
        canDeleteFolders: false,
        canEditFolders: false,
        canViewPermissions: false,
        canSetPermissions: false,
      };
    });
    render(<FolderActionsButton folder={mockFolder} />);
    expect(screen.queryByRole('button', { name: 'Folder actions' })).not.toBeInTheDocument();
  });

  it('renders a "Folder actions" button when the user has permissions to do something', () => {
    render(<FolderActionsButton folder={mockFolder} />);
    expect(screen.getByRole('button', { name: 'Folder actions' })).toBeInTheDocument();
  });

  it('renders all the options if the user has full permissions', async () => {
    const { user } = render(<FolderActionsButton folder={mockFolder} />);

    await user.click(screen.getByRole('button', { name: 'Folder actions' }));
    expect(screen.getByRole('menuitem', { name: managePermissionsLabel })).toBeInTheDocument();
    expect(screen.getByRole('menuitem', { name: moveMenuItemLabel })).toBeInTheDocument();
    expect(screen.getByRole('menuitem', { name: deleteMenuItemLabel })).toBeInTheDocument();
  });

  it('does not render the "Manage permissions" option if the user does not have permission to view permissions', async () => {
    jest.spyOn(permissions, 'getFolderPermissions').mockImplementation(() => {
      return {
        ...mockPermissions,
        canViewPermissions: false,
      };
    });
    render(<FolderActionsButton folder={mockFolder} />);

    await userEvent.click(screen.getByRole('button', { name: 'Folder actions' }));
    expect(screen.queryByRole('menuitem', { name: managePermissionsLabel })).not.toBeInTheDocument();
    expect(screen.getByRole('menuitem', { name: moveMenuItemLabel })).toBeInTheDocument();
    expect(screen.getByRole('menuitem', { name: deleteMenuItemLabel })).toBeInTheDocument();
  });

  it('does not render the "Move" option if the user does not have permission to edit', async () => {
    jest.spyOn(permissions, 'getFolderPermissions').mockImplementation(() => {
      return {
        ...mockPermissions,
        canEditFolders: false,
      };
    });
    render(<FolderActionsButton folder={mockFolder} />);

    await userEvent.click(screen.getByRole('button', { name: 'Folder actions' }));
    expect(screen.getByRole('menuitem', { name: managePermissionsLabel })).toBeInTheDocument();
    expect(screen.queryByRole('menuitem', { name: moveMenuItemLabel })).not.toBeInTheDocument();
    expect(screen.getByRole('menuitem', { name: deleteMenuItemLabel })).toBeInTheDocument();
  });

  it('does not render the "Delete" option if the user does not have permission to delete', async () => {
    jest.spyOn(permissions, 'getFolderPermissions').mockImplementation(() => {
      return {
        ...mockPermissions,
        canDeleteFolders: false,
      };
    });
    render(<FolderActionsButton folder={mockFolder} />);

    await userEvent.click(screen.getByRole('button', { name: 'Folder actions' }));
    expect(screen.getByRole('menuitem', { name: managePermissionsLabel })).toBeInTheDocument();
    expect(screen.getByRole('menuitem', { name: moveMenuItemLabel })).toBeInTheDocument();
    expect(screen.queryByRole('menuitem', { name: deleteMenuItemLabel })).not.toBeInTheDocument();
  });

  it('clicking the "Manage permissions" option opens the permissions drawer', async () => {
    render(<FolderActionsButton folder={mockFolder} />);

    await userEvent.click(screen.getByRole('button', { name: 'Folder actions' }));
    await userEvent.click(screen.getByRole('menuitem', { name: managePermissionsLabel }));
    expect(screen.getByRole('dialog', { name: 'Manage permissions' })).toBeInTheDocument();
  });

  it('clicking the "Move" option opens the move modal', async () => {
    jest.spyOn(appEvents, 'publish');
    render(<FolderActionsButton folder={mockFolder} />);

    await userEvent.click(screen.getByRole('button', { name: 'Folder actions' }));
    await userEvent.click(screen.getByRole('menuitem', { name: moveMenuItemLabel }));
    expect(appEvents.publish).toHaveBeenCalledWith(
      new ShowModalReactEvent(
        expect.objectContaining({
          component: MoveModal,
        })
      )
    );
  });

  it('clicking the "Delete" option opens the delete modal', async () => {
    jest.spyOn(appEvents, 'publish');
    render(<FolderActionsButton folder={mockFolder} />);

    await userEvent.click(screen.getByRole('button', { name: 'Folder actions' }));
    await userEvent.click(screen.getByRole('menuitem', { name: deleteMenuItemLabel }));
    expect(appEvents.publish).toHaveBeenCalledWith(
      new ShowModalReactEvent(
        expect.objectContaining({
          component: DeleteModal,
        })
      )
    );
  });

  it('shows backend delete error message when folder deletion fails', async () => {
    const backendMessage = 'Folder cannot be deleted: folder is not empty';
    const mockDeleteFolder = jest.fn().mockResolvedValue({
      error: { status: 400, data: { message: backendMessage } },
    });
    (useDeleteFolderMutation as jest.Mock).mockReturnValue([mockDeleteFolder, {}]);
    const publishSpy = jest.spyOn(appEvents, 'publish');

    render(<FolderActionsButton folder={mockFolder} />);

    await userEvent.click(screen.getByRole('button', { name: 'Folder actions' }));
    await userEvent.click(screen.getByRole('menuitem', { name: deleteMenuItemLabel }));

    const showModalEvent = publishSpy.mock.calls[0][0] as ShowModalReactEvent;
    await showModalEvent.payload.props.onConfirm();

    expect(publishSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        type: AppEvents.alertError.name,
        payload: [backendMessage],
      })
    );
  });

  it('falls back to generic delete error message when backend message is missing', async () => {
    const mockDeleteFolder = jest.fn().mockResolvedValue({
      error: { status: 500 },
    });
    (useDeleteFolderMutation as jest.Mock).mockReturnValue([mockDeleteFolder, {}]);
    const publishSpy = jest.spyOn(appEvents, 'publish');

    render(<FolderActionsButton folder={mockFolder} />);

    await userEvent.click(screen.getByRole('button', { name: 'Folder actions' }));
    await userEvent.click(screen.getByRole('menuitem', { name: deleteMenuItemLabel }));

    const showModalEvent = publishSpy.mock.calls[0][0] as ShowModalReactEvent;
    await showModalEvent.payload.props.onConfirm();

    expect(publishSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        type: AppEvents.alertError.name,
        payload: ['Error deleting folder. Please try again later.'],
      })
    );
  });

  // Git sync related tests
  it('renders the "Manage permissions" option for a provisioned folder', async () => {
    jest.spyOn(permissions, 'getFolderPermissions').mockImplementation(() => {
      return {
        ...mockPermissions,
        canDeleteFolders: true, // provisioned folder can be deleted too (if not repo root)
      };
    });
    // passing parentUid to make it not a repo root folder
    render(<FolderActionsButton folder={{ ...mockFolder, managedBy: ManagerKind.Repo, parentUid: '123' }} />);

    await userEvent.click(screen.getByRole('button', { name: 'Folder actions' }));
    expect(screen.getByRole('menuitem', { name: managePermissionsLabel })).toBeInTheDocument();
    expect(screen.getByRole('menuitem', { name: deleteMenuItemLabel })).toBeInTheDocument();
  });

  it('renders only "Manage permissions" for a provisioned root repo folder', async () => {
    jest.spyOn(permissions, 'getFolderPermissions').mockImplementation(() => {
      return {
        ...mockPermissions,
      };
    });
    // a `folder` target repository's root folder shares the repository's name
    render(
      <FolderActionsButton
        folder={{ ...mockFolder, managedBy: ManagerKind.Repo, parentUid: undefined }}
        repository={repo('folder', mockFolder.uid)}
      />
    );

    await userEvent.click(screen.getByRole('button', { name: 'Folder actions' }));
    expect(screen.getByRole('menuitem', { name: managePermissionsLabel })).toBeInTheDocument();
    expect(screen.queryByRole('menuitem', { name: moveMenuItemLabel })).not.toBeInTheDocument();
    expect(screen.queryByRole('menuitem', { name: deleteMenuItemLabel })).not.toBeInTheDocument();
  });

  it('renders "Move" and "Delete" for a top-level folder of a folderless repository', async () => {
    jest.spyOn(permissions, 'getFolderPermissions').mockImplementation(() => {
      return {
        ...mockPermissions,
      };
    });
    render(
      <FolderActionsButton
        folder={{ ...mockFolder, managedBy: ManagerKind.Repo, parentUid: undefined }}
        repository={repo('folderless', 'folderless-repo')}
      />
    );

    await userEvent.click(screen.getByRole('button', { name: 'Folder actions' }));
    expect(screen.getByRole('menuitem', { name: moveMenuItemLabel })).toBeInTheDocument();
    expect(screen.getByRole('menuitem', { name: deleteMenuItemLabel })).toBeInTheDocument();
  });

  it('does render the "Move" option if folder is provisioned and is NOT root repo folder', async () => {
    jest.spyOn(permissions, 'getFolderPermissions').mockImplementation(() => {
      return {
        ...mockPermissions,
        canViewPermissions: false,
      };
    });
    render(<FolderActionsButton folder={{ ...mockFolder, managedBy: ManagerKind.Repo, parentUid: '123' }} />);

    await userEvent.click(screen.getByRole('button', { name: 'Folder actions' }));
    expect(screen.getByRole('menuitem', { name: moveMenuItemLabel })).toBeInTheDocument();
  });

  it('renders only "Manage permissions" when repo is read-only', async () => {
    render(
      <FolderActionsButton folder={{ ...mockFolder, managedBy: ManagerKind.Repo, parentUid: '123' }} isReadOnlyRepo />
    );

    await userEvent.click(screen.getByRole('button', { name: 'Folder actions' }));
    expect(screen.getByRole('menuitem', { name: managePermissionsLabel })).toBeInTheDocument();
    expect(screen.queryByRole('menuitem', { name: moveMenuItemLabel })).not.toBeInTheDocument();
    expect(screen.queryByRole('menuitem', { name: deleteMenuItemLabel })).not.toBeInTheDocument();
  });

  it.each([
    {
      name: 'a locked plugin folder',
      folder: { ...mockFolder, managedBy: ManagerKind.Plugin, managerAllowsEdits: false },
      overrides: { canViewPermissions: false },
    },
    {
      name: 'a folder the user can neither move nor delete',
      folder: mockFolder,
      overrides: { canViewPermissions: false, canEditFolders: false, canDeleteFolders: false },
    },
  ])('shows the menu when "Manage folder owner" is its only action, on $name', async ({ folder, overrides }) => {
    jest.spyOn(permissions, 'getFolderPermissions').mockReturnValue({ ...mockPermissions, ...overrides });
    jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
    const { user } = render(<FolderActionsButton folder={folder} />);

    await user.click(screen.getByRole('button', { name: 'Folder actions' }));
    expect(screen.getByRole('menuitem', { name: 'Manage folder owner' })).toBeVisible();
    expect(screen.getAllByRole('menuitem')).toHaveLength(1);
  });

  it.each([
    { label: moveMenuItemLabel, drawer: 'Move provisioned folder' },
    { label: deleteMenuItemLabel, drawer: 'Delete provisioned folder' },
  ])('opens the "$drawer" drawer for a writable repository subfolder', async ({ label, drawer }) => {
    const repository = repo('folder', 'repo-1');
    const folder = {
      ...mockFolder,
      managedBy: ManagerKind.Repo,
      managerId: repository.name,
      parentUid: repository.name,
    };
    const { user } = render(<FolderActionsButton folder={folder} repository={repository} />);

    await user.click(screen.getByRole('button', { name: 'Folder actions' }));
    await user.click(screen.getByRole('menuitem', { name: label }));
    expect(await screen.findByRole('dialog', { name: drawer })).toBeVisible();
  });

  it('renders only "Manage permissions" for a plugin-managed folder whose plugin does not allow edits', async () => {
    render(
      <FolderActionsButton
        folder={{ ...mockFolder, managedBy: ManagerKind.Plugin, managerId: 'my-app', managerAllowsEdits: false }}
      />
    );

    await userEvent.click(screen.getByRole('button', { name: 'Folder actions' }));
    expect(screen.getByRole('menuitem', { name: managePermissionsLabel })).toBeInTheDocument();
    expect(screen.queryByRole('menuitem', { name: moveMenuItemLabel })).not.toBeInTheDocument();
    expect(screen.queryByRole('menuitem', { name: deleteMenuItemLabel })).not.toBeInTheDocument();
  });

  it.each([
    { name: 'a repository', managedBy: ManagerKind.Repo, managerId: 'repo-1' },
    { name: 'Terraform', managedBy: ManagerKind.Terraform, managerId: 'my-provider' },
  ])(
    'keeps move and delete for a folder managed by $name without managerAllowsEdits',
    async ({ managedBy, managerId }) => {
      render(<FolderActionsButton folder={{ ...mockFolder, managedBy, managerId, parentUid: '123' }} />);

      await userEvent.click(screen.getByRole('button', { name: 'Folder actions' }));
      expect(screen.getByRole('menuitem', { name: moveMenuItemLabel })).toBeInTheDocument();
      expect(screen.getByRole('menuitem', { name: deleteMenuItemLabel })).toBeInTheDocument();
    }
  );

  it('renders move and delete for a plugin-managed folder whose plugin allows edits', async () => {
    render(
      <FolderActionsButton
        folder={{ ...mockFolder, managedBy: ManagerKind.Plugin, managerId: 'my-app', managerAllowsEdits: true }}
      />
    );

    await userEvent.click(screen.getByRole('button', { name: 'Folder actions' }));
    expect(screen.getByRole('menuitem', { name: moveMenuItemLabel })).toBeInTheDocument();
    expect(screen.getByRole('menuitem', { name: deleteMenuItemLabel })).toBeInTheDocument();
  });

  describe('with grafana.kubernetesFolderDelete', () => {
    // Spied after render: the test renderer installs its own locationService
    const confirmDelete = async (folder = mockFolder) => {
      render(<FolderActionsButton folder={folder} />);
      const pushSpy = jest.spyOn(locationService, 'push').mockImplementation();
      await userEvent.click(screen.getByRole('button', { name: 'Folder actions' }));
      await userEvent.click(screen.getByRole('menuitem', { name: deleteMenuItemLabel }));
      return pushSpy;
    };

    beforeEach(() => {
      jest.mocked(reportInteraction).mockClear();
      setTestFlags({ 'grafana.kubernetesFolderDelete': true });
    });

    // Reset once the components are unmounted: changing a flag under a mounted component triggers an act warning
    afterAll(() => {
      setTestFlags({});
    });

    it('shows the cascade progress and still redirects when the delete is in progress', async () => {
      const mockDeleteFolder = jest.fn().mockResolvedValue({
        data: { kind: 'inProgress', cascade: { state: 'InProgress', total: 50, remaining: 30 } },
      });
      (useDeleteFolderMutation as jest.Mock).mockReturnValue([mockDeleteFolder, {}]);
      const publishSpy = jest.spyOn(appEvents, 'publish');
      const pushSpy = await confirmDelete();
      await (publishSpy.mock.calls[0][0] as ShowModalReactEvent).payload.props.onConfirm();

      expect(publishSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          type: AppEvents.alertInfo.name,
          payload: [
            'Folder deletion in progress',
            '30 of 50 items directly inside it remain. The rest is deleted in the background.',
          ],
        })
      );
      expect(pushSpy).toHaveBeenCalledWith('/dashboards');
      expect(reportInteraction).not.toHaveBeenCalled();
    });

    it('shows the cascade errors and still redirects when the cascade failed', async () => {
      const mockDeleteFolder = jest.fn().mockResolvedValue({ data: { kind: 'failed', errors: ['boom', 'bang'] } });
      (useDeleteFolderMutation as jest.Mock).mockReturnValue([mockDeleteFolder, {}]);
      const publishSpy = jest.spyOn(appEvents, 'publish');
      const pushSpy = await confirmDelete();
      await (publishSpy.mock.calls[0][0] as ShowModalReactEvent).payload.props.onConfirm();

      expect(publishSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          type: AppEvents.alertError.name,
          payload: ['Folder deletion hit errors', 'boom\nbang'],
        })
      );
      expect(pushSpy).toHaveBeenCalledWith('/dashboards');
      expect(reportInteraction).not.toHaveBeenCalled();
    });

    it('shows no extra toast for a finished delete, the helper already shows one', async () => {
      const mockDeleteFolder = jest.fn().mockResolvedValue({ data: { kind: 'deleted' } });
      (useDeleteFolderMutation as jest.Mock).mockReturnValue([mockDeleteFolder, {}]);
      const publishSpy = jest.spyOn(appEvents, 'publish');
      const pushSpy = await confirmDelete();
      await (publishSpy.mock.calls[0][0] as ShowModalReactEvent).payload.props.onConfirm();

      expect(publishSpy).toHaveBeenCalledTimes(1); // only the modal
      expect(pushSpy).toHaveBeenCalledWith('/dashboards');
      expect(reportInteraction).toHaveBeenCalledWith('grafana_manage_dashboards_item_deleted', {
        item_counts: { folder: 1, dashboard: 0 },
        source: 'folder_actions',
      });
    });

    it('does not offer move or delete for a terminating folder', async () => {
      render(<FolderActionsButton folder={{ ...mockFolder, deletionTimestamp: '2026-01-01T00:00:00Z' }} />);

      await userEvent.click(screen.getByRole('button', { name: 'Folder actions' }));

      expect(screen.getByRole('menuitem', { name: managePermissionsLabel })).toBeInTheDocument();
      expect(screen.queryByRole('menuitem', { name: moveMenuItemLabel })).not.toBeInTheDocument();
      expect(screen.queryByRole('menuitem', { name: deleteMenuItemLabel })).not.toBeInTheDocument();
    });

    it('keeps move and delete for a terminating folder when the toggle is off', async () => {
      setTestFlags({ 'grafana.kubernetesFolderDelete': false });
      render(<FolderActionsButton folder={{ ...mockFolder, deletionTimestamp: '2026-01-01T00:00:00Z' }} />);

      await userEvent.click(screen.getByRole('button', { name: 'Folder actions' }));

      expect(screen.getByRole('menuitem', { name: moveMenuItemLabel })).toBeInTheDocument();
      expect(screen.getByRole('menuitem', { name: deleteMenuItemLabel })).toBeInTheDocument();
    });
  });
});
