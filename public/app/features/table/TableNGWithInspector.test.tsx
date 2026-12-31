import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Point } from 'ol/geom';
import { fromLonLat } from 'ol/proj';

import { createDataFrame, type DataFrame, FieldType } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { mockBoundingClientRect } from '@grafana/test-utils';
import { TableNG } from '@grafana/ui/unstable';

import { TableNGWithInspector } from './TableNGWithInspector';

jest.mock('@grafana/ui/unstable', () => {
  const actual = jest.requireActual('@grafana/ui/unstable');
  return { ...actual, TableNG: jest.fn(actual.TableNG) };
});

const inspectButton = selectors.components.Panels.Visualization.TableNG.cellActions.inspectButton;
const display = (value: unknown) => ({ text: String(value), numeric: NaN });

const createFrame = (value: unknown, type = FieldType.string): DataFrame =>
  createDataFrame({
    fields: [{ name: 'message', type, values: [value], config: { custom: { inspect: true } }, display }],
  });

const createNestedFrame = (frame: DataFrame): DataFrame =>
  createDataFrame({
    meta: { custom: { expandAllRows: true } },
    fields: [
      { name: 'parent', type: FieldType.string, values: ['parent'], display },
      { name: 'nested', type: FieldType.nestedFrames, values: [[frame]] },
    ],
  });

const JSON_VALUE = '{"region":"eu"}';

describe('TableNGWithInspector', () => {
  const user = userEvent.setup();

  beforeAll(() => {
    mockBoundingClientRect({ width: 800, height: 600 });
  });

  it.each([
    { layout: 'flat', data: createFrame(JSON_VALUE) },
    { layout: 'nested', data: createNestedFrame(createFrame(JSON_VALUE)) },
  ])('opens a single CodeMirror inspector for a $layout table and closes it', async ({ data }) => {
    render(<TableNGWithInspector data={data} width={800} height={600} autoDetectJsonEnabled />);
    await user.click(screen.getByTestId(inspectButton));

    expect(await screen.findByRole('textbox', { name: 'Inspect value' })).toHaveTextContent('{ "region": "eu"}');
    expect(screen.getAllByRole('dialog')).toHaveLength(1);
    expect(screen.getByRole('tab', { name: 'Code editor' })).toHaveAttribute('aria-selected', 'true');

    await user.click(screen.getByRole('button', { name: 'Close' }));
    expect(screen.getByTestId(inspectButton)).toBeInTheDocument();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('shows a geometry as WKT outside the OpenLayers context of the table', async () => {
    const data = createFrame(new Point(fromLonLat([-74.0445, 40.6892])), FieldType.geo);
    render(<TableNGWithInspector data={data} width={800} height={600} />);
    const wkt = 'POINT(-74.0445 40.68919999999997)';
    await screen.findByRole('gridcell', { name: wkt });
    await user.click(screen.getByTestId(inspectButton));

    expect(await screen.findByRole('textbox', { name: 'Inspect value' })).toHaveTextContent(wkt);
    await user.click(screen.getByRole('tab', { name: 'Plain text' }));
    expect(screen.getByRole('dialog').querySelector('pre')).toHaveTextContent(wkt);
  });

  it('does not render the table again when the inspector opens and closes', async () => {
    render(<TableNGWithInspector data={createFrame('hello')} width={800} height={600} />);
    jest.mocked(TableNG).mockClear();

    await user.click(screen.getByTestId(inspectButton));
    expect(screen.getByRole('dialog', { name: 'Inspect value' })).toHaveTextContent('hello');
    await user.click(screen.getByRole('button', { name: 'Close' }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(TableNG).not.toHaveBeenCalled();
  });
});
