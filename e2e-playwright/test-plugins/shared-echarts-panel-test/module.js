define(['react', '@grafana/data', 'echarts/core', 'echarts/charts', 'echarts/renderers'], function (
  React,
  grafanaData,
  echarts,
  charts,
  renderers
) {
  echarts.use([charts.PieChart, renderers.CanvasRenderer]);

  function Panel({ width, height }) {
    const element = React.useRef(null);
    const chart = React.useRef(null);
    React.useEffect(() => {
      chart.current = echarts.init(element.current);
      chart.current.setOption({ animation: false, series: [{ type: 'pie', data: [{ value: 3 }, { value: 5 }] }] });
      return () => chart.current.dispose();
    }, []);
    React.useEffect(() => {
      chart.current.resize({ width, height });
    }, [width, height]);
    return React.createElement('div', {
      ref: element,
      style: { width, height },
      'data-testid': 'shared-echarts-chart',
    });
  }

  return { plugin: new grafanaData.PanelPlugin(Panel) };
});
