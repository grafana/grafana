import userEvent from '@testing-library/user-event';
import { act, render, screen, waitFor } from 'test/test-utils';

import { getPanelPlugin } from '@grafana/data/test';
import { setPluginImportUtils } from '@grafana/runtime';
import { VizPanel } from '@grafana/scenes';

import { DashboardScene } from '../scene/DashboardScene';
import { VizPanelLinks, VizPanelLinksMenu } from '../scene/PanelLinks';
import { DefaultGridLayoutManager } from '../scene/layout-default/DefaultGridLayoutManager';
import { DashboardInteractions } from '../utils/interactions';

import {
  getPanelFrameOptions,
  PanelBackgroundSwitch,
  PanelDescriptionTextArea,
  PanelFrameTitleInput,
  ScenePanelLinksEditor,
} from './getPanelFrameOptions';

jest.mock('app/features/dashboard/components/GenAI/LazyGenAIButtons', () => ({
  LazyGenAIPanelTitleButton: ({ onGenerate }: { onGenerate: (title: string) => void }) => (
    <button onClick={() => onGenerate('Generated title')}>Generate title</button>
  ),
}));

setPluginImportUtils({
  importPanelPlugin: () => Promise.resolve(getPanelPlugin({})),
  getPanelPluginFromCache: () => undefined,
});

function setup({ description = 'Original description', subtitle }: { description?: string; subtitle?: string } = {}) {
  const links = new VizPanelLinks({
    rawLinks: [
      { title: 'Docs', url: '/docs' },
      { title: 'Runbook', url: '/runbook' },
    ],
    menu: new VizPanelLinksMenu({}),
  });
  const panel = new VizPanel({
    key: 'panel-2',
    title: 'Original title',
    description,
    subtitle,
    pluginId: 'timeseries',
    titleItems: [links],
  });
  const scene = new DashboardScene({ isEditing: true, body: DefaultGridLayoutManager.fromVizPanels([panel]) });
  return { panel, links, scene };
}

const fromEditPane = { source: 'edit_pane', panel_type: 'timeseries', panel_id: 2 };

describe('panel frame option tracking', () => {
  let panelSettingChanged: jest.SpyInstance;

  beforeEach(() => {
    panelSettingChanged = jest.spyOn(DashboardInteractions, 'panelSettingChanged').mockImplementation();
  });

  afterEach(() => {
    panelSettingChanged.mockRestore();
  });

  it('reports a title change once, when the input loses focus', async () => {
    const { panel } = setup();
    render(<PanelFrameTitleInput panel={panel} />);

    const input = screen.getByRole('textbox');
    await userEvent.clear(input);
    await userEvent.type(input, 'New title');
    expect(panelSettingChanged).not.toHaveBeenCalled();
    await userEvent.tab();

    expect(panelSettingChanged).toHaveBeenCalledTimes(1);
    expect(panelSettingChanged).toHaveBeenCalledWith({ item: 'change_panel_title', ...fromEditPane });
  });

  it('does not report a title that was focused and left unchanged', async () => {
    const { panel } = setup();
    render(<PanelFrameTitleInput panel={panel} />);

    await userEvent.click(screen.getByRole('textbox'));
    await userEvent.tab();

    expect(panel.state.title).toBe('Original title');
    expect(panelSettingChanged).not.toHaveBeenCalled();
  });

  it('reports a description change when the field loses focus', async () => {
    const { panel } = setup();
    render(<PanelDescriptionTextArea panel={panel} />);

    await userEvent.type(screen.getByRole('textbox'), ' more');
    await userEvent.tab();

    expect(panelSettingChanged).toHaveBeenCalledWith({ item: 'change_panel_description', ...fromEditPane });
  });

  it('does not report a description that was focused and left unchanged', async () => {
    const { panel } = setup();
    render(<PanelDescriptionTextArea panel={panel} />);

    await userEvent.click(screen.getByRole('textbox'));
    await userEvent.tab();

    expect(panel.state.description).toBe('Original description');
    expect(panelSettingChanged).not.toHaveBeenCalled();
  });

  it('leaves a missing description undefined when the field is focused and left empty', async () => {
    const panel = new VizPanel({ key: 'panel-2', title: 'Original title', pluginId: 'timeseries' });
    const scene = new DashboardScene({ isEditing: true, body: DefaultGridLayoutManager.fromVizPanels([panel]) });
    scene.activateSidebar();
    render(<PanelDescriptionTextArea panel={panel} />);

    await userEvent.click(screen.getByRole('textbox'));
    await userEvent.tab();

    expect(panel.state.description).toBeUndefined();
  });

  it('leaves a missing description undefined when text is typed and deleted before leaving the field', async () => {
    const panel = new VizPanel({ key: 'panel-2', title: 'Original title', pluginId: 'timeseries' });
    const scene = new DashboardScene({ isEditing: true, body: DefaultGridLayoutManager.fromVizPanels([panel]) });
    scene.activateSidebar();
    render(<PanelDescriptionTextArea panel={panel} />);

    await userEvent.type(screen.getByRole('textbox'), 'a{backspace}');
    await userEvent.tab();

    expect(panel.state.description).toBeUndefined();
    expect(scene.state.sidebar.state.undoStack).toHaveLength(0);
  });

  it('restores a missing description to undefined when the first description is undone', async () => {
    const panel = new VizPanel({ key: 'panel-2', title: 'Original title', pluginId: 'timeseries' });
    const scene = new DashboardScene({ isEditing: true, body: DefaultGridLayoutManager.fromVizPanels([panel]) });
    scene.activateSidebar();
    render(<PanelDescriptionTextArea panel={panel} />);

    await userEvent.type(screen.getByRole('textbox'), 'New description');
    await userEvent.tab();
    expect(panel.state.description).toBe('New description');

    act(() => scene.state.sidebar.undoAction());

    expect(panel.state.description).toBeUndefined();
  });

  it('restores the original text when clearing existing text is undone', async () => {
    const { panel, scene } = setup();
    scene.activateSidebar();
    render(<PanelDescriptionTextArea panel={panel} />);

    await userEvent.clear(screen.getByRole('textbox'));
    await userEvent.tab();
    act(() => scene.state.sidebar.undoAction());

    expect(panel.state.description).toBe('Original description');
  });

  it('saves an empty description when existing text is cleared', async () => {
    const { panel, scene } = setup();
    scene.activateSidebar();
    render(<PanelDescriptionTextArea panel={panel} />);

    await userEvent.clear(screen.getByRole('textbox'));
    await userEvent.tab();

    expect(panel.state.description).toBe('');
  });

  it('reports a title generated with AI as coming from genai', async () => {
    const { panel } = setup();
    const titleItem = getPanelFrameOptions(panel).items.find((item) => item.props.id === 'panel-frame-options-title');
    render(<>{titleItem?.props.addon}</>);

    await userEvent.click(screen.getByRole('button', { name: 'Generate title' }));

    expect(panelSettingChanged).toHaveBeenCalledWith({
      item: 'change_panel_title',
      ...fromEditPane,
      source: 'genai',
    });
  });

  it('reports switching the description to a subtitle', async () => {
    const { panel } = setup();
    render(<PanelDescriptionTextArea panel={panel} />);

    await userEvent.click(screen.getByRole('switch'));

    expect(panelSettingChanged).toHaveBeenCalledWith({ item: 'toggle_panel_subtitle', ...fromEditPane });
  });

  it('does not report the subtitle switch on a panel with no description to move', async () => {
    const { panel } = setup({ description: '' });
    render(<PanelDescriptionTextArea panel={panel} />);

    await userEvent.click(screen.getByRole('switch'));

    expect(screen.getByRole('switch')).toBeInTheDocument();
    expect(panelSettingChanged).not.toHaveBeenCalled();
  });

  // Saved v2 dashboards store a subtitle-only panel with an empty description.
  it('shows and keeps a subtitle when the description is an empty string', async () => {
    const { panel } = setup({ description: '', subtitle: 'Original subtitle' });
    render(<PanelDescriptionTextArea panel={panel} />);

    const textarea = screen.getByRole('textbox');
    expect(textarea).toHaveValue('Original subtitle');
    expect(screen.getByRole('switch')).toBeChecked();

    await userEvent.click(textarea);
    await userEvent.tab();

    expect(panel.state.subtitle).toBe('Original subtitle');
  });

  it('reports a transparent background change', async () => {
    const { panel } = setup();
    render(<PanelBackgroundSwitch panel={panel} />);

    await userEvent.click(screen.getByRole('switch'));

    expect(panelSettingChanged).toHaveBeenCalledWith({ item: 'change_panel_background', ...fromEditPane });
  });

  it('reports removing a panel link', async () => {
    const { panel, links } = setup();
    const { container } = render(<ScenePanelLinksEditor panel={panel} panelLinks={links} />);
    // The sortable list ignores clicks until its drag handles are registered.
    await waitFor(() => {
      expect(container.querySelectorAll('[data-rfd-drag-handle-draggable-id]')).toHaveLength(2);
    });

    await userEvent.click(screen.getAllByRole('button', { name: 'Remove' })[0]);

    expect(links.state.rawLinks).toEqual([{ title: 'Runbook', url: '/runbook' }]);
    expect(panelSettingChanged).toHaveBeenCalledWith({ item: 'remove_panel_link', ...fromEditPane });
  });
});
