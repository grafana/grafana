import { render, screen, waitFor } from 'test/test-utils';

import { dispatch } from 'app/store/store';

import { NotebookAnalytics } from '../analytics/main';
import { NotebookUnavailableError } from '../api/notebookResource';
import { defaultPanelKind, type PanelElement } from '../types';

import { addToExistingNotebook } from './addPanelToNotebook';
import { withCapturedTimeRange } from './capturedTimeRange';
import { quickAddPanelToNotebook } from './quickAddPanelToNotebook';
import { clearRecentNotebook, getRecentNotebook, setRecentNotebook } from './recentNotebook';

jest.mock('./addPanelToNotebook', () => ({
  ...jest.requireActual('./addPanelToNotebook'),
  addToExistingNotebook: jest.fn(),
}));
jest.mock('./recentNotebook', () => ({
  getRecentNotebook: jest.fn(),
  setRecentNotebook: jest.fn(),
  clearRecentNotebook: jest.fn(),
}));
jest.mock('../analytics/main', () => ({ NotebookAnalytics: { addToNotebookFailed: jest.fn() } }));
jest.mock('app/store/store', () => ({ ...jest.requireActual('app/store/store'), dispatch: jest.fn() }));

const addToExisting = jest.mocked(addToExistingNotebook);
const getRecent = jest.mocked(getRecentNotebook);
const openPicker = jest.fn();
const panel: PanelElement = defaultPanelKind();
const destination = { uid: 'nb1', title: 'Investigation', at: 100 };

describe('quickAddPanelToNotebook', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    getRecent.mockReturnValue(destination);
    addToExisting.mockResolvedValue({ uid: 'nb1', title: 'Renamed investigation' });
  });

  it('opens the picker without building a panel when the recent destination expired', async () => {
    getRecent.mockReturnValue(undefined);
    const buildPanel = jest.fn(async () => panel);

    await quickAddPanelToNotebook(buildPanel, 'explore', false, openPicker, 'left', destination);

    expect(openPicker).toHaveBeenCalledTimes(1);
    expect(buildPanel).not.toHaveBeenCalled();
    expect(addToExisting).not.toHaveBeenCalled();
  });

  it('adds directly and refreshes the destination after the write succeeds', async () => {
    const buildPanel = jest.fn(async () => panel);

    await quickAddPanelToNotebook(buildPanel, 'dashboard_panel', true, openPicker, 'panel-1', destination);

    expect(addToExisting).toHaveBeenCalledWith(
      'nb1',
      [{ kind: 'panel', panel, isLibraryPanel: true }],
      'dashboard_panel',
      'user',
      false,
      false,
      undefined,
      'recent_notebook'
    );
    expect(setRecentNotebook).toHaveBeenCalledWith('nb1', 'Renamed investigation');
    expect(openPicker).not.toHaveBeenCalled();
  });

  it.each(['explore', 'dashboard_panel'] as const)(
    'opens the picker when the shortcut names a different notebook from the current destination in %s',
    async (entryPoint) => {
      getRecent.mockReturnValue({ uid: 'nb2', title: 'Other investigation', at: 200 });
      const buildPanel = jest.fn(async () => panel);

      await quickAddPanelToNotebook(buildPanel, entryPoint, false, openPicker, 'panel', destination);

      expect(openPicker).toHaveBeenCalledTimes(1);
      expect(buildPanel).not.toHaveBeenCalled();
      expect(addToExisting).not.toHaveBeenCalled();
    }
  );

  it('writes to the chosen notebook without overwriting a newer shortcut while a panel builds', async () => {
    const buildPanel = async () => {
      getRecent.mockReturnValue({ uid: 'nb2', title: 'Other investigation', at: 200 });
      return panel;
    };

    await quickAddPanelToNotebook(buildPanel, 'dashboard_panel', false, openPicker, 'panel', destination);

    expect(addToExisting).toHaveBeenCalledTimes(1);
    expect(addToExisting).toHaveBeenCalledWith(
      'nb1',
      [{ kind: 'panel', panel, isLibraryPanel: false }],
      'dashboard_panel',
      'user',
      false,
      false,
      undefined,
      'recent_notebook'
    );
    expect(setRecentNotebook).not.toHaveBeenCalled();
  });

  it('preserves the captured window and reports a locked panel when quick adding', async () => {
    const lockedPanel = withCapturedTimeRange(panel, {
      from: '2026-10-20T09:00:00.000Z',
      to: '2026-10-20T10:00:00.000Z',
    });

    await quickAddPanelToNotebook(async () => lockedPanel, 'explore', false, openPicker, 'left', destination);

    expect(addToExisting).toHaveBeenCalledWith(
      'nb1',
      [{ kind: 'panel', panel: lockedPanel, isLibraryPanel: false }],
      'explore',
      'user',
      true,
      false,
      undefined,
      'recent_notebook'
    );
  });

  it.each(['explore', 'dashboard_panel'] as const)('opens the notebook in edit mode from %s', async (entryPoint) => {
    await quickAddPanelToNotebook(async () => panel, entryPoint, false, openPicker, 'panel', destination);

    const notification = jest.mocked(dispatch).mock.lastCall?.[0];
    expect(notification).toMatchObject({ payload: { title: 'Panel added to Renamed investigation' } });
    render(notification.payload.component);

    expect(screen.getByRole('link', { name: 'Open notebook' })).toHaveAttribute(
      'href',
      expect.stringContaining(`/notebooks/nb1?edit=true&source=${entryPoint}`)
    );
  });

  it('reports the captured lock state when a quick add fails', async () => {
    const lockedPanel = withCapturedTimeRange(panel, {
      from: '2026-10-20T09:00:00.000Z',
      to: '2026-10-20T10:00:00.000Z',
    });
    addToExisting.mockRejectedValueOnce(new NotebookUnavailableError('Forbidden'));

    await quickAddPanelToNotebook(async () => lockedPanel, 'explore', false, openPicker, 'left', destination);

    expect(NotebookAnalytics.addToNotebookFailed).toHaveBeenCalledWith(
      'nb1',
      'explore',
      'existing',
      'write_failed',
      true,
      false
    );
    expect(openPicker).toHaveBeenCalledTimes(1);
  });

  it('does not append the same panel twice when quick add is activated again before the write finishes', async () => {
    let finishWrite: (value: { uid: string; title: string }) => void = () => {};
    addToExisting.mockImplementation(
      () =>
        new Promise((resolve) => {
          finishWrite = resolve;
        })
    );

    const first = quickAddPanelToNotebook(
      async () => panel,
      'dashboard_panel',
      false,
      openPicker,
      'panel-1',
      destination
    );
    await Promise.resolve();
    const second = quickAddPanelToNotebook(
      async () => panel,
      'dashboard_panel',
      false,
      openPicker,
      'panel-1',
      destination
    );
    await second;
    finishWrite({ uid: 'nb1', title: 'Investigation' });
    await first;

    expect(addToExisting).toHaveBeenCalledTimes(1);
  });

  it('queues another panel for the same notebook until the first write finishes', async () => {
    const finishWrites: Array<(value: { uid: string; title: string }) => void> = [];
    addToExisting.mockImplementation(
      () =>
        new Promise((resolve) => {
          finishWrites.push(resolve);
        })
    );

    const first = quickAddPanelToNotebook(
      async () => panel,
      'dashboard_panel',
      false,
      openPicker,
      'panel-1',
      destination
    );
    const second = quickAddPanelToNotebook(
      async () => panel,
      'dashboard_panel',
      false,
      openPicker,
      'panel-2',
      destination
    );
    await waitFor(() => expect(addToExisting).toHaveBeenCalledTimes(1));

    finishWrites[0]({ uid: 'nb1', title: 'Investigation' });
    await first;
    await waitFor(() => expect(addToExisting).toHaveBeenCalledTimes(2));
    finishWrites[1]({ uid: 'nb1', title: 'Investigation' });
    await second;

    expect(setRecentNotebook).toHaveBeenCalledTimes(2);
  });

  it('continues queued adds after a write fails', async () => {
    addToExisting.mockRejectedValueOnce(new Error('Temporary failure'));

    const first = quickAddPanelToNotebook(
      async () => panel,
      'dashboard_panel',
      false,
      openPicker,
      'panel-1',
      destination
    );
    const second = quickAddPanelToNotebook(
      async () => panel,
      'dashboard_panel',
      false,
      openPicker,
      'panel-2',
      destination
    );
    await Promise.all([first, second]);

    expect(addToExisting).toHaveBeenCalledTimes(2);
    expect(setRecentNotebook).toHaveBeenCalledTimes(1);
  });

  it('forgets an unavailable destination and opens the picker', async () => {
    addToExisting.mockRejectedValue(new NotebookUnavailableError('Forbidden'));

    await quickAddPanelToNotebook(async () => panel, 'explore', false, openPicker, 'left', destination);

    expect(clearRecentNotebook).toHaveBeenCalledTimes(1);
    expect(openPicker).toHaveBeenCalledTimes(1);
    expect(setRecentNotebook).not.toHaveBeenCalled();
  });

  it('does not retry an unavailable destination for queued panels', async () => {
    addToExisting.mockRejectedValueOnce(new NotebookUnavailableError('Forbidden'));

    const first = quickAddPanelToNotebook(
      async () => panel,
      'dashboard_panel',
      false,
      openPicker,
      'panel-1',
      destination
    );
    const second = quickAddPanelToNotebook(
      async () => panel,
      'dashboard_panel',
      false,
      openPicker,
      'panel-2',
      destination
    );
    await Promise.all([first, second]);

    expect(addToExisting).toHaveBeenCalledTimes(1);
    expect(clearRecentNotebook).toHaveBeenCalledTimes(1);
    expect(openPicker).toHaveBeenCalledTimes(1);
    expect(setRecentNotebook).not.toHaveBeenCalled();
  });

  it('opens the picker only once when the notebook becomes unavailable while another panel is still building', async () => {
    addToExisting.mockRejectedValueOnce(new NotebookUnavailableError('Forbidden'));
    let finishBuild: (value: PanelElement) => void = () => {};
    const slowPanel = new Promise<PanelElement>((resolve) => {
      finishBuild = resolve;
    });

    const slowAdd = quickAddPanelToNotebook(
      () => slowPanel,
      'dashboard_panel',
      false,
      openPicker,
      'panel-1',
      destination
    );
    await quickAddPanelToNotebook(async () => panel, 'dashboard_panel', false, openPicker, 'panel-2', destination);
    expect(openPicker).toHaveBeenCalledTimes(1);

    finishBuild(panel);
    await slowAdd;

    expect(addToExisting).toHaveBeenCalledTimes(1);
    expect(openPicker).toHaveBeenCalledTimes(1);
    expect(setRecentNotebook).not.toHaveBeenCalled();
  });

  it('allows a fresh add after the user picks the notebook again while an old panel is still building', async () => {
    addToExisting.mockRejectedValueOnce(new NotebookUnavailableError('Forbidden'));
    let finishBuild: (value: PanelElement) => void = () => {};
    const slowPanel = new Promise<PanelElement>((resolve) => {
      finishBuild = resolve;
    });
    const slowAdd = quickAddPanelToNotebook(
      () => slowPanel,
      'dashboard_panel',
      false,
      openPicker,
      'panel-1',
      destination
    );
    await quickAddPanelToNotebook(async () => panel, 'dashboard_panel', false, openPicker, 'panel-2', destination);

    const pickedAgain = { ...destination, at: 200 };
    getRecent.mockReturnValue(pickedAgain);
    await quickAddPanelToNotebook(async () => panel, 'dashboard_panel', false, openPicker, 'panel-3', pickedAgain);
    expect(addToExisting).toHaveBeenCalledTimes(2);
    expect(setRecentNotebook).toHaveBeenCalledWith('nb1', 'Renamed investigation');

    finishBuild(panel);
    await slowAdd;
    expect(addToExisting).toHaveBeenCalledTimes(2);
  });

  it('does not forget a destination or reopen the picker on a transient write failure', async () => {
    addToExisting.mockRejectedValue(new Error('Temporary failure'));

    await quickAddPanelToNotebook(async () => panel, 'explore', false, openPicker, 'left', destination);

    expect(clearRecentNotebook).not.toHaveBeenCalled();
    expect(openPicker).not.toHaveBeenCalled();
    expect(setRecentNotebook).not.toHaveBeenCalled();
  });
});
