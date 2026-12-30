import { defaultsDeep, set } from 'lodash';
import { type ComponentClass, type ComponentType } from 'react';

import { type DataTransformerConfig } from '@grafana/schema';
import { type Spec as DashboardV2Spec } from '@grafana/schema/apis/dashboard.grafana.app/v2';

import { FieldConfigOptionsRegistry } from '../field/FieldConfigOptionsRegistry';
import { type StandardEditorContext } from '../field/standardFieldConfigEditorRegistry';
import { type PanelModel } from '../types/dashboard';
import { type FieldConfig } from '../types/dataFrame';
import {
  type FieldConfigProperty,
  type FieldConfigPropertyItem,
  type FieldConfigSource,
} from '../types/fieldOverrides';
import {
  type PanelPluginMeta,
  type PanelProps,
  type PanelEditorProps,
  type PanelMigrationHandler,
  type PanelTypeChangedHandler,
  type PanelPluginDataSupport,
} from '../types/panel';
import { GrafanaPlugin } from '../types/plugin';
import {
  getSuggestionHash,
  type PanelPluginVisualizationSuggestion,
  type VisualizationSuggestion,
  type VisualizationSuggestionsSupplierDeprecated,
  type VisualizationSuggestionsSupplier,
  type VisualizationPresetsContext,
  type VisualizationPresetsSupplier,
  type VisualizationSuggestionsBuilder,
} from '../types/suggestions';
import {
  type FieldMatcher,
  type ResolvedSystemTransformations,
  type SystemTransformations,
  type SystemTransformationsContext,
  type SystemTransformationsSupplier,
} from '../types/transformations';
import { type FieldConfigEditorBuilder, PanelOptionsEditorBuilder } from '../utils/OptionsUIBuilders';
import { deprecationWarning } from '../utils/deprecationWarning';

import { type PanelQuickEdit, type PanelQuickEditsSupplier } from './quickEdits';
import { createFieldConfigRegistry } from './registryFactories';
import { type PanelDataSummary } from './suggestions/getPanelDataSummary';

/** @beta */
export type StandardOptionConfig<TContextOptions = unknown> = {
  defaultValue?: any;
  settings?: any;
  hideFromDefaults?: boolean;
  /**
   * Conditionally hide this standard property in the options pane. Replaces any showIf the property
   * declares itself, so a panel can force a property visible as well as hide it.
   *
   * Only affects the defaults pane - the property is still offered for override rules. Use
   * {@link SetFieldConfigOptionsArgs.disableStandardOptions} to remove it everywhere.
   */
  showIf?: FieldConfigPropertyItem<FieldConfig, unknown, {}, TContextOptions>['showIf'];
};

/**
 * Context passed to a panel plugin's screenshot handler. The plugin uses these
 * fields to render its own image - typically when the default capture path
 * cannot represent the panel correctly (e.g. canvas / WebGL contexts).
 *
 * @alpha
 */
export interface PanelScreenshotContext {
  /** The panel's wrapping DOM element. */
  element: HTMLElement;
  /** Output image format. */
  format: 'png' | 'jpeg' | 'webp';
}

/**
 * Screenshot handler that a panel plugin can register via
 * {@link PanelPlugin.setScreenshotImage}.
 *
 * - Return a `Blob` to use as the captured image.
 * - Return `null` to fall through to the default capture path.
 * - Throw to fail the capture.
 *
 * @alpha
 */
export type PanelScreenshotHandler = (ctx: PanelScreenshotContext) => Promise<Blob | null>;

/** @beta */
export interface SetFieldConfigOptionsArgs<TFieldConfigOptions = any, TContextOptions = unknown> {
  /**
   * Configuration object of the standard field config properites
   *
   * @example
   * ```typescript
   * {
   *   standardOptions: {
   *     [FieldConfigProperty.Decimals]: {
   *       defaultValue: 3
   *     }
   *   }
   * }
   * ```
   */
  standardOptions?: Partial<Record<FieldConfigProperty, StandardOptionConfig<TContextOptions>>>;

  /**
   * Array of standard field config properties that should not be available in the panel
   * @example
   * ```typescript
   * {
   *   disableStandardOptions: [FieldConfigProperty.Min, FieldConfigProperty.Max, FieldConfigProperty.Unit]
   * }
   * ```
   */
  disableStandardOptions?: FieldConfigProperty[];

  /**
   * Function that allows custom field config properties definition.
   *
   * @param builder
   *
   * @example
   * ```typescript
   * useCustomConfig: builder => {
   *   builder
   *    .addNumberInput({
   *      id: 'shapeBorderWidth',
   *      name: 'Border width',
   *      description: 'Border width of the shape',
   *      settings: {
   *        min: 1,
   *        max: 5,
   *      },
   *    })
   *    .addSelect({
   *      id: 'displayMode',
   *      name: 'Display mode',
   *      description: 'How the shape shout be rendered'
   *      settings: {
   *      options: [{value: 'fill', label: 'Fill' }, {value: 'transparent', label: 'Transparent }]
   *    },
   *  })
   * }
   * ```
   */
  useCustomConfig?: (builder: FieldConfigEditorBuilder<TFieldConfigOptions, TContextOptions>) => void;
}

/**
 * Callback used to declare a panel's option editors via {@link PanelPlugin.setPanelOptions}.
 * Receives a builder and an editor context, and should call builder methods to register editors.
 *
 * @typeParam TOptions - The panel options type.
 */
export type PanelOptionsSupplier<TOptions> = (
  builder: PanelOptionsEditorBuilder<TOptions>,
  context: StandardEditorContext<TOptions>
) => void;

/**
 * Controls the view panel side pane controls
 */
export interface PanelPluginViewOptions {
  /**
   * Enable fanout option. Enables splitting a single panel into multiple panels by series or label
   */
  fanout?: {
    enabled: boolean;
  };
  /**
   *  Make some option properties available as quick toggles in the view panel side pane
   */
  quickToggles?: PluginViewOptionsQuickToggles;
}

export interface PluginViewOptionsQuickToggles {
  optionProperties: string[];
  fieldConfigProperties: string[];
}

type PanelInteractionMutation = 'TRANSFORMATION' | 'PANEL_SETTING' | 'FIELD_OVERRIDE';

/** @alpha */
export interface PanelInteraction {
  id: number;
  name: string;
  description?: string;
  /** What parts of the panel the interaction changes when it is promoted. */
  mutates: PanelInteractionMutation[];
  schema: unknown[];
  /** Writes the interaction into the v2 dashboard JSON and returns the updated JSON. */
  promotionHandler: (dashboard: DashboardV2Spec, context: PanelInteractionPromotionContext) => DashboardV2Spec;
}

/** @alpha */
export interface PanelInteractionPromotionContext {
  /** Key of the panel in the dashboard JSON's `elements`. */
  elementKey: string;
  /** The panel's ad hoc transformations, in the same shape as saved transformations. */
  transformations: readonly DataTransformerConfig[];
}

/** @alpha */
export interface PanelInteractions {
  interactions: PanelInteraction[];
}

export class PanelPlugin<
  TOptions = any,
  TFieldConfigOptions extends object = {},
> extends GrafanaPlugin<PanelPluginMeta> {
  private _defaults?: TOptions;
  private _fieldConfigDefaults: FieldConfigSource<TFieldConfigOptions> = {
    defaults: {},
    overrides: [],
  };

  private _viewPanelOptions?: PanelPluginViewOptions;
  private _panelInteractions?: PanelInteractions;
  private _fieldConfigRegistry?: FieldConfigOptionsRegistry;
  private _initConfigRegistry = () => {
    return new FieldConfigOptionsRegistry();
  };

  private optionsSupplier?: PanelOptionsSupplier<TOptions>;
  private suggestionsSupplier?: VisualizationSuggestionsSupplier<TOptions, TFieldConfigOptions>;
  private presetsSupplier?: VisualizationPresetsSupplier<TOptions, TFieldConfigOptions>;
  private quickEditsSupplier?: PanelQuickEditsSupplier<TOptions, TFieldConfigOptions>;
  private systemTransformationsSupplier?: SystemTransformationsSupplier;
  private systemTransformationsSupplierFailed = false;

  panel: ComponentType<PanelProps<TOptions>> | null;
  editor?: ComponentClass<PanelEditorProps<TOptions>>;
  onPanelMigration?: PanelMigrationHandler<TOptions>;
  shouldMigrate?: (panel: PanelModel) => boolean;
  onPanelTypeChanged?: PanelTypeChangedHandler<TOptions>;
  /**
   * Whether this plugin can render in a content-fit layout (no fixed height,
   * sizes to content within the layout's min/max). Declared statically via
   * {@link setFitContentSupport}; content-aware layouts read it to decide
   * whether to offer "fit content" for this panel.
   */
  supportsFitContent?: boolean;
  /**
   * Indicates that the panel does not want the "non-applicable filters" pill row
   * (ad-hoc filter / group-by keys that don't apply to this panel's queries) shown in
   * its header, even when the feature is enabled and the datasource reports
   * inapplicable filters. Declared via {@link setHideNonApplicableFilters}.
   */
  hideNonApplicableFilters?: boolean;
  noPadding?: boolean;
  /**
   * Render the panel before the first query result arrives. Declared via {@link setRenderBeforeData}.
   */
  renderBeforeData?: boolean;
  isInternalField?: FieldMatcher;
  /** @internal - set via {@link setScreenshotImage}, read by the panel screenshot service. */
  onScreenshot?: PanelScreenshotHandler;
  dataSupport: PanelPluginDataSupport = {
    annotations: false,
    alertStates: false,
  };

  constructor(panel: ComponentType<PanelProps<TOptions>> | null) {
    super();
    this.panel = panel;
  }

  get defaults() {
    let result = this._defaults || {};

    if (!this._defaults && this.optionsSupplier) {
      const builder = new PanelOptionsEditorBuilder<TOptions>();
      this.optionsSupplier(builder, { data: [] });
      for (const item of builder.getItems()) {
        if (item.defaultValue != null) {
          set(result, item.path, item.defaultValue);
        }
      }
    }

    return result;
  }

  get fieldConfigDefaults(): FieldConfigSource<TFieldConfigOptions> {
    const configDefaults = this._fieldConfigDefaults.defaults;
    configDefaults.custom = {} as TFieldConfigOptions;

    for (const option of this.fieldConfigRegistry.list()) {
      if (option.defaultValue === undefined) {
        continue;
      }

      set(configDefaults, option.id, option.defaultValue);
    }

    return {
      defaults: {
        ...configDefaults,
      },
      overrides: this._fieldConfigDefaults.overrides,
    };
  }

  get viewPanelOptions() {
    return this._viewPanelOptions;
  }

  /** @alpha */
  get panelInteractions(): PanelInteractions | undefined {
    return this._panelInteractions;
  }

  /**
   * @deprecated setDefaults is deprecated in favor of setPanelOptions
   */
  setDefaults(defaults: TOptions) {
    deprecationWarning('PanelPlugin', 'setDefaults', 'setPanelOptions');
    this._defaults = defaults;
    return this;
  }

  get fieldConfigRegistry() {
    if (!this._fieldConfigRegistry) {
      this._fieldConfigRegistry = this._initConfigRegistry();
    }

    return this._fieldConfigRegistry;
  }

  /**
   * @deprecated setEditor is deprecated in favor of setPanelOptions
   */
  setEditor(editor: ComponentClass<PanelEditorProps<TOptions>>) {
    deprecationWarning('PanelPlugin', 'setEditor', 'setPanelOptions');
    this.editor = editor;
    return this;
  }

  setNoPadding() {
    this.noPadding = true;
    return this;
  }

  /**
   * Allow the panel to render before the first query result arrives.
   *
   * Until then, `data.state` is `NotStarted` or `Loading`, and `data.series` is empty or holds partial results.
   * Check `data.state` before showing a no-data message.
   */
  setRenderBeforeData() {
    this.renderBeforeData = true;
    return this;
  }

  setInternalFields(isInternalField: FieldMatcher) {
    this.isInternalField = isInternalField;
    return this;
  }

  /**
   * This function is called before the panel first loads if
   * the current version is different than the version that was saved.
   *
   * If shouldMigrate is provided, it will be called regardless of whether
   * the version has changed, and can explicitly opt into running the
   * migration handler
   *
   * This is a good place to support any changes to the options model
   */
  setMigrationHandler(handler: PanelMigrationHandler<TOptions>, shouldMigrate?: (panel: PanelModel) => boolean) {
    this.onPanelMigration = handler;
    this.shouldMigrate = shouldMigrate;
    return this;
  }

  /**
   * This function is called when the visualization was changed. This
   * passes in the panel model for previous visualisation options inspection
   * and panel model updates.
   *
   * This is useful for supporting PanelModel API updates when changing
   * between Angular and React panels.
   */
  setPanelChangeHandler(handler: PanelTypeChangedHandler) {
    this.onPanelTypeChanged = handler;
    return this;
  }

  /**
   * Declares that this panel can render in a content-fit layout: with no fixed
   * height, sizing to its content while the layout enforces min/max via CSS.
   * The panel receives {@link PanelProps.fitContent} and is responsible for
   * rendering in flow (or self-sizing) when it is set.
   *
   * Plugins that don't call this stay fixed-height and are not offered the
   * "fit content" layout option.
   */
  setFitContentSupport(supports = true) {
    this.supportsFitContent = supports;
    return this;
  }

  /**
   * Opts this panel out of the "non-applicable filters" pill row that dashboards
   * can show above a panel's header, listing ad-hoc filter / group-by keys that don't
   * apply to the panel's queries.
   */
  setHideNonApplicableFilters(hide = true) {
    this.hideNonApplicableFilters = hide;
    return this;
  }

  /**
   * Enables panel options editor creation
   *
   * @example
   * ```typescript
   *
   * import { ShapePanel } from './ShapePanel';
   *
   * interface ShapePanelOptions {}
   *
   * export const plugin = new PanelPlugin<ShapePanelOptions>(ShapePanel)
   *   .setPanelOptions(builder => {
   *     builder
   *       .addSelect({
   *         id: 'shape',
   *         name: 'Shape',
   *         description: 'Select shape to render'
   *         settings: {
   *           options: [
   *             {value: 'circle', label: 'Circle' },
   *             {value: 'square', label: 'Square },
   *             {value: 'triangle', label: 'Triangle }
   *            ]
   *         },
   *       })
   *   })
   * ```
   *
   * @public
   **/
  setPanelOptions(builder: PanelOptionsSupplier<TOptions>) {
    // builder is applied lazily when options UI is created
    this.optionsSupplier = builder;
    return this;
  }

  /**
   * This is used while building the panel options editor.
   *
   * @internal
   */
  getPanelOptionsSupplier(): PanelOptionsSupplier<TOptions> {
    return this.optionsSupplier ?? (() => {});
  }

  /**
   * Tells Grafana if the plugin should subscribe to annotation and alertState results.
   *
   * @example
   * ```typescript
   *
   * import { ShapePanel } from './ShapePanel';
   *
   * interface ShapePanelOptions {}
   *
   * export const plugin = new PanelPlugin<ShapePanelOptions>(ShapePanel)
   *     .useFieldConfig({})
   *     ...
   *     ...
   *     .setDataSupport({
   *       annotations: true,
   *       alertStates: true,
   *     });
   * ```
   *
   * @public
   **/
  setDataSupport(support: Partial<PanelPluginDataSupport>) {
    this.dataSupport = { ...this.dataSupport, ...support };
    return this;
  }

  /**
   * Registers read-only transformations in dashboard panels.
   *
   * Prepended transformations run before every user-configured transformation, appended ones after
   * all of them. Both run before field overrides, so the fields either position produces are
   * matchable by an override. An array result is shorthand for `prepend`. Neither is persisted to
   * the dashboard.
   *
   * The supplier receives the query result frames on every data update, so it can return
   * different transformations for different shapes of data. Empty results pass through
   * without consulting the supplier. See {@link SystemTransformationsSupplier} for what it may
   * return and {@link SystemTransformations} for the two positions.
   *
   * The query editor shows them as locked cards in its Transformations section.
   *
   * @example
   * ```typescript
   * export const plugin = new PanelPlugin<Options>(MyPanel)
   *     .setSystemTransformations(({ series }) =>
   *       series[0]?.meta?.preferredVisualisationType === 'nodeGraph'
   *         ? [{ id: 'transpose', options: {} }]
   *         : []
   *     );
   * ```
   *
   * @example
   * ```typescript
   * export const plugin = new PanelPlugin<Options>(MyPanel)
   *     .setSystemTransformations(() => ({
   *       prepend: [{ id: 'extractFields', options: {} }],
   *       append: [{ id: 'reduce', options: {} }],
   *     }));
   * ```
   *
   * @alpha
   **/
  setSystemTransformations(supplier: SystemTransformationsSupplier) {
    this.systemTransformationsSupplier = supplier;
    return this;
  }

  /**
   * Transformations registered via {@link setSystemTransformations}, normalized to explicit
   * positions so callers never have to handle the array shorthand. Both groups are empty when the
   * plugin registered none, and when its supplier throws. Never throws.
   *
   * @internal
   */
  getSystemTransformations(ctx: SystemTransformationsContext): ResolvedSystemTransformations {
    let registered: ReturnType<SystemTransformationsSupplier>;

    try {
      registered = this.systemTransformationsSupplier?.(ctx);
    } catch (err) {
      // Callers run the supplier from inside the panel's data pipeline and from inside an editor
      // render, so an escaping exception would error the panel's data or take down the edit pane.
      // Registering nothing leaves the panel on its untransformed data, the same outcome as a plugin
      // that never called setSystemTransformations. Reported once, because those callers reach this on
      // every data update and every render.
      if (!this.systemTransformationsSupplierFailed) {
        this.systemTransformationsSupplierFailed = true;
        console.error(`Panel plugin "${this.meta?.id}" threw from its setSystemTransformations supplier`, err);
      }

      return { prepend: [], append: [] };
    }

    if (!registered) {
      return { prepend: [], append: [] };
    }

    return Array.isArray(registered)
      ? { prepend: registered, append: [] }
      : { prepend: registered.prepend ?? [], append: registered.append ?? [] };
  }

  /**
   * Whether the plugin registered transformations at all, without running the supplier. Answers the
   * data-independent half of the question, which {@link getSystemTransformations} cannot: it needs
   * frames, and a supplier is free to return none for a given set of them.
   *
   * @internal
   */
  hasSystemTransformations() {
    return this.systemTransformationsSupplier !== undefined;
  }

  /**
   * Allows specifying which standard field config options panel should use and defining default values
   *
   * @example
   * ```typescript
   *
   * import { ShapePanel } from './ShapePanel';
   *
   * interface ShapePanelOptions {}
   *
   * // when plugin should use all standard options
   * export const plugin = new PanelPlugin<ShapePanelOptions>(ShapePanel)
   *  .useFieldConfig();
   *
   * // when plugin should only display specific standard options
   * // note, that options will be displayed in the order they are provided
   * export const plugin = new PanelPlugin<ShapePanelOptions>(ShapePanel)
   *  .useFieldConfig({
   *    standardOptions: [FieldConfigProperty.Min, FieldConfigProperty.Max]
   *   });
   *
   * // when standard option's default value needs to be provided
   * export const plugin = new PanelPlugin<ShapePanelOptions>(ShapePanel)
   *  .useFieldConfig({
   *    standardOptions: [FieldConfigProperty.Min, FieldConfigProperty.Max],
   *    standardOptionsDefaults: {
   *      [FieldConfigProperty.Min]: 20,
   *      [FieldConfigProperty.Max]: 100
   *    }
   *  });
   *
   * // when custom field config options needs to be provided
   * export const plugin = new PanelPlugin<ShapePanelOptions>(ShapePanel)
   *  .useFieldConfig({
   *    useCustomConfig: builder => {
   *      builder
   *       .addNumberInput({
   *         id: 'shapeBorderWidth',
   *         name: 'Border width',
   *         description: 'Border width of the shape',
   *         settings: {
   *           min: 1,
   *           max: 5,
   *         },
   *       })
   *       .addSelect({
   *         id: 'displayMode',
   *         name: 'Display mode',
   *         description: 'How the shape shout be rendered'
   *         settings: {
   *         options: [{value: 'fill', label: 'Fill' }, {value: 'transparent', label: 'Transparent }]
   *       },
   *     })
   *   },
   *  });
   *
   * ```
   *
   * @public
   */
  useFieldConfig(config: SetFieldConfigOptionsArgs<TFieldConfigOptions, TOptions> = {}) {
    // builder is applied lazily when custom field configs are accessed
    this._initConfigRegistry = () => createFieldConfigRegistry(config, this.meta.name);

    return this;
  }

  /**
   * @deprecated use VisualizationSuggestionsSupplier
   */
  setSuggestionsSupplier(supplier: VisualizationSuggestionsSupplierDeprecated): this;
  /**
   * sets function that can return visualization examples and suggestions.
   */
  setSuggestionsSupplier(supplier: VisualizationSuggestionsSupplier<TOptions, TFieldConfigOptions>): this;
  setSuggestionsSupplier(
    supplier:
      | VisualizationSuggestionsSupplier<TOptions, TFieldConfigOptions>
      | VisualizationSuggestionsSupplierDeprecated
  ): this {
    if (typeof supplier !== 'function') {
      deprecationWarning(
        'PanelPlugin',
        'plugin.setSuggestionsSupplier(new Supplier())',
        'plugin.setSuggestionsSupplier(dataSummary => [...])'
      );
      return this;
    }
    this.suggestionsSupplier = supplier;
    return this;
  }

  /**
   * @alpha
   * get suggestions based on the PanelDataSummary
   */
  getSuggestions(
    panelDataSummary: PanelDataSummary
  ): Array<PanelPluginVisualizationSuggestion<TOptions, TFieldConfigOptions>> | void {
    const withDefaults = (
      suggestion: VisualizationSuggestion<TOptions, TFieldConfigOptions>
    ): Omit<PanelPluginVisualizationSuggestion<TOptions, TFieldConfigOptions>, 'hash'> =>
      defaultsDeep(suggestion, {
        pluginId: this.meta.id,
        name: this.meta.name,
        options: {},
        fieldConfig: {
          defaults: {},
          overrides: [],
        },
      } satisfies Omit<PanelPluginVisualizationSuggestion<TOptions, TFieldConfigOptions>, 'hash'>);
    return this.suggestionsSupplier?.(panelDataSummary)?.map(
      (s): PanelPluginVisualizationSuggestion<TOptions, TFieldConfigOptions> => {
        const suggestionWithDefaults = withDefaults(s);
        return Object.assign(suggestionWithDefaults, { hash: getSuggestionHash(suggestionWithDefaults) });
      }
    );
  }

  /**
   * @alpha
   * Register a supplier of presets for a panel plugin
   */
  setPresetsSupplier(supplier: VisualizationPresetsSupplier<TOptions, TFieldConfigOptions>): this {
    this.presetsSupplier = supplier;
    return this;
  }

  /**
   * @alpha
   * Return style presets for a panel plugin
   */
  getPresets(
    context: VisualizationPresetsContext = {}
  ): Array<PanelPluginVisualizationSuggestion<TOptions, TFieldConfigOptions>> | void {
    const withDefaults = (
      suggestion: VisualizationSuggestion<TOptions, TFieldConfigOptions>
    ): Omit<PanelPluginVisualizationSuggestion<TOptions, TFieldConfigOptions>, 'hash'> =>
      defaultsDeep(suggestion, {
        pluginId: this.meta.id,
        name: this.meta.name,
        options: {},
        fieldConfig: {
          defaults: {},
          overrides: [],
        },
      } satisfies Omit<PanelPluginVisualizationSuggestion<TOptions, TFieldConfigOptions>, 'hash'>);

    return this.presetsSupplier?.(context)?.map((s) => {
      const withDefaultsApplied = withDefaults(s);
      return Object.assign(withDefaultsApplied, { hash: getSuggestionHash(withDefaultsApplied) });
    });
  }

  /**
   * @alpha
   * Register the quick edits offered for this panel's options, in the order they are shown. Quick edits from
   * `@grafana/data` and `@grafana/ui` cover the standard and shared options, e.g. {@link unitQuickEdit}; the plugin
   * defines its own for the rest. Without quick edits, none are offered.
   *
   * The built-in panels share one order, so a quick edit sits in about the same place on each of them: presets,
   * thresholds, unit, range and calculation, then the panel's own quick edits, most used first, then legend and
   * tooltip. Following it keeps a panel familiar to people who know the others.
   *
   * ```ts
   * export const plugin = new PanelPlugin<Options>(MyPanel)
   *   .setPanelOptions(...)
   *   .setQuickEdits(() => [
   *     unitQuickEdit(),
   *     { id: 'shape', title: 'Shape', icon: 'circle', optionIds: ['shape'] },
   *     commonOptionsBuilder.legendQuickEdit(),
   *   ]);
   * ```
   */
  setQuickEdits(supplier: PanelQuickEditsSupplier<TOptions, TFieldConfigOptions>): this {
    this.quickEditsSupplier = supplier;
    return this;
  }

  /**
   * @alpha
   * Return the panel's quick edits in the display order defined by the plugin.
   */
  getQuickEdits(): Array<PanelQuickEdit<TOptions, TFieldConfigOptions>> {
    return this.quickEditsSupplier?.() ?? [];
  }

  /**
   * @alpha
   * Whether the plugin registered a presets supplier
   */
  hasPresetsSupplier(): boolean {
    return Boolean(this.presetsSupplier);
  }

  /**
   * @deprecated use getSuggestions
   * we have to keep this method intact to support cloud-onboarding plugin.
   */
  getSuggestionsSupplier() {
    const withDefaults = (
      suggestion: VisualizationSuggestion<TOptions, TFieldConfigOptions>
    ): Omit<PanelPluginVisualizationSuggestion<TOptions, TFieldConfigOptions>, 'hash'> =>
      defaultsDeep(suggestion, {
        pluginId: this.meta.id,
        name: this.meta.name,
        options: {},
        fieldConfig: {
          defaults: {},
          overrides: [],
        },
      } satisfies Omit<PanelPluginVisualizationSuggestion<TOptions, TFieldConfigOptions>, 'hash'>);

    return {
      getSuggestionsForData: (builder: VisualizationSuggestionsBuilder) => {
        deprecationWarning('PanelPlugin', 'getSuggestionsSupplier()', 'getSuggestions(panelDataSummary)');
        this.suggestionsSupplier?.(builder.dataSummary)?.forEach((s) => {
          builder.getListAppender(withDefaults(s)).append(s);
        });
      },
    };
  }

  hasPluginId(pluginId: string) {
    return this.meta.id === pluginId;
  }

  /**
   * Register a screenshot handler for this panel.
   *
   * Used by canvas / WebGL panels (geomap, flamegraph, heatmap, canvas, etc.)
   * that the default capture path cannot render correctly. The handler
   * receives the panel's wrapping DOM element plus the requested image format
   * and returns a `Blob`, `null` (fall through to the default path), or throws
   * (fail the capture).
   *
   * Consumed by `getPanelScreenshotService().capture()` from `@grafana/runtime`.
   *
   * @example
   * ```ts
   * new PanelPlugin(MyCanvasPanel).setScreenshotImage(async ({ element, format }) => {
   *   const canvas = element.querySelector<HTMLCanvasElement>('canvas');
   *   if (!canvas) {
   *     return null; // fall through to default capture path
   *   }
   *   // Re-render synchronously before reading - required for WebGL contexts
   *   // that don't preserve their drawing buffer.
   *   myRenderer.renderSync();
   *   const mimeType = format === 'jpeg' ? 'image/jpeg' : format === 'webp' ? 'image/webp' : 'image/png';
   *   return await new Promise<Blob | null>((resolve) =>
   *     canvas.toBlob(resolve, mimeType, format === 'png' ? undefined : 0.92)
   *   );
   * });
   * ```
   *
   * @alpha
   */
  setScreenshotImage(handler: PanelScreenshotHandler) {
    this.onScreenshot = handler;
    return this;
  }

  /**
   * Set options for the view panel side pane, which can include enabling fanout and adding quick toggles for options and field config defaults.
   */
  setViewPanelOptions(options: PanelPluginViewOptions) {
    this._viewPanelOptions = options;
    return this;
  }

  /** @alpha */
  setPanelInteractions(interactions: PanelInteractions) {
    this._panelInteractions = interactions;
    return this;
  }
}
