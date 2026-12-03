import { render, screen } from 'test/test-utils';

import { ManagerKind } from 'app/features/apiserver/types';
import { AccessControlAction } from 'app/types/accessControl';

import { mockFolderDTO } from '../fixtures/folder.fixture';

import { FolderPageTitle } from './FolderPageTitle';

const canEdit = { [AccessControlAction.FoldersWrite]: true };
const pluginFolder = mockFolderDTO(1, {
  managedBy: ManagerKind.Plugin,
  managerId: 'my-app',
  managerAllowsEdits: true,
  accessControl: canEdit,
});

describe('FolderPageTitle', () => {
  it('renders the editable title next to the badge', () => {
    render(<FolderPageTitle title="App folder" folder={pluginFolder} />);

    expect(screen.getByRole('button', { name: 'Edit title' })).toBeInTheDocument();
    expect(screen.getByTestId('icon-exchange-alt')).toBeInTheDocument();
  });

  it.each([
    { name: 'the user cannot edit the folder', folder: { ...pluginFolder, accessControl: {} } },
    {
      name: 'the folder is managed by a repository',
      folder: mockFolderDTO(1, { managedBy: ManagerKind.Repo, managerId: 'my-repo', accessControl: canEdit }),
    },
    { name: 'there is no folder', folder: undefined },
  ])('renders a read-only title when $name', ({ folder }) => {
    render(<FolderPageTitle title="App folder" folder={folder} />);

    expect(screen.getByRole('heading', { name: 'App folder' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Edit title' })).not.toBeInTheDocument();
  });

  it('keeps the title read-only on a plugin-managed folder whose plugin does not allow edits', () => {
    render(<FolderPageTitle title="App folder" folder={{ ...pluginFolder, managerAllowsEdits: false }} />);

    expect(screen.getByRole('heading', { name: 'App folder' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Edit title' })).not.toBeInTheDocument();
    expect(screen.getByTestId('icon-exchange-alt-lock')).toBeInTheDocument();
  });

  it('renders the extra controls', () => {
    render(
      <FolderPageTitle title="App folder" folder={pluginFolder}>
        <button>Rename provisioned folder</button>
      </FolderPageTitle>
    );

    expect(screen.getByRole('button', { name: 'Rename provisioned folder' })).toBeInTheDocument();
  });

  it('shows the lock to a user who can delete the folder but not edit it', () => {
    const folder = {
      ...pluginFolder,
      managerAllowsEdits: false,
      accessControl: { [AccessControlAction.FoldersDelete]: true },
    };
    render(<FolderPageTitle title="App folder" folder={folder} />);

    expect(screen.queryByRole('button', { name: 'Edit title' })).not.toBeInTheDocument();
    expect(screen.getByTestId('icon-exchange-alt-lock')).toBeInTheDocument();
  });
});
