import { http, HttpResponse } from 'msw';
import { Route, Routes } from 'react-router-dom-v5-compat';
import { act, render, screen, waitFor } from 'test/test-utils';

import { type GrafanaConfig, locationUtil } from '@grafana/data';
import { config, locationService, setBackendSrv } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { DASHBOARD_PREFERENCES_MERGED_URL } from '@grafana/test-utils/handlers';
import server, { setupMockServer } from '@grafana/test-utils/server';
import {
  folderHandlers,
  getFolderFixtures,
  mockDashboardPreferences,
  setMockDashboardPreferences,
  setTestFlags,
} from '@grafana/test-utils/unstable';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';

import BrowseFolderDashboardPreferencesPage, {
  folderChain,
  folderInheritedLabel,
  folderRedirect,
  inheritanceFolder,
} from './BrowseFolderDashboardPreferencesPage';
import { mockFolderDTO } from './fixtures/folder.fixture';

setBackendSrv(backendSrv);
setupMockServer();

const [, { folderA, folderA_folderA, folderD }] = getFolderFixtures();
const folderAUid = folderA.item.uid;
const folderATitle = folderA.item.title;

const renderPage = (uid: string) =>
  render(
    <Routes>
      <Route path="/dashboards/f/:uid/:slug/dashboard-preferences" element={<BrowseFolderDashboardPreferencesPage />} />
    </Routes>,
    { historyOptions: { initialEntries: [`/dashboards/f/${uid}/folder/dashboard-preferences`] } }
  );

const recordRequests = () => {
  const requests: string[] = [];
  server.events.on('request:start', ({ request }) => {
    requests.push(request.url);
  });
  return requests;
};

describe('BrowseFolderDashboardPreferencesPage', () => {
  const originalOrgName = contextSrv.user.orgName;

  beforeEach(() => {
    contextSrv.user.orgName = 'Main Org.';
    setTestFlags({ [FlagKeys.GrafanaDashboardPreferences]: true });
  });

  afterEach(async () => {
    contextSrv.user.orgName = originalOrgName;
    server.events.removeAllListeners();
    // setTestFlags fires OpenFeature events that update the still-mounted page.
    await act(async () => {
      setTestFlags({});
    });
  });

  it('top-level folder inherits from the org', async () => {
    setMockDashboardPreferences('namespace', { dashboard: { cursorSync: 'Tooltip' } });
    renderPage(folderAUid);

    expect(await screen.findByRole('radio', { name: 'Tooltip' })).toBeChecked();
    expect(screen.getByText('Inherited from Main Org.')).toBeInTheDocument();
    expect(screen.getByText(`Grafana default › Main Org. › ${folderATitle}`)).toBeInTheDocument();
  });

  it('subfolder inherits from its parent folder', async () => {
    setMockDashboardPreferences(`folder-${folderAUid}`, { dashboard: { preload: true } });
    renderPage(folderA_folderA.item.uid);

    expect(await screen.findByLabelText(/^Preload panels/)).toBeChecked();
    expect(screen.getByText(`Inherited from ${folderATitle}`)).toBeInTheDocument();
  });

  it('a folder reset beats its parent', async () => {
    setMockDashboardPreferences(`folder-${folderAUid}`, { dashboard: { cursorSync: 'Tooltip' } });
    setMockDashboardPreferences(`folder-${folderA_folderA.item.uid}`, { reset: ['dashboard.cursorSync'] });
    const { user } = renderPage(folderA_folderA.item.uid);

    expect(await screen.findByRole('radio', { name: 'Off' })).toBeChecked();
    expect(screen.getByText('Grafana default (reset)')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: `Revert Cursor sync to ${folderATitle}` }));

    expect(screen.getByRole('radio', { name: 'Tooltip' })).toBeChecked();
  });

  it('saves to the folder tier', async () => {
    const { user } = renderPage(folderAUid);

    await user.click(await screen.findByRole('radio', { name: 'Crosshair' }));
    await user.click(screen.getByRole('button', { name: 'Save preferences' }));

    await waitFor(() =>
      expect(mockDashboardPreferences[`folder-${folderAUid}`]).toEqual({ dashboard: { cursorSync: 'Crosshair' } })
    );
  });

  it('a folder whose parent is unreadable inherits through itself', async () => {
    const child = folderA_folderA.item;
    // Like the API, the parents stop at the unreadable parent, which comes back detached with an empty title.
    server.use(
      http.get(`${folderHandlers.FOLDER_BY_NAME}/parents`, () =>
        HttpResponse.json({
          kind: 'FolderInfoList',
          apiVersion: 'folder.grafana.app/v1beta1',
          metadata: {},
          items: [
            { name: folderAUid, title: '', detached: true },
            { name: child.uid, title: child.title, parent: folderAUid },
          ],
        })
      )
    );
    setMockDashboardPreferences(`folder-${folderAUid}`, { dashboard: { cursorSync: 'Tooltip' } });
    setMockDashboardPreferences(`folder-${child.uid}`, { dashboard: { cursorSync: 'Crosshair' } });
    const requests = recordRequests();
    const { user } = renderPage(child.uid);

    expect(await screen.findByRole('radio', { name: 'Crosshair' })).toBeChecked();
    const merged = requests.filter((url) => url.includes('dashboardpreferences/merged'));
    expect(merged.map((url) => new URL(url).searchParams.get('folder'))).toEqual([child.uid]);
    expect(screen.getByText(`Grafana default › Main Org. › … › ${child.title}`)).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Revert Cursor sync to the inherited value' }));
    expect(screen.getByText('Inherited')).toBeInTheDocument();
    expect(screen.getByText('Inherited value, shown after you save')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Save preferences' }));
    expect(await screen.findByRole('radio', { name: 'Tooltip' })).toBeChecked();
    expect(screen.getByText('Inherited from a parent folder')).toBeInTheDocument();
    expect(screen.queryByText('Inherited value, shown after you save')).not.toBeInTheDocument();
  });

  it('a merged failure shows an alert and no false defaults', async () => {
    server.use(http.get(DASHBOARD_PREFERENCES_MERGED_URL, () => HttpResponse.json({}, { status: 500 })));
    setMockDashboardPreferences(`folder-${folderAUid}`, { dashboard: { preload: true } });
    renderPage(folderAUid);

    expect(await screen.findByText("Couldn't load inherited values")).toBeInTheDocument();
    expect(screen.getByText(`Set for ${folderATitle}`)).toBeInTheDocument();
    expect(screen.getAllByText('Inherited')).toHaveLength(4);
    expect(screen.getAllByText("Couldn't load the inherited value")).toHaveLength(4);
    expect(screen.queryByText('Inherited value, shown after you save')).not.toBeInTheDocument();
    // folderA is top level: its values come from the org or Grafana's default, never a parent folder.
    expect(screen.queryByText('Inherited from a parent folder')).not.toBeInTheDocument();
    expect(screen.queryByText('Grafana default')).not.toBeInTheDocument();
  });

  it('is read-only without folder admin', async () => {
    server.use(
      http.get(`${folderHandlers.FOLDER_BY_NAME}/access`, () =>
        HttpResponse.json({
          kind: 'FolderAccessInfo',
          apiVersion: 'folder.grafana.app/v1beta1',
          canEdit: true,
          canSave: true,
          canAdmin: false,
          canDelete: false,
        })
      )
    );
    setMockDashboardPreferences(`folder-${folderAUid}`, { dashboard: { preload: true } });
    renderPage(folderAUid);

    expect(await screen.findByLabelText(/^Preload panels/)).toBeDisabled();
    expect(screen.getByRole('radio', { name: 'Tooltip' })).toBeDisabled();
    expect(screen.getByText(`Set for ${folderATitle}`)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Save preferences' })).not.toBeInTheDocument();
  });

  it('redirects to the folder with the flag off and sends no preferences request', async () => {
    setTestFlags({ [FlagKeys.GrafanaDashboardPreferences]: false });
    const requests = recordRequests();

    renderPage(folderAUid);

    await waitFor(() =>
      expect(locationService.getLocation().pathname).toBe(`/dashboards/f/${folderAUid}/nifuzu-ahapuvecu-fa`)
    );
    expect(requests.filter((url) => url.includes('dashboardpreferences'))).toEqual([]);
  });

  it('redirects to the folder when the flag turns off and stops reading preferences', async () => {
    renderPage(folderAUid);
    expect(await screen.findByRole('radio', { name: 'Tooltip' })).toBeInTheDocument();
    const requests = recordRequests();

    act(() => setTestFlags({ [FlagKeys.GrafanaDashboardPreferences]: false }));

    await waitFor(() =>
      expect(locationService.getLocation().pathname).toBe(`/dashboards/f/${folderAUid}/nifuzu-ahapuvecu-fa`)
    );
    expect(requests.filter((url) => url.includes('dashboardpreferences'))).toEqual([]);
  });

  it('redirects on a Git Sync folder and sends no preferences request', async () => {
    const requests = recordRequests();

    renderPage(folderD.item.uid);

    await waitFor(() =>
      expect(locationService.getLocation().pathname).toBe(`/dashboards/f/${folderD.item.uid}/reboj-wew-ola`)
    );
    expect(requests.filter((url) => url.includes('dashboardpreferences'))).toEqual([]);
  });

  describe('on a virtual folder', () => {
    const originalSharedWithMeFolderUID = config.sharedWithMeFolderUID;

    afterEach(() => {
      config.sharedWithMeFolderUID = originalSharedWithMeFolderUID;
    });

    it('redirects the Shared with me folder and sends no preferences request', async () => {
      config.sharedWithMeFolderUID = 'sharedwithme';
      const requests = recordRequests();

      renderPage('sharedwithme');

      await waitFor(() =>
        expect(locationService.getLocation().pathname).toBe('/dashboards/f/sharedwithme/shared-with-me')
      );
      expect(requests.filter((url) => url.includes('dashboardpreferences'))).toEqual([]);
    });

    it('redirects the root folder to Dashboards and sends no preferences request', async () => {
      const requests = recordRequests();

      renderPage('general');

      await waitFor(() => expect(locationService.getLocation().pathname).toBe('/dashboards'));
      expect(requests.filter((url) => url.includes('dashboardpreferences'))).toEqual([]);
    });
  });

  describe('with appSubUrl', () => {
    const originalAppSubUrl = config.appSubUrl;
    const initializeLocationUtil = (appSubUrl: string) =>
      locationUtil.initialize({
        config: { appSubUrl } as GrafanaConfig,
        getVariablesUrlParams: jest.fn(),
        getTimeRangeForUrl: jest.fn(),
      });

    beforeEach(() => {
      config.appSubUrl = '/grafana';
      initializeLocationUtil('/grafana');
    });

    afterEach(() => {
      config.appSubUrl = originalAppSubUrl;
      initializeLocationUtil(originalAppSubUrl);
    });

    // The app's router adds appSubUrl itself, so the redirect it's given must not already have it.
    it('redirects to the folder without the sub path', async () => {
      setTestFlags({ [FlagKeys.GrafanaDashboardPreferences]: false });

      renderPage(folderAUid);

      await waitFor(() =>
        expect(locationService.getLocation().pathname).toBe(`/dashboards/f/${folderAUid}/nifuzu-ahapuvecu-fa`)
      );
    });

    it.each([
      { name: 'a folder', url: '/grafana/dashboards/f/abc/team', expected: '/dashboards/f/abc/team' },
      { name: 'the root folder', url: '', expected: '/dashboards' },
    ])('folderRedirect sends $name to $expected', ({ url, expected }) => {
      expect(folderRedirect(mockFolderDTO(1, { url }))).toBe(expected);
    });
  });
});

describe('inheritanceFolder', () => {
  it.each([
    { name: 'a top-level folder inherits from the top level', parents: undefined, expected: 'general' },
    {
      name: 'a subfolder inherits from its nearest parent',
      parents: [
        { uid: 'root', title: 'Root', url: '' },
        { uid: 'parent', title: 'Parent', url: '' },
      ],
      expected: 'parent',
    },
    {
      name: 'a subfolder whose parent is unreadable has no inheritance folder',
      parents: [{ uid: 'hidden', title: '', url: '' }],
      expected: undefined,
    },
  ])('$name', ({ parents, expected }) => {
    expect(inheritanceFolder(mockFolderDTO(1, { parents }))).toBe(expected);
  });
});

describe('folderInheritedLabel', () => {
  const label = folderInheritedLabel(
    mockFolderDTO(1, {
      parents: [
        { uid: 'hidden', title: '', url: '' },
        { uid: 'parent', title: 'Parent', url: '' },
      ],
    }),
    'Main Org.'
  );

  it.each([
    { name: 'the org', source: { tier: 'org' as const, name: 'namespace' }, expected: 'Main Org.' },
    { name: 'a readable parent', source: { tier: 'folder' as const, name: 'folder-parent' }, expected: 'Parent' },
    {
      name: 'a parent with an empty title',
      source: { tier: 'folder' as const, name: 'folder-hidden' },
      expected: 'a parent folder',
    },
    { name: 'a nameless folder source', source: { tier: 'folder' as const }, expected: 'a parent folder' },
    {
      name: 'a folder that is not a parent',
      source: { tier: 'folder' as const, name: 'folder-elsewhere' },
      expected: 'a parent folder',
    },
  ])('labels $name as $expected', ({ source, expected }) => {
    expect(label(source)).toBe(expected);
  });
});

describe('folderChain', () => {
  it('lists every parent from the top down', () => {
    const folder = mockFolderDTO(1, {
      title: 'Team',
      parents: [
        { uid: 'root', title: 'Root', url: '' },
        { uid: 'parent', title: 'Parent', url: '' },
      ],
    });

    expect(folderChain(folder, 'Main Org.')).toEqual(['Grafana default', 'Main Org.', 'Root', 'Parent', 'Team']);
  });

  it('collapses an unreadable parent, where the parents stop, into one entry', () => {
    // The API stops the parents at the first one the caller can't read.
    const folder = mockFolderDTO(1, {
      title: 'Team',
      parents: [
        { uid: 'hidden', title: '', url: '' },
        { uid: 'parent', title: 'Parent', url: '' },
      ],
    });

    expect(folderChain(folder, 'Main Org.')).toEqual(['Grafana default', 'Main Org.', '…', 'Parent', 'Team']);
  });

  it('collapses an unreadable parent and everything above it into one entry', () => {
    const folder = mockFolderDTO(1, {
      title: 'Team',
      parents: [
        { uid: 'root', title: 'Root', url: '' },
        { uid: 'hidden', title: '', url: '' },
        { uid: 'parent', title: 'Parent', url: '' },
      ],
    });

    expect(folderChain(folder, 'Main Org.')).toEqual(['Grafana default', 'Main Org.', '…', 'Parent', 'Team']);
  });
});
