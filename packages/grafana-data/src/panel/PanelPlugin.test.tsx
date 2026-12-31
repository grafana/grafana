import { createDataFrame } from '../dataframe/processDataFrame';
import { identityOverrideProcessor } from '../field/overrides/processors';
import {
  type StandardEditorsRegistryItem,
  standardEditorsRegistry,
  standardFieldConfigEditorRegistry,
} from '../field/standardFieldConfigEditorRegistry';
import { FieldType } from '../types/dataFrame';
import { FieldConfigProperty, type FieldConfigPropertyItem } from '../types/fieldOverrides';
import { type PanelMigrationModel } from '../types/panel';
import { VisualizationSuggestionsBuilder, VisualizationSuggestionScore } from '../types/suggestions';
import { PanelOptionsEditorBuilder } from '../utils/OptionsUIBuilders';

import { PanelPlugin } from './PanelPlugin';
import { getPanelDataSummary } from './suggestions/getPanelDataSummary';

describe('PanelPlugin', () => {
  describe('declarative options', () => {
    beforeAll(() => {
      standardFieldConfigEditorRegistry.setInit(() => {
        return [
          {
            id: FieldConfigProperty.Min,
            path: 'min',
          },
          {
            id: FieldConfigProperty.Max,
            path: 'max',
          },
        ] as FieldConfigPropertyItem[];
      });
      standardEditorsRegistry.setInit(() => {
        return [
          {
            id: 'number',
          },
        ] as StandardEditorsRegistryItem[];
      });
    });

    test('field config UI API', () => {
      const panel = new PanelPlugin(() => {
        return <div>Panel</div>;
      });

      panel.useFieldConfig({
        useCustomConfig: (builder) => {
          builder.addCustomEditor({
            id: 'custom',
            path: 'custom',
            name: 'Custom',
            description: 'Custom field config property description',
            // eslint-disable-next-line react/display-name
            editor: () => <div>Editor</div>,
            // eslint-disable-next-line react/display-name
            override: () => <div>Editor</div>,
            process: identityOverrideProcessor,
            settings: {},
            shouldApply: () => true,
          });
        },
      });

      expect(panel.fieldConfigRegistry.list()).toHaveLength(3);
    });

    test('options UI API', () => {
      const panel = new PanelPlugin(() => {
        return <div>Panel</div>;
      });

      panel.setPanelOptions((builder) => {
        builder.addCustomEditor({
          id: 'option',
          path: 'option',
          name: 'Option editor',
          description: 'Option editor description',
          // eslint-disable-next-line react/display-name
          editor: () => <div>Editor</div>,
          settings: {},
        });
      });

      const supplier = panel.getPanelOptionsSupplier();
      expect(supplier).toBeDefined();

      const builder = new PanelOptionsEditorBuilder();
      supplier(builder, { data: [] });
      expect(builder.getItems()).toHaveLength(1);
    });
  });

  describe('default options', () => {
    describe('panel options', () => {
      test('default values', () => {
        const panel = new PanelPlugin(() => {
          return <div>Panel</div>;
        });

        panel.setPanelOptions((builder) => {
          builder
            .addNumberInput({
              path: 'numericOption',
              name: 'Option editor',
              description: 'Option editor description',
              defaultValue: 10,
            })
            .addNumberInput({
              path: 'numericOptionNoDefault',
              name: 'Option editor',
              description: 'Option editor description',
            })
            .addCustomEditor({
              id: 'customOption',
              path: 'customOption',
              name: 'Option editor',
              description: 'Option editor description',
              // eslint-disable-next-line react/display-name
              editor: () => <div>Editor</div>,
              settings: {},
              defaultValue: { value: 'Custom default value' },
            });
        });

        const expectedDefaults = {
          numericOption: 10,
          customOption: { value: 'Custom default value' },
        };

        expect(panel.defaults).toEqual(expectedDefaults);
      });

      test('default values for nested paths', () => {
        const panel = new PanelPlugin(() => {
          return <div>Panel</div>;
        });

        panel.setPanelOptions((builder) => {
          builder.addNumberInput({
            path: 'numericOption.nested',
            name: 'Option editor',
            description: 'Option editor description',
            defaultValue: 10,
          });
        });

        const expectedDefaults = {
          numericOption: { nested: 10 },
        };

        expect(panel.defaults).toEqual(expectedDefaults);
      });
    });

    describe('field config options', () => {
      test('default values', () => {
        const panel = new PanelPlugin(() => {
          return <div>Panel</div>;
        });

        panel.useFieldConfig({
          useCustomConfig: (builder) => {
            builder
              .addNumberInput({
                path: 'numericOption',
                name: 'Option editor',
                description: 'Option editor description',
                defaultValue: 10,
              })
              .addNumberInput({
                path: 'numericOptionNoDefault',
                name: 'Option editor',
                description: 'Option editor description',
              })
              .addCustomEditor({
                id: 'customOption',
                path: 'customOption',
                name: 'Option editor',
                description: 'Option editor description',
                // eslint-disable-next-line react/display-name
                editor: () => <div>Editor</div>,
                // eslint-disable-next-line react/display-name
                override: () => <div>Override editor</div>,
                process: identityOverrideProcessor,
                shouldApply: () => true,
                settings: {},
                defaultValue: { value: 'Custom default value' },
              });
          },
        });

        const expectedDefaults = {
          numericOption: 10,
          customOption: { value: 'Custom default value' },
        };

        expect(panel.fieldConfigDefaults.defaults.custom).toEqual(expectedDefaults);
      });

      test('throw error with array fieldConfigs', () => {
        const panel = new PanelPlugin(() => {
          return <div>Panel</div>;
        });

        panel.useFieldConfig({
          useCustomConfig: (builder) => {
            builder.addCustomEditor({
              id: 'somethingUnique',
              path: 'numericOption[0]',
              name: 'Option editor',
              description: 'Option editor description',
              defaultValue: 10,
            } as FieldConfigPropertyItem);
          },
        });
        expect(() => panel.fieldConfigRegistry).toThrowErrorMatchingInlineSnapshot(
          `"[undefined] Field config paths do not support arrays: custom.somethingUnique"`
        );
      });

      test('default values for nested paths', () => {
        const panel = new PanelPlugin(() => {
          return <div>Panel</div>;
        });

        panel.useFieldConfig({
          useCustomConfig: (builder) => {
            builder.addNumberInput({
              path: 'numericOption.nested',
              name: 'Option editor',
              description: 'Option editor description',
              defaultValue: 10,
            });
          },
        });

        const expectedDefaults = {
          numericOption: { nested: 10 },
        };

        expect(panel.fieldConfigDefaults.defaults.custom).toEqual(expectedDefaults);
      });
    });

    describe('standard field config options', () => {
      test('standard config', () => {
        const panel = new PanelPlugin(() => {
          return <div>Panel</div>;
        });

        panel.useFieldConfig();
        expect(panel.fieldConfigRegistry.list()).toHaveLength(2);
      });

      test('disabling standard config properties', () => {
        const panel = new PanelPlugin(() => {
          return <div>Panel</div>;
        });

        panel.useFieldConfig({
          disableStandardOptions: [FieldConfigProperty.Min],
        });
        expect(panel.fieldConfigRegistry.list()).toHaveLength(1);
      });

      describe('default values', () => {
        test('setting default values', () => {
          const panel = new PanelPlugin(() => {
            return <div>Panel</div>;
          });

          panel.useFieldConfig({
            standardOptions: {
              [FieldConfigProperty.Max]: { defaultValue: 20 },
              [FieldConfigProperty.Min]: { defaultValue: 10 },
            },
          });

          expect(panel.fieldConfigRegistry.list()).toHaveLength(2);

          expect(panel.fieldConfigDefaults).toEqual({
            defaults: {
              min: 10,
              max: 20,
              custom: {},
            },
            overrides: [],
          });
        });

        it('should disable properties independently from the default values settings', () => {
          const panel = new PanelPlugin(() => {
            return <div>Panel</div>;
          });

          panel.useFieldConfig({
            standardOptions: {
              [FieldConfigProperty.Max]: { defaultValue: 20 },
            },
            disableStandardOptions: [FieldConfigProperty.Min],
          });

          expect(panel.fieldConfigRegistry.list()).toHaveLength(1);

          expect(panel.fieldConfigDefaults).toEqual({
            defaults: {
              max: 20,
              custom: {},
            },
            overrides: [],
          });
        });
      });
    });
  });

  describe('setMigrationHandler', () => {
    it('should handle synchronous migrations', () => {
      const panel = new PanelPlugin(() => <div>Panel</div>);
      const mockMigration = () => ({
        newOption: 'migrated',
      });

      panel.setMigrationHandler(mockMigration);

      const migrationModel: PanelMigrationModel = {
        id: 1,
        type: 'test-panel',
        options: { oldOption: 'value' },
        fieldConfig: { defaults: {}, overrides: [] },
        pluginVersion: '1.0.0',
      };

      expect(panel.onPanelMigration).toBeDefined();
      expect(panel.onPanelMigration!(migrationModel)).toEqual({
        newOption: 'migrated',
      });
    });

    it('should handle async migrations', async () => {
      const panel = new PanelPlugin(() => <div>Panel</div>);
      const mockAsyncMigration = async () => {
        return Promise.resolve({
          newOption: 'async-migrated',
        });
      };

      panel.setMigrationHandler(mockAsyncMigration);

      const migrationModel: PanelMigrationModel = {
        id: 1,
        type: 'test-panel',
        options: { oldOption: 'value' },
        fieldConfig: { defaults: {}, overrides: [] },
      };

      const result = await panel.onPanelMigration!(migrationModel);
      expect(result).toEqual({
        newOption: 'async-migrated',
      });
    });

    it('should handle complex panel migrations with advanced transformations', () => {
      const panel = new PanelPlugin(() => <div>Panel</div>);

      const mockMigration = (model: PanelMigrationModel) => {
        const { options, fieldConfig, title, id, type, pluginVersion } = model;

        //notice many of these migrations don't make sense in real code but are here
        //to make sure the attributes of the PanelMigrationModel are used and tested
        const baseMigration = {
          ...options,
          display: {
            ...options.display,
            mode: options.display?.type === 'legacy' ? 'modern' : options.display?.mode,
            title: title?.toLowerCase() ?? 'untitled',
            panelId: `${type}-${id}`,
          },
          thresholds: options.thresholds?.map((t: { value: string | number; color: string }) => ({
            ...t,
            value: typeof t.value === 'string' ? parseInt(t.value, 10) : t.value,
            // Use fieldConfig defaults for threshold colors if available
            color: fieldConfig.defaults?.color ?? t.color,
          })),
          metadata: {
            migrationVersion: pluginVersion ? `${pluginVersion} -> 2.0.0` : '2.0.0',
            migratedFields: Object.keys(fieldConfig.defaults ?? {}),
            overrideCount: fieldConfig.overrides?.length ?? 0,
          },
          // Merge custom field defaults into options
          customDefaults: fieldConfig.defaults?.custom ?? {},
          // Transform overrides into a map
          overrideMap: fieldConfig.overrides?.reduce(
            (acc, override) => ({
              ...acc,
              [override.matcher.id]: override.properties,
            }),
            {}
          ),
        };

        // Apply panel type specific migrations
        if (type.includes('visualization')) {
          return {
            ...baseMigration,
            visualizationSpecific: {
              enhanced: true,
              legacyFormat: false,
            },
          };
        }

        return baseMigration;
      };

      panel.setMigrationHandler(mockMigration);

      const complexModel: PanelMigrationModel = {
        id: 123,
        type: 'visualization-panel',
        title: 'Complex METRICS',
        pluginVersion: '1.0.0',
        options: {
          display: {
            type: 'legacy',
            showHeader: true,
          },
          thresholds: [
            { value: '90', color: 'red' },
            { value: '50', color: 'yellow' },
          ],
          queries: ['A', 'B'],
        },
        fieldConfig: {
          defaults: {
            color: { mode: 'thresholds' },
            custom: {
              lineWidth: 1,
              fillOpacity: 0.5,
            },
            mappings: [],
          },
          overrides: [
            {
              matcher: { id: 'byName', options: 'cpu' },
              properties: [{ id: 'color', value: 'red' }],
            },
            {
              matcher: { id: 'byValue', options: 'memory' },
              properties: [{ id: 'unit', value: 'bytes' }],
            },
          ],
        },
      };

      const result = panel.onPanelMigration!(complexModel);

      expect(result).toMatchObject({
        display: {
          mode: 'modern',
          showHeader: true,
          title: 'complex metrics',
          panelId: 'visualization-panel-123',
        },
        thresholds: [
          { value: 90, color: { mode: 'thresholds' } },
          { value: 50, color: { mode: 'thresholds' } },
        ],
        queries: ['A', 'B'],
        metadata: {
          migrationVersion: '1.0.0 -> 2.0.0',
          migratedFields: ['color', 'custom', 'mappings'],
          overrideCount: 2,
        },
        customDefaults: {
          lineWidth: 1,
          fillOpacity: 0.5,
        },
        overrideMap: {
          byName: [{ id: 'color', value: 'red' }],
          byValue: [{ id: 'unit', value: 'bytes' }],
        },
        visualizationSpecific: {
          enhanced: true,
          legacyFormat: false,
        },
      });
    });
  });

  describe('suggestions', () => {
    it('should register a suggestions supplier', () => {
      const panel = new PanelPlugin(() => <div>Panel</div>);
      panel.meta = panel.meta || {};
      panel.meta.id = 'test-panel';
      panel.meta.name = 'Test Panel';

      panel.setSuggestionsSupplier((ds) => {
        if (!ds.hasFieldType(FieldType.number)) {
          return;
        }

        return [
          {
            name: 'Number Panel',
            score: VisualizationSuggestionScore.Good,
          },
        ];
      });

      const suggestions = panel.getSuggestions(
        getPanelDataSummary([createDataFrame({ fields: [{ type: FieldType.number, name: 'Value' }] })])
      );
      expect(suggestions).toHaveLength(1);
      expect(suggestions![0].pluginId).toBe(panel.meta.id);
      expect(suggestions![0].name).toBe('Number Panel');

      expect(
        panel.getSuggestions(
          getPanelDataSummary([createDataFrame({ fields: [{ type: FieldType.string, name: 'Value' }] })])
        )
      ).toBeUndefined();
    });

    it('should not throw for the old syntax, but also should not register suggestions', () => {
      jest.spyOn(console, 'warn').mockImplementation();

      class DeprecatedSuggestionsSupplier {
        getSuggestionsForData(builder: VisualizationSuggestionsBuilder): void {
          const appender = builder.getListAppender({
            name: 'Deprecated Suggestion',
            pluginId: 'deprecated-plugin',
            options: {},
          });

          if (builder.dataSummary.hasNumberField) {
            appender.append({});
          }
        }
      }

      const panel = new PanelPlugin(() => <div>Panel</div>);

      expect(() => {
        panel.setSuggestionsSupplier(new DeprecatedSuggestionsSupplier());
      }).not.toThrow();
      expect(console.warn).toHaveBeenCalled();
      expect(
        panel.getSuggestions(
          getPanelDataSummary([
            createDataFrame({
              fields: [{ type: FieldType.number, name: 'Value', values: [1, 2, 3, 4, 5] }],
            }),
          ])
        )
      ).toBeUndefined();
    });

    it('should support the deprecated pattern of getSuggestionsSupplier with builder', () => {
      jest.spyOn(console, 'warn').mockImplementation();

      const panel = new PanelPlugin(() => <div>Panel</div>).setSuggestionsSupplier((ds) => {
        if (!ds.hasFieldType(FieldType.number)) {
          return;
        }

        return [
          {
            name: 'Number Panel',
            score: VisualizationSuggestionScore.Good,
          },
        ];
      });

      const oldSupplier = panel.getSuggestionsSupplier();
      const builder1 = new VisualizationSuggestionsBuilder([
        createDataFrame({ fields: [{ type: FieldType.number, name: 'Value' }] }),
      ]);
      oldSupplier.getSuggestionsForData(builder1);
      const suggestions1 = builder1.getList();
      expect(suggestions1).toHaveLength(1);
      expect(suggestions1![0].pluginId).toBe(panel.meta.id);
      expect(suggestions1![0].name).toBe('Number Panel');

      const builder2 = new VisualizationSuggestionsBuilder([
        createDataFrame({ fields: [{ type: FieldType.string, name: 'Value' }] }),
      ]);
      oldSupplier.getSuggestionsForData(builder2);
      const suggestions2 = builder2.getList();
      expect(suggestions2).toHaveLength(0);
    });
  });
  describe('system transformations', () => {
    afterEach(() => {
      jest.restoreAllMocks();
    });

    it('returns no transformations when the plugin registered none', () => {
      const panel = new PanelPlugin(() => <div />);

      expect(panel.getSystemTransformations({ series: [] })).toEqual({ prepend: [], append: [] });
    });

    it('is chainable and passes the query result frames to the supplier', () => {
      const supplier = jest.fn().mockReturnValue([{ id: 'extractFields', options: {} }]);
      const panel = new PanelPlugin(() => <div />);

      expect(panel.setSystemTransformations(supplier)).toBe(panel);

      const series = [createDataFrame({ fields: [{ type: FieldType.number, name: 'Value' }] })];
      panel.getSystemTransformations({ series });

      expect(supplier).toHaveBeenCalledWith({ series });
    });

    it('runs the supplier on every call, leaving memoization to the caller', () => {
      const supplier = jest.fn().mockReturnValue([{ id: 'reduce', options: {} }]);
      const panel = new PanelPlugin(() => <div />).setSystemTransformations(supplier);
      const series = [createDataFrame({ fields: [{ type: FieldType.number, name: 'Value' }] })];

      panel.getSystemTransformations({ series });
      panel.getSystemTransformations({ series });

      // Same frames both times. The dashboard pipeline caches the result against that array, and
      // that cache is only correct while this layer does no caching of its own.
      expect(supplier).toHaveBeenCalledTimes(2);
    });

    it('treats an undefined result from the supplier as no transformations', () => {
      const panel = new PanelPlugin(() => <div />).setSystemTransformations(() => undefined);

      expect(panel.getSystemTransformations({ series: [] })).toEqual({ prepend: [], append: [] });
    });

    it('treats an array result as prepended transformations', () => {
      const panel = new PanelPlugin(() => <div />).setSystemTransformations(() => [{ id: 'reduce', options: {} }]);

      expect(panel.getSystemTransformations({ series: [] })).toEqual({
        prepend: [{ id: 'reduce', options: {} }],
        append: [],
      });
    });

    it('accepts explicit prepend and append groups', () => {
      const panel = new PanelPlugin(() => <div />).setSystemTransformations(() => ({
        prepend: [{ id: 'extractFields', options: {} }],
        append: [{ id: 'reduce', options: {} }],
      }));

      expect(panel.getSystemTransformations({ series: [] })).toEqual({
        prepend: [{ id: 'extractFields', options: {} }],
        append: [{ id: 'reduce', options: {} }],
      });
    });

    it('fills in the group the supplier omitted', () => {
      const panel = new PanelPlugin(() => <div />).setSystemTransformations(() => ({
        append: [{ id: 'reduce', options: {} }],
      }));

      expect(panel.getSystemTransformations({ series: [] })).toEqual({
        prepend: [],
        append: [{ id: 'reduce', options: {} }],
      });
    });

    it('reports no registered transformations before a supplier is set', () => {
      const panel = new PanelPlugin(() => <div />);

      expect(panel.hasSystemTransformations()).toBe(false);
    });

    it('falls back to no transformations when the supplier throws', () => {
      jest.spyOn(console, 'error').mockImplementation();
      const panel = new PanelPlugin(() => <div />).setSystemTransformations(() => {
        throw new Error('boom');
      });

      // The pipeline runs this inside a data operator and the editor inside a render, so a throw
      // that escapes here errors the panel's data or takes down the edit pane.
      expect(() => panel.getSystemTransformations({ series: [] })).not.toThrow();
      expect(panel.getSystemTransformations({ series: [] })).toEqual({ prepend: [], append: [] });
    });

    it('reports a throwing supplier once, not on every call', () => {
      const errorSpy = jest.spyOn(console, 'error').mockImplementation();
      const panel = new PanelPlugin(() => <div />).setSystemTransformations(() => {
        throw new Error('boom');
      });

      panel.getSystemTransformations({ series: [] });
      panel.getSystemTransformations({ series: [] });
      panel.getSystemTransformations({ series: [] });

      expect(errorSpy).toHaveBeenCalledTimes(1);
    });

    it('reports registered transformations without consulting the supplier', () => {
      const supplier = jest.fn().mockReturnValue([{ id: 'reduce', options: {} }]);
      const panel = new PanelPlugin(() => <div />).setSystemTransformations(supplier);

      expect(panel.hasSystemTransformations()).toBe(true);
      // The data-independent half of the question: a caller with no frames in hand still needs to
      // know whether to install anything, and a supplier is free to return nothing for given frames.
      expect(supplier).not.toHaveBeenCalled();
    });
  });

  describe('quick edits', () => {
    it('offers no quick edits unless the panel declares them', () => {
      expect(new PanelPlugin(() => <div />).getQuickEdits()).toEqual([]);
    });

    it('returns the declared quick edits in order', () => {
      const panel = new PanelPlugin(() => <div />).setQuickEdits(() => [
        { id: 'shape', title: 'Shape', icon: 'circle', optionIds: ['shape'] },
        { id: 'size', title: 'Size', icon: 'expand-arrows', optionIds: ['size', 'custom.scale'] },
      ]);

      expect(panel.getQuickEdits().map((edit) => [edit.id, edit.optionIds])).toEqual([
        ['shape', ['shape']],
        ['size', ['size', 'custom.scale']],
      ]);
    });

    it('reports whether a presets supplier is registered', () => {
      expect(new PanelPlugin(() => <div />).hasPresetsSupplier()).toBe(false);
      expect(new PanelPlugin(() => <div />).setPresetsSupplier(() => []).hasPresetsSupplier()).toBe(true);
    });
  });

  describe('panel interactions', () => {
    it('has no interactions unless the panel declares them', () => {
      expect(new PanelPlugin(() => <div />).panelInteractions).toBeUndefined();
    });

    it('exposes the declared interactions', () => {
      const interactions = {
        interactions: [
          {
            id: 0,
            name: 'organize',
            mutates: ['TRANSFORMATION' as const],
            schema: ['columnName'],
            promotionHandler: jest.fn(),
          },
        ],
      };
      const panel = new PanelPlugin(() => <div />).setPanelInteractions(interactions).setNoPadding();

      expect(panel.panelInteractions).toBe(interactions);
    });
  });

  describe('render before data', () => {
    it('is off unless the panel opts in', () => {
      expect(new PanelPlugin(() => <div />).renderBeforeData).toBeUndefined();
      expect(new PanelPlugin(() => <div />).setRenderBeforeData().renderBeforeData).toBe(true);
    });
  });

  describe('internal fields', () => {
    it('are only known when the panel declares them', () => {
      const isInternalField = () => true;

      expect(new PanelPlugin(() => <div />).isInternalField).toBeUndefined();
      expect(new PanelPlugin(() => <div />).setInternalFields(isInternalField).isInternalField).toBe(isInternalField);
    });
  });
});
