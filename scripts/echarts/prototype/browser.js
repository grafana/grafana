import createVirtualEnvironment from '@locker/near-membrane-dom';

// Prototype only: production must use Grafana's policies and plugin-specific DOM distortions.
let source;
function loadSource() {
  return (source ??= fetch('/runtime.js').then((response) => {
    if (!response.ok) {
      throw new Error('Could not fetch ECharts runtime');
    }
    return response.text();
  }));
}
const runtimes = new Map();
function load(plugin, sandbox) {
  if (!runtimes.has(plugin)) {
    runtimes.set(
      plugin,
      loadSource().then((code) => {
        if (!sandbox) {
          return new Function(`${code}; return EChartsRuntime;`)();
        }
        let runtime;
        const environment = createVirtualEnvironment(window, {
          endowments: Object.getOwnPropertyDescriptors({
            acceptRuntime(value) {
              runtime = value;
            },
          }),
        });
        environment.evaluate(`${code}; acceptRuntime(EChartsRuntime);`);
        return runtime;
      })
    );
  }
  return runtimes.get(plugin);
}
function check(condition, message) {
  if (!condition) {
    throw new Error(message);
  }
}
window.runPrototype = async () => {
  const results = [];
  for (const sandbox of [false, true]) {
    const prefix = sandbox ? 'sandbox' : 'ordinary';
    const [a, b, again] = await Promise.all([
      load(`${prefix}-a`, sandbox),
      load(`${prefix}-b`, sandbox),
      load(`${prefix}-a`, sandbox),
    ]);
    check(a === again, 'Repeated/concurrent imports did not reuse plugin runtime');
    check(a.core.init !== b.core.init, 'Plugins share core implementation state');
    a.core.use([a.charts.PieChart, a.components.GridComponent, a.features.LabelLayout, a.renderers.CanvasRenderer]);
    b.core.use([b.charts.PieChart, b.renderers.CanvasRenderer]);
    const hosts = [document.createElement('div'), document.createElement('div')];
    hosts.forEach((host) => document.body.appendChild(host));
    const first = a.core.init(hosts[0], null, { width: 300, height: 200 });
    const second = b.core.init(hosts[1], null, { width: 300, height: 200 });
    let aUpdates = 0;
    let bUpdates = 0;
    a.core.registerUpdateLifecycle('afterupdate', () => {
      aUpdates++;
    });
    b.core.registerUpdateLifecycle('afterupdate', () => {
      bUpdates++;
    });
    let aCalls = 0;
    let bCalls = 0;
    a.core.registerPreprocessor(() => {
      aCalls++;
    });
    b.core.registerPreprocessor(() => {
      bCalls++;
    });
    try {
      first.setOption({ animation: false, series: [{ type: 'pie', data: [3, 5] }] });
      check(aCalls === 1 && bCalls === 0, 'A update reached B hook');
      second.setOption({ animation: false, series: [{ type: 'pie', data: [7, 9] }] });
      check(aCalls === 1 && bCalls === 1, 'B update reached A hook');
      check(aUpdates === 1 && bUpdates === 1, 'Lifecycle callbacks leaked');
      check(a.core.getInstanceByDom(hosts[1]) === undefined, 'A can retrieve B chart by DOM');
      check(b.core.getInstanceByDom(hosts[0]) === undefined, 'B can retrieve A chart by DOM');
      check(a.core.getInstanceById(second.id) !== second, 'A can retrieve B chart by ID');
      check(b.core.getInstanceById(first.id) !== first, 'B can retrieve A chart by ID');
      check(first.getZr() !== second.getZr(), 'Charts share zrender instance');
      for (const host of hosts) {
        const canvas = host.querySelector('canvas');
        check(canvas !== null, 'Missing canvas');
        const pixels = canvas.getContext('2d').getImageData(0, 0, canvas.width, canvas.height).data;
        check(
          pixels.some((value, index) => index % 4 === 3 && value > 0),
          'Canvas is blank'
        );
      }
      first.dispose();
      second.resize({ width: 400, height: 250 });
      second.setOption({ series: [{ data: [11, 13] }] });
      check(
        second.getWidth() === 400 && second.getOption().series[0].data[0] === 11,
        'Surviving chart stopped working'
      );
      check(aCalls === 1 && bCalls === 2, 'Hooks leaked after disposal');
      results.push({ environment: prefix, passed: true });
    } finally {
      if (!first.isDisposed()) {
        first.dispose();
      }
      second.dispose();
      hosts.forEach((host) => host.remove());
    }
  }
  return results;
};
