/**
 * This file is used to share internal grafana/data code with Grafana core.
 * Note that these exports are also used within Enterprise.
 *
 * Through the exports declared in package.json we can import this code in core Grafana and the grafana/data
 * package will continue to be able to access all code when it's published to npm as it's private to the package.
 *
 * During the pnpm pack lifecycle the exports[./internal] property is deleted from the package.json
 * preventing the code from being importable by plugins or other npm packages making it truly "internal".
 *
 */

export {
  actionsOverrideProcessor,
  getVarMappingKind,
  hasVarMappingVariableReference,
  isInVarMappingRange,
  isVarMappingExpressionInput,
  type VarMappingKind,
} from '../field/overrides/processors';
export { setVarMappingsEnabledResolver } from '../field/fieldOverrides';
export { hasValidFieldMatcherOptions } from '../transformations/matchers/fieldMatcherOptions';
export {
  clearCustomFieldConfig,
  clearCustomVarMappings,
  isVarMappingProp,
  unwrapVarMappingPropId,
  wrapVarMappingPropId,
} from '../panel/getPanelOptionsWithDefaults';
export { nullToUndefThreshold } from '../transformations/transformers/nulls/nullToUndefThreshold';
export { applyNullInsertThreshold } from '../transformations/transformers/nulls/nullInsertThreshold';
export {
  NULL_EXPAND,
  NULL_REMOVE,
  NULL_RETAIN,
  isLikelyAscendingVector,
  maybeSortFrame,
} from '../transformations/transformers/joinDataFrames';
export { ConcatenateFrameNameMode, type ConcatenateTransformerOptions } from '../transformations/transformers/concat';
export {
  type ConvertFieldTypeOptions,
  type ConvertFieldTypeTransformerOptions,
  convertFieldType,
} from '../transformations/transformers/convertFieldType';
export {
  convertFrameTypeTransformer,
  type ConvertFrameTypeTransformerOptions,
  FrameType,
} from '../transformations/transformers/convertFrameType';
export {
  filterFieldsByNameTransformer,
  type FilterFieldsByNameTransformerOptions,
} from '../transformations/transformers/filterByName';
export { type FilterFramesByRefIdTransformerOptions } from '../transformations/transformers/filterByRefId';
export { FormatStringOutput, type FormatStringTransformerOptions } from '../transformations/transformers/formatString';
export { organizeFieldsTransformer } from '../transformations/transformers/organize';
export { labelsToFieldsTransformer } from '../transformations/transformers/labelsToFields';
export { type FormatTimeTransformerOptions } from '../transformations/transformers/formatTime';
export {
  type GroupByFieldOptions,
  GroupByOperationID,
  type GroupByTransformerOptions,
} from '../transformations/transformers/groupBy';
export {
  type GroupToNestedTableTransformerOptions,
  type GroupToNestedTableTransformerOptionsV2,
  type GroupToNestedTableMatcherConfig,
  SHOW_NESTED_HEADERS_DEFAULT,
  EXPAND_ALL_ROWS_DEFAULT,
  migrateGroupToNestedTableOptions,
  isV1GroupToNestedTableOptions,
} from '../transformations/transformers/groupToNestedTable';
export {
  type BinaryValue,
  type BinaryOptions,
  CalculateFieldMode,
  type CalculateFieldTransformerOptions,
  getNameFromOptions,
  defaultWindowOptions,
  checkBinaryValueType,
  type CumulativeOptions,
  getFieldTemplateReference,
  parseFieldTemplate,
  type ReduceOptions,
  type TemplateOptions,
  type UnaryOptions,
  WindowAlignment,
  type WindowOptions,
  WindowSizeMode,
} from '../transformations/transformers/calculateField';
export { type SeriesToRowsTransformerOptions } from '../transformations/transformers/seriesToRows';
export { histogramFieldInfo, type HistogramTransformerInputs } from '../transformations/transformers/histogram';
export { joinByFieldTransformer, type JoinByFieldOptions } from '../transformations/transformers/joinByField';
export { JoinMode } from '../transformations/transformers/joinShared';
export { LabelsToFieldsMode, type LabelsToFieldsOptions } from '../transformations/transformers/labelsToFields';
export { type LimitTransformerOptions } from '../transformations/transformers/limit';
export { type MergeTransformerOptions } from '../transformations/transformers/merge';
export {
  reduceTransformer,
  ReduceTransformerMode,
  type ReduceTransformerOptions,
} from '../transformations/transformers/reduce';
export {
  createOrderFieldsComparer,
  Order,
  OrderByMode,
  OrderByType,
  type OrderByItem,
} from '../transformations/transformers/order';
export { type RenameByRegexTransformerOptions } from '../transformations/transformers/renameByRegex';
export { type OrganizeFieldsTransformerOptions } from '../transformations/transformers/organize';
export { compareValues } from '../transformations/matchers/compareValues';
export {
  type SortByField,
  type SortByTransformerOptions,
  sortByTransformer,
} from '../transformations/transformers/sortBy';
export { type TransposeTransformerOptions } from '../transformations/transformers/transpose';
export {
  type FilterByValueTransformerOptions,
  FilterByValueMatch,
  FilterByValueType,
  type FilterByValueFilter,
} from '../transformations/transformers/filterByValue';
export { getMatcherConfig } from '../transformations/transformers/filterByName';
export { mockTransformationsRegistry } from '../utils/tests/mockTransformationsRegistry';
export { noopTransformer } from '../transformations/transformers/noop';
export { DataTransformerID } from '../transformations/transformers/ids';

export { mergeTransformer } from '../transformations/transformers/merge';
export { getThemeById } from '../themes/registry';
export { GrafanaEdition } from '../types/config';
export { SIPrefix } from '../valueFormats/symbolFormatters';

export { type PluginAddedLinksConfigureFunc, type PluginExtensionEventHelpers } from '../types/pluginExtensions';

export { getStreamingFrameOptions } from '../dataframe/StreamingDataFrame';
export { fieldIndexComparer } from '../field/fieldComparers';
export { decoupleHideFromState } from '../field/decoupleHideFromState';
export { findNumericFieldMinMax } from '../field/fieldOverrides';
export { type PluginViewOptionsQuickToggles, type PanelPluginViewOptions } from '../panel/PanelPlugin';
export { sanitize, sanitizeUrl } from '../text/sanitize';
export { getPanelDataStatusItems, PanelStatusStore } from '../panel/PanelNotices';

export { NewThemeOptionsSchema } from '../themes/createTheme';
export { createFieldsOrdererAuto } from '../transformations/transformers/order';
export { getRowIdentity } from '../transformations/frameIdentity';

export { filterByValueTransformer, type FilterByValueConfig } from '../transformations/transformers/filterByValue';
export {
  type ValueSetOptions,
  isPillCellField,
  getValueSetCandidates,
} from '../transformations/matchers/valueMatchers/setMatchers';
export { getPillElements } from '../transformations/matchers/pillElements';
export { dateTimeFormatTimeAgoShort } from '../datetime/formatter';
export { getAllowedRestrictedGrafanaApis } from '../context/plugins/RestrictedGrafanaApis';

export { getFieldColorPalette } from '../field/fieldColor';
export { cacheFieldUniqueIds, getFieldUniqueId } from '../field/fieldState';
export { getValueMappingResult, isNumeric } from '../utils/valueMappings';
