import {
  type DynamicConfigValue,
  type FieldConfig,
  type FieldConfigOptionsRegistry,
  type FieldConfigPropertyItem,
  type FieldConfigSource,
  type DataFrame,
  type FieldMatcher,
  FieldType,
  identityOverrideProcessor,
  numberOverrideProcessor,
  Registry,
  standardEditorsRegistry,
  stringOverrideProcessor,
  ThresholdsMode,
} from '@grafana/data';
import { getAllOptionEditors } from 'app/core/components/OptionsUI/registry';

import { type OptionsPaneCategoryDescriptor } from './OptionsPaneCategoryDescriptor';
import { getFieldOverrideCategories } from './getFieldOverrideElements';

jest.mock('app/features/panel/panellinks/link_srv', () => ({
  getDataLinksVariableSuggestions: () => [],
}));

jest.mock('@grafana/ui', () => {
  const byNameMatcherUi = {
    name: 'By Name',
    matcher: {},
    component: () => null,
  };

  return {
    ...jest.requireActual('@grafana/ui'),
    fieldMatchersUI: {
      get: jest.fn().mockReturnValue(byNameMatcherUi),
      getIfExists: jest.fn().mockImplementation((id?: string) => (id === 'byName' ? byNameMatcherUi : undefined)),
      selectOptions: jest.fn().mockReturnValue({ options: [] }),
    },
  };
});

standardEditorsRegistry.setInit(getAllOptionEditors);

function makeRegistry(items: FieldConfigPropertyItem[]): FieldConfigOptionsRegistry {
  return new Registry<FieldConfigPropertyItem>(() => items);
}

function makeItem<TContextOptions = unknown>(
  id: string,
  overrides?: Partial<FieldConfigPropertyItem<FieldConfig, unknown, {}, TContextOptions>>
): FieldConfigPropertyItem {
  return {
    id,
    path: id,
    name: id,
    isCustom: true,
    process: (value) => value,
    shouldApply: () => true,
    override: jest.fn(),
    editor: jest.fn(),
    ...overrides,
  };
}

describe('getFieldOverrideCategories', () => {
  describe('scope-aware context for DataLink suggestions', () => {
    it('passes nested frames as context data for nested-scope overrides', () => {
      const nestedFrame: DataFrame = {
        fields: [{ name: 'event', type: FieldType.string, config: {}, values: [] }],
        length: 0,
      };
      const topLevelFrame: DataFrame = {
        fields: [
          { name: 'time', type: FieldType.time, config: {}, values: [] },
          { name: 'nested', type: FieldType.nestedFrames, config: {}, values: [[nestedFrame]] },
        ],
        length: 1,
      };

      const registry = makeRegistry([makeItem('links')]);
      const fieldConfig: FieldConfigSource = {
        defaults: {},
        overrides: [
          { matcher: { id: 'byName', options: 'nested', scope: 'nested' }, properties: [{ id: 'links', value: [] }] },
          { matcher: { id: 'byName', options: 'time' }, properties: [{ id: 'links', value: [] }] },
        ],
      };

      const categories = getFieldOverrideCategories(fieldConfig, registry, [topLevelFrame], '', jest.fn());

      function getContextData(categoryIndex: number): DataFrame[] {
        const propertyItem = categories[categoryIndex].items.find((item) => item.props.id?.includes('-property-'));
        const element = propertyItem?.props.render(propertyItem) as React.ReactElement<{
          context: { data: DataFrame[] };
        }>;
        return element.props.context.data;
      }

      expect(getContextData(0)).toEqual([nestedFrame]);
      expect(getContextData(1)).toEqual([topLevelFrame]);
    });
  });

  describe('internal fields', () => {
    const frame: DataFrame = {
      fields: [
        { name: 'labels', type: FieldType.other, config: {}, values: [] },
        { name: 'timestamp', type: FieldType.time, config: {}, values: [] },
        { name: 'body', type: FieldType.string, config: {}, values: [] },
      ],
      length: 0,
    };

    const getEditorFields = (matcherOptions: unknown, isInternalField?: FieldMatcher) => {
      const [category] = getFieldOverrideCategories(
        {
          defaults: {},
          overrides: [
            { matcher: { id: 'byName', options: matcherOptions }, properties: [{ id: 'custom.lineWidth', value: 5 }] },
          ],
        },
        makeRegistry([makeItem('custom.lineWidth')]),
        [frame],
        '',
        jest.fn(),
        undefined,
        false,
        undefined,
        isInternalField
      );
      const getProps = (idPart: string) => {
        const item = category.items.find(({ props }) => props.id?.includes(idPart))!;
        const element = item.props.render(item) as React.ReactElement<{
          data: DataFrame[];
          context: { data: DataFrame[] };
        }>;
        return element.props;
      };
      const getNames = ([{ fields }]: DataFrame[]) => fields.map(({ name }) => name);

      return {
        matcher: getNames(getProps('-matcher').data),
        property: getNames(getProps('-property-').context.data),
      };
    };

    it('are left out of the matcher editor but not of the property editors', () => {
      expect(getEditorFields('body', ({ name }) => name === 'labels')).toEqual({
        matcher: ['timestamp', 'body'],
        property: ['labels', 'timestamp', 'body'],
      });
    });

    it.each([
      { desc: 'an override on one of them', options: 'labels' },
      { desc: 'an override that lists one of them', options: { mode: 'include', names: ['body', 'labels'] } },
    ])('stay in the matcher editor of $desc', ({ options }) => {
      expect(getEditorFields(options, ({ name }) => name === 'labels').matcher).toEqual([
        'labels',
        'timestamp',
        'body',
      ]);
    });

    it('stay in the matcher editor when the panel declares none', () => {
      expect(getEditorFields('body').matcher).toEqual(['labels', 'timestamp', 'body']);
    });
  });

  describe('panel options in the editor context', () => {
    const fieldConfig: FieldConfigSource = {
      defaults: {},
      overrides: [
        { matcher: { id: 'byName', options: 'A-series' }, properties: [{ id: 'custom.lineWidth', value: 5 }] },
      ],
    };

    const getContextOptions = (options?: Record<string, unknown>) => {
      const registry = makeRegistry([makeItem('custom.lineWidth')]);
      const categories = getFieldOverrideCategories(fieldConfig, registry, [], '', jest.fn(), options);

      const propertyItem = categories[0].items.find((item) => item.props.id?.includes('-property-'));
      const element = propertyItem?.props.render(propertyItem!) as React.ReactElement<{
        context: { options?: Record<string, unknown> };
      }>;

      return element.props.context.options;
    };

    it('hands the panel options to an override property editor', () => {
      const options = { layout: 'bars' };

      expect(getContextOptions(options)).toBe(options);
    });

    it('leaves options undefined when a caller does not supply them', () => {
      // not defaulted to {}, so an editor's `context.options ?? fallback` still reaches the fallback
      expect(getContextOptions()).toBeUndefined();
    });
  });

  describe('field config in the editor context', () => {
    it('hands the whole panel field config to an override property editor', () => {
      const registry = makeRegistry([makeItem('custom.lineWidth')]);
      const fieldConfig: FieldConfigSource = {
        defaults: { unit: 'bytes', custom: { lineWidth: 2 } },
        overrides: [
          { matcher: { id: 'byName', options: 'A-series' }, properties: [{ id: 'custom.lineWidth', value: 5 }] },
        ],
      };

      const categories = getFieldOverrideCategories(fieldConfig, registry, [], '', jest.fn());

      const propertyItem = categories[0].items.find((item) => item.props.id?.includes('-property-'));
      const element = propertyItem?.props.render(propertyItem!) as React.ReactElement<{
        context: { fieldConfig?: FieldConfigSource; isOverride?: boolean };
      }>;

      // an editor in an override row can read the defaults it is overriding, not just its own value
      expect(element.props.context.fieldConfig).toBe(fieldConfig);
      expect(element.props.context.isOverride).toBe(true);
    });
  });

  describe('hideFromOverrides', () => {
    it('excludes items with hideFromOverrides:true from the add override property picker', () => {
      const registry = makeRegistry([
        makeItem('custom.visible1'),
        makeItem('custom.hidden', { hideFromOverrides: true }),
        makeItem('custom.visible2'),
        makeItem('custom.hidden2', { excludeFromPicker: true }),
      ]);

      const fieldConfig: FieldConfigSource = {
        defaults: {},
        overrides: [
          // matcher.options must be truthy for the add-property button to appear
          { matcher: { id: 'byName', options: 'someField' }, properties: [] },
        ],
      };

      const categories = getFieldOverrideCategories(fieldConfig, registry, [], '', jest.fn());

      // categories[0] is the override rule; the last item is the "Add override property" ValuePicker
      const overrideCategory = categories[0];
      const addButtonItem = overrideCategory.items[overrideCategory.items.length - 1];
      const element = addButtonItem.props.render(addButtonItem) as React.ReactElement<{
        options: Array<{ value: string }>;
      }>;

      const optionValues = element.props.options.map((o) => o.value);
      expect(optionValues).toContain('custom.visible1');
      expect(optionValues).toContain('custom.visible2');
      expect(optionValues).not.toContain('custom.hidden');
      expect(optionValues).not.toContain('custom.hidden2');
    });

    it('includes all items when none have hideFromOverrides set', () => {
      const registry = makeRegistry([makeItem('custom.a'), makeItem('custom.b'), makeItem('custom.c')]);

      const fieldConfig: FieldConfigSource = {
        defaults: {},
        overrides: [{ matcher: { id: 'byName', options: 'someField' }, properties: [] }],
      };

      const categories = getFieldOverrideCategories(fieldConfig, registry, [], '', jest.fn());

      const overrideCategory = categories[0];
      const addButtonItem = overrideCategory.items[overrideCategory.items.length - 1];
      const element = addButtonItem.props.render(addButtonItem) as React.ReactElement<{
        options: Array<{ value: string }>;
      }>;

      expect(element.props.options).toHaveLength(3);
    });
  });

  describe('showIfOverride', () => {
    const fieldConfigWith = (properties: FieldConfigSource['overrides'][number]['properties']): FieldConfigSource => ({
      defaults: {},
      // matcher.options must be truthy for the add-property button to appear
      overrides: [{ matcher: { id: 'byName', options: 'someField' }, properties }],
    });

    function getPickerOptionValues(categories: OptionsPaneCategoryDescriptor[]): string[] {
      const overrideCategory = categories[0];
      const addButtonItem = overrideCategory.items[overrideCategory.items.length - 1];
      const element = addButtonItem.props.render(addButtonItem) as React.ReactElement<{
        options: Array<{ value: string }>;
      }>;
      return element.props.options.map((o) => o.value);
    }

    it('excludes an item from the add override property picker when its predicate returns false', () => {
      const registry = makeRegistry([
        // context.options is typed here, not unknown - this stops compiling if that regresses
        makeItem<{ layout?: string }>('custom.lineWidth', {
          showIfOverride: (context) => context.options?.layout !== 'bars',
        }),
        makeItem('custom.fillOpacity'),
      ]);

      const categories = getFieldOverrideCategories(fieldConfigWith([]), registry, [], '', jest.fn(), {
        layout: 'bars',
      });

      expect(getPickerOptionValues(categories)).toEqual(['custom.fillOpacity']);
    });

    it('offers the item when the same predicate returns true for the current panel options', () => {
      const registry = makeRegistry([
        makeItem<{ layout?: string }>('custom.lineWidth', {
          showIfOverride: (context) => context.options?.layout !== 'bars',
        }),
        makeItem('custom.fillOpacity'),
      ]);

      const categories = getFieldOverrideCategories(fieldConfigWith([]), registry, [], '', jest.fn(), {
        layout: 'lines',
      });

      expect(getPickerOptionValues(categories)).toEqual(['custom.lineWidth', 'custom.fillOpacity']);
    });

    it('offers items that declare no predicate', () => {
      const registry = makeRegistry([makeItem('custom.a'), makeItem('custom.b')]);

      const categories = getFieldOverrideCategories(fieldConfigWith([]), registry, [], '', jest.fn());

      expect(getPickerOptionValues(categories)).toEqual(['custom.a', 'custom.b']);
    });

    it('offers the item when an untyped predicate returns undefined', () => {
      // the return type forbids undefined, but an untyped plugin can still produce it and only an
      // explicit false hides
      const showIfOverride = (() => undefined) as unknown as FieldConfigPropertyItem['showIfOverride'];
      const registry = makeRegistry([makeItem('custom.lineWidth', { showIfOverride })]);

      const categories = getFieldOverrideCategories(fieldConfigWith([]), registry, [], '', jest.fn());

      expect(getPickerOptionValues(categories)).toEqual(['custom.lineWidth']);
    });

    it('still renders the row for a rule that already set the hidden property, keeping its value', () => {
      const registry = makeRegistry([makeItem('custom.lineWidth', { showIfOverride: () => false })]);
      const fieldConfig = fieldConfigWith([{ id: 'custom.lineWidth', value: 5 }]);

      const categories = getFieldOverrideCategories(fieldConfig, registry, [], '', jest.fn(), { layout: 'bars' });

      // hiding it from the picker must not strand an existing override the user cannot see or remove
      expect(getPickerOptionValues(categories)).toEqual([]);

      const propertyItem = categories[0].items.find((item) => item.props.id?.includes('-property-'));
      expect(propertyItem).toBeDefined();

      const element = propertyItem!.props.render(propertyItem!) as React.ReactElement<{
        property: DynamicConfigValue;
      }>;
      expect(element.props.property).toEqual({ id: 'custom.lineWidth', value: 5 });
    });
  });

  describe('varMappings', () => {
    const makeMinItem = (process: FieldConfigPropertyItem['process'] = numberOverrideProcessor) =>
      makeItem('min', { isCustom: false, process, editor: standardEditorsRegistry.get('number').editor });

    it('shows the stored number and drops the varMappings.<id> entry on change when the flag is off', () => {
      const registry = makeRegistry([makeMinItem()]);
      const onFieldConfigsChange = jest.fn();
      const fieldConfig: FieldConfigSource = {
        defaults: {},
        overrides: [
          {
            matcher: { id: 'byName', options: 'A-series' },
            properties: [
              { id: 'min', value: 20 },
              { id: 'varMappings.min', value: '$myVar' },
            ],
          },
        ],
      };

      const categories = getFieldOverrideCategories(fieldConfig, registry, [], '', onFieldConfigsChange);
      const propertyItem = categories[0].items.find((item) => item.props.id?.includes('-property-'));
      const element = propertyItem?.props.render(propertyItem!) as React.ReactElement<{
        property: DynamicConfigValue;
        varMappingKind?: string;
        onChange: (value: unknown) => void;
      }>;

      expect(element.props.property).toEqual({ id: 'min', value: 20 });
      expect(element.props.varMappingKind).toBeUndefined();

      element.props.onChange(42);
      expect(onFieldConfigsChange).toHaveBeenCalledWith({
        ...fieldConfig,
        overrides: [{ matcher: { id: 'byName', options: 'A-series' }, properties: [{ id: 'min', value: 42 }] }],
      });
    });

    it('displays the stored expression instead of the numeric value when a sibling varMappings.<id> entry exists', () => {
      const registry = makeRegistry([makeMinItem()]);
      const fieldConfig: FieldConfigSource = {
        defaults: {},
        overrides: [
          {
            matcher: { id: 'byName', options: 'A-series' },
            properties: [
              { id: 'min', value: 20 },
              { id: 'varMappings.min', value: '$myVar' },
            ],
          },
        ],
      };

      const categories = getFieldOverrideCategories(fieldConfig, registry, [], '', jest.fn(), undefined, true);
      const propertyItem = categories[0].items.find((item) => item.props.id?.includes('-property-'));
      const element = propertyItem?.props.render(propertyItem!) as React.ReactElement<{
        property: DynamicConfigValue;
      }>;

      expect(element.props.property).toEqual({ id: 'min', value: '$myVar' });
    });

    it('renders exactly one row for a property with a varMappings.<id> sibling entry, not two', () => {
      const registry = makeRegistry([makeMinItem()]);
      const fieldConfig: FieldConfigSource = {
        defaults: {},
        overrides: [
          {
            matcher: { id: 'byName', options: 'A-series' },
            properties: [
              { id: 'min', value: 20 },
              { id: 'varMappings.min', value: '$myVar' },
            ],
          },
        ],
      };

      const categories = getFieldOverrideCategories(fieldConfig, registry, [], '', jest.fn(), undefined, true);
      const propertyItems = categories[0].items.filter((item) => item.props.id?.includes('-property-'));

      expect(propertyItems).toHaveLength(1);
    });

    it('never offers a varMappings.<id> synthetic id in the "Add override property" picker', () => {
      const registry = makeRegistry([makeMinItem()]);
      const fieldConfig: FieldConfigSource = {
        defaults: {},
        overrides: [
          {
            matcher: { id: 'byName', options: 'A-series' },
            properties: [
              { id: 'min', value: 20 },
              { id: 'varMappings.min', value: '$myVar' },
            ],
          },
        ],
      };

      const categories = getFieldOverrideCategories(fieldConfig, registry, [], '', jest.fn(), undefined, true);
      const addButtonItem = categories[0].items[categories[0].items.length - 1];
      const element = addButtonItem.props.render(addButtonItem) as React.ReactElement<{
        options: Array<{ value: string }>;
      }>;

      const optionValues = element.props.options.map((o) => o.value);
      expect(optionValues).not.toContain('varMappings.min');
    });

    it('routes a $-containing onChange value into a new varMappings.<id> entry, leaving the stored value untouched', () => {
      const registry = makeRegistry([makeMinItem()]);
      const onFieldConfigsChange = jest.fn();
      const fieldConfig: FieldConfigSource = {
        defaults: {},
        overrides: [{ matcher: { id: 'byName', options: 'A-series' }, properties: [{ id: 'min', value: 20 }] }],
      };

      const categories = getFieldOverrideCategories(
        fieldConfig,
        registry,
        [],
        '',
        onFieldConfigsChange,
        undefined,
        true
      );
      const propertyItem = categories[0].items.find((item) => item.props.id?.includes('-property-'));
      const element = propertyItem?.props.render(propertyItem!) as React.ReactElement<{
        onChange: (value: unknown) => void;
      }>;

      element.props.onChange('$myVar');

      expect(onFieldConfigsChange).toHaveBeenCalledWith({
        ...fieldConfig,
        overrides: [
          {
            matcher: { id: 'byName', options: 'A-series' },
            properties: [
              { id: 'min', value: 20 },
              { id: 'varMappings.min', value: '$myVar' },
            ],
          },
        ],
      });
    });

    it('updates an existing varMappings.<id> entry in place rather than appending a duplicate', () => {
      const registry = makeRegistry([makeMinItem()]);
      const onFieldConfigsChange = jest.fn();
      const fieldConfig: FieldConfigSource = {
        defaults: {},
        overrides: [
          {
            matcher: { id: 'byName', options: 'A-series' },
            properties: [
              { id: 'min', value: 20 },
              { id: 'varMappings.min', value: '$old' },
            ],
          },
        ],
      };

      const categories = getFieldOverrideCategories(
        fieldConfig,
        registry,
        [],
        '',
        onFieldConfigsChange,
        undefined,
        true
      );
      const propertyItem = categories[0].items.find((item) => item.props.id?.includes('-property-'));
      const element = propertyItem?.props.render(propertyItem!) as React.ReactElement<{
        onChange: (value: unknown) => void;
      }>;

      element.props.onChange('$new');

      expect(onFieldConfigsChange).toHaveBeenCalledWith({
        ...fieldConfig,
        overrides: [
          {
            matcher: { id: 'byName', options: 'A-series' },
            properties: [
              { id: 'min', value: 20 },
              { id: 'varMappings.min', value: '$new' },
            ],
          },
        ],
      });
    });

    it('clears an existing varMappings.<id> entry when a plain number is committed', () => {
      const registry = makeRegistry([makeMinItem()]);
      const onFieldConfigsChange = jest.fn();
      const fieldConfig: FieldConfigSource = {
        defaults: {},
        overrides: [
          {
            matcher: { id: 'byName', options: 'A-series' },
            properties: [
              { id: 'min', value: 20 },
              { id: 'varMappings.min', value: '$myVar' },
            ],
          },
        ],
      };

      const categories = getFieldOverrideCategories(
        fieldConfig,
        registry,
        [],
        '',
        onFieldConfigsChange,
        undefined,
        true
      );
      const propertyItem = categories[0].items.find((item) => item.props.id?.includes('-property-'));
      const element = propertyItem?.props.render(propertyItem!) as React.ReactElement<{
        onChange: (value: unknown) => void;
      }>;

      element.props.onChange(42);

      expect(onFieldConfigsChange).toHaveBeenCalledWith({
        ...fieldConfig,
        overrides: [{ matcher: { id: 'byName', options: 'A-series' }, properties: [{ id: 'min', value: 42 }] }],
      });
    });

    it('does not route a string onChange value into varMappings for a non-numeric property', () => {
      const registry = makeRegistry([makeMinItem(identityOverrideProcessor)]);
      const onFieldConfigsChange = jest.fn();
      const fieldConfig: FieldConfigSource = {
        defaults: {},
        overrides: [{ matcher: { id: 'byName', options: 'A-series' }, properties: [{ id: 'min', value: 20 }] }],
      };

      const categories = getFieldOverrideCategories(
        fieldConfig,
        registry,
        [],
        '',
        onFieldConfigsChange,
        undefined,
        true
      );
      const propertyItem = categories[0].items.find((item) => item.props.id?.includes('-property-'));
      const element = propertyItem?.props.render(propertyItem!) as React.ReactElement<{
        onChange: (value: unknown) => void;
      }>;

      element.props.onChange('$myVar');

      expect(onFieldConfigsChange).toHaveBeenCalledWith({
        ...fieldConfig,
        overrides: [{ matcher: { id: 'byName', options: 'A-series' }, properties: [{ id: 'min', value: '$myVar' }] }],
      });
    });

    describe('unit', () => {
      const fieldConfig: FieldConfigSource = {
        defaults: {},
        overrides: [
          {
            matcher: { id: 'byName', options: 'A-series' },
            properties: [
              { id: 'unit', value: 'short' },
              { id: 'varMappings.unit', value: '$unit' },
            ],
          },
        ],
      };

      function renderRow(varMappingsEnabled: boolean, onFieldConfigsChange = jest.fn()) {
        const registry = makeRegistry([makeItem('unit', { isCustom: false, process: stringOverrideProcessor })]);
        const categories = getFieldOverrideCategories(
          fieldConfig,
          registry,
          [],
          '',
          onFieldConfigsChange,
          undefined,
          varMappingsEnabled
        );
        const propertyItem = categories[0].items.find((item) => item.props.id?.includes('-property-'));
        return propertyItem?.props.render(propertyItem!) as React.ReactElement<{
          property: DynamicConfigValue;
          varMappingKind?: string;
          onChange: (value: unknown) => void;
        }>;
      }

      const properties = (onFieldConfigsChange: jest.Mock) =>
        onFieldConfigsChange.mock.calls[0][0].overrides[0].properties;

      it('shows the expression with the unit picker and writes a new one to the sibling entry', () => {
        const onFieldConfigsChange = jest.fn();
        const element = renderRow(true, onFieldConfigsChange);

        expect(element.props.property).toEqual({ id: 'unit', value: '$unit' });
        expect(element.props.varMappingKind).toBe('string');

        element.props.onChange('${other}');
        expect(properties(onFieldConfigsChange)).toEqual([
          { id: 'unit', value: 'short' },
          { id: 'varMappings.unit', value: '${other}' },
        ]);
      });

      it('drops the sibling entry when a plain unit is picked', () => {
        const onFieldConfigsChange = jest.fn();
        renderRow(true, onFieldConfigsChange).props.onChange('bytes');

        expect(properties(onFieldConfigsChange)).toEqual([{ id: 'unit', value: 'bytes' }]);
      });

      it('shows the stored unit with the flag off, and a picked unit drops the sibling entry', () => {
        const onFieldConfigsChange = jest.fn();
        const element = renderRow(false, onFieldConfigsChange);

        expect(element.props.property).toEqual({ id: 'unit', value: 'short' });

        element.props.onChange('bytes');
        expect(properties(onFieldConfigsChange)).toEqual([{ id: 'unit', value: 'bytes' }]);
      });
    });

    describe('thresholds', () => {
      const thresholds = {
        mode: ThresholdsMode.Absolute,
        steps: [
          { value: -Infinity, color: 'green' },
          { value: 50, color: 'orange', valueExpr: '$warn' },
          { value: 80, color: 'red' },
        ],
      };
      const fieldConfig: FieldConfigSource = {
        defaults: {},
        overrides: [
          {
            matcher: { id: 'byName', options: 'A-series' },
            properties: [{ id: 'thresholds', value: thresholds }],
          },
        ],
      };

      function renderRow(varMappingsEnabled: boolean, onFieldConfigsChange = jest.fn()) {
        const registry = makeRegistry([makeItem('thresholds', { isCustom: false })]);
        const categories = getFieldOverrideCategories(
          fieldConfig,
          registry,
          [],
          '',
          onFieldConfigsChange,
          undefined,
          varMappingsEnabled
        );
        const propertyItem = categories[0].items.find((item) => item.props.id?.includes('-property-'));
        return propertyItem?.props.render(propertyItem!) as React.ReactElement<{
          property: DynamicConfigValue;
          onChange: (value: unknown) => void;
          onRemove: () => void;
        }>;
      }

      it('edits the thresholds with their step valueExprs as stored', () => {
        const onFieldConfigsChange = jest.fn();
        const element = renderRow(true, onFieldConfigsChange);

        expect(element.props.property).toEqual({ id: 'thresholds', value: thresholds });

        const edited = {
          ...thresholds,
          steps: [
            { value: -Infinity, color: 'green' },
            { value: 10, color: 'red' },
            { value: 50, color: 'orange', valueExpr: '$warn' },
          ],
        };
        element.props.onChange(edited);
        expect(onFieldConfigsChange.mock.calls[0][0].overrides[0].properties).toEqual([
          { id: 'thresholds', value: edited },
        ]);
      });
    });

    it('removing the property row also removes its varMappings.<id> sibling entry', () => {
      const registry = makeRegistry([makeMinItem()]);
      const onFieldConfigsChange = jest.fn();
      const fieldConfig: FieldConfigSource = {
        defaults: {},
        overrides: [
          {
            matcher: { id: 'byName', options: 'A-series' },
            properties: [
              { id: 'min', value: 20 },
              { id: 'varMappings.min', value: '$myVar' },
            ],
          },
        ],
      };

      const categories = getFieldOverrideCategories(
        fieldConfig,
        registry,
        [],
        '',
        onFieldConfigsChange,
        undefined,
        true
      );
      const propertyItem = categories[0].items.find((item) => item.props.id?.includes('-property-'));
      const element = propertyItem?.props.render(propertyItem!) as React.ReactElement<{ onRemove: () => void }>;

      element.props.onRemove();

      expect(onFieldConfigsChange).toHaveBeenCalledWith({
        ...fieldConfig,
        overrides: [{ matcher: { id: 'byName', options: 'A-series' }, properties: [] }],
      });
    });
  });

  describe('unknown matcher id', () => {
    const fieldConfig: FieldConfigSource = {
      defaults: {},
      overrides: [{ matcher: { id: 'byNamePattern', options: 'foo.*' }, properties: [{ id: 'links', value: [] }] }],
    };

    it('renders an error state for the override instead of throwing', () => {
      const registry = makeRegistry([makeItem('links')]);
      const categories = getFieldOverrideCategories(fieldConfig, registry, [], '', jest.fn());

      // the broken override category + the "add button" category
      expect(categories).toHaveLength(2);

      const overrideCategory = categories[0];
      expect(overrideCategory.items).toHaveLength(1);
      expect(overrideCategory.items[0].props.id).toBe('panel-options-override-0-unknown-matcher');

      const element = overrideCategory.items[0].props.render(overrideCategory.items[0]) as React.ReactElement<{
        severity: string;
        title: string;
      }>;
      expect(element.props.severity).toBe('error');
      expect(element.props.title).toContain('byNamePattern');
    });

    it('keeps the remove override action working', () => {
      const registry = makeRegistry([makeItem('links')]);
      const onFieldConfigsChange = jest.fn();
      const categories = getFieldOverrideCategories(fieldConfig, registry, [], '', onFieldConfigsChange);

      const titleElement = categories[0].props.renderTitle?.(true) as React.ReactElement<{
        onOverrideRemove: () => void;
      }>;
      titleElement.props.onOverrideRemove();

      expect(onFieldConfigsChange).toHaveBeenCalledWith({ defaults: {}, overrides: [] });
    });
  });

  describe('matcher without visual editor', () => {
    // 'numeric' exists in the runtime fieldMatchers registry but has no options-pane UI
    const fieldConfig: FieldConfigSource = {
      defaults: {},
      overrides: [{ matcher: { id: 'numeric', options: {} }, properties: [{ id: 'links', value: [] }] }],
    };

    it('renders an info state saying the override is active, not an error', () => {
      const registry = makeRegistry([makeItem('links')]);
      const categories = getFieldOverrideCategories(fieldConfig, registry, [], '', jest.fn());

      const overrideCategory = categories[0];
      expect(overrideCategory.items).toHaveLength(1);

      const element = overrideCategory.items[0].props.render(overrideCategory.items[0]) as React.ReactElement<{
        severity: string;
        title: string;
      }>;
      expect(element.props.severity).toBe('info');
      expect(element.props.title).toContain('no visual editor');
    });

    it('keeps the remove override action working', () => {
      const registry = makeRegistry([makeItem('links')]);
      const onFieldConfigsChange = jest.fn();
      const categories = getFieldOverrideCategories(fieldConfig, registry, [], '', onFieldConfigsChange);

      const titleElement = categories[0].props.renderTitle?.(true) as React.ReactElement<{
        onOverrideRemove: () => void;
      }>;
      titleElement.props.onOverrideRemove();

      expect(onFieldConfigsChange).toHaveBeenCalledWith({ defaults: {}, overrides: [] });
    });
  });
});

describe('getFieldOverrideCategories change reporting', () => {
  const registry = makeRegistry([
    makeItem('min', { isCustom: false, process: numberOverrideProcessor }),
    makeItem('displayName', { isCustom: false, process: stringOverrideProcessor }),
  ]);
  const fieldConfig: FieldConfigSource = {
    defaults: {},
    overrides: [{ matcher: { id: 'byName', options: 'Revenue' }, properties: [{ id: 'min', value: 20 }] }],
  };

  function setup() {
    const onOverrideChanged = jest.fn();
    const categories = getFieldOverrideCategories(
      fieldConfig,
      registry,
      [],
      '',
      jest.fn(),
      undefined,
      false,
      onOverrideChanged
    );
    const findItem = (fragment: string) => categories[0].items.find((item) => item.props.id?.includes(fragment))!;
    return { categories, findItem, onOverrideChanged };
  }

  it('reports adding an override with its matcher id', () => {
    const { categories, onOverrideChanged } = setup();
    const addButton = categories[categories.length - 1].props.customRender!() as React.ReactElement<{
      onOverrideAdd: (value: { value: string }) => void;
    }>;

    addButton.props.onOverrideAdd({ value: 'byRegexp' });

    expect(onOverrideChanged).toHaveBeenCalledWith({ item: 'add_override', overrideIndex: 1, matcherId: 'byRegexp' });
  });

  it('reports removing an override with its matcher id', () => {
    const { categories, onOverrideChanged } = setup();
    const title = categories[0].props.renderTitle!(true) as React.ReactElement<{ onOverrideRemove: () => void }>;

    title.props.onOverrideRemove();

    expect(onOverrideChanged).toHaveBeenCalledWith({ item: 'remove_override', overrideIndex: 0, matcherId: 'byName' });
  });

  it('reports a matcher change without the matcher options', () => {
    const { findItem, onOverrideChanged } = setup();
    const matcherItem = findItem('-matcher');
    const matcher = matcherItem.props.render(matcherItem) as React.ReactElement<{
      onChange: (options: unknown) => void;
    }>;

    matcher.props.onChange('Cost');

    expect(onOverrideChanged).toHaveBeenCalledWith({
      item: 'change_override_matcher',
      overrideIndex: 0,
      matcherId: 'byName',
    });
    expect(JSON.stringify(onOverrideChanged.mock.calls)).not.toContain('Cost');
  });

  it('does not report a matcher editor that sends back the options it has', () => {
    const { findItem, onOverrideChanged } = setup();
    const matcherItem = findItem('-matcher');
    const matcher = matcherItem.props.render(matcherItem) as React.ReactElement<{
      onChange: (options: unknown, scope?: string) => void;
    }>;

    matcher.props.onChange('Revenue', 'series');
    matcher.props.onChange('Cost', 'series');

    expect(onOverrideChanged.mock.calls).toEqual([
      [{ item: 'change_override_matcher', overrideIndex: 0, matcherId: 'byName' }],
    ]);
  });

  it('reports adding, changing and removing a property by its id', () => {
    const { findItem, onOverrideChanged } = setup();
    const addItem = findItem('-add-button');
    const addPicker = addItem.props.render(addItem) as React.ReactElement<{
      onChange: (value: { value: string }) => void;
    }>;
    const propertyItem = findItem('-property-min');
    const property = propertyItem.props.render(propertyItem) as React.ReactElement<{
      onChange: (value: unknown) => void;
      onRemove: () => void;
    }>;

    addPicker.props.onChange({ value: 'displayName' });
    property.props.onChange(42);
    property.props.onRemove();

    expect(onOverrideChanged.mock.calls).toEqual([
      [{ item: 'add_override_property', overrideIndex: 0, matcherId: 'byName', propertyId: 'displayName' }],
      [{ item: 'change_override_property', overrideIndex: 0, matcherId: 'byName', propertyId: 'min' }],
      [{ item: 'remove_override_property', overrideIndex: 0, matcherId: 'byName', propertyId: 'min' }],
    ]);
  });
});
