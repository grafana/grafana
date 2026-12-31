import { HttpResponse, http } from 'msw';
import { render, screen, waitFor } from 'test/test-utils';

import { selectors } from '@grafana/e2e-selectors';
import { config, setBackendSrv } from '@grafana/runtime';
import { PROVISIONING_API_BASE as PROVISIONING_BASE } from '@grafana/test-utils/handlers';
import server, { setupMockServer } from '@grafana/test-utils/server';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';

import { mockFolderDTO } from '../../fixtures/folder.fixture';

import { FolderDetailsActions } from './FolderDetailsActions';

setBackendSrv(backendSrv);
setupMockServer();

describe('FolderDetailsActions', () => {
  it('hides the Recently deleted button when requested by the page navigation', () => {
    render(<FolderDetailsActions showRecentlyDeleted={false} />);

    expect(screen.queryByRole('link', { name: 'Recently deleted' })).not.toBeInTheDocument();
  });

  describe('with a read-only folderless repository configured', () => {
    let originalProvisioning: boolean;

    beforeEach(() => {
      originalProvisioning = config.provisioningEnabled;
      config.provisioningEnabled = true;
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
      jest.spyOn(contextSrv, 'hasPermissionInMetadata').mockReturnValue(true);
      server.use(
        http.get(`${PROVISIONING_BASE}/settings`, () =>
          HttpResponse.json({
            items: [
              { name: 'folderless-repo', title: 'Folderless', type: 'github', target: 'folderless', workflows: [] },
            ],
          })
        )
      );
    });

    afterEach(() => {
      config.provisioningEnabled = originalProvisioning;
      jest.restoreAllMocks();
    });

    // This resolves no repository at the root on purpose. Creating a folder in the Grafana database
    // is still valid there, so a read-only Git repo must not disable the whole New menu
    it('leaves the New button enabled at the root', async () => {
      render(<FolderDetailsActions />);

      const newButton = await screen.findByTestId(selectors.components.CreateNewButton.newButton);
      await waitFor(() => expect(newButton).toBeEnabled());
    });
  });

  describe('with grafana.kubernetesFolderDelete', () => {
    beforeEach(() => {
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
      jest.spyOn(contextSrv, 'hasPermissionInMetadata').mockReturnValue(true);
    });

    afterEach(() => {
      jest.restoreAllMocks();
    });

    // Reset once the components are unmounted: changing a flag under a mounted component triggers an act warning
    afterAll(() => {
      setTestFlags({});
    });

    it('hides the New button for a terminating folder', async () => {
      setTestFlags({ 'grafana.kubernetesFolderDelete': true });
      render(<FolderDetailsActions folderDTO={mockFolderDTO(1, { deletionTimestamp: '2026-01-01T00:00:00Z' })} />);

      await screen.findByRole('button', { name: 'Folder actions' });
      expect(screen.queryByTestId(selectors.components.CreateNewButton.newButton)).not.toBeInTheDocument();
    });

    it('keeps the New button for a terminating folder when the toggle is off', async () => {
      setTestFlags({ 'grafana.kubernetesFolderDelete': false });
      render(<FolderDetailsActions folderDTO={mockFolderDTO(1, { deletionTimestamp: '2026-01-01T00:00:00Z' })} />);

      expect(await screen.findByTestId(selectors.components.CreateNewButton.newButton)).toBeInTheDocument();
    });
  });
});
