import { getGrafanaContextMock } from 'test/mocks/getGrafanaContextMock';
import { getWrapper, render, screen } from 'test/test-utils';

import { SceneRefreshPicker, SceneTimePicker, SceneTimeRange } from '@grafana/scenes';
import { KioskMode } from 'app/types/dashboard';

import { NotebookCommentsProvider } from './NotebookCommentsProvider';
import { NotebookScene } from './NotebookScene';
import { NotebookLayoutManager } from './layout-notebook/NotebookLayoutManager';

jest.mock('../../comments/CommentsExtension', () => ({
  CommentsProvider: ({ children }: { children: React.ReactNode }) => (
    <div data-testid="comments-provider">{children}</div>
  ),
}));

function renderProvider(kioskMode?: KioskMode) {
  const scene = new NotebookScene({
    title: 'My notebook',
    uid: 'nb1',
    body: new NotebookLayoutManager({ cells: [] }),
    $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now' }),
    timePicker: new SceneTimePicker({}),
    refreshPicker: new SceneRefreshPicker({}),
  });
  const context = getGrafanaContextMock();
  context.chrome.update({ kioskMode });
  const wrapper = getWrapper({ renderWithRouter: true, grafanaContext: context });
  render(
    <NotebookCommentsProvider scene={scene}>
      <p>document</p>
    </NotebookCommentsProvider>,
    { wrapper }
  );
}

describe('NotebookCommentsProvider', () => {
  it('provides comments around the document by default', () => {
    renderProvider();

    expect(screen.getByTestId('comments-provider')).toBeInTheDocument();
    expect(screen.getByText('document')).toBeInTheDocument();
  });

  it('renders only the document, with no comments provider, in full kiosk mode', () => {
    renderProvider(KioskMode.Full);

    expect(screen.queryByTestId('comments-provider')).not.toBeInTheDocument();
    expect(screen.getByText('document')).toBeInTheDocument();
  });
});
