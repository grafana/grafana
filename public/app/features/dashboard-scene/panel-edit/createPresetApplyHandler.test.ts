import { type FieldConfigSource, type PanelPluginVisualizationSuggestion } from '@grafana/data';
import { type VizPanel } from '@grafana/scenes';

import { edit } from '../actions/utils/edit';

import { createPresetApplyHandler } from './createPresetApplyHandler';

jest.mock('../actions/utils/edit', () => ({
  edit: jest.fn(),
}));

jest.mock('@grafana/scenes', () => ({
  ...jest.requireActual('@grafana/scenes'),
}));

const mockEdit = jest.mocked(edit);

function buildPanel(
  fieldConfig: FieldConfigSource = { defaults: { custom: {} }, overrides: [] },
  options: Record<string, unknown> = {}
) {
  return {
    state: { fieldConfig, options },
    onFieldConfigChange: jest.fn(),
    onOptionsChange: jest.fn(),
  } as unknown as VizPanel;
}

function buildPreset(overrides: Partial<PanelPluginVisualizationSuggestion> = {}): PanelPluginVisualizationSuggestion {
  return {
    pluginId: 'timeseries',
    name: 'Smooth',
    hash: 'smooth-hash',
    options: {},
    fieldConfig: { defaults: { custom: { lineWidth: 1 } }, overrides: [] },
    ...overrides,
  };
}

describe('createPresetApplyHandler', () => {
  beforeEach(() => {
    jest.clearAllMocks();
  });

  it('returns a function', () => {
    expect(typeof createPresetApplyHandler(buildPanel())).toBe('function');
  });

  it('calls edit with a description', () => {
    const panel = buildPanel();
    createPresetApplyHandler(panel)(buildPreset(), panel.state.fieldConfig);

    expect(mockEdit).toHaveBeenCalledWith(expect.objectContaining({ description: expect.any(String) }));
  });

  it('only records changes after merging a partial preset with existing options and field overrides', () => {
    const panel = buildPanel(
      {
        defaults: { unit: 'bytes', custom: { lineWidth: 1, axisPlacement: 'right' } },
        overrides: [{ matcher: { id: 'byName', options: 'A' }, properties: [{ id: 'decimals', value: 2 }] }],
      },
      { legend: { showLegend: true, placement: 'right', calcs: ['max'] } }
    );
    const apply = createPresetApplyHandler(panel);
    apply(buildPreset({ options: { legend: { showLegend: true } } }), panel.state.fieldConfig);
    expect(mockEdit).not.toHaveBeenCalled();

    apply(buildPreset({ options: { legend: { showLegend: false, calcs: [] } } }), panel.state.fieldConfig);
    const [action] = mockEdit.mock.calls[0];
    action.perform();
    expect(panel.onOptionsChange).toHaveBeenCalledWith(
      { legend: { showLegend: false, placement: 'right', calcs: [] } },
      true
    );
    action.undo();
    expect(panel.onOptionsChange).toHaveBeenLastCalledWith(
      { legend: { showLegend: true, placement: 'right', calcs: ['max'] } },
      true
    );
    expect(panel.onFieldConfigChange).not.toHaveBeenCalled();
  });

  describe('perform - merges preset on top of current panel config', () => {
    it('applies preset custom fields over panel custom fields', () => {
      const panel = buildPanel({ defaults: { custom: { lineWidth: 3 } }, overrides: [] });
      const preset = buildPreset({ fieldConfig: { defaults: { custom: { lineWidth: 1 } }, overrides: [] } });
      mockEdit.mockImplementation(({ perform }) => perform());

      createPresetApplyHandler(panel)(preset, panel.state.fieldConfig);

      expect(panel.onFieldConfigChange).toHaveBeenCalledWith(
        expect.objectContaining({
          defaults: expect.objectContaining({ custom: expect.objectContaining({ lineWidth: 1 }) }),
        }),
        true
      );
    });

    it('preserves panel custom fields not defined in the preset', () => {
      const panel = buildPanel({ defaults: { custom: { lineWidth: 3, axisPlacement: 'right' } }, overrides: [] });
      const preset = buildPreset({ fieldConfig: { defaults: { custom: { lineWidth: 1 } }, overrides: [] } });
      mockEdit.mockImplementation(({ perform }) => perform());

      createPresetApplyHandler(panel)(preset, panel.state.fieldConfig);

      expect(panel.onFieldConfigChange).toHaveBeenCalledWith(
        expect.objectContaining({
          defaults: expect.objectContaining({ custom: expect.objectContaining({ axisPlacement: 'right' }) }),
        }),
        true
      );
    });

    it('clears stacking when the preset explicitly resets it', () => {
      const panel = buildPanel({
        defaults: { custom: { lineWidth: 3, stacking: { mode: 'normal', group: 'A' } } },
        overrides: [],
      });
      const preset = buildPreset({
        fieldConfig: { defaults: { custom: { lineWidth: 1, stacking: { mode: 'none', group: 'A' } } }, overrides: [] },
      });
      mockEdit.mockImplementation(({ perform }) => perform());

      createPresetApplyHandler(panel)(preset, panel.state.fieldConfig);

      expect(panel.onFieldConfigChange).toHaveBeenCalledWith(
        expect.objectContaining({
          defaults: expect.objectContaining({
            custom: expect.objectContaining({ stacking: { mode: 'none', group: 'A' } }),
          }),
        }),
        true
      );
    });

    it('preserves non-custom panel defaults (unit, thresholds, etc.)', () => {
      const panel = buildPanel({
        defaults: { custom: {}, unit: 'bytes', min: 0 },
        overrides: [],
      });
      const preset = buildPreset({ fieldConfig: { defaults: { custom: { lineWidth: 1 } }, overrides: [] } });
      mockEdit.mockImplementation(({ perform }) => perform());

      createPresetApplyHandler(panel)(preset, panel.state.fieldConfig);

      expect(panel.onFieldConfigChange).toHaveBeenCalledWith(
        expect.objectContaining({
          defaults: expect.objectContaining({ unit: 'bytes', min: 0 }),
        }),
        true
      );
    });

    it('preserves panel overrides', () => {
      const override = { matcher: { id: 'byName', options: 'A' }, properties: [{ id: 'decimals', value: 2 }] };
      const panel = buildPanel({ defaults: { custom: {} }, overrides: [override] });
      const preset = buildPreset({ fieldConfig: { defaults: { custom: { lineWidth: 1 } }, overrides: [] } });
      mockEdit.mockImplementation(({ perform }) => perform());

      createPresetApplyHandler(panel)(preset, panel.state.fieldConfig);

      expect(panel.onFieldConfigChange).toHaveBeenCalledWith(expect.objectContaining({ overrides: [override] }), true);
    });

    it('applies preset color when the preset defines one', () => {
      const panel = buildPanel({ defaults: { custom: {} }, overrides: [] });
      const presetColor = { mode: 'palette-classic' as const };
      const preset = buildPreset({
        fieldConfig: { defaults: { custom: { lineWidth: 1 }, color: presetColor }, overrides: [] },
      });
      mockEdit.mockImplementation(({ perform }) => perform());

      createPresetApplyHandler(panel)(preset, panel.state.fieldConfig);

      expect(panel.onFieldConfigChange).toHaveBeenCalledWith(
        expect.objectContaining({
          defaults: expect.objectContaining({ color: presetColor }),
        }),
        true
      );
    });

    it('preserves panel color when the preset does not define one', () => {
      const panelColor = { mode: 'fixed' as const, fixedColor: 'red' };
      const panel = buildPanel({ defaults: { custom: {}, color: panelColor }, overrides: [] });
      const preset = buildPreset({ fieldConfig: { defaults: { custom: { lineWidth: 1 } }, overrides: [] } });
      mockEdit.mockImplementation(({ perform }) => perform());

      createPresetApplyHandler(panel)(preset, panel.state.fieldConfig);

      expect(panel.onFieldConfigChange).toHaveBeenCalledWith(
        expect.objectContaining({
          defaults: expect.objectContaining({ color: panelColor }),
        }),
        true
      );
    });
  });

  describe('undo', () => {
    it('restores the previous fieldConfig', () => {
      const prevFieldConfig: FieldConfigSource = { defaults: { custom: { lineWidth: 2 } }, overrides: [] };
      const panel = buildPanel(prevFieldConfig);
      mockEdit.mockImplementation(({ undo }) => undo());

      createPresetApplyHandler(panel)(buildPreset(), prevFieldConfig);

      expect(panel.onFieldConfigChange).toHaveBeenCalledWith(prevFieldConfig, true);
    });
  });
});
