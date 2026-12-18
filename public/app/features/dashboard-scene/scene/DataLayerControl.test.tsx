import { act, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { makeDataSourceSettings } from 'test/helpers/makeDataSourceSettings';
import {
  type DataSourceFallbackWatcher,
  seedDataSources,
  watchDataSourceFallbacks,
} from 'test/helpers/seedDataSources';
import { MockDataSourceApi } from 'test/mocks/datasource_srv';

import { SceneDataLayerBase, type SceneDataLayerProvider, type SceneDataLayerProviderState } from '@grafana/scenes';

import { DashboardAnnotationsDataLayer } from './DashboardAnnotationsDataLayer';
import { DataLayerControl } from './DataLayerControl';

beforeEach(() => {
  const settings = makeDataSourceSettings('default-ds', 'Default', 'default-ds-type', { isDefault: true });
  seedDataSources([{ settings, api: new MockDataSourceApi(settings) }], { legacySrv: 'mock' });
});

class TestDataLayer extends SceneDataLayerBase<SceneDataLayerProviderState> implements SceneDataLayerProvider {
  public onEnable(): void {}
  public onDisable(): void {}
  protected runLayer(): void {}
}

function buildAnnotationLayer() {
  return new DashboardAnnotationsDataLayer({
    key: 'annotation-layer-key',
    name: 'test-annotation',
    isEnabled: true,
    query: {
      name: 'test-query',
      enable: true,
      iconColor: 'red',
    },
  });
}

async function renderControl(layer: SceneDataLayerProvider, inMenu?: boolean) {
  let renderResult!: ReturnType<typeof render>;

  await act(async () => {
    renderResult = render(<DataLayerControl layer={layer} inMenu={inMenu} />);
  });

  return renderResult;
}

let dataSourceFallbacks: DataSourceFallbackWatcher;

beforeEach(() => {
  dataSourceFallbacks = watchDataSourceFallbacks();
});

afterEach(() => {
  dataSourceFallbacks.expectNoFallbacks(['instance', 'settings', 'list']);
});

describe('<DataLayerControl />', () => {
  it('should expose element key and annotation type on the default control', async () => {
    const { container } = await renderControl(buildAnnotationLayer());

    const wrapper = container.querySelector('[data-dashboard-element-key="annotation-layer-key"]');
    expect(wrapper).toBeInTheDocument();
    expect(wrapper).toHaveAttribute('data-dashboard-element-type', 'annotation');
  });

  it('should expose element key and annotation type on the in-menu control', async () => {
    const { container } = await renderControl(buildAnnotationLayer(), true);

    const wrapper = container.querySelector('[data-dashboard-element-key="annotation-layer-key"]');
    expect(wrapper).toBeInTheDocument();
    expect(wrapper).toHaveAttribute('data-dashboard-element-type', 'annotation');
  });

  it('should show no info icon when the annotation has no description', async () => {
    await renderControl(buildAnnotationLayer());

    expect(screen.getByText('test-annotation')).toBeInTheDocument();
    expect(screen.getByText('test-annotation').querySelector('svg')).toBeNull();
  });

  it("should prefer the layer's own description over the annotation query description", async () => {
    const layer = buildAnnotationLayer();
    layer.setState({ description: 'From the layer', query: { ...layer.state.query, description: 'From the query' } });

    await renderControl(layer);
    await userEvent.hover(screen.getByText('test-annotation').querySelector('svg')!);

    expect(await screen.findByText('From the layer')).toBeInTheDocument();
    expect(screen.queryByText('From the query')).not.toBeInTheDocument();
  });

  it.each([
    { name: 'default', inMenu: false },
    { name: 'in-menu', inMenu: true },
  ])('should show the annotation query description as a tooltip on the $name control', async ({ inMenu }) => {
    const layer = buildAnnotationLayer();
    layer.setState({ query: { ...layer.state.query, description: 'Production deploys' } });

    await renderControl(layer, inMenu);
    await userEvent.hover(screen.getByText('test-annotation').querySelector('svg')!);

    expect(await screen.findByText('Production deploys')).toBeInTheDocument();
  });

  it('should expose data-layer type for non-annotation layers', async () => {
    const layer = new TestDataLayer({ key: 'test-layer-key', name: 'test-layer', isEnabled: true });

    const { container } = await renderControl(layer);

    const wrapper = container.querySelector('[data-dashboard-element-key="test-layer-key"]');
    expect(wrapper).toBeInTheDocument();
    expect(wrapper).toHaveAttribute('data-dashboard-element-type', 'data-layer');
  });
});
