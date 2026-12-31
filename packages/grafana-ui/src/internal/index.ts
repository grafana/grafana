/**
 * This file is used to share internal grafana/ui code with Grafana core.
 * Note that these exports are also used within Enterprise.
 *
 * Through the exports declared in package.json we can import this code in core Grafana and the grafana/ui
 * package will continue to be able to access all code when it's published to npm as it's private to the package.
 *
 * During the pnpm pack lifecycle the exports[./internal] property is deleted from the package.json
 * preventing the code from being importable by plugins or other npm packages making it truly "internal".
 *
 */

export { groupPanelStatusItems } from '../components/PanelChrome/groupPanelStatusItems';
export { useDragAndDrop } from '../components/DragAndDrop/useDragAndDrop';
export type { DragAndDropComponents, DragAndDropModule } from '../components/DragAndDrop/useDragAndDrop';

export { UPlotChart } from '../components/uPlot/Plot';
export { EventsCanvasView } from '../components/uPlot/geometries/EventsCanvas';
export { type AxisProps, UPLOT_AXIS_FONT_SIZE, timeUnitSize } from '../components/uPlot/config/UPlotAxisBuilder';
export {
  type Renderers,
  UPlotConfigBuilder,
  type UPlotConfigPrepFn,
} from '../components/uPlot/config/UPlotConfigBuilder';
export { type ScaleProps } from '../components/uPlot/config/UPlotScaleBuilder';
export { type BarGeometry, getBarGeometry } from '../components/uPlot/config/UPlotSeriesBuilder';
export {
  pluginLog,
  preparePlotData2,
  getStackingGroups,
  getDisplayValuesForCalcs,
  type StackingGroup,
} from '../components/uPlot/utils';
export { hasVisibleLegendSeries, PlotLegend } from '../components/uPlot/PlotLegend';
export { shouldShowLegend } from '../components/VizLegend/utils';
export { getScaleGradientFn } from '../components/uPlot/config/gradientFills';
export { buildScaleKey } from '../components/uPlot/internal';
export { type TimeRange2, TooltipHoverMode } from '../components/uPlot/plugins/TooltipPlugin2';
export type { FacetedData, FacetSeries } from '../components/uPlot/types';

export { getResponsiveStyle, type ResponsiveProp } from '../components/Layout/utils/responsiveness';
export { ColorSwatch } from '../components/ColorPicker/ColorSwatch';

export { FieldNamePicker } from '../components/MatchersUI/FieldNamePicker';
export { comparisonOperationOptions } from '../components/MatchersUI/FieldValueMatcher';
export {
  frameHasName,
  getFrameFieldsDisplayNames,
  useFieldDisplayNames,
  useMatcherSelectOptions,
} from '../components/MatchersUI/utils';
export type { FieldMatcherUIRegistryItem } from '../components/MatchersUI/types';
export { RefIDMultiPicker, RefIDPicker, stringsToRegexp } from '../components/MatchersUI/FieldsByFrameRefIdMatcher';
export { getAllFieldTypeIconOptions } from '../components/MatchersUI/FieldTypeMatcherEditor';

export { getStyles as getSliderStyles } from '../components/Slider/styles';
export { getSelectStyles } from '../components/Select/getSelectStyles';
export type { Props as InputProps } from '../components/Input/Input';
export { getLabelStyles } from '../components/Forms/Label';
export type { ModalsContextState } from '../components/Modal/ModalsContext';
export { ModalBase, type ModalBaseProps } from '../components/Modal/ModalBase';
export { getModalStyles } from '../components/Modal/getModalStyles';
export { MultiValueRemove, type MultiValueRemoveProps } from '../components/Select/MultiValue';
export { getSvgSize } from '../components/Icon/utils';
export { LoadingIndicator } from '../components/PanelChrome/LoadingIndicator';
export {
  PanelChromeHeaderControlsContext,
  usePanelChromeHeaderControls,
  type PanelChromeHeaderControls,
} from '../components/PanelChrome/PanelChromeHeaderControlsContext';
export { getButtonStyles } from '../components/Button/StyledButton.styles';
export { type ButtonLinkProps } from '../components/LinkButton/LinkButton';
export {
  type TableSortByFieldState,
  type TableFieldOptions,
  TableCellDisplayMode,
  FILTER_FOR_OPERATOR,
  FILTER_OUT_OPERATOR,
} from '../components/Table/types';
export { defaultSparklineCellConfig } from '../components/Table/Cells/SparklineCell';
export { TableCell } from '../components/Table/Cells/TableCell';
export { useTableStyles } from '../components/Table/TableRT/styles';
export { migrateTableDisplayModeToCellOptions } from '../components/Table/cellUtils';
export {
  type DataLinksContextMenuApi,
  type DataLinksMenuTriggerProps,
} from '../components/DataLinks/DataLinksContextMenu';
export { MenuDivider } from '../components/Menu/MenuDivider';
export { MenuLabelTooltipContext } from '../components/Menu/MenuLabelTooltipContext';
export { AbstractList } from '../components/List/AbstractList';
export type { HttpSettingsBaseProps, AzureAuthSettings } from '../components/DataSourceSettings/types';
export { TimeZoneOffset, formatUtcOffset } from '../components/DateTimePickers/TimeZonePicker/TimeZoneOffset';
export { TimeZoneTitle, getTimeZoneTitle } from '../components/DateTimePickers/TimeZonePicker/TimeZoneTitle';
export {
  getTimeZoneDisplayInfo,
  type TimeZoneDisplayInfo,
} from '../components/DateTimePickers/TimeZonePicker/timeZoneUtils';
export type { CodeEditorProps } from '../components/Monaco/types';
export { type Props as InlineFieldProps } from '../components/Forms/InlineField';
export { DataLinkSuggestions } from '../components/DataLinks/DataLinkSuggestions';
export { type Props as AlertProps } from '../components/Alert/Alert';
export { type TooltipPlacement } from '../components/Tooltip/types';
export { ConfirmContent, type ConfirmContentProps } from '../components/ConfirmModal/ConfirmContent';

export { EmotionPerfTest } from '../components/ThemeDemos/EmotionPerfTest';
export { ThemeDemo } from '../components/ThemeDemos/ThemeDemo';

export { mapMouseEventToMode } from '../components/VizLegend/utils';
export { Carousel } from '../components/Carousel/Carousel';
export { SearchStatus, type SearchStatusProps } from '../components/SearchStatus/SearchStatus';
export { GrotCompleted } from '../components/EmptyState/GrotCompleted/GrotCompleted';

export { getFocusStyles, getMouseFocusStyles, getTooltipContainerStyles } from '../themes/mixins';

export { optsWithHideZeros } from '../options/builder/tooltip';
export { StackingEditor } from '../options/builder/stacking';
export { addHideFrom } from '../options/builder/hideSeries';
export { ScaleDistributionEditor } from '../options/builder/axis';

export { useComponentInstanceId } from '../utils/useComponetInstanceId';
export { closePopover } from '../utils/closePopover';

export { flattenTokens } from '../slate-plugins/slate-prism';
export { RadialGauge } from '../components/RadialGauge/RadialGauge';

export { MaybeWrapWithLink } from '../components/Table/TableNG/components/MaybeWrapWithLink';
export type { AdHocFilterItem, TableFilterInteraction } from '../components/Table/TableNG/types';
export { useColumnTransformations } from '../components/Table/TableNG/transformations/useColumnTransformations';
export { getSourceFrameIndex } from '../components/Table/TableNG/transformations/columnContext';

export { getInternalRadius, getExternalRadius } from '../themes/mixins';
export { BrandingContext, useBranding, type BrandingContextValue } from '../components/Branding/BrandingContext';
export { DRAWER_INSIDE_ATTRIBUTE } from '../components/Drawer/Drawer';

export { InternalCodeMirrorEditor } from '../components/CodeMirror/CodeEditorLazy';
export type { InternalCodeMirrorEditorProps, CodeMirrorExtension } from '../components/CodeMirror/types';

export { TimeRangePickerContext } from '../components/DateTimePickers/TimeRangePicker/TimeRangePickerContext';

export {
  ExperimentalTimeRangePicker,
  type ExperimentalTimeRangePickerProps,
} from '../components/DateTimePickers/TimeRangePicker';

export { setRemovalUsageReporter, useRemovalUsage } from '../graveyard/removalUsage';
