import { testWithNotebooks } from 'test/helpers/testWithNotebooks';
import { testWithStarsUser } from 'test/helpers/testWithStarsUser';
import { act, getWrapper, renderHook, waitFor } from 'test/test-utils';

import { setBackendSrv } from '@grafana/runtime';
import { getKindSearchHandler } from '@grafana/test-utils/handlers';
import server, { setupMockServer } from '@grafana/test-utils/server';
import { setMockStarred, setMockStarredDashboards } from '@grafana/test-utils/unstable';
import { useDeleteNotebookMutation } from 'app/api/clients/dashboard/v2beta1';
import { backendSrv } from 'app/core/services/backend_srv';
import { useStarredSearch } from 'app/features/stars/hooks';

import { NotebookAnalytics } from '../analytics/main';
import { NOTEBOOK_DELETE_SOURCE, type NotebookDeleteSource } from '../analytics/types';

import { useDeleteNotebook } from './useDeleteNotebook';

// Only the write is stubbed.
jest.mock('app/api/clients/dashboard/v2beta1', () => ({
  useDeleteNotebookMutation: jest.fn(),
}));

jest.mock('../analytics/main', () => ({ NotebookAnalytics: { deleted: jest.fn() } }));

const mockUseDeleteNotebookMutation = jest.mocked(useDeleteNotebookMutation);
const NOTEBOOK_KIND = { group: 'dashboard.grafana.app', version: 'v2beta1', kind: 'Notebook', resource: 'notebooks' };

// The starred lists read the stars through the app's own backend service.
setBackendSrv(backendSrv);

/** The toasts dispatch for real, so the hook needs the store around it. */
function setupHook(source: NotebookDeleteSource) {
  const wrapper = getWrapper({ renderWithRouter: false });
  return renderHook(() => useDeleteNotebook(source), { wrapper });
}

/** Stands in for the delete mutation hook. The hook awaits its result through `.unwrap()`. */
function setupDelete(unwrap: () => Promise<unknown> = async () => ({})) {
  const trigger = jest.fn().mockReturnValue({ unwrap });
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- only the trigger and isLoading are used
  mockUseDeleteNotebookMutation.mockReturnValue([trigger, { isLoading: false }] as unknown as ReturnType<
    typeof useDeleteNotebookMutation
  >);

  return trigger;
}

describe('useDeleteNotebook', () => {
  beforeEach(() => jest.clearAllMocks());

  it('reports the delete with the surface it was confirmed from', async () => {
    setupDelete();
    const { result } = setupHook(NOTEBOOK_DELETE_SOURCE.NOTEBOOK_LIST);

    await expect(result.current.remove('nb1', 'Q2 latency regression')).resolves.toBe(true);

    expect(NotebookAnalytics.deleted).toHaveBeenCalledTimes(1);
    expect(NotebookAnalytics.deleted).toHaveBeenCalledWith('nb1', 'notebook_list');
  });

  it('reports the notebook surface when the delete came from the notebook itself', async () => {
    setupDelete();
    const { result } = setupHook(NOTEBOOK_DELETE_SOURCE.NOTEBOOK_TOOLBAR);

    await result.current.remove('nb1', 'Q2 latency regression');

    expect(NotebookAnalytics.deleted).toHaveBeenCalledWith('nb1', 'notebook_toolbar');
  });

  it('reports nothing when the delete fails', async () => {
    setupDelete(() => Promise.reject(new Error('apiserver said no')));
    const { result } = setupHook(NOTEBOOK_DELETE_SOURCE.NOTEBOOK_LIST);

    await expect(result.current.remove('nb1', 'Q2 latency regression')).resolves.toBe(false);

    expect(NotebookAnalytics.deleted).not.toHaveBeenCalled();
  });

  describe('of a starred notebook', () => {
    setupMockServer();
    testWithStarsUser();
    testWithNotebooks();

    it('takes the notebook off the starred lists', async () => {
      setMockStarredDashboards([]);
      setMockStarred(NOTEBOOK_KIND.group, NOTEBOOK_KIND.kind, ['nb1']);
      server.use(getKindSearchHandler(NOTEBOOK_KIND, [{ name: 'nb1', title: 'Q2 latency regression' }]));
      setupDelete();
      const { result } = renderHook(
        () => ({ ...useDeleteNotebook(NOTEBOOK_DELETE_SOURCE.NOTEBOOK_LIST), starred: useStarredSearch().rows }),
        { wrapper: getWrapper({ renderWithRouter: false }) }
      );
      await waitFor(() => expect(result.current.starred?.map((row) => row.name)).toEqual(['Q2 latency regression']));

      // The server no longer finds the notebook. Its star stays stored, so only a new search drops the row
      server.use(getKindSearchHandler(NOTEBOOK_KIND, []));
      await act(async () => {
        await result.current.remove('nb1', 'Q2 latency regression');
      });

      await waitFor(() => expect(result.current.starred).toEqual([]));
    });
  });
});
