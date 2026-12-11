import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import {
  applyFieldOverrides,
  CoreApp,
  createTheme,
  type DataQueryRequest,
  FieldType,
  getDefaultTimeRange,
  type GrafanaTheme2,
  type InterpolateFunction,
  standardEditorsRegistry,
  standardFieldConfigEditorRegistry,
  ThemeContext,
  ThresholdsMode,
  toDataFrame,
} from '@grafana/data';
import { PanelStatusStore } from '@grafana/data/internal';
import { config, getTemplateSrv } from '@grafana/runtime';
import { mockComboboxRect } from '@grafana/test-utils';
import { PanelContextProvider, type PanelContext } from '@grafana/ui';
import { getAllOptionEditors, getAllStandardFieldConfigs } from 'app/core/components/OptionsUI/registry';
import { allowOrigins, getBlockedSummary } from 'app/features/dashboard-scene/scene/sandbox-consent/sandboxConsent';
import { DashboardInteractions } from 'app/features/dashboard-scene/utils/interactions';
import { initialCustomVariableModelState } from 'app/features/variables/custom/reducer';

import { CodeLanguage, RenderMode, TextMode } from '../panelcfg.gen';

import { SandboxFrame } from './SandboxFrame';
import { FOOTER_TEST_ID } from './TextNGFooter';
import { type Props, TextNGPanel } from './TextNGPanel';
import { TRUNCATION_NOTICE_TEST_ID } from './TextNGTruncationNotice';
import { PREVIEW_TEST_ID } from './editor/TextNGEditor';
import { MAX_RENDERED_CHARS } from './limits';
import { createData, createProps, renderPanel } from './test-utils';

mockComboboxRect();
jest.mock('./SandboxFrame');

standardEditorsRegistry.setInit(getAllOptionEditors);
standardFieldConfigEditorRegistry.setInit(getAllStandardFieldConfigs);

// Stub the lazy CodeMirror bundle used by the inline editor and the read-only code view.
jest.mock('@grafana/ui/unstable', () => ({
  ...jest.requireActual('@grafana/ui/unstable'),
  CodeMirrorEditor: ({
    value,
    basicSetup,
    height,
    'aria-label': ariaLabel,
  }: {
    value: string;
    basicSetup?: { lineNumbers?: boolean };
    height?: string;
    'aria-label'?: string;
  }) => (
    <textarea
      aria-label={ariaLabel}
      value={value}
      data-line-numbers={String(Boolean(basicSetup?.lineNumbers))}
      data-height={height}
      readOnly
    />
  ),
}));

const replaceVariablesMock = jest.fn();
const defaultProps = createProps(replaceVariablesMock);

const setup = async (props: Props = defaultProps, app?: CoreApp) => {
  renderPanel(props, app);
  await act(async () => {});
};

describe('TextNGPanel', () => {
  beforeEach(() => {
    replaceVariablesMock.mockReset();
  });

  it('protects guest HTML and refreshes setup after a script edit', async () => {
    const props = createProps((s) => s, {
      options: {
        mode: TextMode.HTML,
        content: '{{{helper}}}',
        beforeRender: 'context.handlebars.registerHelper("helper", () => "<b>first</b><script>ignored()</script>");',
      },
    });
    const { rerender, unmount } = renderPanel(props);
    expect(await screen.findByText('first')).toBeVisible();
    expect(screen.getByTestId('TextNGPanel-converted-content').querySelector('script')).toBeNull();
    expect(jest.mocked(SandboxFrame).mock.lastCall?.[0].policy).toBeTruthy();
    rerender(
      <TextNGPanel
        {...props}
        options={{ ...props.options, beforeRender: 'context.handlebars.registerHelper("helper", () => "second")' }}
      />
    );
    expect(await screen.findByText('second')).toBeVisible();
    expect(screen.queryByText('first')).toBeNull();
    unmount();
  });

  it.each([
    ['invalid syntax', 'const unfinished ='],
    ['runtime error', 'aasdf'],
    ['partially registered helpers', 'context.handlebars.registerHelper("name", () => "partial"); throw Error();'],
    [
      'failure on the second row',
      'if (context.data.name === "second") throw Error(); context.handlebars.registerHelper("name", () => "partial");',
    ],
    ['interrupted setup', 'while (true) {}'],
  ])('skips %s, renders current data, and clears its panel notice after a fix', async (_case, beforeRender) => {
    const notices = new PanelStatusStore();
    const props = createProps((s) => s, {
      data: createData([toDataFrame({ fields: [{ name: 'name', values: ['first', 'second'] }] })]),
      options: { content: '{{name}}', renderMode: RenderMode.PerRow, beforeRender },
    });
    const panel = (script: string) => (
      <PanelContextProvider value={{ notices } as unknown as PanelContext}>
        <TextNGPanel {...props} options={{ ...props.options, beforeRender: script }} />
      </PanelContextProvider>
    );
    const { rerender } = render(panel(beforeRender));
    await waitFor(() => expect(screen.getByTestId('TextNGPanel-converted-content')).toHaveTextContent('first second'));
    expect(notices.getSnapshot().items).toEqual([
      expect.objectContaining({ severity: 'warning', text: expect.stringContaining('Before-render script skipped') }),
    ]);
    expect(screen.queryByRole('alert')).toBeNull();
    rerender(panel('context.handlebars.registerHelper("name", () => "fixed");'));
    await waitFor(() => expect(screen.getByTestId('TextNGPanel-converted-content')).toHaveTextContent('fixed fixed'));
    expect(notices.getSnapshot().items).toEqual([]);
  });

  it('reports a separate panel error if the template requires a skipped helper', async () => {
    const notices = new PanelStatusStore();
    const props = createProps((s) => s, {
      options: { content: '{{missingHelper "name"}}', beforeRender: 'aasdf' },
    });
    render(
      <PanelContextProvider value={{ notices } as unknown as PanelContext}>
        <TextNGPanel {...props} />
      </PanelContextProvider>
    );
    await waitFor(() =>
      expect(notices.getSnapshot().items).toEqual(
        expect.arrayContaining([
          expect.objectContaining({
            severity: 'warning',
            text: expect.stringContaining('Before-render script skipped'),
          }),
          expect.objectContaining({
            severity: 'error',
            text: expect.stringContaining('could not render without the before-render script'),
          }),
        ])
      )
    );
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('renders formatted per-row values and refreshes dashboard variables without panel configuration', async () => {
    let host = 'east';
    const models = jest
      .spyOn(getTemplateSrv(), 'getVariables')
      .mockReturnValue(['host', 'regions'].map((name) => ({ ...initialCustomVariableModelState, name })));
    const props = createProps(
      (token, _scope, format) => {
        const value = token === '${host}' ? host : ['north', 'south'];
        return typeof format === 'function' ? format(value) : String(value);
      },
      {
        data: createData([
          toDataFrame({
            fields: [
              {
                name: 'count',
                type: FieldType.number,
                values: [3],
                display: () => ({ numeric: 3, text: '3', suffix: ' pods' }),
              },
            ],
          }),
        ]),
        options: {
          mode: TextMode.HTML,
          renderMode: RenderMode.PerRow,
          beforeRender: 'context.handlebars.registerHelper("site", () => context.grafana.replaceVariables("${host}"));',
          content:
            '{{display "count"}} {{fmt.count}} {{site}} {{variableValue "host"}} {{#each (variable "regions")}}{{this}} {{/each}}',
        },
      }
    );
    const { rerender } = renderPanel(props);
    expect(await screen.findByText('3 pods 3 pods east east north south')).toBeVisible();
    host = 'west';
    rerender(<TextNGPanel {...props} renderCounter={2} />);
    expect(await screen.findByText('3 pods 3 pods west west north south')).toBeVisible();
    models.mockRestore();
  });

  it('renders an empty content container when there is no content', async () => {
    replaceVariablesMock.mockReturnValueOnce('');

    await setup();

    expect(
      screen.getByTestId('TextNGPanel-converted-content').querySelector('[data-text-blocks]')!.innerHTML.trim()
    ).toBe('');
  });

  it('renders empty content when interpolating variables results in an empty string', async () => {
    const contentTest = '${__all_variables}';
    replaceVariablesMock.mockReturnValueOnce('');
    const props = Object.assign({}, defaultProps, {
      options: { content: contentTest, mode: TextMode.HTML },
    });

    await setup(props);

    expect(
      screen.getByTestId('TextNGPanel-converted-content').querySelector('[data-text-blocks]')!.innerHTML.trim()
    ).toBe('');
  });

  // Markdown renders these to '', which DangerouslySetHtmlContent throws on.
  it.each(['\n', '\n\n', '   \n  ', '<!-- just a comment -->'])(
    'renders empty content for markdown that renders to nothing: %j',
    async (content) => {
      replaceVariablesMock.mockReturnValueOnce(content);
      const props = Object.assign({}, defaultProps, {
        options: { content, mode: TextMode.Markdown },
      });

      await setup(props);

      expect(
        screen.getByTestId('TextNGPanel-converted-content').querySelector('[data-text-blocks]')!.innerHTML.trim()
      ).toBe('');
    }
  );

  it('sanitizes content in html mode', async () => {
    const contentTest = '<form><p>Form tags are sanitized.</p></form>\n<script>Script tags are sanitized.</script>';
    replaceVariablesMock.mockReturnValueOnce(contentTest);
    const props = Object.assign({}, defaultProps, {
      options: { content: contentTest, mode: TextMode.HTML },
    });

    await setup(props);

    expect(screen.getByTestId('TextNGPanel-converted-content').querySelector('[data-text-blocks]')!.innerHTML).toEqual(
      '&lt;form&gt;<p>Form tags are sanitized.</p>&lt;/form&gt;\n&lt;script&gt;Script tags are sanitized.&lt;/script&gt;'
    );
  });

  it('sanitizes content in markdown mode', async () => {
    const contentTest = '<form><p>Form tags are sanitized.</p></form>\n<script>Script tags are sanitized.</script>';
    replaceVariablesMock.mockReturnValueOnce(contentTest);

    const props = Object.assign({}, defaultProps, {
      options: { content: contentTest, mode: TextMode.Markdown },
    });

    await setup(props);

    expect(screen.getByTestId('TextNGPanel-converted-content').querySelector('[data-text-blocks]')!.innerHTML).toEqual(
      '&lt;form&gt;<p>Form tags are sanitized.</p>&lt;/form&gt;\n&lt;script&gt;Script tags are sanitized.&lt;/script&gt;'
    );
  });

  it('converts content to markdown when in markdown mode', async () => {
    const contentTest = 'We begin by a simple sentence.\n```code block```';
    replaceVariablesMock.mockReturnValueOnce(contentTest);

    const props = Object.assign({}, defaultProps, {
      options: { content: contentTest, mode: TextMode.Markdown },
    });

    await setup(props);

    const rendered = await screen.findByTestId('TextNGPanel-converted-content');
    expect(rendered.querySelector('[data-text-blocks]')!.innerHTML).toEqual(
      '<p>We begin by a simple sentence.\n<code>code block</code></p>\n'
    );
  });

  it('interpolates variables before content is converted to markdown', async () => {
    const contentTest = '${myVariable}';
    replaceVariablesMock.mockImplementationOnce((str) => {
      return str.replace('${myVariable}', '_hello_');
    });

    const props = Object.assign({}, defaultProps, {
      options: { content: contentTest, mode: TextMode.Markdown },
    });

    await setup(props);

    const rendered = await screen.findByTestId('TextNGPanel-converted-content');
    expect(rendered.querySelector('[data-text-blocks]')!.innerHTML).toEqual('<p><em>hello</em></p>\n');
  });

  it('interpolates variables correctly so they can be used in markdown urls', async () => {
    const contentTest = '[Example: ${__url_time_range}](https://example.com/?${__url_time_range})';
    replaceVariablesMock.mockImplementationOnce((str) => {
      return str.replace(/\${__url_time_range}/g, 'from=now-6h&to=now');
    });

    const props = Object.assign({}, defaultProps, {
      options: { content: contentTest, mode: TextMode.Markdown },
    });

    await setup(props);

    const rendered = await screen.findByTestId('TextNGPanel-converted-content');
    expect(rendered.querySelector('[data-text-blocks]')!.innerHTML).toEqual(
      '<p><a href="https://example.com/?from=now-6h&amp;to=now">Example: from=now-6h&amp;to=now</a></p>\n'
    );
  });

  it('passes raw content through unmodified in html mode', async () => {
    const contentTest = 'We begin by a simple sentence.\n```This is a code block\n```';
    replaceVariablesMock.mockReturnValueOnce(contentTest);
    const props = Object.assign({}, defaultProps, {
      options: { content: contentTest, mode: TextMode.HTML },
    });

    await setup(props);

    expect(screen.getByTestId('TextNGPanel-converted-content').querySelector('[data-text-blocks]')!.innerHTML).toEqual(
      'We begin by a simple sentence.\n```This is a code block\n```'
    );
  });

  it('renders code mode as an unrendered, syntax-highlighted block', async () => {
    const contentTest = '{\n  "a": 1\n}';
    replaceVariablesMock.mockReturnValue(contentTest);
    const props = Object.assign({}, defaultProps, {
      options: { content: contentTest, mode: TextMode.Code },
    });

    await setup(props);

    expect(screen.getByTestId('TextNGPanel-code')).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole('textbox')).toHaveValue('{\n  "a": 1\n}'));
    expect(screen.queryByTestId('TextNGPanel-converted-content')).not.toBeInTheDocument();
  });

  // The format has to follow the mode, not just code.language, which lingers after
  // switching out of code mode.
  it.each([
    [TextMode.Code, CodeLanguage.Yaml, 'raw'],
    [TextMode.Code, CodeLanguage.Json, 'json'],
    [TextMode.Markdown, CodeLanguage.Json, 'html'],
  ] as const)('interpolates %s mode with the %s language using the %s format', async (mode, language, format) => {
    replaceVariablesMock.mockReturnValueOnce('a: 1');
    await setup(
      Object.assign({}, defaultProps, {
        options: { content: 'a: ${var}', mode, code: { language, showLineNumbers: false } },
      })
    );

    if (mode === TextMode.Code) {
      expect(screen.getByRole('textbox')).toHaveValue('a: ${var}');
    } else {
      expect(replaceVariablesMock).toHaveBeenCalledWith('${var}', {}, format);
    }
  });

  it('passes showLineNumbers to the code view', async () => {
    const contentTest = '{\n  "a": 1\n}';
    replaceVariablesMock.mockReturnValueOnce(contentTest);
    const props = Object.assign({}, defaultProps, {
      options: {
        content: contentTest,
        mode: TextMode.Code,
        code: { language: CodeLanguage.Json, showLineNumbers: true },
      },
    });

    await setup(props);

    expect(await screen.findByRole('textbox')).toHaveAttribute('data-line-numbers', 'true');
  });

  describe('edit mode', () => {
    it('renders the inline editor in the panel area when the panel is being edited', async () => {
      const props = Object.assign({}, defaultProps, {
        options: { content: '# Hello', mode: TextMode.Markdown },
      });

      await setup(props, CoreApp.PanelEditor);

      expect(await screen.findByTestId('TextNGEditor')).toBeInTheDocument();
      expect(screen.queryByTestId('TextNGPanel-converted-content')).not.toBeInTheDocument();
    });

    it('opens the editor on the split view', async () => {
      replaceVariablesMock.mockImplementation((str: string) => str);
      const props = Object.assign({}, defaultProps, {
        options: { content: '# Hello', mode: TextMode.Markdown },
      });

      await setup(props, CoreApp.PanelEditor);

      expect(await screen.findByRole('radio', { name: 'Split' })).toBeChecked();
      expect(await screen.findByRole('textbox')).toHaveTextContent('# Hello');
      expect(screen.queryByRole('button', { name: 'Edit file' })).toBeNull();
      expect(screen.getByTestId(PREVIEW_TEST_ID).innerHTML).toContain('<h1');
    });

    describe('view mode', () => {
      const switchToWrite = async (props: Props) => {
        replaceVariablesMock.mockImplementation((str: string) => str);
        const { unmount } = renderPanel(props, CoreApp.PanelEditor);
        await userEvent.click(await screen.findByRole('radio', { name: 'Write' }));
        expect(screen.getByRole('radio', { name: 'Write' })).toBeChecked();
        unmount();
      };

      // Table view swaps in a different VizPanel, which unmounts and remounts this
      // component even though the user never actually left panel edit.
      it('keeps the view mode across a remount that happens while still editing (e.g. table view)', async () => {
        const props = createProps(replaceVariablesMock, { options: { content: 'hello', mode: TextMode.Markdown } });

        await switchToWrite(props);

        renderPanel(props, CoreApp.PanelEditor);
        expect(await screen.findByRole('radio', { name: 'Write' })).toBeChecked();
      });

      it('restores the CSS file across editor remounts', async () => {
        const props = createProps(replaceVariablesMock, { options: { content: 'hello', mode: TextMode.HTML } });
        const { unmount } = renderPanel(props, CoreApp.PanelEditor);
        await userEvent.click(await screen.findByRole('button', { name: 'Edit file' }));
        await userEvent.click(await screen.findByRole('menuitemradio', { name: 'CSS' }));
        unmount();
        renderPanel(props, CoreApp.PanelEditor);
        expect(await screen.findByRole('button', { name: 'Edit file' })).toHaveTextContent('CSS');
      });

      it('resets to the split view once the panel is actually shown outside edit mode', async () => {
        const props = createProps(replaceVariablesMock, { options: { content: 'hello', mode: TextMode.Markdown } });

        await switchToWrite(props);
        renderPanel(props, CoreApp.Dashboard).unmount();

        renderPanel(props, CoreApp.PanelEditor);
        expect(await screen.findByRole('radio', { name: 'Split' })).toBeChecked();
      });

      // Both panels carry the same id, as ids only ever have to be unique within a dashboard.
      it('does not carry the view mode over to another panel', async () => {
        const options = { content: 'hello', mode: TextMode.Markdown };

        await switchToWrite(createProps(replaceVariablesMock, { options }));

        renderPanel(createProps(replaceVariablesMock, { options }), CoreApp.PanelEditor);
        expect(await screen.findByRole('radio', { name: 'Split' })).toBeChecked();
      });
    });

    it('merges a language change made in the editor into the existing code options', async () => {
      replaceVariablesMock.mockImplementation((str: string) => str);
      const onOptionsChange = jest.fn();
      const props = Object.assign({}, defaultProps, {
        options: {
          content: 'SELECT 1',
          mode: TextMode.Code,
          code: { language: CodeLanguage.Plaintext, showLineNumbers: true, showMiniMap: false },
        },
        onOptionsChange,
      });

      await setup(props, CoreApp.PanelEditor);

      await userEvent.click(await screen.findByRole('button', { name: /^Text mode/ }));
      await userEvent.hover(screen.getByRole('menuitem', { name: 'Code' }));
      await userEvent.click(await screen.findByRole('menuitemradio', { name: 'SQL' }));

      expect(onOptionsChange).toHaveBeenCalledWith({
        content: 'SELECT 1',
        mode: TextMode.Code,
        code: { language: CodeLanguage.Sql, showLineNumbers: true, showMiniMap: false },
      });
    });

    describe('line numbers toggled in the editor footer', () => {
      const toggleLineNumbers = async (options: Props['options']) => {
        replaceVariablesMock.mockImplementation((str: string) => str);
        const onOptionsChange = jest.fn();

        await setup(Object.assign({}, defaultProps, { options, onOptionsChange }), CoreApp.PanelEditor);
        await userEvent.click(await screen.findByRole('switch', { name: 'Line numbers' }));

        return onOptionsChange;
      };

      it('keeps the existing code options and reports the toggle', async () => {
        const setVisualOption = jest.spyOn(DashboardInteractions, 'setVisualOption').mockImplementation();
        const onOptionsChange = await toggleLineNumbers({
          content: 'SELECT 1',
          mode: TextMode.Code,
          code: { language: CodeLanguage.Sql, showLineNumbers: false, showMiniMap: false },
        });

        expect(onOptionsChange).toHaveBeenCalledWith({
          content: 'SELECT 1',
          mode: TextMode.Code,
          code: { language: CodeLanguage.Sql, showLineNumbers: true, showMiniMap: false },
        });
        expect(setVisualOption).toHaveBeenCalledWith({
          ui: 'text-panel-editor',
          option: 'code.showLineNumbers',
          value: 'true',
          value_type: 'boolean',
          panel_type: 'text',
          panel_id: 1,
        });
        setVisualOption.mockRestore();
      });

      it('fills in the defaults when no code options are set', async () => {
        const onOptionsChange = await toggleLineNumbers({ content: 'SELECT 1', mode: TextMode.Code });

        expect(onOptionsChange).toHaveBeenCalledWith({
          content: 'SELECT 1',
          mode: TextMode.Code,
          code: { language: CodeLanguage.Plaintext, showLineNumbers: true, showMiniMap: false },
        });
      });
    });

    it('does not render the inline editor in view mode', async () => {
      replaceVariablesMock.mockImplementation((str: string) => str);
      const props = Object.assign({}, defaultProps, {
        options: { content: '# Hello', mode: TextMode.Markdown },
      });

      await setup(props, CoreApp.Dashboard);

      expect(screen.queryByTestId('TextNGEditor')).not.toBeInTheDocument();
      expect(screen.getByTestId('TextNGPanel-converted-content')).toBeInTheDocument();
    });

    it('shows the edited template after leaving edit mode', async () => {
      replaceVariablesMock.mockImplementation((str: string) => str);
      const props = Object.assign({}, defaultProps, {
        options: { content: '# Hello', mode: TextMode.Markdown },
      });

      const { rerender } = render(
        <PanelContextProvider value={{ app: CoreApp.PanelEditor } as PanelContext}>
          <TextNGPanel {...props} />
        </PanelContextProvider>
      );
      expect(await screen.findByTestId('TextNGEditor')).toBeInTheDocument();

      // The debounce that applies while the editor owns rendering must not delay this.
      const edited = Object.assign({}, props, {
        options: { content: '# Edited', mode: TextMode.Markdown },
      });
      rerender(
        <PanelContextProvider value={{ app: CoreApp.Dashboard } as PanelContext}>
          <TextNGPanel {...edited} />
        </PanelContextProvider>
      );

      await waitFor(() => expect(screen.getByTestId('TextNGPanel-converted-content').innerHTML).toContain('Edited'));
    });
  });

  describe('render mode', () => {
    const series = [
      toDataFrame({
        fields: [{ name: 'host', values: ['web-1', 'web-2'] }],
      }),
    ];

    // Reports the row context it was handed, so these assert the wiring rather
    // than re-testing macro resolution (covered in renderContent.test.ts).
    const reportRowContext: InterpolateFunction = (target, scopedVars) => {
      const rowIndex = scopedVars?.__dataContext?.value.rowIndex;
      return rowIndex === undefined ? (target === '$rowContext' ? 'no row context' : 'row') : `row-${rowIndex}`;
    };

    async function setupWithData(renderMode?: RenderMode) {
      const props = createProps(reportRowContext, {
        data: createData(series),
        options: { content: '$rowContext', mode: TextMode.Markdown, renderMode },
      });

      await setup(props, CoreApp.Dashboard);
      return screen.getByTestId('TextNGPanel-converted-content').innerHTML;
    }

    it('renders the content once per row in every row mode', async () => {
      const html = await setupWithData(RenderMode.PerRow);

      expect(html).toContain('row-0');
      expect(html).toContain('row-1');
    });

    it.each([
      ['once mode', RenderMode.Once],
      ['an unset render mode', undefined],
    ])('renders once with no row context in %s', async (_name, renderMode) => {
      expect(await setupWithData(renderMode)).toContain('no row context');
    });

    it('renders rows from only the selected frame when multiple frames are returned', async () => {
      const frames = [
        toDataFrame({ refId: 'A', fields: [{ name: 'host', values: ['web-1'] }] }),
        toDataFrame({ refId: 'B', fields: [{ name: 'host', values: ['web-2', 'web-3'] }] }),
      ];
      const props = createProps(reportRowContext, {
        data: createData(frames),
        options: { content: '$rowContext', mode: TextMode.Markdown, renderMode: RenderMode.PerRow, frameIndex: 1 },
      });

      await setup(props, CoreApp.Dashboard);

      const html = screen.getByTestId('TextNGPanel-converted-content').innerHTML;
      expect(html).toContain('row-0');
      expect(html).toContain('row-1');
      expect(html.match(/row-\d/g)).toHaveLength(2);
    });
  });

  describe('pagination', () => {
    // The fit measures the pane's clientHeight, and the panel height is the fallback while it is 0, as in JSDOM.
    const clientHeight = Object.getOwnPropertyDescriptor(Element.prototype, 'clientHeight');

    beforeEach(() => {
      Object.defineProperty(Element.prototype, 'clientHeight', { get: () => 0, configurable: true });
    });

    afterEach(() => {
      Object.defineProperty(Element.prototype, 'clientHeight', clientHeight!);
    });

    const reportRowIndex: InterpolateFunction = (target, scopedVars) => {
      const rowIndex = scopedVars?.__dataContext?.value.rowIndex;
      return rowIndex === undefined ? (target === '$rowContext' ? 'no row context' : 'row') : `row-${rowIndex}`;
    };

    function numberedFrame(rows: number) {
      return toDataFrame({ fields: [{ name: 'n', values: Array.from({ length: rows }, (_, i) => i) }] });
    }

    /** Wide, so the row summary shows alongside the full control. */
    async function setupPaged(options: Partial<Props['options']> = {}, rows = 150, app = CoreApp.Dashboard) {
      const props = createProps(reportRowIndex, {
        width: 1000,
        height: 400,
        data: createData([numberedFrame(rows)]),
        options: { content: '$row', mode: TextMode.Markdown, renderMode: RenderMode.PerRow, ...options },
      });

      await setup(props, app);
    }

    function renderedRows() {
      return screen.getByTestId('TextNGPanel-converted-content').innerHTML.match(/row-\d+/g) ?? [];
    }

    it('renders only the first page of a per-row render past 100 rows', async () => {
      await setupPaged({ pageSize: 10 });
      const rendered = renderedRows();

      expect(rendered).toHaveLength(10);
      expect([rendered[0], rendered[9]]).toEqual(['row-0', 'row-9']);
      expect(screen.getByText('1 - 10 of 150 rows')).toBeInTheDocument();
    });

    it('renders the rows of the page the reader moves to', async () => {
      await setupPaged({ pageSize: 10 });

      await userEvent.click(screen.getByRole('button', { name: '2' }));
      const rendered = renderedRows();

      expect(rendered).toHaveLength(10);
      expect([rendered[0], rendered[9]]).toEqual(['row-10', 'row-19']);
      expect(screen.getByText('11 - 20 of 150 rows')).toBeInTheDocument();
    });

    it('fits the page to the panel height when no page size is set', async () => {
      // 400px less the 38px the bar takes, over a 24px block, is 15 rows.
      await setupPaged();

      expect(renderedRows()).toHaveLength(15);
    });

    it('renders every row in one pass at the threshold', async () => {
      await setupPaged({}, 100);

      expect(renderedRows()).toHaveLength(100);
      expect(screen.queryByRole('navigation')).not.toBeInTheDocument();
    });

    it('pages the preview from the editor footer, which is the panel while editing', async () => {
      await setupPaged({ pageSize: 10 }, 150, CoreApp.PanelEditor);

      const footer = await screen.findByTestId(FOOTER_TEST_ID);
      expect(within(footer).getByText('1 - 10 of 150 rows')).toBeInTheDocument();

      await userEvent.click(within(footer).getByRole('button', { name: '2' }));
      const rendered = screen.getByTestId(PREVIEW_TEST_ID).innerHTML.match(/row-\d+/g) ?? [];

      expect(rendered).toHaveLength(10);
      expect([rendered[0], rendered[9]]).toEqual(['row-10', 'row-19']);
    });

    it('renders every row in one pass when the panel sizes to its content', async () => {
      const props = createProps(reportRowIndex, {
        width: 1000,
        height: 400,
        fitContent: true,
        data: createData([numberedFrame(150)]),
        options: { content: '$row', mode: TextMode.Markdown, renderMode: RenderMode.PerRow },
      });

      await setup(props, CoreApp.Dashboard);

      expect(renderedRows()).toHaveLength(150);
      expect(screen.queryByRole('navigation')).not.toBeInTheDocument();
    });

    it('pages a panel sized to its content when the layout caps its height', async () => {
      const props = createProps(reportRowIndex, {
        width: 1000,
        height: 0,
        fitContent: true,
        fitMaxHeight: 400,
        data: createData([numberedFrame(150)]),
        options: { content: '$row', mode: TextMode.Markdown, renderMode: RenderMode.PerRow },
      });

      await setup(props, CoreApp.Dashboard);

      expect(renderedRows().length).toBeLessThan(150);
      expect(screen.getByRole('navigation')).toBeInTheDocument();
    });

    it('renders a once template whole, having no per-row blocks to page', async () => {
      await setupPaged({ renderMode: RenderMode.Once });

      expect(screen.getByTestId('TextNGPanel-converted-content')).toHaveTextContent('row');
      expect(screen.queryByRole('navigation')).not.toBeInTheDocument();
    });
  });

  describe('frame selector', () => {
    const frameA = toDataFrame({ name: 'Frame A', fields: [{ name: 'host', values: ['web-1'] }] });
    const frameB = toDataFrame({ name: 'Frame B', fields: [{ name: 'host', values: ['web-2'] }] });

    it('does not show a frame picker for a single frame', async () => {
      await setup(createProps(replaceVariablesMock, { data: createData([frameA]) }), CoreApp.Dashboard);

      expect(screen.queryByRole('combobox')).not.toBeInTheDocument();
    });

    it('lets the user pick which frame to render', async () => {
      replaceVariablesMock.mockImplementation((str: string) => str);
      const onOptionsChange = jest.fn();
      const props = createProps(replaceVariablesMock, {
        data: createData([frameA, frameB]),
        options: { content: 'hello', mode: TextMode.Markdown },
        onOptionsChange,
      });

      await setup(props, CoreApp.Dashboard);

      await userEvent.click(screen.getByRole('combobox'));
      await userEvent.click(await screen.findByRole('option', { name: 'Frame B' }));

      expect(onOptionsChange).toHaveBeenCalledWith(expect.objectContaining({ frameIndex: 1 }));
    });

    it('renders the selector left of the pagination in a single panel footer', async () => {
      replaceVariablesMock.mockImplementation((str: string) => str);
      const pagedFrame = toDataFrame({
        name: 'Frame C',
        fields: [{ name: 'n', values: Array.from({ length: 150 }, (_, i) => i) }],
      });
      const props = createProps(replaceVariablesMock, {
        // Wide, so the pagination summary shows alongside the full control.
        width: 1000,
        height: 400,
        data: createData([pagedFrame, frameB]),
        options: { content: '$row', mode: TextMode.Markdown, renderMode: RenderMode.PerRow, pageSize: 10 },
      });

      await setup(props, CoreApp.Dashboard);

      const [left, center] = Array.from(
        screen.getByTestId(FOOTER_TEST_ID).querySelectorAll<HTMLElement>(':scope > div')
      );

      expect(within(left).getByRole('combobox')).toHaveValue('Frame C');
      expect(center).toHaveTextContent('1 - 10 of 150 rows');
    });

    it('holds the frame selector in the editor footer while editing, not in a row of its own', async () => {
      replaceVariablesMock.mockImplementation((str: string) => str);
      const props = createProps(replaceVariablesMock, {
        data: createData([frameA, frameB]),
        options: { content: 'hello', mode: TextMode.Markdown },
      });

      await setup(props, CoreApp.PanelEditor);
      const footers = await screen.findAllByTestId(FOOTER_TEST_ID);

      expect(footers).toHaveLength(1);
      expect(within(footers[0]).getByRole('combobox')).toHaveValue('Frame A');
    });

    it('does not make the rendered content a row flex item', async () => {
      replaceVariablesMock.mockImplementation((str: string) => str);
      const props = createProps(replaceVariablesMock, {
        data: createData([frameA, frameB]),
        options: { content: 'hello', mode: TextMode.Markdown },
      });

      await setup(props, CoreApp.Dashboard);

      let view: HTMLElement | null = screen.getByTestId('TextNGPanel-converted-content');
      while (view && getComputedStyle(view).contain !== 'strict') {
        view = view.parentElement;
      }

      expect(view).not.toBeNull();
      expect(getComputedStyle(view!.parentElement!).flexDirection).toBe('column');
    });

    // Crossing one frame adds or removes the picker, which changes the tree shape
    // and remounts the editor. The view mode lives in the panel so it survives.
    describe('keeps the editor view mode when the query count changes', () => {
      const frames = (count: number) =>
        Array.from({ length: count }, (_, i) =>
          toDataFrame({ name: `Frame ${i}`, fields: [{ name: 'host', values: [`web-${i}`] }] })
        );

      const editing = (props: Props) => (
        <PanelContextProvider value={{ app: CoreApp.PanelEditor } as PanelContext}>
          <TextNGPanel {...props} />
        </PanelContextProvider>
      );

      it.each([
        ['a query is added', 1, 2],
        ['a query is removed', 2, 1],
        ['the picker stays visible', 2, 3],
      ])('when %s', async (_name, from, to) => {
        replaceVariablesMock.mockImplementation((str: string) => str);
        const props = createProps(replaceVariablesMock, {
          data: createData(frames(from)),
          options: { content: 'hello', mode: TextMode.Markdown },
        });

        const { rerender } = render(editing(props));
        expect(await screen.findByTestId('TextNGEditor')).toBeInTheDocument();

        await userEvent.click(screen.getByRole('radio', { name: 'Split' }));
        expect(screen.getByRole('radio', { name: 'Split' })).toBeChecked();

        rerender(editing(Object.assign({}, props, { data: createData(frames(to)) })));

        expect(await screen.findByTestId('TextNGEditor')).toBeInTheDocument();
        expect(screen.getByRole('radio', { name: 'Split' })).toBeChecked();
      });
    });
  });

  describe('frame fill', () => {
    const frameProps = () => jest.mocked(SandboxFrame).mock.calls.at(-1)![0];

    it('stretches the frame to the measured panel box so positioned content lays out against the panel', async () => {
      replaceVariablesMock.mockReturnValue('hello');
      await setup(
        Object.assign({}, defaultProps, { options: { content: 'hello', mode: TextMode.Markdown } }),
        CoreApp.Dashboard
      );

      await waitFor(() => expect(frameProps().minHeight).toBe(500));
    });

    it('lets a fit-content panel size to its content instead of a panel box', async () => {
      replaceVariablesMock.mockReturnValue('hello');
      await setup(
        Object.assign({}, defaultProps, { fitContent: true, options: { content: 'hello', mode: TextMode.Markdown } }),
        CoreApp.Dashboard
      );

      await act(async () => {});
      expect(frameProps().minHeight).toBeUndefined();
    });
  });

  describe('fit content', () => {
    it('does not apply size containment to markdown content when fitContent is set', async () => {
      replaceVariablesMock.mockReturnValueOnce('hello');
      const props = Object.assign({}, defaultProps, {
        fitContent: true,
        options: { content: 'hello', mode: TextMode.Markdown },
      });

      await setup(props, CoreApp.Dashboard);

      let view: HTMLElement | null = screen.getByTestId('TextNGPanel-converted-content');
      while (view) {
        expect(getComputedStyle(view).contain).not.toBe('strict');
        view = view.parentElement;
      }
    });

    it.each([
      ['auto', 'line 1\nline 2\nline 3', true],
      ['100%', 'line 1\nline 2\nline 3', false],
    ])('gives the code view a height of %s when fitContent is %s', async (expectedHeight, contentTest, fitContent) => {
      replaceVariablesMock.mockReturnValueOnce(contentTest);
      const props = Object.assign({}, defaultProps, {
        fitContent,
        options: { content: contentTest, mode: TextMode.Code },
      });

      await setup(props, CoreApp.Dashboard);

      expect(await screen.findByRole('textbox')).toHaveAttribute('data-height', expectedHeight);
    });

    it('ignores fitContent while the panel is being edited', async () => {
      const frames = [
        toDataFrame({ name: 'Frame A', fields: [{ name: 'host', values: ['web-1'] }] }),
        toDataFrame({ name: 'Frame B', fields: [{ name: 'host', values: ['web-2'] }] }),
      ];
      const props = createProps(replaceVariablesMock, {
        fitContent: true,
        data: createData(frames),
        options: { content: '# Hello', mode: TextMode.Markdown },
      });

      await setup(props, CoreApp.PanelEditor);

      // The editing surface keeps its bounded, scrollable layout: some ancestor
      // is still stretched to fill the panel instead of sizing to content.
      let ancestor: HTMLElement | null = await screen.findByTestId('TextNGEditor');
      while (ancestor && getComputedStyle(ancestor).height !== '100%') {
        ancestor = ancestor.parentElement;
      }
      expect(ancestor).not.toBeNull();
    });
  });

  describe('refresh lifecycle', () => {
    beforeEach(() => {
      jest.useFakeTimers();
    });

    afterEach(() => {
      jest.useRealTimers();
    });

    const viewing = (props: Props) => (
      <PanelContextProvider value={{ app: CoreApp.Dashboard } as PanelContext}>
        <TextNGPanel {...props} />
      </PanelContextProvider>
    );

    const html = () => screen.getByTestId('TextNGPanel-converted-content').innerHTML;

    it('re-renders the content when new query data arrives', async () => {
      const props = createProps((target) => target, {
        data: createData([toDataFrame({ fields: [{ name: 'host', values: ['web-1'] }] })]),
        options: { content: '{{#each data}}{{host}}{{/each}}', mode: TextMode.Markdown },
      });

      const { rerender } = render(viewing(props));
      await act(async () => {});
      expect(html()).toContain('web-1');

      const refreshed = Object.assign({}, props, {
        data: createData([toDataFrame({ fields: [{ name: 'host', values: ['web-2'] }] })]),
      });
      rerender(viewing(refreshed));
      await act(async () => {});

      expect(html()).toContain('web-2');
      expect(html()).not.toContain('web-1');
    });

    it('renders the new template when its source changes', async () => {
      const props = createProps((target) => target, {
        options: { content: 'first', mode: TextMode.Markdown },
      });

      const { rerender } = render(viewing(props));
      await act(async () => {});
      expect(html()).toContain('first');

      rerender(viewing(Object.assign({}, props, { options: { ...props.options, content: 'second' } })));

      await waitFor(() => expect(html()).toContain('second'));
    });

    // Both passes cut on the ceiling, so the output is byte-identical and only the flag moves.
    it('shows the truncation notice when a refresh crosses the ceiling without changing the output', async () => {
      const dataOf = (length: number) =>
        createData([toDataFrame({ fields: [{ name: 'n', values: ['x'.repeat(length)] }] })]);
      const props = createProps((target) => target, {
        data: dataOf(MAX_RENDERED_CHARS),
        options: { content: '{{#each data}}{{n}}{{/each}}', mode: TextMode.HTML },
      });

      const { rerender } = render(viewing(props));
      await act(async () => {});
      const before = html();
      expect(screen.queryByTestId(TRUNCATION_NOTICE_TEST_ID)).not.toBeInTheDocument();

      rerender(viewing(Object.assign({}, props, { data: dataOf(MAX_RENDERED_CHARS + 1) })));
      await act(async () => {});

      expect(html()).toBe(before);
      expect(screen.getByTestId(TRUNCATION_NOTICE_TEST_ID)).toBeInTheDocument();
    });

    it('re-renders the content when a referenced variable changes', async () => {
      let value = 'first';
      const props = createProps((target) => target.replace('${host}', value), {
        options: { content: '${host}', mode: TextMode.Markdown },
      });

      const { rerender } = render(viewing(props));
      await act(async () => {});
      expect(html()).toContain('first');

      value = 'second';
      rerender(viewing(Object.assign({}, props, { renderCounter: props.renderCounter + 1 })));
      await act(async () => {});

      await waitFor(() => expect(html()).toContain('second'));
      expect(html()).not.toContain('first');
    });

    it('re-colors display values when the field configuration changes', async () => {
      const theme = createTheme();
      const withBaseColor = (color: string) =>
        createData(
          applyFieldOverrides({
            data: [toDataFrame({ fields: [{ name: 'cpu', type: FieldType.number, values: [84] }] })],
            fieldConfig: {
              defaults: { thresholds: { mode: ThresholdsMode.Absolute, steps: [{ value: -Infinity, color }] } },
              overrides: [],
            },
            replaceVariables: (value) => value,
            theme,
            timeZone: 'utc',
          })
        );
      const props = createProps((target) => target, {
        data: withBaseColor('green'),
        options: {
          content: '{{#each data}}<b style="color:{{display "cpu" "color"}}">{{display "cpu"}}</b>{{/each}}',
          mode: TextMode.HTML,
        },
      });

      const { rerender } = render(viewing(props));
      await act(async () => {});
      expect(screen.getByText('84')).toHaveStyle({ color: theme.visualization.getColorByName('green') });

      rerender(viewing(Object.assign({}, props, { data: withBaseColor('red') })));
      await act(async () => {});

      expect(screen.getByText('84')).toHaveStyle({ color: theme.visualization.getColorByName('red') });
    });

    describe('with a ${__theme} macro', () => {
      const originalTheme = config.theme2;
      const dark = createTheme({ colors: { mode: 'dark' } });
      const light = createTheme({ colors: { mode: 'light' } });

      // The app's ThemeProvider updates config.theme2 before its children render.
      const themed = (theme: GrafanaTheme2, props: Props) => {
        config.theme2 = theme;
        return <ThemeContext.Provider value={theme}>{viewing(props)}</ThemeContext.Provider>;
      };

      afterEach(() => {
        config.theme2 = originalTheme;
      });

      it('re-renders the content with the new theme tokens when the theme changes', async () => {
        const props = createProps(
          (target) => target.replace('${__theme.colors.text.primary}', () => config.theme2.colors.text.primary),
          {
            options: { content: '<span style="color: ${__theme.colors.text.primary}">hi</span>', mode: TextMode.HTML },
          }
        );

        const { rerender } = render(themed(dark, props));
        await act(async () => {});
        expect(screen.getByText('hi')).toHaveStyle({ color: dark.colors.text.primary });

        rerender(themed(light, props));
        await act(async () => {});

        expect(screen.getByText('hi')).toHaveStyle({ color: light.colors.text.primary });
      });
    });
  });

  describe('mermaid', () => {
    const fence = '```mermaid\ngraph TD; A-->B;\n```';

    it('sends a Mermaid fence and its rendering configuration to the iframe', async () => {
      replaceVariablesMock.mockImplementation((str: string) => str);
      await setup(
        Object.assign({}, defaultProps, { options: { content: fence, mode: TextMode.Markdown } }),
        CoreApp.Dashboard
      );

      const content = screen.getByTestId('TextNGPanel-converted-content');
      expect(content.querySelector('code.language-mermaid')).toHaveTextContent('graph TD; A-->B;');
      expect(jest.mocked(SandboxFrame).mock.calls.at(-1)![0].mermaid).toMatchObject({
        securityLevel: 'strict',
        htmlLabels: false,
      });
    });
  });

  it('keeps consent for a repeated copy to that copy, not every copy of the panel', async () => {
    const origin = 'https://images.example.com';
    const request: DataQueryRequest = {
      app: CoreApp.Dashboard,
      dashboardUID: 'repeats',
      // A repeat clone shares `id` with its source, but the dashboard gives it its own id here.
      panelId: 1234,
      requestId: 'A',
      interval: '1s',
      intervalMs: 1000,
      range: getDefaultTimeRange(),
      scopedVars: {},
      targets: [],
      timezone: 'utc',
      startTime: 0,
    };
    const props = createProps((target) => target, {
      id: 3,
      data: { ...createData([toDataFrame({ fields: [] })]), request },
      options: { content: `<img src="${origin}/a.png">`, mode: TextMode.HTML },
    });
    await setup(props, CoreApp.Dashboard);
    const frame = () => jest.mocked(SandboxFrame).mock.calls.at(-1)![0];

    act(() => frame().onState({ status: 'ready', resources: [{ directive: 'img-src', origin, urls: [] }] }));
    expect(getBlockedSummary('repeats')).toEqual([expect.objectContaining({ origin, panelIds: [1234] })]);

    act(() => allowOrigins([{ origin, panelIds: [3] }], 'dashboard', 'repeats'));
    expect(frame().policy).not.toContain(origin);
    act(() => allowOrigins([{ origin, panelIds: [1234] }], 'dashboard', 'repeats'));
    expect(frame().policy).toContain(origin);
  });

  it('evaluates handlebars expressions against the query data', async () => {
    const series = [toDataFrame({ fields: [{ name: 'host', values: ['web-1', 'web-2'] }] })];
    const props = createProps((target) => target, {
      data: createData(series),
      options: { content: '{{#each data}}- {{host}}\n{{/each}}', mode: TextMode.Markdown },
    });

    await setup(props, CoreApp.Dashboard);

    const html = screen.getByTestId('TextNGPanel-converted-content').innerHTML;
    expect(html).toContain('web-1');
    expect(html).toContain('web-2');
  });

  it('shows an alert instead of the content when the handlebars template is broken', async () => {
    const props = createProps((target) => target, {
      options: { content: '{{#each data}}', mode: TextMode.Markdown },
    });

    await setup(props, CoreApp.Dashboard);

    expect(screen.getByTestId('TextNGPanel-error')).toHaveTextContent('QuickJS compile failed');
    expect(screen.queryByTestId('TextNGPanel-converted-content')).not.toBeInTheDocument();
  });

  describe('truncation notice', () => {
    /** A row wide enough to pass the character ceiling, if the template emits it. */
    async function setupWide(content: string) {
      const wide = toDataFrame({ fields: [{ name: 'n', values: ['x'.repeat(MAX_RENDERED_CHARS * 2)] }] });
      const props = createProps((target) => target, {
        data: createData([wide]),
        options: { content, mode: TextMode.HTML, renderMode: RenderMode.Once },
      });

      await setup(props, CoreApp.Dashboard);
    }

    it('says the render was cut short, and still shows what fit', async () => {
      await setupWide('<b>kept</b>\n{{#each data}}{{n}}{{/each}}');
      const footer = await screen.findByTestId(FOOTER_TEST_ID);

      expect(screen.getByText('kept')).toBeInTheDocument();
      expect(within(footer).getByTestId(TRUNCATION_NOTICE_TEST_ID)).toHaveTextContent('Content truncated');
    });

    it('stays quiet when the render fit under the ceiling', async () => {
      await setupWide('<b>kept</b>');

      expect(screen.getByText('kept')).toBeInTheDocument();
      expect(screen.queryByTestId(TRUNCATION_NOTICE_TEST_ID)).not.toBeInTheDocument();
    });
  });
});
