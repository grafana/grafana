import { act, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { render } from 'test/test-utils';

import { standardEditorsRegistry } from '@grafana/data';
import { FlagKeys } from '@grafana/runtime/internal';
import { GraphDrawStyle, TableCellDisplayMode, type TableSparklineCellOptions } from '@grafana/schema';
import { mockComboboxRect } from '@grafana/test-utils';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { getAllOptionEditors } from 'app/core/components/OptionsUI/registry';

import { getSparklineCellOptionTitles, SparklineCellOptionsEditor } from './SparklineCellOptionsEditor';

// the graph field-config editors this component lists resolve standard option
// editors from this registry; the panel framework normally initialises it
standardEditorsRegistry.setInit(getAllOptionEditors);
mockComboboxRect();

async function setup(cellOptions: Partial<TableSparklineCellOptions> = {}) {
  const onChange = jest.fn();
  // Registry editors are lazy, so let them resolve before the test asserts
  await act(async () => {
    render(
      <SparklineCellOptionsEditor
        cellOptions={{ type: TableCellDisplayMode.Sparkline, ...cellOptions }}
        onChange={onChange}
      />
    );
  });
  return { onChange };
}

describe('SparklineCellOptionsEditor', () => {
  it('renders the "Hide value" control it adds on top of the graph config', async () => {
    await setup();
    expect(screen.getByLabelText('Hide value')).toBeInTheDocument();
  });

  it('forwards a changed option while preserving the existing cell options', async () => {
    const { onChange } = await setup({ lineWidth: 5 });
    await userEvent.click(screen.getByLabelText('Hide value'));
    expect(onChange).toHaveBeenCalledWith(expect.objectContaining({ lineWidth: 5, hideValue: true }));
  });

  describe('Time range selection', () => {
    afterEach(() => setTestFlags({}));

    it.each([false, true])('gates time selection with table.refresh=%s', async (enabled) => {
      setTestFlags({ [FlagKeys.TableRefresh]: enabled });
      const { onChange } = await setup({ lineWidth: 5 });
      expect(screen.getByLabelText('Hide value')).toBeInTheDocument();
      if (enabled) {
        await userEvent.click(screen.getByLabelText('Enable time range selection'));
        expect(onChange).toHaveBeenCalledWith({
          type: TableCellDisplayMode.Sparkline,
          lineWidth: 5,
          selectTimeRange: true,
        });
      } else {
        expect(screen.queryByLabelText('Enable time range selection')).not.toBeInTheDocument();
      }
    });
  });

  describe('Show hover tooltip', () => {
    afterEach(() => {
      setTestFlags({});
    });

    it.each([false, undefined])('hides the option when the feature flag is %s', async (enabled) => {
      setTestFlags(enabled === undefined ? {} : { [FlagKeys.TableRefresh]: enabled });
      await setup();
      expect(screen.getByLabelText('Hide value')).toBeInTheDocument();
      expect(screen.queryByLabelText('Show hover tooltip')).not.toBeInTheDocument();
    });

    it('shows the option when the feature flag is enabled', async () => {
      setTestFlags({ [FlagKeys.TableRefresh]: true });
      await setup();
      expect(screen.getByLabelText('Show hover tooltip')).toBeInTheDocument();
    });

    it('forwards the toggle while preserving existing cell options', async () => {
      setTestFlags({ [FlagKeys.TableRefresh]: true });
      const { onChange } = await setup({ lineWidth: 5 });
      await userEvent.click(screen.getByLabelText('Show hover tooltip'));
      expect(onChange).toHaveBeenCalledWith(expect.objectContaining({ lineWidth: 5, showTooltip: true }));
    });
  });

  // barAlignment only applies to the Bars draw style. Query by the field's label
  // text (not getByLabelText): a wrapped radiogroup editor has no label association,
  // so getByLabelText would be null whether the option is shown or hidden.
  it('shows the bar-alignment option for the Bars draw style', async () => {
    await setup({ drawStyle: GraphDrawStyle.Bars });
    expect(screen.getByText('Bar alignment')).toBeInTheDocument();
  });

  it('hides the bar-alignment option for non-Bars draw styles', async () => {
    await setup({ drawStyle: GraphDrawStyle.Line });
    expect(screen.queryByText('Bar alignment')).not.toBeInTheDocument();
  });
});

// The options-pane search keywords must cover everything the editor CAN render,
// including sub-options that only appear under non-default config.
describe('getSparklineCellOptionTitles', () => {
  it('indexes the bar-alignment option although the default draw style hides it', () => {
    expect(getSparklineCellOptionTitles()).toContain('Bar alignment');
  });
});
