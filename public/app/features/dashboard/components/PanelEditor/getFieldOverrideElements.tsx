import { css } from '@emotion/css';
import { cloneDeep, isEqual } from 'lodash';

import {
  type FieldConfigOptionsRegistry,
  type SelectableValue,
  isSystemOverride as isSystemOverrideGuard,
  type VariableSuggestionsScope,
  type DynamicConfigValue,
  type ConfigOverrideRule,
  fieldMatchers,
  type FieldConfigSource,
  type DataFrame,
  type StandardEditorContext,
  FieldType,
} from '@grafana/data';
import {
  getVarMappingKind,
  hasValidFieldMatcherOptions,
  isVarMappingExpressionInput,
  isVarMappingProp,
  wrapVarMappingPropId,
} from '@grafana/data/internal';
import { t } from '@grafana/i18n';
import { type MatcherScope } from '@grafana/schema';
import {
  Alert,
  fieldMatchersUI,
  getUniqueMatcherScopes,
  MatcherScopeSelector,
  buildScopeOptions,
  useStyles2,
  ValuePicker,
  useFieldMatchersOptions,
} from '@grafana/ui';
import { getDataLinksVariableSuggestions } from 'app/features/panel/panellinks/link_srv';

import { DynamicConfigValueEditor } from './DynamicConfigValueEditor';
import { OptionsPaneCategoryDescriptor } from './OptionsPaneCategoryDescriptor';
import { OptionsPaneItemDescriptor } from './OptionsPaneItemDescriptor';
import { OverrideCategoryTitle } from './OverrideCategoryTitle';

const ALLOWED_SCOPES: MatcherScope[] = ['series', 'nested'];

function getFramesForMatcherScope(data: DataFrame[], scope?: MatcherScope): DataFrame[] {
  if (scope !== 'nested') {
    return data;
  }
  for (const frame of data) {
    for (const field of frame.fields) {
      if (field.type === FieldType.nestedFrames && field.values.length > 0) {
        return field.values[0];
      }
    }
  }
  return data;
}

/** An override change, described by registry ids only. Matcher options and property values are never included. */
export type OverrideChange =
  | { item: 'add_override' | 'remove_override' | 'change_override_matcher'; overrideIndex: number; matcherId: string }
  | {
      item: 'add_override_property' | 'change_override_property' | 'remove_override_property';
      overrideIndex: number;
      matcherId: string;
      propertyId: string;
    };

export function getFieldOverrideCategories(
  fieldConfig: FieldConfigSource,
  registry: FieldConfigOptionsRegistry,
  data: DataFrame[],
  searchQuery: string,
  onFieldConfigsChange: (config: FieldConfigSource) => void,
  // Panel options, so an override editor can render against them
  options?: Record<string, unknown>,
  varMappingsEnabled = false,
  onOverrideChanged?: (change: OverrideChange) => void
): OptionsPaneCategoryDescriptor[] {
  const categories: OptionsPaneCategoryDescriptor[] = [];
  const currentFieldConfig = fieldConfig;

  if (!registry || registry.isEmpty()) {
    return [];
  }

  const onOverrideChange = (index: number, override: ConfigOverrideRule) => {
    let overrides = cloneDeep(currentFieldConfig.overrides);
    overrides[index] = override;
    onFieldConfigsChange({ ...currentFieldConfig, overrides });
  };

  const onOverrideRemove = (overrideIndex: number) => {
    const matcherId = currentFieldConfig.overrides[overrideIndex].matcher.id;
    let overrides = cloneDeep(currentFieldConfig.overrides);
    overrides.splice(overrideIndex, 1);
    onFieldConfigsChange({ ...currentFieldConfig, overrides });
    onOverrideChanged?.({ item: 'remove_override', overrideIndex, matcherId });
  };

  const onOverrideAdd = (value: SelectableValue<string>) => {
    const info = fieldMatchers.getIfExists(value.value!);
    if (!info) {
      return;
    }

    onFieldConfigsChange({
      ...currentFieldConfig,
      overrides: [
        ...currentFieldConfig.overrides,
        { matcher: { id: info.id, options: info.defaultOptions }, properties: [] },
      ],
    });
    onOverrideChanged?.({
      item: 'add_override',
      overrideIndex: currentFieldConfig.overrides.length,
      matcherId: info.id,
    });
  };

  const uniqueMatcherScopes = getUniqueMatcherScopes(data);

  /**
   * Main loop through all override rules
   */
  for (let idx = 0; idx < currentFieldConfig.overrides.length; idx++) {
    const override = currentFieldConfig.overrides[idx];
    const overrideData = getFramesForMatcherScope(data, override.matcher.scope);
    const context: StandardEditorContext<unknown, unknown> = {
      data: overrideData,
      options,
      fieldConfig: currentFieldConfig,
      getSuggestions: (scope?: VariableSuggestionsScope) => getDataLinksVariableSuggestions(overrideData, scope),
      isOverride: true,
    };
    const overrideName = t('dashboard.get-field-override-categories.override-name', 'Override {{overrideNum}}', {
      overrideNum: idx + 1,
    });
    const overrideId = `panel-options-override-${idx}`;
    const matcherUi = fieldMatchersUI.getIfExists(override.matcher.id);
    const runtimeMatcher = fieldMatchers.getIfExists(override.matcher.id);
    const hasValidOptions = hasValidFieldMatcherOptions(override.matcher.id, override.matcher.options);

    // No usable options-pane editor: the matcher has no UI (e.g. numeric - the override still applies),
    // or its id is unknown or its options have the wrong shape (hand-edited or generated JSON - the
    // override has no effect). Matcher editors assume their options shape, so render a state that
    // cannot crash and keeps the override removable.
    if (!matcherUi || !hasValidOptions) {
      const category = new OptionsPaneCategoryDescriptor({
        title: overrideName,
        id: overrideId,
        forceOpen: true,
        renderTitle: function renderOverrideTitle(isExpanded: boolean) {
          return (
            <OverrideCategoryTitle
              override={override}
              isExpanded={isExpanded}
              registry={registry}
              overrideName={overrideName}
              onOverrideRemove={() => onOverrideRemove(idx)}
            />
          );
        },
      });

      category.addItem(
        new OptionsPaneItemDescriptor({
          skipField: true,
          id:
            runtimeMatcher && !hasValidOptions
              ? `${overrideId}-invalid-matcher-options`
              : `${overrideId}-unknown-matcher`,
          render: function renderUnknownMatcher() {
            if (runtimeMatcher && !hasValidOptions) {
              return (
                <Alert
                  severity="error"
                  title={t(
                    'dashboard.get-field-override-categories.title-invalid-matcher-options',
                    'Invalid options for matcher "{{matcherName}}"',
                    { matcherName: runtimeMatcher.name }
                  )}
                >
                  {t(
                    'dashboard.get-field-override-categories.body-invalid-matcher-options',
                    'This override has no effect. Remove it, or correct the matcher options in the dashboard JSON.'
                  )}
                </Alert>
              );
            }
            if (runtimeMatcher) {
              return (
                <Alert
                  severity="info"
                  title={t(
                    'dashboard.get-field-override-categories.title-matcher-no-editor',
                    'Matcher "{{matcherName}}" has no visual editor',
                    { matcherName: runtimeMatcher.name }
                  )}
                >
                  {t(
                    'dashboard.get-field-override-categories.body-matcher-no-editor',
                    'This override is active, but this matcher type can only be edited in the dashboard JSON.'
                  )}
                </Alert>
              );
            }
            return (
              <Alert
                severity="error"
                title={t(
                  'dashboard.get-field-override-categories.title-unknown-matcher',
                  'Unknown matcher type "{{matcherId}}"',
                  { matcherId: override.matcher.id }
                )}
              >
                {t(
                  'dashboard.get-field-override-categories.body-unknown-matcher',
                  'This override has no effect. Remove it, or correct the matcher id in the dashboard JSON.'
                )}
              </Alert>
            );
          },
        })
      );

      categories.push(category);
      continue;
    }

    const configPropertiesOptions = registry.selectOptions(
      undefined,
      (item) => !item.hideFromOverrides && item.showIfOverride?.(context) !== false,
      (item) => {
        let label = item.name;
        if (item.category) {
          label = [...item.category, item.name].join(' > ');
        }
        return label;
      }
    ).options;
    const isSystemOverride = isSystemOverrideGuard(override);
    // A way to force open new override categories
    const forceOpen = override.properties.length === 0;

    const category = new OptionsPaneCategoryDescriptor({
      title: overrideName,
      id: overrideId,
      forceOpen,
      renderTitle: function renderOverrideTitle(isExpanded: boolean) {
        return (
          <OverrideCategoryTitle
            override={override}
            isExpanded={isExpanded}
            registry={registry}
            overrideName={overrideName}
            matcherUi={matcherUi}
            onOverrideRemove={() => onOverrideRemove(idx)}
          />
        );
      },
    });

    const reportOverrideChange = (
      item:
        | 'change_override_matcher'
        | 'add_override_property'
        | 'change_override_property'
        | 'remove_override_property',
      propertyId?: string
    ) => {
      if (item === 'change_override_matcher') {
        onOverrideChanged?.({ item, overrideIndex: idx, matcherId: override.matcher.id });
      } else if (propertyId) {
        onOverrideChanged?.({ item, overrideIndex: idx, matcherId: override.matcher.id, propertyId });
      }
    };

    const onMatcherConfigChange = (options: unknown, scope: MatcherScope | undefined = override.matcher.scope) => {
      onOverrideChange(idx, { ...override, matcher: { ...override.matcher, scope, options } });
      // Some matcher editors (the regex one) call onChange on every blur. Scope isn't compared: editors send
      // their default scope when none is stored, which isn't a change either.
      if (!isEqual(options, override.matcher.options)) {
        reportOverrideChange('change_override_matcher');
      }
    };

    const onMatcherScopeChange = (scope: MatcherScope) => {
      onOverrideChange(idx, { ...override, matcher: { ...override.matcher, scope } });
      reportOverrideChange('change_override_matcher');
    };

    const onDynamicConfigValueAdd = (override: ConfigOverrideRule, value: SelectableValue<string>) => {
      const registryItem = registry.get(value.value!);
      const propertyConfig: DynamicConfigValue = { id: registryItem.id, value: registryItem.defaultValue };

      const properties = override.properties ?? [];
      properties.push(propertyConfig);

      onOverrideChange(idx, { ...override, properties });
      reportOverrideChange('add_override_property', registryItem.id);
    };

    const hasInvalidScope = override.matcher.scope && !uniqueMatcherScopes.has(override.matcher.scope);
    const scopeOptions = buildScopeOptions(uniqueMatcherScopes, override.matcher.scope, ALLOWED_SCOPES);
    const shouldShowScopeSelector = scopeOptions.length > 1 || hasInvalidScope;

    const htmlId = `${overrideId}-matcher`;
    if (shouldShowScopeSelector) {
      const scopeId = `${overrideId}-scope`;
      category.addItem(
        new OptionsPaneItemDescriptor({
          id: scopeId,
          title: t('grafana-ui.field-name-by-regex-matcher.scope', 'Target fields'),
          // @todo tooltips should be possible to add to an OptionsPanelItemDescriptor
          // tooltip: t('grafana-ui.field-name-by-regex-matcher.scope-tooltip', 'To avoid issues when applying overrides, overrides cannot be applied across multiple target scopes. The default "dataframe" scope is applied if no scope is selected.'),
          render: function renderMatcherScopeEditor() {
            return (
              <MatcherScopeSelector
                id={scopeId}
                value={override.matcher.scope}
                scopes={uniqueMatcherScopes}
                onChange={onMatcherScopeChange}
                allowedScopes={ALLOWED_SCOPES}
              />
            );
          },
        })
      );
    }

    category.addItem(
      new OptionsPaneItemDescriptor({
        id: htmlId,
        title: matcherUi.name,
        render: function renderMatcherUI() {
          return (
            <matcherUi.component
              id={htmlId}
              matcher={matcherUi.matcher}
              data={data ?? []}
              scope={override.matcher.scope}
              options={override.matcher.options}
              onChange={onMatcherConfigChange}
            />
          );
        },
      })
    );

    /**
     * Loop through all override properties
     */
    for (let propIdx = 0; propIdx < override.properties.length; propIdx++) {
      const property = override.properties[propIdx];

      // varMappings.<id> entries are edited through the row of the property they map.
      if (isVarMappingProp(property)) {
        continue;
      }

      const registryItemForProperty = registry.getIfExists(property.id);

      if (!registryItemForProperty) {
        continue;
      }

      const varMappingId = wrapVarMappingPropId(property.id);
      const varMappingKind = varMappingsEnabled ? getVarMappingKind(registryItemForProperty) : undefined;
      const varMappingExpr = varMappingKind ? override.properties.find((p) => p.id === varMappingId)?.value : undefined;
      // The stored value stays as the fallback while an expression is shown.
      const displayValue = typeof varMappingExpr === 'string' ? varMappingExpr : property.value;

      const onPropertyChange = (value: unknown) => {
        if (varMappingKind && isVarMappingExpressionInput(varMappingKind, value)) {
          const varMappingEntry: DynamicConfigValue = { id: varMappingId, value };
          const properties = override.properties.some((p) => p.id === varMappingId)
            ? override.properties.map((p) => (p.id === varMappingId ? varMappingEntry : p))
            : [...override.properties, varMappingEntry];
          onOverrideChange(idx, { ...override, properties });
          reportOverrideChange('change_override_property', property.id);
          return;
        }

        // Writing a plain value also drops the expression, so the plain value takes effect. With the
        // flag off this is the only way to get rid of an expression saved with the flag on.
        const properties = override.properties
          .map((prop, i) => (i === propIdx ? { ...prop, value } : prop))
          .filter((p) => p.id !== varMappingId);

        onOverrideChange(idx, { ...override, properties });
        reportOverrideChange('change_override_property', property.id);
      };

      const onPropertyRemove = () => {
        onOverrideChange(idx, {
          ...override,
          properties: override.properties.filter((p, i) => i !== propIdx && p.id !== varMappingId),
        });
        reportOverrideChange('remove_override_property', property.id);
      };

      const htmlId = `${overrideId}-property-${property.id}`;

      /**
       * Add override property item
       */
      category.addItem(
        new OptionsPaneItemDescriptor({
          skipField: true,
          id: htmlId,
          render: function renderPropertyEditor() {
            return (
              <DynamicConfigValueEditor
                key={htmlId}
                isSystemOverride={isSystemOverride}
                onChange={onPropertyChange}
                onRemove={onPropertyRemove}
                property={{ ...property, value: displayValue }}
                registry={registry}
                context={context}
                searchQuery={searchQuery}
                varMappingKind={varMappingKind}
              />
            );
          },
        })
      );
    }

    /**
     * Add button that adds new overrides
     */
    if (!isSystemOverride && override.matcher.options) {
      category.addItem(
        new OptionsPaneItemDescriptor({
          skipField: true,
          id: `${overrideId}-add-button`,
          render: function renderAddPropertyButton() {
            return (
              <ValuePicker
                key="Add override property"
                label={t(
                  'dashboard.get-field-override-categories.label-add-override-property',
                  'Add override property'
                )}
                variant="secondary"
                isFullWidth={true}
                icon="plus"
                menuPlacement="auto"
                options={configPropertiesOptions}
                onChange={(v) => onDynamicConfigValueAdd(override, v)}
              />
            );
          },
        })
      );
    }

    categories.push(category);
  }

  categories.push(
    new OptionsPaneCategoryDescriptor({
      title: t('dashboard.get-field-override-categories.title.add-button', 'add button'),
      id: 'add button',
      customRender: () => <AddButtonWrapper key="Add override" onOverrideAdd={onOverrideAdd} />,
    })
  );

  return categories;
}

function AddButtonWrapper({ onOverrideAdd }: { onOverrideAdd: (value: SelectableValue<string>) => void }) {
  const options = useFieldMatchersOptions();
  const styles = useStyles2((theme) =>
    css({
      borderTop: `1px solid ${theme.colors.border.weak}`,
      padding: `${theme.spacing(2)}`,
      display: 'flex',
    })
  );

  return (
    <div className={styles}>
      <ValuePicker
        icon="plus"
        label={t('dashboard.get-field-override-categories.label-add-field-override', 'Add field override')}
        variant="secondary"
        menuPlacement="auto"
        isFullWidth={true}
        size="md"
        options={options}
        onChange={(value) => onOverrideAdd(value)}
      />
    </div>
  );
}
