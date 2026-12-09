import { initTemplateSrv } from 'test/helpers/initTemplateSrv';

import {
  applyFieldOverrides,
  createTheme,
  type DataFrame,
  FALLBACK_COLOR,
  type FieldConfig,
  FieldType,
  type InterpolateFunction,
  MappingType,
  standardEditorsRegistry,
  standardFieldConfigEditorRegistry,
  ThresholdsMode,
  toDataFrame,
} from '@grafana/data';
import { getAllOptionEditors, getAllStandardFieldConfigs } from 'app/core/components/OptionsUI/registry';

import { RenderMode, TextMode } from '../panelcfg.gen';

import { MAX_RENDERED_CHARS, MAX_RENDERED_ROWS } from './limits';
import {
  catchTemplateError,
  countRows,
  hasRenderableData,
  interpolateTemplate,
  renderContent,
  type RowWindow,
} from './renderContent';

// applyFieldOverrides copies panel defaults through this registry, which app.ts seeds.
standardEditorsRegistry.setInit(getAllOptionEditors);
standardFieldConfigEditorRegistry.setInit(getAllStandardFieldConfigs);

const hosts = toDataFrame({
  name: 'frameA',
  refId: 'A',
  fields: [
    { name: 'host', type: FieldType.string, values: ['web-1', 'web-2'] },
    { name: 'cpu', type: FieldType.number, values: [84, 12] },
  ],
});

const regions = toDataFrame({
  name: 'frameB',
  refId: 'B',
  fields: [{ name: 'host', type: FieldType.string, values: ['db-1'] }],
});

const services = toDataFrame({
  name: 'frameC',
  refId: 'C',
  fields: [
    { name: 'service', type: FieldType.string, values: ['checkout', 'payments', 'search'] },
    { name: 'state', type: FieldType.string, values: ['ok', 'degraded', 'unknown'] },
  ],
});

/** Rows numbered 0..n, so a rendered block names its own row index. */
function numberedFrame(rowCount: number) {
  return toDataFrame({
    fields: [{ name: 'n', type: FieldType.number, values: Array.from({ length: rowCount }, (_, i) => i) }],
  });
}

/** The real macro registry, so ${__data.*} resolution is not faked. */
function createReplaceVariables(): InterpolateFunction {
  const templateSrv = initTemplateSrv('hello', []);
  return (target, scopedVars, format) => templateSrv.replace(target, scopedVars, format);
}

function interpolate(
  content: string,
  series: DataFrame[] | undefined,
  renderMode: RenderMode | undefined,
  mode = TextMode.Markdown,
  rowWindow?: RowWindow
) {
  return interpolateTemplate({ content, series, renderMode, mode, rowWindow }, createReplaceVariables()).content;
}

/** One page of a per-row render, in markdown mode. */
function withWindow(content: string, series: DataFrame[], rowWindow: RowWindow) {
  return interpolate(content, series, RenderMode.PerRow, TextMode.Markdown, rowWindow).split('\n\n');
}

const theme = createTheme();
const green = theme.visualization.getColorByName('green');
const red = theme.visualization.getColorByName('red');
const blue = theme.visualization.getColorByName('blue');

/**
 * Without this the frame has no `field.display`, the macro falls back to a processor
 * that returns no color, and every `.color` assertion silently passes on ''.
 */
function withFieldConfig(series: DataFrame[], defaults: FieldConfig): DataFrame[] {
  return applyFieldOverrides({
    data: series,
    fieldConfig: { defaults, overrides: [] },
    replaceVariables: (value) => value,
    theme,
    timeZone: 'utc',
  });
}

const absoluteThresholds = {
  mode: ThresholdsMode.Absolute,
  steps: [
    { value: -Infinity, color: 'green' },
    { value: 80, color: 'red' },
  ],
};

function withThresholds(series: DataFrame[]): DataFrame[] {
  return withFieldConfig(series, { thresholds: absoluteThresholds });
}

/** `unknown` matches nothing, so it exercises the unmapped fallback. */
function withMappings(series: DataFrame[]): DataFrame[] {
  return withFieldConfig(series, {
    mappings: [
      {
        type: MappingType.ValueToText,
        options: {
          ok: { text: 'Healthy', color: 'green' },
          degraded: { text: 'Degraded', color: 'red' },
        },
      },
    ],
  });
}

describe('hasRenderableData', () => {
  it.each([
    ['undefined', undefined],
    ['no frames', []],
    ['a frame with no fields', [{ fields: [], length: 0 }]],
    ['a frame with fields but no rows', [toDataFrame({ fields: [{ name: 'host', values: [] }] })]],
  ])('returns false for %s', (_name, series) => {
    expect(hasRenderableData(series)).toBe(false);
  });

  it('returns true when any frame has rows', () => {
    expect(hasRenderableData([{ fields: [], length: 0 }, hosts])).toBe(true);
  });
});

describe('interpolateTemplate', () => {
  describe('all rows', () => {
    it.each([
      ['Once', RenderMode.Once],
      ['an undefined render mode', undefined],
    ])('renders the content once for %s', (_name, renderMode) => {
      expect(interpolate('CPU is ${__data.fields.cpu}%', [hosts], renderMode)).toBe('CPU is ${__data.fields.cpu}%');
    });
  });

  describe('every row', () => {
    it('repeats the content once per row, resolving fields for that row', () => {
      expect(interpolate('- ${__data.fields.host}: ${__data.fields.cpu}%', [hosts], RenderMode.PerRow)).toBe(
        '- web-1: 84%\n\n- web-2: 12%'
      );
    });

    it('iterates every frame in series order', () => {
      expect(interpolate('${__data.fields.host}', [hosts, regions], RenderMode.PerRow)).toBe('web-1\n\nweb-2\n\ndb-1');
    });

    it('resolves ${__series.name} so rows can name their frame', () => {
      expect(interpolate('${__series.name} ${__data.fields.host}', [hosts, regions], RenderMode.PerRow)).toBe(
        'frameA web-1\n\nframeA web-2\n\nframeB db-1'
      );
    });

    it('leaves references to unknown fields empty', () => {
      expect(interpolate('[${__data.fields.nope}]', [regions], RenderMode.PerRow)).toBe('[]');
    });

    it.each([
      ['HTML', TextMode.HTML],
      ['code', TextMode.Code],
    ])('joins rows with a single newline in %s mode', (_name, mode) => {
      expect(interpolate('${__data.fields.host}', [hosts], RenderMode.PerRow, mode)).toBe('web-1\nweb-2');
    });

    it.each([
      ['there is no data', undefined],
      ['every frame is empty', [{ fields: [], length: 0 }]],
    ])('falls back to a single render when %s', (_name, series) => {
      expect(interpolate('CPU is ${__data.fields.cpu}%', series, RenderMode.PerRow)).toBe(
        'CPU is ${__data.fields.cpu}%'
      );
    });

    it('colors each row from its own value', () => {
      const colored = '<span style="color:${__data.fields.cpu.color}">${__data.fields.cpu}</span>';

      expect(interpolate(colored, withThresholds([hosts]), RenderMode.PerRow)).toBe(
        `<span style="color:${red}">84</span>\n\n<span style="color:${green}">12</span>`
      );
    });

    it('renders the mapped text in place of the raw value', () => {
      expect(
        interpolate('${__data.fields.service}: ${__data.fields.state}', withMappings([services]), RenderMode.PerRow)
      ).toBe('checkout: Healthy\n\npayments: Degraded\n\nsearch: unknown');
    });

    it('colors each row from its mapping', () => {
      const colored = '<span style="color:${__data.fields.state.color}">${__data.fields.state}</span>';

      expect(interpolate(colored, withMappings([services]), RenderMode.PerRow)).toBe(
        [
          `<span style="color:${green}">Healthy</span>`,
          `<span style="color:${red}">Degraded</span>`,
          // Nothing matched, so the color comes from the field's scale instead of the mapping.
          `<span style="color:${FALLBACK_COLOR}">unknown</span>`,
        ].join('\n\n')
      );
    });

    it('prefers a mapping over the threshold for the rows it matches', () => {
      const withBoth = withFieldConfig([hosts], {
        thresholds: absoluteThresholds,
        mappings: [{ type: MappingType.RangeToText, options: { from: 80, to: 100, result: { color: 'blue' } } }],
      });
      const colored = '<span style="color:${__data.fields.cpu.color}">${__data.fields.cpu}</span>';

      // 84 is in the mapped range, so blue wins over the red threshold; 12 keeps the green one.
      expect(interpolate(colored, withBoth, RenderMode.PerRow)).toBe(
        `<span style="color:${blue}">84</span>\n\n<span style="color:${green}">12</span>`
      );
    });

    it('renders every row of a frame smaller than the hard ceiling', () => {
      expect(interpolate('${__data.fields.n}', [numberedFrame(3)], RenderMode.PerRow)).toBe('0\n\n1\n\n2');
    });

    it('renders every row up to the hard ceiling', () => {
      const series = [numberedFrame(MAX_RENDERED_ROWS + 10)];
      const blocks = interpolate('${__data.fields.n}', series, RenderMode.PerRow).split('\n\n');

      expect(blocks).toHaveLength(MAX_RENDERED_ROWS);
      expect(blocks[MAX_RENDERED_ROWS - 1]).toBe(String(MAX_RENDERED_ROWS - 1));
    });

    it('renders only the rows the page covers', () => {
      expect(withWindow('${__data.fields.n}', [numberedFrame(50)], { start: 20, count: 5 })).toEqual([
        '20',
        '21',
        '22',
        '23',
        '24',
      ]);
    });

    it('counts the page across frames, so a page can start inside a later one', () => {
      const series = [numberedFrame(3), numberedFrame(3)];

      expect(withWindow('${__data.fields.n}', series, { start: 2, count: 3 })).toEqual(['2', '0', '1']);
    });

    it('ends the last page at the final row instead of padding it out', () => {
      expect(withWindow('${__data.fields.n}', [numberedFrame(12)], { start: 10, count: 5 })).toEqual(['10', '11']);
    });

    it('reaches rows past the hard ceiling, which no single pass renders', () => {
      const series = [numberedFrame(MAX_RENDERED_ROWS + 10)];

      expect(withWindow('${__data.fields.n}', series, { start: MAX_RENDERED_ROWS, count: 5 })).toEqual([
        '1000',
        '1001',
        '1002',
        '1003',
        '1004',
      ]);
    });

    it('holds a page over the hard ceiling to the rows one pass can render', () => {
      const series = [numberedFrame(MAX_RENDERED_ROWS + 500)];
      const blocks = withWindow('${__data.fields.n}', series, { start: 0, count: MAX_RENDERED_ROWS + 500 });

      expect(blocks).toHaveLength(MAX_RENDERED_ROWS);
    });

    it('stops at the size backstop before reaching the hard ceiling', () => {
      const rendered = interpolate('x'.repeat(1000), [numberedFrame(MAX_RENDERED_ROWS)], RenderMode.PerRow);

      expect(rendered.length).toBeLessThanOrEqual(MAX_RENDERED_CHARS);
      expect(rendered.split('\n\n').length).toBeLessThan(MAX_RENDERED_ROWS);
    });

    it('truncates a single row that passes the size backstop on its own', () => {
      const wide = toDataFrame({
        fields: [{ name: 'n', type: FieldType.string, values: ['x'.repeat(MAX_RENDERED_CHARS * 2)] }],
      });

      expect(interpolate('${__data.fields.n}', [wide], RenderMode.PerRow).length).toBeLessThanOrEqual(
        MAX_RENDERED_CHARS
      );
    });
  });

  describe('field, value and series macros', () => {
    const cpu = toDataFrame({
      name: 'cpu',
      fields: [
        { name: 'time', type: FieldType.time, values: [1, 2] },
        { name: 'value', type: FieldType.number, values: [84, 12], labels: { cluster: 'us' } },
      ],
    });

    describe('rendering once', () => {
      it.each([
        ['${__field.name}', 'value'],
        ['${__field.labels.cluster}', 'us'],
        ['${__series.name}', 'cpu'],
      ])('resolves %s against the value field', (content, expected) => {
        expect(interpolate(content, [cpu], RenderMode.Once)).toBe(expected);
      });

      it.each([
        ['${__value.text}', '12'],
        ['${__value.numeric}', '12'],
      ])('resolves %s from the reduced value, since there is no row', (content, expected) => {
        expect(interpolate(content, [cpu], RenderMode.Once)).toBe(expected);
      });

      it('formats the reduced value with the display processor that field overrides attach', () => {
        const formatted = toDataFrame({ fields: [{ name: 'value', type: FieldType.number, values: [0.4213] }] });
        formatted.fields[0].display = (value) => ({ text: `${Number(value).toFixed(1)}%`, numeric: Number(value) });

        expect(interpolate('${__value.text}', [formatted], RenderMode.Once)).toBe('0.4%');
      });

      it('reduces an all-null field to an empty value rather than NaN', () => {
        const missing = toDataFrame({
          fields: [{ name: 'value', type: FieldType.number, values: [null, null] }],
        });

        expect(interpolate('[${__value.text}]', [missing], RenderMode.Once)).toBe('[]');
      });

      it('leaves the reference alone when the frame has no field to read', () => {
        expect(interpolate('${__field.name}', [{ fields: [], length: 0 }], RenderMode.Once)).toBe('${__field.name}');
      });

      it('reads the frame handlebars binds to, so the two syntaxes agree', () => {
        const empty = toDataFrame({ name: 'empty', fields: [{ name: 'value', type: FieldType.number, values: [] }] });

        expect(interpolate('{{data.length}} ${__series.name}', [empty, cpu], RenderMode.Once)).toBe('2 cpu');
      });
    });

    describe('rendering every row', () => {
      it('resolves the value field rather than the time field it precedes', () => {
        expect(interpolate('${__field.name}=${__value.text}', [cpu], RenderMode.PerRow)).toBe('value=84\n\nvalue=12');
      });

      it('resolves labels on every row', () => {
        expect(interpolate('${__field.labels.cluster}', [cpu], RenderMode.PerRow)).toBe('us\n\nus');
      });
    });
  });

  describe('reducer macros', () => {
    // Each field's last non-null value sits on a different row.
    const usage = withFieldConfig(
      [
        toDataFrame({
          name: 'usage',
          fields: [
            { name: 'Time', type: FieldType.time, values: [1000, 2000, 3000] },
            { name: 'CPU', type: FieldType.number, values: [40, 75, null], config: { unit: 'percent', decimals: 1 } },
            { name: 'Memory usage', type: FieldType.number, values: [100, null, 120], config: { unit: 'bytes' } },
          ],
        }),
      ],
      {}
    );

    it('reduces each field independently, without a shared row', () => {
      expect(
        interpolate(
          '${__data.fields.CPU:reduce:lastNotNull} ${__data.fields["Memory usage"]:reduce:lastNotNull}',
          usage,
          RenderMode.Once
        )
      ).toBe('75.0% 120 B');
    });

    it.each([
      ['mean', '${__data.fields.CPU:reduce:mean}', '57.5%'],
      ['max', '${__data.fields.CPU:reduce:max}', '75.0%'],
      ['sum', '${__data.fields[2]:reduce:sum}', '220 B'],
      ['numeric', '${__data.fields.CPU.numeric:reduce:mean}', '57.5'],
      ['an alias', '${__data.fields.CPU:reduce:current}', '75.0%'],
    ])('resolves %s with the field display config', (_name, content, expected) => {
      expect(interpolate(content, usage, RenderMode.Once)).toBe(expected);
    });

    it('drops the unit for a reducer whose result is not in it', () => {
      expect(interpolate('${__data.fields["Memory usage"]:reduce:count}', usage, RenderMode.Once)).toBe('2');
    });

    it('renders the configured no value text for an all-null field', () => {
      const missing = withFieldConfig(
        [toDataFrame({ fields: [{ name: 'value', type: FieldType.number, values: [null, null] }] })],
        { noValue: 'n/a' }
      );

      expect(interpolate('${__data.fields.value:reduce:lastNotNull}', missing, RenderMode.Once)).toBe('n/a');
    });

    it('leaves an unknown field empty, as row macros do', () => {
      expect(interpolate('[${__data.fields.nope:reduce:mean}]', usage, RenderMode.Once)).toBe('[]');
    });

    it.each([
      ['an unknown reducer', '${__data.fields.CPU:reduce:nope}'],
      ['a reducer that returns every value', '${__data.fields.CPU:reduce:allValues}'],
    ])('leaves %s literal, in both render modes', (_name, content) => {
      expect(interpolate(content, usage, RenderMode.Once)).toBe(content);
      expect(interpolate(content, usage, RenderMode.PerRow)).toBe([content, content, content].join('\n\n'));
    });

    it('resolves the same value on every row, leaving row macros alone', () => {
      expect(interpolate('${__data.fields.CPU}/${__data.fields.CPU:reduce:max}', usage, RenderMode.PerRow)).toBe(
        '40.0%/75.0%\n\n75.0%/75.0%\n\n/75.0%'
      );
    });

    it('resolves inside handlebars output', () => {
      expect(interpolate('{{#if data.length}}${__data.fields.CPU:reduce:max}{{/if}}', usage, RenderMode.Once)).toBe(
        '75.0%'
      );
    });

    describe('with a string field', () => {
      function interpolateHtml(content: string, value: string) {
        const frame = toDataFrame({
          name: 'labels',
          fields: [{ name: 'host', type: FieldType.string, values: [value] }],
        });

        return interpolateTemplate(
          { content, series: [frame], renderMode: RenderMode.Once, mode: TextMode.HTML, format: 'html' },
          createReplaceVariables()
        ).content;
      }

      it('escapes the result with the panel format', () => {
        expect(interpolateHtml('${__data.fields.host:reduce:lastNotNull}', '<b>web</b>')).toBe(
          '&lt;b&gt;web&lt;/b&gt;'
        );
      });

      it('applies a format written after the reducer', () => {
        expect(interpolateHtml('${__data.fields.host:reduce:lastNotNull:percentencode}', 'web 1')).toBe('web%201');
      });

      it('does not interpolate a variable reference in the data', () => {
        expect(interpolateHtml('${__data.fields.host:reduce:lastNotNull}', '${__series.name}')).toBe(
          '${__series.name}'
        );
      });
    });
  });

  describe('handlebars', () => {
    it('renders the whole result set for Once', () => {
      expect(interpolate('{{#each data}}- {{host}}\n{{/each}}', [hosts], RenderMode.Once)).toBe('- web-1\n- web-2\n');
    });

    it('renders every row of a Once template, which pages nothing to page through', () => {
      const series = [numberedFrame(150)];
      const rendered = interpolate('{{#each data}}{{n}},{{/each}}', series, RenderMode.Once, TextMode.Markdown, {
        start: 0,
        count: 5,
      });

      expect(rendered.split(',').filter(Boolean)).toHaveLength(150);
    });

    it('caps the rows a Once template can iterate, so a huge frame cannot lock up the browser', () => {
      const series = [numberedFrame(MAX_RENDERED_ROWS + 10)];
      const rendered = interpolate('{{#each data}}{{n}},{{/each}}', series, RenderMode.Once);

      expect(rendered.split(',').filter(Boolean)).toHaveLength(MAX_RENDERED_ROWS);
    });

    it('truncates a Once template that passes the size backstop', () => {
      const row = 'x'.repeat(1000);
      const wide = toDataFrame({
        fields: [{ name: 'n', type: FieldType.string, values: Array.from({ length: 400 }, () => row) }],
      });

      const rendered = interpolate('{{#each data}}{{n}}\n{{/each}}', [wide], RenderMode.Once);

      expect(rendered.length).toBeLessThanOrEqual(MAX_RENDERED_CHARS);
      // Every line is whole, so the cut landed on a line break rather than mid-row.
      expect(rendered.split('\n').every((line) => line === row)).toBe(true);
    });

    it('cuts at the limit when the nearest line break is far behind it', () => {
      const wide = toDataFrame({
        fields: [{ name: 'n', type: FieldType.string, values: ['x'.repeat(MAX_RENDERED_CHARS * 2)] }],
      });

      // The only line break sits at the top, so cutting on it would drop everything below.
      const rendered = interpolate('# Heading\n{{#each data}}{{n}}{{/each}}', [wide], RenderMode.Once);

      expect(rendered).toHaveLength(MAX_RENDERED_CHARS);
    });

    it('reports a cut render as truncated, and one that fit as not', () => {
      const wide = toDataFrame({
        fields: [{ name: 'n', type: FieldType.string, values: ['x'.repeat(MAX_RENDERED_CHARS * 2)] }],
      });
      const template = {
        content: '{{#each data}}{{n}}{{/each}}',
        mode: TextMode.Markdown,
        renderMode: RenderMode.Once,
      };

      expect(interpolateTemplate({ ...template, series: [wide] }, createReplaceVariables()).truncated).toBe(true);
      expect(interpolateTemplate({ ...template, series: [hosts] }, createReplaceVariables()).truncated).toBe(false);
    });

    describe('the row ceiling', () => {
      const tall = (rows: number) =>
        toDataFrame({
          fields: [{ name: 'n', type: FieldType.number, values: Array.from({ length: rows }, (_, i) => i) }],
        });

      function interpolateRows(series: DataFrame[], renderMode: RenderMode, rowWindow?: RowWindow) {
        return interpolateTemplate(
          { content: '{{data.length}}', mode: TextMode.Markdown, renderMode, series, rowWindow },
          createReplaceVariables()
        );
      }

      // The output is short enough to fit, so only the row count reveals the loss - and it
      // reports the ceiling rather than the real total.
      it('reports a Once render over the ceiling as truncated', () => {
        const result = interpolateRows([tall(MAX_RENDERED_ROWS + 1)], RenderMode.Once);

        expect(result.content).toBe(String(MAX_RENDERED_ROWS));
        expect(result.truncated).toBe(true);
      });

      it('leaves a Once render at the ceiling untruncated', () => {
        expect(interpolateRows([tall(MAX_RENDERED_ROWS)], RenderMode.Once).truncated).toBe(false);
      });

      it('counts rows across frames, where no single frame passes the ceiling', () => {
        const half = MAX_RENDERED_ROWS / 2;

        expect(interpolateRows([tall(half), tall(half + 1)], RenderMode.Once).truncated).toBe(true);
      });

      // The ceiling trims `data`, so a template that never reaches for a row has lost nothing.
      // The default panel content is one of these, and reports on every sizeable query.
      it.each([
        { desc: 'the panel content ignores its data', content: '# Just a title' },
        { desc: 'only frame names are read', content: '{{#each frames}}{{name}},{{/each}}' },
        { desc: 'only the frame count is read', content: '{{frames.length}}' },
      ])('stays quiet in Once when $desc', ({ content }) => {
        const result = interpolateTemplate(
          { content, mode: TextMode.Markdown, renderMode: RenderMode.Once, series: [tall(MAX_RENDERED_ROWS + 1)] },
          createReplaceVariables()
        );

        expect(result.truncated).toBe(false);
      });

      it.each([
        { desc: 'the row count', content: '{{data.length}}' },
        { desc: 'a loop over the rows', content: '{{#each data}}{{n}}{{/each}}' },
        { desc: 'rows reached through a frame', content: '{{#each frames}}{{#each data}}{{n}}{{/each}}{{/each}}' },
      ])('reports in Once when the template reads $desc', ({ content }) => {
        const result = interpolateTemplate(
          { content, mode: TextMode.Markdown, renderMode: RenderMode.Once, series: [tall(MAX_RENDERED_ROWS + 1)] },
          createReplaceVariables()
        );

        expect(result.truncated).toBe(true);
      });

      // Each row is its own block, so a row the ceiling drops is a block the reader never sees,
      // whether or not the template reads anything out of it.
      it('reports an unpaginated PerRow render that ignores its data', () => {
        const result = interpolateTemplate(
          {
            content: 'hello',
            mode: TextMode.Markdown,
            renderMode: RenderMode.PerRow,
            series: [tall(MAX_RENDERED_ROWS + 1)],
          },
          createReplaceVariables()
        );

        expect(result.truncated).toBe(true);
      });

      it('reports an unpaginated PerRow render over the ceiling as truncated', () => {
        expect(interpolateRows([tall(MAX_RENDERED_ROWS + 1)], RenderMode.PerRow).truncated).toBe(true);
      });

      // Pagination renders the rest on another page, so the reader is not missing them.
      it('leaves a paginated PerRow page untruncated', () => {
        const result = interpolateRows([tall(MAX_RENDERED_ROWS * 3)], RenderMode.PerRow, { start: 0, count: 100 });

        expect(result.truncated).toBe(false);
      });

      it('leaves the last page untruncated, where fewer rows remain than the page holds', () => {
        const result = interpolateRows([tall(150)], RenderMode.PerRow, { start: 100, count: 100 });

        expect(result.truncated).toBe(false);
      });
    });

    it('exposes every frame for Once', () => {
      expect(interpolate('{{#each frames}}{{name}}:{{data.length}} {{/each}}', [hosts, regions], undefined)).toBe(
        'frameA:2 frameB:1 '
      );
    });

    it('gives each row its own context for PerRow', () => {
      expect(interpolate('{{#if (gt cpu 50)}}**{{host}}** hot{{/if}}', [hosts], RenderMode.PerRow)).toBe(
        '**web-1** hot\n\n'
      );
    });

    it('runs before variable interpolation, so its output is still interpolated', () => {
      const nested = toDataFrame({
        fields: [
          { name: 'host', type: FieldType.string, values: ['${__data.fields.cpu}'] },
          { name: 'cpu', type: FieldType.number, values: [84] },
        ],
      });

      expect(interpolate('{{host}}', [nested], RenderMode.PerRow)).toBe('84');
    });

    it('is skipped in code mode, where escaping would mangle the source', () => {
      expect(interpolate('{ "a": "{{b}}" }', [hosts], RenderMode.Once, TextMode.Code)).toBe('{ "a": "{{b}}" }');
    });

    it('throws on a broken template, so the panel can surface the error', () => {
      expect(() => interpolate('{{#each data}}', [hosts], RenderMode.Once)).toThrow();
    });

    describe('display values', () => {
      const colored = '<b style="color:{{display "cpu" "color"}}">{{display "cpu"}}</b>';

      it('colors every row of a Once template from its own value', () => {
        expect(interpolate(`{{#each data}}${colored}{{/each}}`, withThresholds([hosts]), RenderMode.Once)).toBe(
          `<b style="color:${red}">84</b><b style="color:${green}">12</b>`
        );
      });

      it('colors each block of a PerRow template from its own row', () => {
        expect(interpolate(colored, withThresholds([hosts]), RenderMode.PerRow)).toBe(
          `<b style="color:${red}">84</b>\n\n<b style="color:${green}">12</b>`
        );
      });

      it('agrees with the data macro on the text and the color of a mapped value', () => {
        expect(
          interpolate(
            '{{display "state" "text"}}=${__data.fields.state} {{display "state" "color"}}=${__data.fields.state.color}',
            withMappings([services]),
            RenderMode.PerRow
          )
        ).toBe(
          [
            `Healthy=Healthy ${green}=${green}`,
            `Degraded=Degraded ${red}=${red}`,
            `unknown=unknown ${FALLBACK_COLOR}=${FALLBACK_COLOR}`,
          ].join('\n\n')
        );
      });

      it('reads the rows of the page, not the first rows of the frame', () => {
        expect(withWindow('{{n}}={{display "n" "numeric"}}', [numberedFrame(50)], { start: 20, count: 3 })).toEqual([
          '20=20',
          '21=21',
          '22=22',
        ]);
      });

      it('formats with the unit and decimals of the field', () => {
        const series = withFieldConfig([hosts], { unit: 'percent', decimals: 1 });

        expect(
          interpolate(
            '{{display "cpu" "text"}}|{{display "cpu" "suffix"}}|{{display "cpu"}}',
            series,
            RenderMode.PerRow
          )
        ).toBe('84.0|%|84.0%\n\n12.0|%|12.0%');
      });
    });
  });
});

describe('renderContent', () => {
  function render(content: string, renderMode: RenderMode, mode = TextMode.Markdown) {
    return renderContent({ content, series: [hosts], renderMode, mode }, createReplaceVariables(), false).content;
  }

  it('renders repeated list items as a single list', () => {
    const html = render('- ${__data.fields.host}', RenderMode.PerRow);

    // The blank line between rows makes it a loose list, so items carry a <p>.
    expect(html).toContain('<li><p>web-1</p>');
    expect(html).toContain('<li><p>web-2</p>');
    expect(html.match(/<ul>/g)).toHaveLength(1);
  });

  it('keeps each row a separate block rather than one run-on paragraph', () => {
    const html = render('${__data.fields.host}', RenderMode.PerRow);

    expect(html.match(/<p>/g)).toHaveLength(2);
  });

  it('leaves code mode content untransformed', () => {
    expect(render('${__data.fields.host},', RenderMode.PerRow, TextMode.Code)).toBe('web-1,\nweb-2,');
  });

  function renderMarkdownPerRow(content: string, series: DataFrame[]) {
    return renderContent(
      {
        content,
        series,
        renderMode: RenderMode.PerRow,
        mode: TextMode.Markdown,
        // What the panel passes for markdown, and it escapes what it interpolates.
        format: 'html',
      },
      createReplaceVariables(),
      false
    ).content;
  }

  it('keeps threshold colors through markdown rendering and sanitization', () => {
    const html = renderMarkdownPerRow(
      '<span style="color:${__data.fields.cpu.color}">${__data.fields.cpu}</span>',
      withThresholds([hosts])
    );

    // The sanitizer rewrites the style attribute, adding a trailing semicolon.
    expect(html).toContain(`<span style="color:${red};">84</span>`);
    expect(html).toContain(`<span style="color:${green};">12</span>`);
  });

  it('keeps mapped text and colors through markdown rendering and sanitization', () => {
    const html = renderMarkdownPerRow(
      '<span style="color:${__data.fields.state.color}">${__data.fields.state}</span>',
      withMappings([services])
    );

    expect(html).toContain(`<span style="color:${green};">Healthy</span>`);
    expect(html).toContain(`<span style="color:${red};">Degraded</span>`);
  });

  it('keeps display colors through markdown rendering and sanitization', () => {
    const html = renderMarkdownPerRow(
      '<span style="color:{{display "cpu" "color"}}">{{display "cpu"}}</span>',
      withThresholds([hosts])
    );

    expect(html).toContain(`<span style="color:${red};">84</span>`);
    expect(html).toContain(`<span style="color:${green};">12</span>`);
  });

  describe('markup in a value mapping', () => {
    const series = withFieldConfig([services], {
      mappings: [
        {
          type: MappingType.ValueToText,
          options: {
            ok: { text: '<b>up</b><script>alert(1)</script>', color: '#0f0"onmouseover="alert(1)' },
          },
        },
      ],
    });

    function renderFirstRow(content: string) {
      return renderContent(
        { content, series, renderMode: RenderMode.PerRow, mode: TextMode.HTML, rowWindow: { start: 0, count: 1 } },
        createReplaceVariables(),
        false
      ).content;
    }

    it('is escaped by a double-brace expression', () => {
      expect(renderFirstRow('{{display "state" "text"}}')).toBe(
        '&lt;b&gt;up&lt;/b&gt;&lt;script&gt;alert(1)&lt;/script&gt;'
      );
    });

    it('is sanitized when a triple-brace expression lets it through', () => {
      expect(renderFirstRow('{{{display "state" "text"}}}')).toBe('<b>up</b>&lt;script&gt;alert(1)&lt;/script&gt;');
    });

    it('cannot close the attribute a color is written into', () => {
      expect(renderFirstRow('<i style="color:{{display "state" "color"}}">x</i>')).toBe(
        '<i style="color:#0f0&quot;onmouseover=&quot;alert(1);">x</i>'
      );
    });

    it('loses an attribute that a triple-brace color adds', () => {
      expect(renderFirstRow('<i style="color:{{{display "state" "color"}}}">x</i>')).toBe(
        '<i style="color:#0f0;">x</i>'
      );
    });
  });

  it('sanitizes per-row HTML output', () => {
    expect(render('<b>${__data.fields.host}</b><script>alert(1)</script>', RenderMode.PerRow, TextMode.HTML)).toBe(
      '<b>web-1</b>&lt;script&gt;alert(1)&lt;/script&gt;\n<b>web-2</b>&lt;script&gt;alert(1)&lt;/script&gt;'
    );
  });

  describe('handlebars inside an HTML comment', () => {
    function renderOnce(content: string, mode: TextMode) {
      return renderContent(
        { content, series: [hosts], renderMode: RenderMode.Once, mode },
        createReplaceVariables(),
        false
      );
    }

    it.each([TextMode.HTML, TextMode.Markdown])(
      'leaves the template below a commented-out loop renderable in %s mode',
      (mode) => {
        // Rendered, the loop fills the whole character budget inside the comment, so the cut
        // lands there and takes both the closing `-->` and everything below it.
        const wide = toDataFrame({
          fields: [{ name: 'n', type: FieldType.string, values: ['x'.repeat(MAX_RENDERED_CHARS * 2)] }],
        });
        const { content, truncated } = renderContent(
          {
            content: '<!-- {{#each data}}{{n}}{{/each}} -->\n<b>below</b>',
            series: [wide],
            renderMode: RenderMode.Once,
            mode,
          },
          createReplaceVariables(),
          false
        );

        expect(content).toContain('<b>below</b>');
        expect(truncated).toBe(false);
      }
    );

    it.each([
      {
        desc: 'a plain comment in HTML, which the sanitizer drops as before',
        mode: TextMode.HTML,
        content: '<!-- note --><p>hi</p>',
        expected: '<p>hi</p>',
      },
      {
        desc: 'a templated comment in HTML, which the sanitizer drops the same way',
        mode: TextMode.HTML,
        content: '<!-- {{#each data}}{{host}}{{/each}} --><p>hi</p>',
        expected: '<p>hi</p>',
      },
      {
        desc: 'a plain comment inside markdown inline code',
        mode: TextMode.Markdown,
        content: 'Use `<!-- hide me -->` for that.',
        expected: '<p>Use <code>&lt;!-- hide me --&gt;</code> for that.</p>\n',
      },
      // Escaping rather than dropping is what keeps these two readable: the comment is the
      // content here, and a panel documenting the syntax is a plausible panel.
      {
        desc: 'a templated comment inside markdown inline code',
        mode: TextMode.Markdown,
        content: 'Write `<!-- {{host}} -->` to hide it.',
        expected: '<p>Write <code>&lt;!-- {{host}} --&gt;</code> to hide it.</p>\n',
      },
      {
        desc: 'a plain comment inside a markdown code fence',
        mode: TextMode.Markdown,
        content: '```html\n<!-- set the title -->\n```\n',
        expected: '<pre><code class="language-html">&lt;!-- set the title --&gt;\n</code></pre>\n',
      },
      {
        desc: 'a templated comment inside a markdown code fence',
        mode: TextMode.Markdown,
        content: '```html\n<!-- {{#each data}}{{host}}{{/each}} -->\n```\n',
        expected: '<pre><code class="language-html">&lt;!-- {{#each data}}{{host}}{{/each}} --&gt;\n</code></pre>\n',
      },
      {
        desc: 'a mustache the author escaped inside a comment, which must not interpolate',
        mode: TextMode.Markdown,
        content: 'Write `<!-- \\{{host}} -->` to hide it.',
        expected: '<p>Write <code>&lt;!-- {{host}} --&gt;</code> to hide it.</p>\n',
      },
    ])('keeps $desc untouched', ({ mode, content, expected }) => {
      expect(renderOnce(content, mode).content).toBe(expected);
    });

    // Expressions are neutralised, not the comment, so with the sanitizer off a templated
    // comment reaches the DOM exactly as a plain one always has.
    it('leaves a templated comment in the output when sanitizing is disabled', () => {
      const content = '<!-- {{#each data}}{{host}}{{/each}} --><b>below</b>';
      const rendered = renderContent(
        { content, series: [hosts], renderMode: RenderMode.Once, mode: TextMode.HTML },
        createReplaceVariables(),
        true
      );

      expect(rendered.content).toBe(content);
    });

    it('shows a commented-out loop verbatim in code mode, where nothing is rendered', () => {
      const content = '<!-- {{#each data}}{{host}}{{/each}} -->';

      expect(renderOnce(content, TextMode.Code).content).toBe(content);
    });

    // The sanitizer closes these on the `>` that overlaps the opener, so the template after
    // one is content, not the inside of a comment that swallows it.
    it.each(['<!-->', '<!--->', '<!---->'])('closes an empty comment written as %s', (comment) => {
      expect(renderOnce(`${comment}<b>{{data.length}}</b>`, TextMode.HTML).content).toBe('<b>2</b>');
    });

    it('keeps what precedes an unterminated templated comment, which the sanitizer reads to the end', () => {
      expect(renderOnce('<b>above</b><!-- {{#each data}}{{host}}{{/each}}', TextMode.HTML).content).toBe(
        '<b>above</b>'
      );
    });
  });
});

describe('countRows', () => {
  it('sums the rows of every frame', () => {
    expect(countRows([hosts, regions])).toBe(3);
  });

  it('ignores a frame without fields, which a template is given no rows for', () => {
    expect(countRows([{ fields: [], length: 12 }, regions])).toBe(1);
  });
});

describe('catchTemplateError', () => {
  it('passes the content and the truncation flag through when nothing throws', () => {
    expect(catchTemplateError(() => ({ content: 'hello', truncated: true }))).toEqual({
      content: 'hello',
      truncated: true,
    });
  });

  it('describes the failure instead', () => {
    expect(
      catchTemplateError(() => {
        throw new Error('boom');
      })
    ).toEqual({ content: '', error: 'Handlebars error: boom' });
  });
});

describe('QuickJS output interpolation', () => {
  it('resolves authored macros against each visible row and leaves guest-only references literal', () => {
    const content = '${__data.fields.n}: {{helper}}';
    const resolve = jest.fn(createReplaceVariables());
    const result = interpolateTemplate(
      {
        mode: TextMode.HTML,
        format: 'html',
        renderMode: RenderMode.PerRow,
        series: [numberedFrame(4)],
        rowWindow: { start: 2, count: 2 },
        content,
        guest: () => '${__data.fields.n}: ${__series.name}',
      },
      resolve
    );
    expect(result.content).toBe('2: ${__series.name}\n3: ${__series.name}');
    expect(resolve.mock.calls.map(([token, , format]) => [token, format])).toEqual([
      ['${__data.fields.n}', 'html'],
      ['${__data.fields.n}', 'html'],
    ]);
  });

  it('interpolates dashboard tokens in Once without expanding the result again', () => {
    const content = '$region / ${hosts:csv}';
    const result = interpolateTemplate({ mode: TextMode.Markdown, content, guest: () => content }, (token) =>
      token === '$region' ? '$other' : 'web-1,web-2'
    );
    expect(result.content).toBe('$other / web-1,web-2');
  });
});
