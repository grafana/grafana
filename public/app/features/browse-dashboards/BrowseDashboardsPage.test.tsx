import { http, HttpResponse } from 'msw';
import { type ComponentProps } from 'react';
import { useParams } from 'react-router-dom-v5-compat';
import type AutoSizer from 'react-virtualized-auto-sizer';
import { of } from 'rxjs';
import { testWithStarsUser } from 'test/helpers/testWithStarsUser';
import { act, render as testRender, screen, waitFor, within } from 'test/test-utils';

import { type DataSourceInstanceListItem } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { config } from '@grafana/runtime';
import { mockComboboxRect } from '@grafana/test-utils';
import { PROVISIONING_API_BASE } from '@grafana/test-utils/handlers';
import server from '@grafana/test-utils/server';
import { folderHandlers, getFolderFixtures, setTestFlags } from '@grafana/test-utils/unstable';
import { contextSrv } from 'app/core/services/context_srv';
import { setupProvisioningMswServer } from 'app/features/provisioning/mocks/server';

import BrowseDashboardsPage from './BrowseDashboardsPage';
import * as permissions from './permissions';

jest.mock('./permissions', () => makeSpyable('./permissions'));

setupProvisioningMswServer();

const [_, { dashbdD, folderA, folderA_folderA }] = getFolderFixtures();

mockComboboxRect();

jest.mock('react-virtualized-auto-sizer', () => {
  return {
    __esModule: true,
    default(props: ComponentProps<typeof AutoSizer>) {
      return (
        <div>
          {props.children({
            width: 800,
            scaledWidth: 800,
            scaledHeight: 600,
            height: 600,
          })}
        </div>
      );
    },
  };
});

jest.mock('react-router-dom-v5-compat', () => ({
  ...jest.requireActual('react-router-dom-v5-compat'),
  useParams: jest.fn().mockReturnValue({}),
}));

const defaultTestDataSource = {
  name: 'Test Data Source',
  uid: 'test-data-source-uid',
  type: 'grafana-testdata-datasource',
} as DataSourceInstanceListItem;

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  useDataSourceInstanceList: jest.fn(() => ({ isLoading: false, items: [defaultTestDataSource] })),
}));

jest.mock('@grafana/assistant', () => ({
  useAssistant: jest.fn(() => ({
    isAvailable: true,
    openAssistant: jest.fn(),
  })),
  createAssistantContextItem: jest.fn((type: string, data: object) => ({ type, ...data })),
  isAssistantAvailable: jest.fn(() => of(true)),
}));

function mockManagedFolder(manager: {
  managedBy: string;
  managerId?: string;
  managerAllowsEdits?: string;
  sourcePath?: string;
}) {
  const { sourcePath, ...input } = manager;
  const folder = folderHandlers.buildFolderResource({ uid: folderA.item.uid, title: folderA.item.title, ...input });
  if (sourcePath) {
    folder.metadata.annotations = { ...folder.metadata.annotations, 'grafana.app/sourcePath': sourcePath };
  }
  server.use(
    http.get(`/apis/folder.grafana.app/:version/namespaces/:namespace/folders/${folderA.item.uid}`, () =>
      HttpResponse.json(folder)
    )
  );
}

function render(ui: Parameters<typeof testRender>[0], options: Parameters<typeof testRender>[1] = {}) {
  return testRender(ui, {
    preloadedState: {
      navIndex: { 'dashboards/browse': { text: 'Dashboards', id: 'dashboards/browse' } },
    },
    ...options,
  });
}

testWithStarsUser();

describe('browse-dashboards BrowseDashboardsPage', () => {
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
    config.unifiedAlertingEnabled = true;
    jest.spyOn(permissions, 'getFolderPermissions').mockImplementation(() => mockPermissions);
    jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
  });

  afterEach(() => {
    // Reset permissions back to defaults
    Object.assign(mockPermissions, {
      canCreateDashboards: true,
      canEditDashboards: true,
      canCreateFolders: true,
      canDeleteFolders: true,
      canEditFolders: true,
      canViewPermissions: true,
      canSetPermissions: true,
      canDeleteDashboards: true,
    });
    jest.restoreAllMocks();
  });

  describe('at the root level', () => {
    it('displays "Dashboards" as the page title', async () => {
      render(<BrowseDashboardsPage queryParams={{}} />);
      expect(await screen.findByRole('heading', { name: 'Dashboards' })).toBeInTheDocument();
    });

    it('displays a search input', async () => {
      render(<BrowseDashboardsPage queryParams={{}} />);
      expect(await screen.findByPlaceholderText('Search for dashboards and folders')).toBeInTheDocument();
    });
    it('shows the "New" button', async () => {
      render(<BrowseDashboardsPage queryParams={{}} />);
      expect(await screen.findByRole('button', { name: 'New' })).toBeInTheDocument();
    });

    it('shows the "Recently deleted" button', async () => {
      render(<BrowseDashboardsPage queryParams={{}} />);
      await screen.findByPlaceholderText('Search for dashboards and folders');
      expect(await screen.findByRole('link', { name: 'Recently deleted' })).toBeInTheDocument();
    });

    it('does not show the "New" button if the user does not have permissions', async () => {
      mockPermissions.canCreateDashboards = false;
      mockPermissions.canCreateFolders = false;
      render(<BrowseDashboardsPage queryParams={{}} />);
      expect(await screen.findByRole('heading', { name: 'Dashboards' })).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'New' })).not.toBeInTheDocument();
    });

    it('does not show "Folder actions"', async () => {
      render(<BrowseDashboardsPage queryParams={{}} />);
      expect(await screen.findByRole('heading', { name: 'Dashboards' })).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Folder actions' })).not.toBeInTheDocument();
    });

    it('does not show an "Edit title" button', async () => {
      render(<BrowseDashboardsPage queryParams={{}} />);
      expect(await screen.findByRole('heading', { name: 'Dashboards' })).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Edit title' })).not.toBeInTheDocument();
    });

    it('does not show any tabs', async () => {
      render(<BrowseDashboardsPage queryParams={{}} />);
      expect(await screen.findByRole('heading', { name: 'Dashboards' })).toBeInTheDocument();

      expect(screen.queryByRole('tab', { name: 'Dashboards' })).not.toBeInTheDocument();
      expect(screen.queryByRole('tab', { name: 'Panels' })).not.toBeInTheDocument();
      expect(screen.queryByRole('tab', { name: 'Alert rules' })).not.toBeInTheDocument();
    });

    it('displays the filters and hides the actions initially', async () => {
      render(<BrowseDashboardsPage queryParams={{}} />);
      await screen.findByPlaceholderText('Search for dashboards and folders');

      expect(await screen.findByText('Sort')).toBeInTheDocument();
      expect(await screen.findByText('Filter by tag')).toBeInTheDocument();

      expect(screen.queryByRole('button', { name: 'Move' })).not.toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument();
    });

    it('selecting an item hides the filters and shows the actions instead', async () => {
      const { user } = render(<BrowseDashboardsPage queryParams={{}} />);

      const checkbox = await screen.findByTestId(selectors.pages.BrowseDashboards.table.checkbox(dashbdD.item.uid));
      await user.click(checkbox);

      // Check the filters are now hidden
      expect(screen.queryByText('Filter by tag')).not.toBeInTheDocument();
      expect(screen.queryByText('Sort')).not.toBeInTheDocument();

      // Check the actions are now visible
      expect(screen.getByRole('button', { name: 'Move' })).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Delete' })).toBeInTheDocument();
    });

    it('navigating into a child item resets the selected state', async () => {
      const { rerender, user } = render(<BrowseDashboardsPage queryParams={{}} />);

      const checkbox = await screen.findByTestId(selectors.pages.BrowseDashboards.table.checkbox(folderA.item.uid));
      await user.click(checkbox);

      // Check the actions are now visible
      expect(screen.getByRole('button', { name: 'Move' })).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Delete' })).toBeInTheDocument();

      (useParams as jest.Mock).mockReturnValue({ uid: folderA.item.uid });
      rerender(<BrowseDashboardsPage queryParams={{}} />);

      // Check the filters are now visible again
      expect(await screen.findByText('Filter by tag')).toBeInTheDocument();
      expect(await screen.findByText('Sort')).toBeInTheDocument();

      // Check the actions are no longer visible
      expect(screen.queryByRole('button', { name: 'Move' })).not.toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument();
    });

    describe('folder owner', () => {
      beforeEach(() => {
        jest.spyOn(contextSrv, 'hasRole').mockReturnValue(true);
      });

      it('allows choosing a team to own the folder', async () => {
        (useParams as jest.Mock).mockReturnValue({ uid: folderA_folderA.item.uid });
        const { user } = render(<BrowseDashboardsPage queryParams={{}} />);

        await user.click(await screen.findByRole('button', { name: 'Folder actions' }));
        await user.click(await screen.findByRole('menuitem', { name: 'Manage folder owner' }));

        expect(await screen.findByRole('dialog', { name: 'Manage folder owner' })).toBeInTheDocument();

        await user.click(screen.getByRole('combobox', { name: /team/i }));
        await user.click(await screen.findByText(/test team/i));

        await user.click(screen.getByRole('button', { name: 'Save owner' }));
        await waitFor(() => {
          expect(screen.queryByRole('dialog', { name: 'Manage folder owner' })).not.toBeInTheDocument();
        });
      });

      it('allows removing the team that owns the folder', async () => {
        (useParams as jest.Mock).mockReturnValue({ uid: folderA.item.uid });
        const { user } = render(<BrowseDashboardsPage queryParams={{}} />);

        await screen.findByText(/owned by/i);

        await user.click(await screen.findByRole('button', { name: 'Folder actions' }));
        await user.click(await screen.findByRole('menuitem', { name: 'Manage folder owner' }));

        expect(await screen.findByRole('dialog', { name: 'Manage folder owner' })).toBeInTheDocument();

        await user.click(await screen.findByTitle(/clear value/i));

        await user.click(screen.getByRole('button', { name: 'Save owner' }));
        await waitFor(() => {
          expect(screen.queryByRole('dialog', { name: 'Manage folder owner' })).not.toBeInTheDocument();
        });
      });
    });
  });

  describe('for a child folder', () => {
    beforeEach(() => {
      (useParams as jest.Mock).mockReturnValue({ uid: folderA.item.uid });
    });

    it('shows the folder name as the page title', async () => {
      render(<BrowseDashboardsPage queryParams={{}} />);
      expect(await screen.findByRole('heading', { name: folderA.item.title })).toBeInTheDocument();
    });

    it('displays a search input', async () => {
      render(<BrowseDashboardsPage queryParams={{}} />);
      expect(await screen.findByPlaceholderText('Search for dashboards and folders')).toBeInTheDocument();
    });

    it('shows the "New" button', async () => {
      render(<BrowseDashboardsPage queryParams={{}} />);
      expect(await screen.findByRole('button', { name: 'New' })).toBeInTheDocument();
    });

    it('does not show the "New" button if the user does not have permissions', async () => {
      mockPermissions.canCreateDashboards = false;
      mockPermissions.canCreateFolders = false;
      render(<BrowseDashboardsPage queryParams={{}} />);
      expect(await screen.findByRole('heading', { name: folderA.item.title })).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'New' })).not.toBeInTheDocument();
    });

    it('shows the "Folder actions" button', async () => {
      render(<BrowseDashboardsPage queryParams={{}} />);
      expect(await screen.findByRole('button', { name: 'Folder actions' })).toBeInTheDocument();
    });

    it('does not show the "Folder actions" button if the user does not have permissions', async () => {
      mockPermissions.canDeleteFolders = false;
      mockPermissions.canEditFolders = false;
      mockPermissions.canSetPermissions = false;
      mockPermissions.canViewPermissions = false;
      render(<BrowseDashboardsPage queryParams={{}} />);
      expect(await screen.findByRole('heading', { name: folderA.item.title })).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Folder actions' })).not.toBeInTheDocument();
    });

    it('shows an "Edit title" button', async () => {
      render(<BrowseDashboardsPage queryParams={{}} />);
      expect(await screen.findByRole('button', { name: 'Edit title' })).toBeInTheDocument();
    });

    it('shows the plugin badge beside the editable folder title', async () => {
      mockManagedFolder({ managedBy: 'plugin', managerId: 'my-app', managerAllowsEdits: 'true' });

      const { user } = render(<BrowseDashboardsPage queryParams={{}} />);
      await user.hover(await screen.findByTestId('icon-exchange-alt'));
      expect(await screen.findByText('Managed by: Plugin my-app')).toBeVisible();
      await user.click(screen.getByRole('button', { name: 'Edit title' }));
      expect(screen.getByRole('textbox', { name: 'Name' })).toHaveValue(folderA.item.title);
    });

    it('does not show the "Edit title" button if the user does not have permissions', async () => {
      mockPermissions.canEditFolders = false;
      render(<BrowseDashboardsPage queryParams={{}} />);
      expect(await screen.findByRole('heading', { name: folderA.item.title })).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Edit title' })).not.toBeInTheDocument();
    });

    it('shows the locked plugin badge and hides the edit button when the plugin omits edit permission', async () => {
      mockManagedFolder({ managedBy: 'plugin', managerId: 'my-app' });
      render(<BrowseDashboardsPage queryParams={{}} />);

      expect(await screen.findByTestId('icon-exchange-alt-lock')).toBeVisible();
      expect(screen.queryByRole('button', { name: 'Edit title' })).not.toBeInTheDocument();
    });

    it('keeps the title editable on a Terraform-managed folder', async () => {
      mockManagedFolder({ managedBy: 'terraform' });
      render(<BrowseDashboardsPage queryParams={{}} />);

      expect(await screen.findByRole('heading', { name: folderA.item.title })).toBeVisible();
      expect(screen.getByRole('button', { name: 'Edit title' })).toBeVisible();
    });

    describe('when the folder is terminating', () => {
      const mockTerminatingFolder = () => {
        const folder = folderHandlers.buildFolderResource({ uid: folderA.item.uid, title: folderA.item.title });
        folder.metadata.deletionTimestamp = '2026-01-01T00:00:00Z';
        folder.status = {
          cascadeDelete: { state: 'Failed', started: Date.UTC(2026, 0, 1), total: 10, remaining: 4, errors: ['boom'] },
        };
        server.use(
          http.get(`/apis/folder.grafana.app/:version/namespaces/:namespace/folders/${folderA.item.uid}`, () =>
            HttpResponse.json(folder)
          )
        );
      };

      it('shows the progress and errors and blocks creating and deleting with the toggle on', async () => {
        setTestFlags({ 'grafana.kubernetesFolderDelete': true });
        mockTerminatingFolder();

        const { unmount } = render(<BrowseDashboardsPage queryParams={{}} />);

        expect(await screen.findByText('This folder is being deleted')).toBeVisible();
        expect(screen.getByText('60% done: 4 of 10 items directly inside this folder remain.')).toBeVisible();
        expect(screen.getByText('boom')).toBeVisible();
        expect(screen.queryByTestId(selectors.components.CreateNewButton.newButton)).not.toBeInTheDocument();
        // Reset once unmounted: changing a flag under a mounted component triggers an act warning
        unmount();
        setTestFlags({});
      });

      it('shows no banner with the toggle off', async () => {
        mockTerminatingFolder();

        render(<BrowseDashboardsPage queryParams={{}} />);

        expect(await screen.findByRole('heading', { name: folderA.item.title })).toBeVisible();
        expect(screen.queryByText('This folder is being deleted')).not.toBeInTheDocument();
      });
    });

    it('opens the provisioned rename drawer for a writable repository subfolder', async () => {
      jest.replaceProperty(config, 'provisioningEnabled', true);
      mockManagedFolder({ managedBy: 'repo', managerId: 'repo-1', sourcePath: 'dashboards' });
      server.use(
        http.get(`${PROVISIONING_API_BASE}/settings`, () =>
          HttpResponse.json({ items: [{ name: 'repo-1', type: 'github', target: 'folder', workflows: ['write'] }] })
        )
      );
      const { user } = render(<BrowseDashboardsPage queryParams={{}} />);

      await user.click(await screen.findByRole('button', { name: 'Rename provisioned folder' }));
      const drawer = await screen.findByRole('dialog', { name: 'Rename provisioned folder' });
      expect(await within(drawer).findByRole('textbox', { name: 'Folder name' })).toHaveValue(folderA.item.title);
    });

    it('displays all the folder tabs and shows the "Dashboards" tab as selected', async () => {
      render(<BrowseDashboardsPage queryParams={{}} />);
      expect(await screen.findByRole('tab', { name: 'Dashboards' })).toBeInTheDocument();
      expect(await screen.findByRole('tab', { name: 'Dashboards' })).toHaveAttribute('aria-selected', 'true');

      expect(await screen.findByRole('tab', { name: /^Panels/ })).toBeInTheDocument();
      expect(await screen.findByRole('tab', { name: /^Panels/ })).toHaveAttribute('aria-selected', 'false');

      expect(await screen.findByRole('tab', { name: /^Alert rules/ })).toBeInTheDocument();
      expect(await screen.findByRole('tab', { name: /^Alert rules/ })).toHaveAttribute('aria-selected', 'false');
    });

    it('displays the filters and hides the actions initially', async () => {
      render(<BrowseDashboardsPage queryParams={{}} />);
      await screen.findByPlaceholderText('Search for dashboards and folders');

      expect(await screen.findByText('Sort')).toBeInTheDocument();
      expect(await screen.findByText('Filter by tag')).toBeInTheDocument();

      expect(screen.queryByRole('button', { name: 'Move' })).not.toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument();
    });

    it('selecting an item hides the filters and shows the actions instead', async () => {
      const { user } = render(<BrowseDashboardsPage queryParams={{}} />);

      const checkbox = await screen.findByTestId(
        selectors.pages.BrowseDashboards.table.checkbox(folderA_folderA.item.uid)
      );
      await user.click(checkbox);

      // Check the filters are now hidden
      expect(screen.queryByText('Filter by tag')).not.toBeInTheDocument();
      expect(screen.queryByText('Sort')).not.toBeInTheDocument();

      // Check the actions are now visible
      expect(screen.getByRole('button', { name: 'Move' })).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Delete' })).toBeInTheDocument();
    });

    it('should not show checkbox for folder when user has dashboards:write but lacks folder edit permissions', async () => {
      mockPermissions.canCreateFolders = false;
      mockPermissions.canDeleteFolders = false;
      mockPermissions.canEditFolders = false;
      mockPermissions.canSetPermissions = false;
      mockPermissions.canViewPermissions = false;
      mockPermissions.canDeleteDashboards = false;

      render(<BrowseDashboardsPage queryParams={{}} />);

      await waitFor(() => {
        const checkbox = screen.queryByTestId(
          selectors.pages.BrowseDashboards.table.checkbox(folderA_folderA.item.uid)
        );

        expect(checkbox).not.toBeInTheDocument();
      });
    });

    it('should not show checkbox for folder when user has folder:write but lacks folder delete permissions', async () => {
      mockPermissions.canCreateFolders = false;
      mockPermissions.canDeleteFolders = false;
      mockPermissions.canEditFolders = true;
      mockPermissions.canSetPermissions = false;
      mockPermissions.canViewPermissions = false;

      render(<BrowseDashboardsPage queryParams={{}} />);

      await waitFor(() => {
        const checkbox = screen.queryByTestId(
          selectors.pages.BrowseDashboards.table.checkbox(folderA_folderA.item.uid)
        );

        expect(checkbox).not.toBeInTheDocument();
      });
    });

    it('should show checkbox for folder when user has folder:write and folder delete permissions', async () => {
      mockPermissions.canCreateFolders = false;
      mockPermissions.canEditDashboards = false;
      mockPermissions.canDeleteDashboards = false;
      mockPermissions.canSetPermissions = false;
      mockPermissions.canViewPermissions = false;
      mockPermissions.canDeleteFolders = true;
      mockPermissions.canEditFolders = true;

      render(<BrowseDashboardsPage queryParams={{}} />);

      const checkbox = await screen.findByTestId(
        selectors.pages.BrowseDashboards.table.checkbox(folderA_folderA.item.uid)
      );

      expect(checkbox).toBeInTheDocument();
    });

    it('shows the star toggle as the first action, before "Recently deleted"', async () => {
      render(<BrowseDashboardsPage queryParams={{}} />);

      const star = await screen.findByTestId(selectors.components.NavToolbar.markAsFavorite);
      const recentlyDeleted = await screen.findByRole('link', { name: 'Recently deleted' });

      // star precedes "Recently deleted" in document order, so it is the first action
      expect(star.compareDocumentPosition(recentlyDeleted) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    });
  });

  describe('Template dashboard modal', () => {
    beforeEach(() => {
      config.featureToggles.dashboardTemplates = true;
      server.use(
        http.get('/api/gnet/dashboards', () => {
          return HttpResponse.json({
            page: 1,
            pages: 1,
            items: [
              {
                id: 1,
                name: 'Test Template Dashboard',
                description: 'A test template dashboard',
                downloads: 100,
                datasource: 'grafana-testdata-datasource',
              },
            ],
          });
        })
      );
    });

    it('should show TemplateDashboard modal when the feature flag is enabled', async () => {
      render(<BrowseDashboardsPage queryParams={{}} />, {
        historyOptions: { initialEntries: [`/dashboards?templateDashboards=true`] },
      });
      expect(await screen.findByRole('dialog', { name: 'Start a dashboard from a template' })).toBeInTheDocument();
    });

    it('should not show TemplateDashboard modal when the feature flag is disabled', async () => {
      config.featureToggles.dashboardTemplates = false;
      render(<BrowseDashboardsPage queryParams={{}} />, {
        historyOptions: { initialEntries: [`/dashboards?templateDashboards=true`] },
      });
      await screen.findByText('Sort');
      expect(screen.queryByRole('dialog', { name: 'Start a dashboard from a template' })).not.toBeInTheDocument();
    });
  });

  describe('starred view', () => {
    // The starred view swaps the page's nav identity, so the nav index needs both entries.
    const preloadedState = {
      navIndex: {
        'dashboards/browse': {
          text: 'Dashboards',
          id: 'dashboards/browse',
          url: '/dashboards',
          children: [
            { id: 'dashboards/library-panels', text: 'Library panels', url: '/library-panels' },
            { id: 'dashboards/variables', text: 'Variables', url: '/dashboards/variables' },
            { id: 'dashboards/recently-deleted', text: 'Recently deleted', url: '/dashboard/recently-deleted' },
          ],
        },
        starred: { text: 'Starred', id: 'starred', url: '/dashboards?starred' },
      },
    };

    beforeEach(() => {
      // The child-folder describe's useParams mock leaks across describes; force the root view.
      (useParams as jest.Mock).mockReturnValue({});
    });

    it('displays "Starred" as the page title when the starred param is set', async () => {
      render(<BrowseDashboardsPage queryParams={{}} />, {
        preloadedState,
        historyOptions: { initialEntries: ['/dashboards?starred'] },
      });
      expect(await screen.findByRole('heading', { name: 'Starred' })).toBeInTheDocument();
      // The heading appears before the search completes; wait for real rows before cleanup.
      expect(await screen.findByRole('link', { name: dashbdD.item.title })).toBeInTheDocument();
    });

    it('displays "Starred" as the page title for the starred=true shape the filter checkbox writes', async () => {
      render(<BrowseDashboardsPage queryParams={{}} />, {
        preloadedState,
        historyOptions: { initialEntries: ['/dashboards?starred=true'] },
      });
      expect(await screen.findByRole('heading', { name: 'Starred' })).toBeInTheDocument();
      expect(await screen.findByRole('link', { name: dashbdD.item.title })).toBeInTheDocument();
    });

    it('keeps the Dashboards tab active while Starred owns the page title', async () => {
      setTestFlags({ 'grafana.navigationInfoArchRefresh': true });

      try {
        render(<BrowseDashboardsPage queryParams={{}} />, {
          preloadedState,
          historyOptions: { initialEntries: ['/dashboards?starred'] },
        });

        expect(await screen.findByRole('tab', { name: 'Dashboards' })).toHaveAttribute('aria-selected', 'true');
        expect(screen.queryByRole('tab', { name: 'Starred' })).not.toBeInTheDocument();
        expect(screen.queryByRole('link', { name: 'Recently deleted' })).not.toBeInTheDocument();
        await waitFor(() => expect(document.title).toBe('Starred - Grafana'));
      } finally {
        await act(async () => {
          setTestFlags({});
        });
      }
    });
  });
});
