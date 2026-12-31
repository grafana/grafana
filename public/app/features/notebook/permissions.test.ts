import { folderAPIVersionResolver } from '@grafana/api-clients/rtkq/folder/v1beta1';
import { setBackendSrv } from '@grafana/runtime';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';

import {
  canAddPanelToNotebook,
  canCreateNotebooks,
  canDeleteNotebooks,
  canEditNotebooks,
  canReadNotebooks,
  loadNotebookCreatePermission,
  notebookCreatePermission,
} from './permissions';

/** Grants exactly these actions and nothing else. */
function grant(...actions: AccessControlAction[]) {
  jest.spyOn(contextSrv, 'hasPermission').mockImplementation((action) => actions.some((granted) => granted === action));
}

describe('notebook permissions', () => {
  beforeEach(() => {
    setBackendSrv(backendSrv);
    notebookCreatePermission.inGeneral = true;
  });

  afterEach(() => {
    notebookCreatePermission.inGeneral = false;
    folderAPIVersionResolver.reset();
    jest.restoreAllMocks();
  });

  // One action per verb, as the apiserver authorizes them. The fixed writer role bundles all four,
  // so these only come apart for a custom role — which is exactly where checking the wrong one
  // hides an affordance a user is entitled to, or offers one the backend will refuse.
  it.each([
    ['canReadNotebooks', canReadNotebooks, AccessControlAction.NotebooksRead],
    ['canEditNotebooks', canEditNotebooks, AccessControlAction.NotebooksWrite],
    ['canCreateNotebooks', canCreateNotebooks, AccessControlAction.NotebooksCreate],
    ['canDeleteNotebooks', canDeleteNotebooks, AccessControlAction.NotebooksDelete],
  ])('%s keys off its own action alone', (_name, can, action) => {
    grant(action);
    expect(can()).toBe(true);

    const others = [
      AccessControlAction.NotebooksRead,
      AccessControlAction.NotebooksWrite,
      AccessControlAction.NotebooksCreate,
      AccessControlAction.NotebooksDelete,
    ].filter((other) => other !== action);

    grant(...others);
    expect(can()).toBe(false);
  });

  it.each([
    ['has create in General', { 'notebooks:create': true }, true],
    ['has create only in a different folder', {}, false],
  ])('checks permission against General when the user %s', async (_name, accessControl, expected) => {
    grant(AccessControlAction.NotebooksCreate);
    folderAPIVersionResolver.set('v1');
    const get = jest.spyOn(backendSrv, 'get').mockResolvedValue({ accessControl });

    await loadNotebookCreatePermission();

    expect(get).toHaveBeenCalledWith(expect.stringMatching(/\/folders\/general\/access$/), undefined, undefined, {
      showErrorAlert: false,
    });
    expect(canCreateNotebooks()).toBe(expected);
  });

  it('hides creation when General folder access cannot be checked', async () => {
    grant(AccessControlAction.NotebooksCreate);
    folderAPIVersionResolver.set('v1');
    jest.spyOn(backendSrv, 'get').mockRejectedValue(new Error('Folder access unavailable'));

    await loadNotebookCreatePermission();

    expect(canCreateNotebooks()).toBe(false);
  });

  // The picker offers two routes — adding to an existing notebook needs write, creating one needs
  // create — so either is enough to open it, and the modal hides the tab the user cannot use.
  describe('canAddPanelToNotebook', () => {
    it.each([
      ['write only', [AccessControlAction.NotebooksWrite]],
      ['create only', [AccessControlAction.NotebooksCreate]],
      ['both', [AccessControlAction.NotebooksWrite, AccessControlAction.NotebooksCreate]],
    ])('opens the picker with %s', (_name, actions) => {
      grant(...actions);

      expect(canAddPanelToNotebook()).toBe(true);
    });

    it('stays shut for a reader who can do neither', () => {
      grant(AccessControlAction.NotebooksRead);

      expect(canAddPanelToNotebook()).toBe(false);
    });
  });
});
