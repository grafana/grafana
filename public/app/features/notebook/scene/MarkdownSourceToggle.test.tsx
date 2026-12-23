import { createMemoryHistory } from 'history';
import { act, render, screen } from 'test/test-utils';

import { store } from '@grafana/data';
import { HistoryWrapper, locationService, setLocationService } from '@grafana/runtime';
import { SceneRefreshPicker, SceneTimePicker, SceneTimeRange } from '@grafana/scenes';
import { contextSrv } from 'app/core/services/context_srv';

import { NotebookAnalytics } from '../analytics/main';

import { MarkdownSourceToggle } from './MarkdownSourceToggle';
import { NotebookScene } from './NotebookScene';
import { NotebookLayoutManager } from './layout-notebook/NotebookLayoutManager';
import { MARKDOWN_SOURCE_MODE_STORAGE_KEY } from './layout-notebook/cells/markdownEditorMode';

function buildScene() {
  return new NotebookScene({
    uid: 'nb1',
    title: 'My notebook',
    body: new NotebookLayoutManager({ cells: [] }),
    $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now' }),
    timePicker: new SceneTimePicker({}),
    refreshPicker: new SceneRefreshPicker({}),
  });
}

describe('MarkdownSourceToggle', () => {
  const originalLocationService = locationService;

  beforeEach(() => {
    setLocationService(new HistoryWrapper(createMemoryHistory({ initialEntries: ['/notebooks/nb1'] })));
  });

  afterEach(() => {
    act(() => store.delete(MARKDOWN_SOURCE_MODE_STORAGE_KEY));
    setLocationService(originalLocationService);
    jest.restoreAllMocks();
  });

  function setup({ canEdit = true, editing = true }: { canEdit?: boolean; editing?: boolean } = {}) {
    jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(canEdit);
    const notebook = buildScene();
    if (editing) {
      notebook.setState({ isEditing: true });
    }
    return { notebook, ...render(<MarkdownSourceToggle notebook={notebook} />) };
  }

  const preview = () => screen.getByRole('radio', { name: 'Preview' });
  const source = () => screen.getByRole('radio', { name: 'Source' });

  it('is not offered while the notebook is being read', () => {
    setup({ editing: false });

    expect(screen.queryByRole('radiogroup', { name: 'Text editing mode' })).not.toBeInTheDocument();
  });

  it('is not offered to a user who cannot edit', () => {
    setup({ canEdit: false });

    expect(screen.queryByRole('radiogroup', { name: 'Text editing mode' })).not.toBeInTheDocument();
  });

  it('switches every Markdown cell to source and back, remembering the choice', async () => {
    const toggled = jest.spyOn(NotebookAnalytics, 'markdownSourceModeToggled').mockImplementation(() => {});
    const { user } = setup();

    expect(preview()).toBeChecked();

    await user.click(source());
    expect(source()).toBeChecked();
    expect(store.getBool(MARKDOWN_SOURCE_MODE_STORAGE_KEY, false)).toBe(true);
    expect(toggled).toHaveBeenLastCalledWith('nb1', true);

    await user.click(preview());
    expect(preview()).toBeChecked();
    expect(store.getBool(MARKDOWN_SOURCE_MODE_STORAGE_KEY, false)).toBe(false);
    expect(toggled).toHaveBeenLastCalledWith('nb1', false);
  });

  it('starts on Source when it was chosen before', () => {
    store.set(MARKDOWN_SOURCE_MODE_STORAGE_KEY, true);
    setup();

    expect(source()).toBeChecked();
  });
});
