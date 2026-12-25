import { createDataFrame, getLinksSupplier, urlUtil } from '@grafana/data';
import { getTemplateSrv, setTemplateSrv } from '@grafana/runtime';
import { AdHocFiltersVariable, VizPanel } from '@grafana/scenes';

import { initTemplateSrv } from '../../../../test/helpers/initTemplateSrv';

describe('ad hoc filter data links', () => {
  const previous = getTemplateSrv();

  beforeAll(() => setTemplateSrv(initTemplateSrv('adhoc-data-link', [])));
  afterAll(() => setTemplateSrv(previous));

  it.each(['literal%2Ctext', 'a+b,東京', ',one,,two,'])('round-trips %s as one filter value', (value) => {
    const url = '/d/test/details?var-Filters=country|=|${__value.raw:percentencode}';
    const query = getQuery(url, value);
    const variable = new AdHocFiltersVariable({ name: 'Filters' });
    variable.urlSync!.updateFromUrl(query);
    expect(variable.state.filters).toMatchObject([{ key: 'country', value }]);
  });

  it('preserves an encoded label delimiter next to a variable', () => {
    const query = getQuery('/d/test/details?var-Filters=city|=|${__value.raw}%2CNY', 'New,York');
    expect(query['var-Filters']).toBe('city|=|New__gfc__York,NY');
  });

  it('keeps commas inside scalar and list entries across dashboard URL sync', () => {
    const url =
      '/d/test/details?var-Filters=country|=|${__value.raw:percentencode}' +
      '&var-Filters=region|=__gfp__|${__value.raw}|es' +
      '&var-Filters=multi|=__gfp__|de|gb|fr|es&var-Filters=city|=|New__gfc__York,NY&var-other=${__value.raw:percentencode}';
    const query = getQuery(url, 'de,gb,fr,es');
    expect(query['var-other']).toBe('de,gb,fr,es');

    const variable = new AdHocFiltersVariable({ name: 'Filters' });
    variable.urlSync!.updateFromUrl(query);
    const serialized = urlUtil.toUrlParams(variable.urlSync!.getUrlState());
    const restored = new AdHocFiltersVariable({ name: 'Filters' });
    restored.urlSync!.updateFromUrl(urlUtil.parseKeyValue(serialized));

    expect(restored.state.filters).toMatchObject([
      { key: 'country', value: 'de,gb,fr,es' },
      { key: 'region', operator: '=|', values: ['de,gb,fr,es', 'es'] },
      { key: 'multi', operator: '=|', values: ['de', 'gb', 'fr', 'es'] },
      { key: 'city', value: 'New,York', valueLabels: ['NY'] },
    ]);
  });
});

function getQuery(url: string, value: string) {
  const frame = createDataFrame({
    fields: [{ name: 'country', values: [value], config: { links: [{ title: 'Details', url }] } }],
  });
  const panel = new VizPanel({});
  const [link] = getLinksSupplier(frame, frame.fields[0], {}, panel.interpolate)({ valueRowIndex: 0 });
  return urlUtil.parseKeyValue(link.href.split('?')[1]);
}
