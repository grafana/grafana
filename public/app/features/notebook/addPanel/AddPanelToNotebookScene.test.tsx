import { render, screen } from 'test/test-utils';

import { getDefaultTimeRange, LoadingState, toDataFrame } from '@grafana/data';
import { FlagKeys } from '@grafana/runtime/internal';
import {
  SceneDataNode,
  SceneFlexItem,
  SceneFlexLayout,
  type SceneObject,
  SceneTimeRange,
  type SceneTimeRangeLike,
  VizPanel,
} from '@grafana/scenes';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { LibraryPanelBehavior } from 'app/features/dashboard-scene/scene/LibraryPanelBehavior';
import { PanelTimeRange } from 'app/features/dashboard-scene/scene/panel-timerange/PanelTimeRange';

import { AddPanelToNotebookScene } from './AddPanelToNotebookScene';
import { useNotebookPicker } from './useNotebookPicker';

jest.mock('./useNotebookPicker', () => ({
  ...jest.requireActual('./useNotebookPicker'),
  useNotebookPicker: jest.fn(),
}));

// The existing route's tag filter reads a facet off this module, which calls injectEndpoints on a client
// nothing here provides.
jest.mock('../list/notebookSearchApi', () => ({
  useLazyNotebookFieldFacetQuery: jest.fn(() => [jest.fn().mockResolvedValue({ data: { items: [], facets: {} } })]),
}));

function sceneForPanel(behaviors?: SceneObject[], timeRange?: SceneTimeRangeLike, panelTimeRange?: SceneTimeRangeLike) {
  const panel = new VizPanel({
    key: 'panel-1',
    title: 'CPU',
    pluginId: 'timeseries',
    $behaviors: behaviors,
    $timeRange: panelTimeRange,
  });

  let layout: SceneFlexLayout | undefined;
  if (timeRange) {
    // Inside a layout so the panel has to resolve the range through the graph, the way it does on a
    // dashboard, rather than carrying it itself.
    layout = new SceneFlexLayout({ $timeRange: timeRange, children: [new SceneFlexItem({ body: panel })] });
  }

  return Object.assign(new AddPanelToNotebookScene({ panelRef: panel.getRef() }), { layout });
}

function libraryPanelBehavior(isLoaded: boolean) {
  return new LibraryPanelBehavior({ uid: 'lp-1', name: 'shared-cpu', isLoaded });
}

/**
 * buildPanelElementFromDashboard inlines a loaded library panel. The element it returns then reads
 * as an ordinary panel, which reported every library panel as not one.
 *
 * So the flag is read from the panel the menu opened on.
 */
describe('AddPanelToNotebookScene.isLibraryPanel', () => {
  it.each([true, false])('is true for a library panel, whether or not its model has loaded: %p', (isLoaded) => {
    expect(sceneForPanel([libraryPanelBehavior(isLoaded)]).isLibraryPanel()).toBe(true);
  });

  it('is false for an ordinary dashboard panel', () => {
    expect(sceneForPanel().isLibraryPanel()).toBe(false);
  });
});

describe('AddPanelToNotebookScene.getCapturedTimeRange', () => {
  it('reports the dashboard window the panel is showing, with its time zone', () => {
    const scene = sceneForPanel(
      undefined,
      new SceneTimeRange({ from: '2026-10-05T08:00:00.000Z', to: '2026-10-05T09:30:00.000Z', timeZone: 'utc' })
    );

    expect(scene.getCapturedTimeRange()).toEqual({
      from: '2026-10-05T08:00:00.000Z',
      to: '2026-10-05T09:30:00.000Z',
      timeZone: 'utc',
    });
  });

  it('reports a relative window as the picker wrote it, so nothing is pinned by accident', () => {
    const scene = sceneForPanel(undefined, new SceneTimeRange({ from: 'now-6h', to: 'now', timeZone: 'browser' }));

    expect(scene.getCapturedTimeRange()).toEqual({ from: 'now-6h', to: 'now', timeZone: 'browser' });
  });

  it("carries the dashboard's fiscal year start month, which date math like now/fy resolves against", () => {
    const scene = sceneForPanel(
      undefined,
      new SceneTimeRange({ from: 'now/fy', to: 'now', timeZone: 'utc', fiscalYearStartMonth: 3 })
    );

    expect(scene.getCapturedTimeRange()).toEqual({
      from: 'now/fy',
      to: 'now',
      timeZone: 'utc',
      fiscalYearStartMonth: 3,
    });
  });

  it("follows a panel's relative time after it changes, not the override it had before", () => {
    const panelTimeRange = new PanelTimeRange({ timeFrom: '2h' });
    const scene = sceneForPanel(
      undefined,
      new SceneTimeRange({ from: 'now-6h', to: 'now', timeZone: 'utc' }),
      panelTimeRange
    );

    scene.layout!.state.$timeRange!.activate();
    panelTimeRange.activate();

    panelTimeRange.setState({ timeFrom: '1h' });

    expect(scene.getCapturedTimeRange()).toEqual({ from: 'now-1h', to: 'now', timeZone: 'utc' });
  });

  it("keeps the dashboard's fiscal year start month when the panel has its own time override", () => {
    const panelTimeRange = new PanelTimeRange({ timeFrom: '2h' });
    const scene = sceneForPanel(
      undefined,
      new SceneTimeRange({ from: 'now-6h', to: 'now', timeZone: 'utc', fiscalYearStartMonth: 3 }),
      panelTimeRange
    );

    scene.layout!.state.$timeRange!.activate();
    panelTimeRange.activate();

    expect(scene.getCapturedTimeRange()).toMatchObject({ from: 'now-2h', to: 'now', fiscalYearStartMonth: 3 });
  });
});

describe('AddPanelToNotebookScene.getBuildAnnotations', () => {
  function sceneShowingAnnotations() {
    const panel = new VizPanel({
      key: 'panel-1',
      $data: new SceneDataNode({
        data: {
          state: LoadingState.Done,
          series: [],
          timeRange: getDefaultTimeRange(),
          annotations: [toDataFrame([{ time: 1700000000000, text: 'deploy', source: { name: 'Deploys' } }])],
        },
      }),
    });
    return new AddPanelToNotebookScene({ panelRef: panel.getRef() });
  }

  afterEach(() => setTestFlags({}));

  it('offers the annotations the panel is showing when the flag is on', () => {
    setTestFlags({ [FlagKeys.DashboardNotebookAnnotations]: true });

    expect(
      sceneShowingAnnotations()
        .getBuildAnnotations()?.()
        .map((annotation) => annotation.spec.name)
    ).toEqual(['Deploys']);
  });

  it('offers none while the flag is off, so the modal shows no checkbox', () => {
    setTestFlags({ [FlagKeys.DashboardNotebookAnnotations]: false });

    expect(sceneShowingAnnotations().getBuildAnnotations()).toBeUndefined();
  });

  describe('in the modal', () => {
    beforeEach(() => {
      const picker: Partial<ReturnType<typeof useNotebookPicker>> = {
        rows: [],
        isFiltered: false,
        isTruncated: false,
        isLoading: false,
        isReloading: false,
        isLoadingMore: false,
        error: undefined,
        searchQuery: '',
        setSearchQuery: jest.fn(),
        createdByMe: false,
        setCreatedByMe: jest.fn(),
        canFilterByMe: true,
        tagFilter: [],
        setTagFilter: jest.fn(),
        sort: 'updated',
        setSort: jest.fn(),
      };
      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- the modal reads only these fields
      jest.mocked(useNotebookPicker).mockReturnValue(picker as ReturnType<typeof useNotebookPicker>);
    });

    function renderModal() {
      const scene = sceneShowingAnnotations();
      render(<scene.Component model={scene} />);
    }

    it('shows the annotations checkbox when the flag is on', async () => {
      setTestFlags({ [FlagKeys.DashboardNotebookAnnotations]: true });
      renderModal();

      expect(await screen.findByRole('checkbox', { name: /^Include annotations/ })).toBeChecked();
    });

    it('hides the annotations checkbox when the flag is off', async () => {
      setTestFlags({ [FlagKeys.DashboardNotebookAnnotations]: false });
      renderModal();

      expect(await screen.findByRole('checkbox', { name: /^Lock time range/ })).toBeInTheDocument();
      expect(screen.queryByRole('checkbox', { name: /^Include annotations/ })).not.toBeInTheDocument();
    });
  });
});
