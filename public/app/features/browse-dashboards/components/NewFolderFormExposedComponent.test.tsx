import { screen, waitFor } from '@testing-library/react';
import { HttpResponse, delay, http } from 'msw';
import { render } from 'test/test-utils';

import { selectors } from '@grafana/e2e-selectors';
import { config } from '@grafana/runtime';
import { PROVISIONING_API_BASE } from '@grafana/test-utils/handlers';
import server from '@grafana/test-utils/server';
import { customCreateFolderHandler, folderHandlers, getFolderFixtures } from '@grafana/test-utils/unstable';
import { type Folder } from 'app/api/clients/folder/v1beta1';
import { type RepositoryView } from 'app/api/clients/provisioning/v0alpha1';
import { AppNotificationList } from 'app/core/components/AppNotifications/AppNotificationList';
import { contextSrv } from 'app/core/services/context_srv';
import { AnnoKeyFolder, AnnoKeyGrantPermissions, ManagerKind } from 'app/features/apiserver/types';
import { setupProvisioningMswServer } from 'app/features/provisioning/mocks/server';
import { AccessControlAction } from 'app/types/accessControl';

import { type NewFolderFormExposedComponentProps } from './NewFolderFormExposedComponent';
import { NewFolderFormExposedComponentLazy } from './NewFolderFormExposedComponentLazy';

setupProvisioningMswServer();

type CreateFolderRequest = Pick<Folder, 'metadata' | 'spec'>;

const [_, { folderA, folderB }] = getFolderFixtures();
const parentUid = folderA.item.uid;
const otherParentUid = folderB.item.uid;

const canCreate = { [AccessControlAction.FoldersCreate]: true };
const { form: formTestId, nameInput: nameInputTestId } = selectors.pages.BrowseDashboards.NewFolderForm;
const READ_ONLY_TOOLTIP =
  'This resource is read-only and provisioned through Git. To make any changes, update the connected repository. To modify the settings go to Administration > Provisioning > Repositories.';

const onDismiss = jest.fn();
const onCreated = jest.fn();

const ui = (props: Partial<NewFolderFormExposedComponentProps> = {}) => (
  <>
    <AppNotificationList />
    <NewFolderFormExposedComponentLazy onDismiss={onDismiss} onCreated={onCreated} {...props} />
  </>
);

/** Sets what the access endpoint grants for each folder. `slowFolder` answers after its folder has loaded. */
function setAccess(accessByFolder: Record<string, Record<string, boolean>>, slowFolder?: string) {
  server.use(
    http.get<{ folderUid: string }>(`${folderHandlers.FOLDER_BY_NAME}/access`, async ({ params }) => {
      if (params.folderUid === slowFolder) {
        await delay(50);
      }
      return HttpResponse.json({
        kind: 'FolderAccessInfo',
        apiVersion: 'folder.grafana.app/v1beta1',
        canAdmin: false,
        canDelete: false,
        canEdit: false,
        canSave: false,
        accessControl: accessByFolder[params.folderUid] ?? {},
      });
    })
  );
}

/** Answers creates with a known folder and records what was sent. */
function mockFolderCreate() {
  const requests: CreateFolderRequest[] = [];
  server.use(
    http.post<{ namespace: string }, CreateFolderRequest>(folderHandlers.FOLDERS, async ({ request }) => {
      const body = await request.json();
      requests.push(body);
      return HttpResponse.json(folderHandlers.buildFolderResource({ uid: 'new-folder-uid', title: body.spec.title }));
    })
  );
  return requests;
}

function repository(target: RepositoryView['target']): RepositoryView {
  return { name: `${target}-repo`, title: `${target} repo`, type: 'github', target, workflows: ['write'] };
}

function mockRepositories(items: RepositoryView[]) {
  server.use(http.get(`${PROVISIONING_API_BASE}/settings`, () => HttpResponse.json({ items })));
}

/** Makes every folder the lookup asks for one that a Git repository manages. */
function mockRepositoryManagedFolder(repoName: string) {
  server.use(
    http.get<{ folderUid: string }>(folderHandlers.FOLDER_BY_NAME, ({ params }) =>
      HttpResponse.json(
        folderHandlers.buildFolderResource({
          uid: params.folderUid,
          title: 'Managed folder',
          managedBy: ManagerKind.Repo,
          managerId: repoName,
        })
      )
    )
  );
}

async function typeName(user: ReturnType<typeof render>['user'], title: string) {
  await user.type(await screen.findByTestId(nameInputTestId), title);
}

async function createFolder(props: Partial<NewFolderFormExposedComponentProps>, title: string) {
  const { user } = render(ui(props));
  await typeName(user, title);
  await user.click(screen.getByRole('button', { name: 'Create' }));
}

describe('grafana/new-folder-form/v1', () => {
  const originalSharedWithMeFolderUID = config.sharedWithMeFolderUID;
  const originalProvisioning = config.provisioningEnabled;
  const originalPermissions = contextSrv.user.permissions;

  beforeEach(() => {
    onDismiss.mockClear();
    onCreated.mockClear();
  });

  afterEach(() => {
    config.sharedWithMeFolderUID = originalSharedWithMeFolderUID;
    config.provisioningEnabled = originalProvisioning;
    contextSrv.user.permissions = originalPermissions;
  });

  it.each([
    { where: 'no folder is named', uid: undefined },
    { where: 'the root uid general is named', uid: 'general' },
  ])('creates at the root when $where, tells the user, then reports it and closes', async ({ uid }) => {
    setAccess({ general: canCreate });
    const requests = mockFolderCreate();

    await createFolder({ parentFolderUid: uid }, 'Team Alpha');

    await waitFor(() => expect(onCreated).toHaveBeenCalledWith({ uid: 'new-folder-uid', title: 'Team Alpha' }));
    expect(await screen.findByText('Folder created')).toBeInTheDocument();
    expect(requests.map((r) => r.spec.title)).toEqual(['Team Alpha']);
    expect(requests[0].metadata.annotations).toEqual({ [AnnoKeyGrantPermissions]: 'default' });
    expect(onDismiss).toHaveBeenCalledTimes(1);
    expect(onCreated.mock.invocationCallOrder[0]).toBeLessThan(onDismiss.mock.invocationCallOrder[0]);
  });

  it('creates inside the named folder', async () => {
    setAccess({ [parentUid]: canCreate });
    const requests = mockFolderCreate();

    await createFolder({ parentFolderUid: parentUid }, 'Team Alpha');

    await waitFor(() => expect(onCreated).toHaveBeenCalledWith({ uid: 'new-folder-uid', title: 'Team Alpha' }));
    expect(requests[0].metadata.annotations?.[AnnoKeyFolder]).toBe(parentUid);
    expect(onDismiss).toHaveBeenCalledTimes(1);
  });

  it('dismisses on Cancel without creating anything', async () => {
    setAccess({ [parentUid]: canCreate });
    const requests = mockFolderCreate();
    const { user } = render(ui({ parentFolderUid: parentUid }));

    await user.click(await screen.findByRole('button', { name: 'Cancel' }));

    expect(onDismiss).toHaveBeenCalledTimes(1);
    expect(onCreated).not.toHaveBeenCalled();
    expect(requests).toEqual([]);
  });

  it('keeps the form open on Cancel when the host gives no onDismiss', async () => {
    setAccess({ [parentUid]: canCreate });
    const { user } = render(<NewFolderFormExposedComponentLazy parentFolderUid={parentUid} />);

    await user.click(await screen.findByRole('button', { name: 'Cancel' }));

    expect(screen.getByTestId(formTestId)).toBeInTheDocument();
  });

  it('tells the user it failed and does not report a folder, but still closes, as the New button does', async () => {
    setAccess({ [parentUid]: canCreate });
    server.use(customCreateFolderHandler(() => HttpResponse.json({ message: 'boom' }, { status: 500 })));

    await createFolder({ parentFolderUid: parentUid }, 'Team Alpha');

    expect(await screen.findByText('Failed to create folder')).toBeInTheDocument();
    await waitFor(() => expect(onDismiss).toHaveBeenCalledTimes(1));
    expect(onCreated).not.toHaveBeenCalled();
  });

  it('reports a parent that cannot be loaded and shows no form', async () => {
    render(ui({ parentFolderUid: 'does-not-exist' }));

    expect(await screen.findByText('Unable to load this folder.')).toBeInTheDocument();
    expect(screen.queryByTestId(formTestId)).not.toBeInTheDocument();
  });

  it.each([
    { where: 'a named folder', uid: parentUid, createsElsewhere: false },
    { where: 'the root', uid: undefined, createsElsewhere: false },
    // The user's flat permission list says yes, but the root's own access says no
    { where: 'the root, for a user who can create folders somewhere else', uid: 'general', createsElsewhere: true },
    { where: 'the shared with me folder', uid: 'sharedwithme', createsElsewhere: false },
  ])('explains and shows no form when the user cannot create folders in $where', async ({ uid, createsElsewhere }) => {
    config.sharedWithMeFolderUID = 'sharedwithme';
    contextSrv.user.permissions = createsElsewhere ? canCreate : {};
    setAccess({});

    render(ui({ parentFolderUid: uid }));

    expect(await screen.findByText('You do not have permission to create folders here.')).toBeInTheDocument();
    expect(screen.queryByTestId(formTestId)).not.toBeInTheDocument();
  });

  it('shows nothing of the first folder when the host names a different one', async () => {
    setAccess({ [parentUid]: canCreate, [otherParentUid]: canCreate }, otherParentUid);
    const requests = mockFolderCreate();
    const { user, rerender } = render(ui({ parentFolderUid: parentUid }));
    await typeName(user, 'Draft');

    rerender(ui({ parentFolderUid: otherParentUid }));

    expect(screen.getByTestId('Spinner')).toBeInTheDocument();
    expect(await screen.findByTestId(nameInputTestId)).toHaveValue('');
    await user.type(screen.getByTestId(nameInputTestId), 'Beta');
    await user.click(screen.getByRole('button', { name: 'Create' }));
    await waitFor(() => expect(onCreated).toHaveBeenCalled());
    expect(requests.map((r) => r.spec.title)).toEqual(['Beta']);
    expect(requests[0].metadata.annotations?.[AnnoKeyFolder]).toBe(otherParentUid);
  });

  describe('with Git Sync configured', () => {
    beforeEach(() => {
      config.provisioningEnabled = true;
      setAccess({ general: canCreate, [parentUid]: canCreate });
    });

    it('cannot create under a folder a repository manages, and offers no Git form', async () => {
      mockRepositories([repository('folder')]);
      mockRepositoryManagedFolder('folder-repo');
      const requests = mockFolderCreate();
      const { user } = render(ui({ parentFolderUid: parentUid }));
      await typeName(user, 'Team Alpha');
      const create = screen.getByRole('button', { name: 'Create' });

      // aria-disabled, not disabled, so the tooltip can show. Click and Enter still go through the form.
      expect(create).toHaveAttribute('aria-disabled', 'true');
      await user.hover(create);
      expect(await screen.findByRole('tooltip')).toHaveTextContent(READ_ONLY_TOOLTIP);
      await user.click(create);
      await user.type(screen.getByTestId(nameInputTestId), '{Enter}');
      await user.click(screen.getByRole('button', { name: 'Cancel' }));

      expect(onDismiss).toHaveBeenCalledTimes(1);
      expect(requests).toEqual([]);
      expect(onCreated).not.toHaveBeenCalled();
      expect(screen.queryByRole('textbox', { name: /comment/i })).not.toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Create in Git repository instead' })).not.toBeInTheDocument();
    });

    it('cannot create at the root under an instance-wide repository', async () => {
      mockRepositories([repository('instance')]);

      render(ui());

      const create = await screen.findByRole('button', { name: 'Create' });
      expect(create).toHaveAttribute('aria-disabled', 'true');
    });

    it('creates in the database at the root under a folderless repository, with no Git form or switch', async () => {
      mockRepositories([repository('folderless')]);
      const requests = mockFolderCreate();

      await createFolder({}, 'Team Alpha');

      await waitFor(() => expect(onCreated).toHaveBeenCalledWith({ uid: 'new-folder-uid', title: 'Team Alpha' }));
      expect(requests[0].metadata.annotations).toEqual({ [AnnoKeyGrantPermissions]: 'default' });
      expect(screen.queryByRole('textbox', { name: /comment/i })).not.toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Create in Git repository instead' })).not.toBeInTheDocument();
    });

    it('shows the lookup failure and still lets a folder outside any repository be created', async () => {
      server.use(http.get(`${PROVISIONING_API_BASE}/settings`, () => HttpResponse.json({}, { status: 500 })));

      render(ui({ parentFolderUid: parentUid }));

      expect(await screen.findByText('Error loading form')).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Create' })).not.toHaveAttribute('aria-disabled', 'true');
    });
  });
});
