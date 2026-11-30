import { render, screen } from 'test/test-utils';

import { ManagerKind } from 'app/features/apiserver/types';

import { mockFolderDTO } from '../fixtures/folder.fixture';

import { FolderPageTitle } from './FolderPageTitle';

const pluginFolder = mockFolderDTO(1, { managedBy: ManagerKind.Plugin, managerId: 'my-app', managerAllowsEdits: true });

describe('FolderPageTitle', () => {
  it('renders the editable title next to the badge', () => {
    render(<FolderPageTitle title="App folder" folder={pluginFolder} editable />);

    expect(screen.getByRole('button', { name: 'Edit title' })).toBeInTheDocument();
    expect(screen.getByTestId('icon-exchange-alt')).toBeInTheDocument();
  });

  it('renders a read-only title, the extra controls and the badge', () => {
    render(
      <FolderPageTitle title="App folder" folder={pluginFolder} editable={false}>
        <button>Rename provisioned folder</button>
      </FolderPageTitle>
    );

    expect(screen.getByRole('heading', { name: 'App folder' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Edit title' })).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Rename provisioned folder' })).toBeInTheDocument();
    expect(screen.getByTestId('icon-exchange-alt')).toBeInTheDocument();
  });
});
