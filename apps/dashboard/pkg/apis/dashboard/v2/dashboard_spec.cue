// This file is managed by grafana-app-sdk - DO NOT EDIT MANUALLY
// Source: apps/dashboard/kinds/v2/dashboard_spec.cue
// To sync changes, run: make generate in apps/dashboard

package v2

DashboardSpec: {
	annotations: [...AnnotationQueryKind] | *[]

	// Configuration of dashboard cursor sync behavior.
	// "Off" for no shared crosshair or tooltip (default).
	// "Crosshair" for shared crosshair.
	// "Tooltip" for shared crosshair AND shared tooltip.
	cursorSync: DashboardCursorSync

	// Description of dashboard.
	description?: string

	// Whether a dashboard is editable or not.
	editable?: bool | *true

	elements: [ElementReference.name]: Element | *{}

	layout: GridLayoutKind | RowsLayoutKind | AutoGridLayoutKind | TabsLayoutKind

	// Links with references to other dashboards or external websites.
	links: [...DashboardLink] | *[]

	// When set to true, the dashboard will redraw panels at an interval matching the pixel width.
	// This will keep data "moving left" regardless of the query refresh rate. This setting helps
	// avoid dashboards presenting stale live data.
	liveNow?: bool

	// When set to true, the dashboard will load all panels in the dashboard when it's loaded.
	preload: bool | *false

	// Plugins only. The version of the dashboard installed together with the plugin.
	// This is used to determine if the dashboard should be updated when the plugin is updated.
	revision?: uint16

	// Tags associated with dashboard.
	tags: [...string] | *[]

	timeSettings: TimeSettingsSpec

	// Title of dashboard.
	title: string

	// Configured template variables.
	variables: [...VariableKind] | *[]

	// Prompts viewers can run on the dashboard, offered by plugins in the dashboard controls.
	prompts?: [...Prompt]

	preferences?: Preferences
}

// A prompt viewers can run on a dashboard, row, or tab, offered by plugins in its controls.
Prompt: {
	// The prompt that is run. Viewers see it on the dashboard unless it has a title.
	text: string
	// A short title viewers see on the dashboard instead of the prompt. Unset to show the prompt.
	title?: string
	// The panels to answer it from. Unset for every panel in the dashboard, row, or tab the prompt is saved on.
	sources?: [...PromptSource]
	// Placement can be used to display the prompt somewhere else on the dashboard other than above the visualisations.
	// Only prompts saved on the dashboard have a controls menu to be placed in. Rows and tabs ignore it.
	placement?: PromptPlacement
}

// Prompt placement. Defines where the prompt should be displayed.
// - "inControlsMenu" renders the prompt in the dashboard controls dropdown menu
PromptPlacement: "inControlsMenu"

// A panel that a prompt is answered from.
PromptSource: {
	// The panel, by its name in dashboard.spec.elements.
	element: ElementReference
}

// Supported dashboard elements
Element: PanelKind | LibraryPanelKind // |* more element types in the future

LibraryPanelKind: {
	kind: "LibraryPanel"
	spec: LibraryPanelKindSpec
}

LibraryPanelKindSpec: {
	// Panel ID for the library panel in the dashboard
	id: number
	// Title for the library panel in the dashboard
	title: string

	libraryPanel: LibraryPanelRef
}

// A library panel is a reusable panel that you can use in any dashboard.
// When you make a change to a library panel, that change propagates to all instances of where the panel is used.
// Library panels streamline reuse of panels across multiple dashboards.
LibraryPanelRef: {
	// Library panel name
	name: string
	// Library panel uid
	uid: string
}

AnnotationPanelFilter: {
	// Should the specified panels be included or excluded
	exclude?: bool | *false

	// Panel IDs that should be included or excluded
	ids: [...number]
}

// Annotation event field source. Defines how to obtain the value for an annotation event field.
// - "field": Find the value with a matching key (default)
// - "text": Write a constant string into the value
// - "skip": Do not include the field
AnnotationEventFieldSource: "field" | "text" | "skip" | *"field"

// Annotation event field mapping. Defines how to map a data frame field to an annotation event field.
AnnotationEventFieldMapping: {
	// Source type for the field value
	source?: AnnotationEventFieldSource | *"field"
	// Constant value to use when source is "text"
	value?: string
	// Regular expression to apply to the field value
	regex?: string
}

// "Off" for no shared crosshair or tooltip (default).
// "Crosshair" for shared crosshair.
// "Tooltip" for shared crosshair AND shared tooltip.
DashboardCursorSync: "Crosshair" | "Tooltip" | *"Off"

// Links with references to other dashboards or external resources
DashboardLink: {
	// Title to display with the link
	title: string
	// Link type. Accepted values are dashboards (to refer to another dashboard) and link (to refer to an external resource)
	// FIXME: The type is generated as `type: DashboardLinkType | dashboardLinkType.Link;` but it should be `type: DashboardLinkType`
	type: DashboardLinkType
	// Icon name to be displayed with the link
	icon: string
	// Tooltip to display when the user hovers their mouse over it
	tooltip: string
	// Link URL. Only required/valid if the type is link
	url?: string
	// List of tags to limit the linked dashboards. If empty, all dashboards will be displayed. Only valid if the type is dashboards
	tags: [...string] | *[]
	// If true, all dashboards links will be displayed in a dropdown. If false, all dashboards links will be displayed side by side. Only valid if the type is dashboards
	asDropdown: bool | *false
	// If true, the link will be opened in a new tab
	targetBlank: bool | *false
	// If true, includes current template variables values in the link as query params
	includeVars: bool | *false
	// If true, includes current time range in the link as query params
	keepTime: bool | *false
	// Placement can be used to display the link somewhere else on the dashboard other than above the visualisations.
	placement?: DashboardLinkPlacement
	// The source that registered the link (if any)
	origin?: ControlSourceRef
}

// Dashboard Link placement. Defines where the link should be displayed.
// - "inControlsMenu" renders the link in bottom part of the dashboard controls dropdown menu
DashboardLinkPlacement: "inControlsMenu"

// Annotation Query placement. Defines where the annotation query should be displayed.
// - "inControlsMenu" renders the annotation query in the dashboard controls dropdown menu
AnnotationQueryPlacement: "inControlsMenu"

// A topic is attached to DataFrame metadata in query results.
// This specifies where the data should be used.
DataTopic: "series" | "annotations" | "alertStates" @cog(kind="enum",memberNames="Series|Annotations|AlertStates")

// Transformations allow to manipulate data returned by a query before the system applies a visualization.
// Using transformations you can: rename fields, join time series data, perform mathematical operations across queries,
// use the output of one transformation as the input to another transformation, etc.
TransformationSpec: {
	// Unique identifier of the instance of the transformer
	refId?: string
	// Disabled transformations are skipped
	disabled?: bool
	// Optional frame matcher. When missing it will be applied to all results
	filter?: MatcherConfig
	// Where to pull DataFrames from as input to transformation
	topic?: DataTopic
	// Options to be passed to the transformer
	// Valid options depend on the transformer id
	options: _
}

DataLink: {
	title:        string
	url:          string
	targetBlank?: bool
}

// The data model used in Grafana, namely the data frame, is a columnar-oriented table structure that unifies both time series and table query results.
// Each column within this structure is called a field. A field can represent a single time series or table column.
// Field options allow you to change how the data is displayed in your visualizations.
FieldConfigSource: {
	// Defaults are the options applied to all fields.
	defaults: FieldConfig
	// Overrides are the options applied to specific fields overriding the defaults.
	overrides: [...{
		// Describes config override rules created when interacting with Grafana.
		"__systemRef"?: string
		matcher:        MatcherConfig
		properties: [...DynamicConfigValue]
	}]
}

// The data model used in Grafana, namely the data frame, is a columnar-oriented table structure that unifies both time series and table query results.
// Each column within this structure is called a field. A field can represent a single time series or table column.
// Field options allow you to change how the data is displayed in your visualizations.
FieldConfig: {
	// The display value for this field.  This supports template variables blank is auto
	displayName?: string

	// This can be used by data sources that return and explicit naming structure for values and labels
	// When this property is configured, this value is used rather than the default naming strategy.
	displayNameFromDS?: string

	// Human readable field metadata
	description?: string

	// An explicit path to the field in the datasource.  When the frame meta includes a path,
	// This will default to `${frame.meta.path}/${field.name}
	//
	// When defined, this value can be used as an identifier within the datasource scope, and
	// may be used to update the results
	path?: string

	// True if data source can write a value to the path. Auth/authz are supported separately
	writeable?: bool

	// True if data source field supports ad-hoc filters
	filterable?: bool

	// Unit a field should use. The unit you select is applied to all fields except time.
	// You can use the units ID available in Grafana or a custom unit.
	// Available units in Grafana: https://github.com/grafana/grafana/blob/main/packages/grafana-data/src/valueFormats/categories.ts
	// As custom unit, you can use the following formats:
	// `suffix:<suffix>` for custom unit that should go after value.
	// `prefix:<prefix>` for custom unit that should go before value.
	// `time:<format>` For custom date time formats type for example `time:YYYY-MM-DD`.
	// `si:<base scale><unit characters>` for custom SI units. For example: `si: mF`. This one is a bit more advanced as you can specify both a unit and the source data scale. So if your source data is represented as milli (thousands of) something prefix the unit with that SI scale character.
	// `count:<unit>` for a custom count unit.
	// `currency:<unit>` for custom a currency unit.
	unit?: string

	// Specify the number of decimals Grafana includes in the rendered value.
	// If you leave this field blank, Grafana automatically truncates the number of decimals based on the value.
	// For example 1.1234 will display as 1.12 and 100.456 will display as 100.
	// To display all decimals, set the unit to `String`.
	decimals?: number

	// The minimum value used in percentage threshold calculations. Leave blank for auto calculation based on all series and fields.
	min?: number
	// The maximum value used in percentage threshold calculations. Leave blank for auto calculation based on all series and fields.
	max?: number

	// Convert input values into a display string
	mappings?: [...ValueMapping]

	// Map numeric values to states
	thresholds?: ThresholdsConfig

	// Panel color configuration
	color?: FieldColor

	// The behavior when clicking on a result
	links?: [...]

	// Define interactive HTTP requests that can be triggered from data visualizations.
	actions?: [...Action]

	// Alternative to empty string
	noValue?: string

	// custom is specified by the FieldConfig field
	// in panel plugin schemas.
	custom?: {...}

	// Calculate min max per field
	fieldMinMax?: bool

	// How null values should be handled when calculating field stats
	// "null" - Include null values, "connected" - Ignore nulls, "null as zero" - Treat nulls as zero
	nullValueMode?: NullValueMode

	// Maps field-config property ids (e.g. `min`, `unit` or `custom.lineWidth`) to a dashboard-variable
	// expression resolved at render time. The property's own value is the fallback when the expression
	// doesn't resolve to a valid value for that property.
	varMappings?: {[string]: string}
}

// How null values should be handled
NullValueMode: "null" | "connected" | "null as zero"

DynamicConfigValue: {
	id:     string | *""
	value?: _
}

MatcherScope: "series" | "nested" | "annotation" | "exemplar"

// Matcher is a predicate configuration. Based on the config a set of field(s) or values is filtered in order to apply override / transformation.
// It comes with in id ( to resolve implementation from registry) and a configuration that’s specific to a particular matcher type.
MatcherConfig: {
	// The matcher id. This is used to find the matcher implementation from registry.
	id: string | *""
	// If set, limits this matcher to fields of that type. If not set, "series" mode is used.
	scope?: MatcherScope
	// The matcher options. This is specific to the matcher implementation.
	options?: _
}

Threshold: {
	// Value null means -Infinity
	value: number | null
	// Optional dashboard-variable expression (e.g. `$myVar`) resolved at render time; `value` is the numeric fallback when the expression cannot be resolved to a single finite number.
	valueExpr?: string
	color:      string
}

ThresholdsMode: "absolute" | "percentage"

ThresholdsConfig: {
	mode: ThresholdsMode
	steps: [...Threshold]
}

ValueMapping: ValueMap | RangeMap | RegexMap | SpecialValueMap

// Supported value mapping types
// `value`: Maps text values to a color or different display text and color. For example, you can configure a value mapping so that all instances of the value 10 appear as Perfection! rather than the number.
// `range`: Maps numerical ranges to a display text and color. For example, if a value is within a certain range, you can configure a range value mapping to display Low or High rather than the number.
// `regex`: Maps regular expressions to replacement text and a color. For example, if a value is www.example.com, you can configure a regex value mapping so that Grafana displays www and truncates the domain.
// `special`: Maps special values like Null, NaN (not a number), and boolean values like true and false to a display text and color. See SpecialValueMatch to see the list of special values. For example, you can configure a special value mapping so that null values appear as N/A.
MappingType: "value" | "range" | "regex" | "special"

// Maps text values to a color or different display text and color.
// For example, you can configure a value mapping so that all instances of the value 10 appear as Perfection! rather than the number.
ValueMap: {
	type: MappingType & "value"
	// Map with <value_to_match>: ValueMappingResult. For example: { "10": { text: "Perfection!", color: "green" } }
	options: [string]: ValueMappingResult
}

// Maps numerical ranges to a display text and color.
// For example, if a value is within a certain range, you can configure a range value mapping to display Low or High rather than the number.
RangeMap: {
	type: MappingType & "range"
	// Range to match against and the result to apply when the value is within the range
	options: {
		// Min value of the range. It can be null which means -Infinity
		from: float64 | null
		// Max value of the range. It can be null which means +Infinity
		to: float64 | null
		// Config to apply when the value is within the range
		result: ValueMappingResult
	}
}

// Maps regular expressions to replacement text and a color.
// For example, if a value is www.example.com, you can configure a regex value mapping so that Grafana displays www and truncates the domain.
RegexMap: {
	type: MappingType & "regex"
	// Regular expression to match against and the result to apply when the value matches the regex
	options: {
		// Regular expression to match against
		pattern: string
		// Config to apply when the value matches the regex
		result: ValueMappingResult
	}
}

// Maps special values like Null, NaN (not a number), and boolean values like true and false to a display text and color.
// See SpecialValueMatch to see the list of special values.
// For example, you can configure a special value mapping so that null values appear as N/A.
SpecialValueMap: {
	type: MappingType & "special"
	options: {
		// Special value to match against
		match: SpecialValueMatch
		// Config to apply when the value matches the special value
		result: ValueMappingResult
	}
}

// Special value types supported by the `SpecialValueMap`
SpecialValueMatch: "true" | "false" | "null" | "nan" | "null+nan" | "empty" @cog(kind="enum",memberNames="True|False|Null|NaN|NullAndNaN|Empty")

// Result used as replacement with text and color when the value matches
ValueMappingResult: {
	// Text to display when the value matches
	text?: string
	// Text to use when the value matches
	color?: string
	// Icon to display when the value matches. Only specific visualizations.
	icon?: string
	// Position in the mapping array. Only used internally.
	index?: int32
}

// Color mode for a field. You can specify a single color, or select a continuous (gradient) color schemes, based on a value.
// Continuous color interpolates a color using the percentage of a value relative to min and max.
// Accepted values are:
// `thresholds`: From thresholds. Informs Grafana to take the color from the matching threshold
// `palette-classic`: Classic palette. Grafana will assign color by looking up a color in a palette by series index. Useful for Graphs and pie charts and other categorical data visualizations
// `palette-classic-by-name`: Classic palette (by name). Grafana will assign color by looking up a color in a palette by series name. Useful for Graphs and pie charts and other categorical data visualizations
// `palette-colorblind`: Color blind safe palette. A discrete palette whose colors are distinguishable under common forms of color vision deficiency. Useful for categorical and multi-series data visualizations
// `palette-categorical-next`: Experimental categorical palette. Useful for categorical and multi-series data visualizations
// `palette-categorical-next-2`: Experimental categorical palette. Useful for categorical and multi-series data visualizations
// `palette-categorical-next-3`: Experimental categorical palette. Useful for categorical and multi-series data visualizations
// `continuous-viridis`: Continuous Viridis palette mode
// `continuous-magma`: Continuous Magma palette mode
// `continuous-plasma`: Continuous Plasma palette mode
// `continuous-inferno`: Continuous Inferno palette mode
// `continuous-cividis`: Continuous Cividis palette mode
// `continuous-GrYlRd`: Continuous Green-Yellow-Red palette mode
// `continuous-RdYlGr`: Continuous Red-Yellow-Green palette mode
// `continuous-BlYlRd`: Continuous Blue-Yellow-Red palette mode
// `continuous-YlRd`: Continuous Yellow-Red palette mode
// `continuous-BlPu`: Continuous Blue-Purple palette mode
// `continuous-YlBl`: Continuous Yellow-Blue palette mode
// `continuous-blues`: Continuous Blue palette mode
// `continuous-reds`: Continuous Red palette mode
// `continuous-greens`: Continuous Green palette mode
// `continuous-purples`: Continuous Purple palette mode
// `shades`: Shades of a single color. Specify a single color, useful in an override rule.
// `fixed`: Fixed color mode. Specify a single color, useful in an override rule.
// `gradient`: Gradient color mode. Interpolate between two colors based on value order; the start color is taken from fixedColor and the end color from gradientColorTo.
FieldColorModeId: "thresholds" | "palette-classic" | "palette-classic-by-name" | "palette-colorblind" | "palette-categorical-next" | "palette-categorical-next-2" | "palette-categorical-next-3" | "continuous-viridis" | "continuous-magma" | "continuous-plasma" | "continuous-inferno" | "continuous-cividis" | "continuous-GrYlRd" | "continuous-RdYlGr" | "continuous-BlYlRd" | "continuous-YlRd" | "continuous-BlPu" | "continuous-YlBl" | "continuous-blues" | "continuous-reds" | "continuous-greens" | "continuous-purples" | "fixed" | "shades" | "gradient"

// Defines how to assign a series color from "by value" color schemes. For example for an aggregated data points like a timeseries, the color can be assigned by the min, max or last value.
FieldColorSeriesByMode: "min" | "max" | "last"

// How a categorical palette picks a color: by the position of the series (seriesIndex),
// by hashing the series name (seriesName), or by hashing each value (value).
FieldColorAssignment: "seriesIndex" | "seriesName" | "value"

// Map a field to a color.
FieldColor: {
	// The main color scheme mode.
	mode: FieldColorModeId
	// The fixed color value for fixed or shades color modes.
	fixedColor?: string
	// The end color for the gradient color mode (smallest value). Only used when mode is gradient.
	gradientColorTo?: string
	// Some visualizations need to know how to assign a series color from by value color schemes.
	seriesBy?: FieldColorSeriesByMode
	// Reverse the order of the colors in a by value color scheme.
	reverse?: bool
	// How a categorical palette assigns its colors. Defaults to the palette's own assignment.
	assignment?: FieldColorAssignment
}

// Dashboard Link type. Accepted values are dashboards (to refer to another dashboard) and link (to refer to an external resource)
DashboardLinkType: "link" | "dashboards"

ActionType: "fetch" | "infinity"

FetchOptions: {
	method: HttpRequestMethod
	url:    string
	body?:  string
	// These are 2D arrays of strings, each representing a key-value pair
	// We are defining them this way because we can't generate a go struct that
	// that would have exactly two strings in each sub-array
	queryParams?: [...[...string]]
	headers?: [...[...string]]
}

InfinityOptions: FetchOptions & {
	datasourceUid: string
}

HttpRequestMethod: "GET" | "PUT" | "POST" | "DELETE" | "PATCH"

// Action variable type
ActionVariableType: "string"

ActionVariable: {
	key:  string
	name: string
	type: ActionVariableType
}

Action: {
	type:          ActionType
	title:         string
	fetch?:        FetchOptions
	infinity?:     InfinityOptions
	confirmation?: string
	oneClick?:     bool
	variables?: [...ActionVariable]
	style?: {
		backgroundColor?: string
	}
}

// --- Common types ---
Kind: {
	kind:      string
	spec:      _
	metadata?: _
}

// --- Kinds ---
VizConfigSpec: {
	options: [string]: _
	fieldConfig: FieldConfigSource
}

VizConfigKind: {
	kind: "VizConfig"
	// The group is the plugin ID
	group:   string
	version: string
	spec:    VizConfigSpec
}

AnnotationQuerySpec: {
	query:     DataQueryKind
	enable:    bool
	hide:      bool
	iconColor: string
	name:      string
	// Description of the annotation query, shown as a tooltip on its toggle in the dashboard controls.
	description?: string
	builtIn?:     bool | *false
	filter?:      AnnotationPanelFilter
	// Placement can be used to display the annotation query somewhere else on the dashboard other than the default location.
	placement?: AnnotationQueryPlacement
	// Mappings define how to convert data frame fields to annotation event fields.
	mappings?: [string]: AnnotationEventFieldMapping
	// Catch-all field for datasource-specific properties. Should not be available in as code tooling.
	legacyOptions?: [string]: _
}

AnnotationQueryKind: {
	kind: "AnnotationQuery"
	spec: AnnotationQuerySpec
}

QueryOptionsSpec: {
	timeFrom?:         string
	timeTo?:           string
	maxDataPoints?:    int
	timeShift?:        string
	queryCachingTTL?:  int
	interval?:         string
	cacheTimeout?:     string
	hideTimeOverride?: bool
	timeCompare?:      string
}

DataQueryKind: {
	kind:    "DataQuery"
	group:   string
	version: string | *"v0"
	labels?: [string]: string
	// New type for datasource reference
	// Not creating a new type until we figure out how to handle DS refs for group by, adhoc, and every place that uses DataSourceRef in TS.
	datasource?: {
		name?: string
	}
	spec: [string]: _
}

PanelQuerySpec: {
	query:  DataQueryKind
	refId:  string | *"A"
	hidden: bool
	// When set, the query only runs while the group evaluates to visible
	conditionalRendering?: QueryConditionalRenderingGroupKind
}

PanelQueryKind: {
	kind: "PanelQuery"
	spec: PanelQuerySpec
}

TransformationKind: {
	kind: "Transformation"
	// The group is the transformation ID
	group: string
	spec:  TransformationSpec
}

QueryGroupSpec: {
	queries: [...PanelQueryKind]
	transformations: [...TransformationKind]
	queryOptions: QueryOptionsSpec
}

QueryGroupKind: {
	kind: "QueryGroup"
	spec: QueryGroupSpec
}

TimeRangeOption: {
	display: string | *"Last 6 hours"
	from:    string | *"now-6h"
	to:      string | *"now"
}

// Time configuration
// It defines the default time config for the time picker, the refresh picker for the specific dashboard.
TimeSettingsSpec: {
	// Timezone of dashboard. Accepted values are IANA TZDB zone ID or "browser" or "utc".
	timezone?: string | *"browser"
	// Start time range for dashboard.
	// Accepted values are relative time strings like "now-6h" or absolute time strings like "2020-07-10T08:00:00.000Z".
	from: string | *"now-6h"
	// End time range for dashboard.
	// Accepted values are relative time strings like "now-6h" or absolute time strings like "2020-07-10T08:00:00.000Z".
	to: string | *"now"
	// Refresh rate of dashboard. Represented via interval string, e.g. "5s", "1m", "1h", "1d".
	autoRefresh: string | *"" // v1: refresh
	// Interval options available in the refresh picker dropdown.
	autoRefreshIntervals: [...string] | *["5s", "10s", "30s", "1m", "5m", "15m", "30m", "1h", "2h", "1d"] // v1: timepicker.refresh_intervals
	// Selectable options available in the time picker dropdown. Has no effect on provisioned dashboard.
	quickRanges?: [...TimeRangeOption] // v1: timepicker.quick_ranges , not exposed in the UI
	// Whether timepicker is visible or not.
	hideTimepicker: bool | *false // v1: timepicker.hidden
	// Day when the week starts. Expressed by the name of the day in lowercase, e.g. "monday".
	weekStart?: "saturday" | "monday" | "sunday"
	// The month that the fiscal year starts on. 0 = January, 11 = December
	fiscalYearStartMonth: int | *0
	// Override the now time by entering a time delay. Use this option to accommodate known delays in data aggregation to avoid null values.
	nowDelay?: string // v1: timepicker.nowDelay
}

RepeatMode: "variable" // other repeat modes will be added in the future: label, frame

RepeatOptions: {
	mode:       RepeatMode
	value:      string
	direction?: "h" | "v"
	maxPerRow?: int
}

RowRepeatOptions: {
	mode:  RepeatMode
	value: string
}

TabRepeatOptions: {
	mode:  RepeatMode
	value: string
}

AutoGridRepeatOptions: {
	mode:  RepeatMode
	value: string
}

GridLayoutItemSpec: {
	x:       int
	y:       int
	width:   int
	height:  int
	element: ElementReference // reference to a PanelKind from dashboard.spec.elements Expressed as JSON Schema reference
	repeat?: RepeatOptions
}

GridLayoutItemKind: {
	kind: "GridLayoutItem"
	spec: GridLayoutItemSpec
}

GridLayoutSpec: {
	items: [...GridLayoutItemKind]
}

GridLayoutKind: {
	kind: "GridLayout"
	spec: GridLayoutSpec
}

RowsLayoutKind: {
	kind: "RowsLayout"
	spec: RowsLayoutSpec
}

RowsLayoutSpec: {
	rows: [...RowsLayoutRowKind]
}

RowsLayoutRowKind: {
	kind: "RowsLayoutRow"
	spec: RowsLayoutRowSpec
}

RowsLayoutRowSpec: {
	title?:                string
	collapse?:             bool
	hideHeader?:           bool
	fillScreen?:           bool
	conditionalRendering?: ConditionalRenderingGroupKind
	repeat?:               RowRepeatOptions
	layout:                GridLayoutKind | AutoGridLayoutKind | TabsLayoutKind | RowsLayoutKind
	variables?: [...VariableKind]
	annotations?: [...AnnotationQueryKind]
	// Prompts viewers can run on the panels in this row, offered by plugins in the row's controls.
	prompts?: [...Prompt]
}

AutoGridLayoutKind: {
	kind: "AutoGridLayout"
	spec: AutoGridLayoutSpec
}

AutoGridLayoutSpec: {
	maxColumnCount?:  number | *3
	columnWidthMode:  "narrow" | *"standard" | "wide" | "custom"
	columnWidth?:     number
	rowHeightMode:    "short" | *"standard" | "tall" | "custom"
	rowHeight?:       number
	fillScreen?:      bool | *false
	fitContent?:      bool | *false
	minHeightMode?:   "none" | "short" | "standard" | "tall" | "custom"
	minHeight?:       number
	maxHeightMode?:   "unlimited" | "short" | "standard" | "tall" | "custom"
	maxHeight?:       number
	matchRowHeights?: bool | *true
	items: [...AutoGridLayoutItemKind]
}

AutoGridLayoutItemKind: {
	kind: "AutoGridLayoutItem"
	spec: AutoGridLayoutItemSpec
}

AutoGridLayoutItemSpec: {
	element:               ElementReference
	repeat?:               AutoGridRepeatOptions
	conditionalRendering?: ConditionalRenderingGroupKind
	fitContent?:           bool
}

TabsLayoutKind: {
	kind: "TabsLayout"
	spec: TabsLayoutSpec
}

TabsLayoutSpec: {
	tabs: [...TabsLayoutTabKind]
}

TabsLayoutTabKind: {
	kind: "TabsLayoutTab"
	spec: TabsLayoutTabSpec
}

TabsLayoutTabSpec: {
	title?:                string
	layout:                GridLayoutKind | RowsLayoutKind | AutoGridLayoutKind | TabsLayoutKind
	conditionalRendering?: ConditionalRenderingGroupKind
	repeat?:               TabRepeatOptions
	variables?: [...VariableKind]
	annotations?: [...AnnotationQueryKind]
	// Prompts viewers can run on the panels in this tab, offered by plugins in the tab's controls.
	prompts?: [...Prompt]
}

PanelSpec: {
	id:    number
	title: string
	// Shown in a info icon tooltip next to panel title
	description?: string
	// Shown in a sub header below the title.
	subtitle?: string
	links: [...DataLink]
	data:         QueryGroupKind
	vizConfig:    VizConfigKind
	transparent?: bool
}

PanelKind: {
	kind: "Panel"
	spec: PanelSpec
}

ElementReference: {
	kind: "ElementReference"
	name: string
}

// Start FIXME: variables - in CUE PR - this are things that should be added into the cue schema
// TODO: properties such as `hide`, `skipUrlSync`, `multi` are type boolean, and in the old schema they are conditional,
// should we make them conditional in the new schema as well? or should we make them required but default to false?

// Variable types
VariableValue: VariableValueSingle | [...VariableValueSingle]

VariableValueSingle: string | bool | number | CustomVariableValue

// Custom formatter variable
CustomFormatterVariable: {
	name:       string
	type:       VariableType
	multi:      bool
	includeAll: bool
}

// Custom variable value
CustomVariableValue: {
	// The format name or function used in the expression
	formatter: *null | string | VariableCustomFormatterFn
}

// Custom formatter function
VariableCustomFormatterFn: {
	value: _
	legacyVariableModel: {
		name:       string
		type:       VariableType
		multi:      bool
		includeAll: bool
	}
	legacyDefaultFormatter?: VariableCustomFormatterFn
}

// Dashboard variable type
// `query`: Query-generated list of values such as metric names, server names, sensor IDs, data centers, and so on.
// `adhoc`: Key/value filters that are automatically added to all metric queries for a data source (Prometheus, Loki, InfluxDB, and Elasticsearch only).
// `constant`: 	Define a hidden constant.
// `datasource`: Quickly change the data source for an entire dashboard.
// `interval`: Interval variables represent time spans.
// `textbox`: Display a free text input field with an optional default value.
// `custom`: Define the variable options manually using a comma-separated list.
// `system`: Variables defined by Grafana. See: https://grafana.com/docs/grafana/latest/dashboards/variables/add-template-variables/#global-variables
VariableType: "query" | "adhoc" | "groupby" | "constant" | "datasource" | "interval" | "textbox" | "custom" |
	"system" | "snapshot" | "switch"

VariableKind: QueryVariableKind | TextVariableKind | ConstantVariableKind | DatasourceVariableKind | IntervalVariableKind | CustomVariableKind | GroupByVariableKind | AdhocVariableKind | SwitchVariableKind

// Sort variable options
// Accepted values are:
// `disabled`: No sorting
// `alphabeticalAsc`: Alphabetical ASC
// `alphabeticalDesc`: Alphabetical DESC
// `numericalAsc`: Numerical ASC
// `numericalDesc`: Numerical DESC
// `alphabeticalCaseInsensitiveAsc`: Alphabetical Case Insensitive ASC
// `alphabeticalCaseInsensitiveDesc`: Alphabetical Case Insensitive DESC
// `naturalAsc`: Natural ASC
// `naturalDesc`: Natural DESC
// VariableSort enum with default value
VariableSort: "disabled" | "alphabeticalAsc" | "alphabeticalDesc" | "numericalAsc" | "numericalDesc" | "alphabeticalCaseInsensitiveAsc" | "alphabeticalCaseInsensitiveDesc" | "naturalAsc" | "naturalDesc"

// Options to config when to refresh a variable
// `never`: Never refresh the variable
// `onDashboardLoad`: Queries the data source every time the dashboard loads.
// `onTimeRangeChanged`: Queries the data source when the dashboard time range changes.
VariableRefresh: *"never" | "onDashboardLoad" | "onTimeRangeChanged"

// Determine if the variable shows on dashboard
// Accepted values are `dontHide` (show label and value), `hideLabel` (show value only), `hideVariable` (show nothing), `inControlsMenu` (show in a drop-down menu).
VariableHide: *"dontHide" | "hideLabel" | "hideVariable" | "inControlsMenu"

// Determine whether regex applies to variable value or display text
// Accepted values are `value` (apply to value used in queries) or `text` (apply to display text shown to users)
VariableRegexApplyTo: *"value" | "text"

// Determine the origin of the adhoc variable filter
FilterOrigin: "dashboard"

// FIXME: should we introduce this? --- Variable value option
VariableValueOption: {
	label:  string
	value:  VariableValueSingle
	group?: string
}

// Variable option specification
VariableOption: {
	// Whether the option is selected or not
	selected?: bool
	// Text to be displayed for the option
	text: string | [...string]
	// Value of the option
	value: string | [...string]
	// Additional properties for multi-props variables
	properties?: [string]: string
}

// Source information for controls (e.g. variables or links)
DatasourceControlSourceRef: {
	type: "datasource"
	// The plugin type-id
	group: string
}

ControlSourceRef: DatasourceControlSourceRef

// Query variable specification
QueryVariableSpec: {
	name: string | *""
	current: VariableOption | *{
		text:  ""
		value: ""
	}
	label?:        string
	hide:          VariableHide
	refresh:       VariableRefresh
	skipUrlSync:   bool | *false
	description?:  string
	query:         DataQueryKind
	regex:         string | *""
	regexApplyTo?: VariableRegexApplyTo
	sort:          VariableSort
	definition?:   string
	options: [...VariableOption] | *[]
	multi:            bool | *false
	includeAll:       bool | *false
	allValue?:        string
	placeholder?:     string
	allowCustomValue: bool | *true
	staticOptions?: [...VariableOption]
	staticOptionsOrder?: "before" | "after" | "sorted"
	origin?:             ControlSourceRef
}

// Query variable kind
QueryVariableKind: {
	kind: "QueryVariable"
	spec: QueryVariableSpec
}

// Text variable specification
TextVariableSpec: {
	name: string | *""
	current: VariableOption | *{
		text:  ""
		value: ""
	}
	query:        string | *""
	label?:       string
	hide:         VariableHide
	skipUrlSync:  bool | *false
	description?: string
	origin?:      ControlSourceRef
}

// Text variable kind
TextVariableKind: {
	kind: "TextVariable"
	spec: TextVariableSpec
}

// Constant variable specification
ConstantVariableSpec: {
	name:  string | *""
	query: string | *""
	current: VariableOption | *{
		text:  ""
		value: ""
	}
	label?:       string
	hide:         VariableHide
	skipUrlSync:  bool | *false
	description?: string
	origin?:      ControlSourceRef
}

// Constant variable kind
ConstantVariableKind: {
	kind: "ConstantVariable"
	spec: ConstantVariableSpec
}

// Datasource variable specification
DatasourceVariableSpec: {
	name:     string | *""
	pluginId: string | *""
	refresh:  VariableRefresh
	regex:    string | *""
	current: VariableOption | *{
		text:  ""
		value: ""
	}
	options: [...VariableOption] | *[]
	multi:            bool | *false
	includeAll:       bool | *false
	allValue?:        string
	label?:           string
	hide:             VariableHide
	skipUrlSync:      bool | *false
	description?:     string
	allowCustomValue: bool | *true
	origin?:          ControlSourceRef
}

// Datasource variable kind
DatasourceVariableKind: {
	kind: "DatasourceVariable"
	spec: DatasourceVariableSpec
}

// Interval variable specification
IntervalVariableSpec: {
	name:  string | *""
	query: string | *""
	current: VariableOption | *{
		text:  ""
		value: ""
	}
	options: [...VariableOption] | *[]
	auto:         bool | *false
	auto_min:     string | *""
	auto_count:   int | *0
	refresh:      "onTimeRangeChanged"
	label?:       string
	hide:         VariableHide
	skipUrlSync:  bool | *false
	description?: string
	origin?:      ControlSourceRef
}

// Interval variable kind
IntervalVariableKind: {
	kind: "IntervalVariable"
	spec: IntervalVariableSpec
}

// Custom variable specification
CustomVariableSpec: {
	name:    string | *""
	query:   string | *""
	current: VariableOption
	options: [...VariableOption] | *[]
	multi:            bool | *false
	includeAll:       bool | *false
	allValue?:        string
	label?:           string
	hide:             VariableHide
	skipUrlSync:      bool | *false
	description?:     string
	allowCustomValue: bool | *true
	valuesFormat?:    "csv" | "json"
	origin?:          ControlSourceRef
}

// Custom variable kind
CustomVariableKind: {
	kind: "CustomVariable"
	spec: CustomVariableSpec
}

SwitchVariableSpec: {
	name:          string | *""
	current:       string | *"false"
	enabledValue:  string | *"true"
	disabledValue: string | *"false"
	label?:        string
	hide:          VariableHide
	skipUrlSync:   bool | *false
	description?:  string
	origin?:       ControlSourceRef
}

SwitchVariableKind: {
	kind: "SwitchVariable"
	spec: SwitchVariableSpec
}

// GroupBy variable specification
GroupByVariableSpec: {
	name:          string | *""
	defaultValue?: VariableOption
	current: VariableOption | *{
		text:  ""
		value: ""
	}
	options: [...VariableOption] | *[]
	multi:        bool | *false
	label?:       string
	hide:         VariableHide
	skipUrlSync:  bool | *false
	description?: string
	origin?:      ControlSourceRef
}

// Group variable kind
GroupByVariableKind: {
	kind:  "GroupByVariable"
	group: string
	labels?: [string]: string
	datasource?: {
		name?: string
	}
	spec: GroupByVariableSpec
}

// Adhoc variable specification
AdhocVariableSpec: {
	name: string | *""
	baseFilters: [...AdHocFilterWithLabels] | *[]
	filters: [...AdHocFilterWithLabels] | *[]
	defaultKeys: [...MetricFindValue] | *[]
	label?:           string
	hide:             VariableHide
	skipUrlSync:      bool | *false
	description?:     string
	allowCustomValue: bool | *true
	// Whether the group-by operator is enabled in the ad hoc filter combobox.
	enableGroupBy?: bool | *false
	origin?:        ControlSourceRef
}

// Define the MetricFindValue type
MetricFindValue: {
	text:        string
	value?:      string | number
	group?:      string
	expandable?: bool
}

// Define the AdHocFilterWithLabels type
AdHocFilterWithLabels: {
	key:      string
	operator: string
	value:    string
	values?: [...string]
	keyLabel?: string
	valueLabels?: [...string]
	forceEdit?: bool
	origin?:    FilterOrigin
	// @deprecated
	condition?: string
}

// Adhoc variable kind
AdhocVariableKind: {
	kind:  "AdhocVariable"
	group: string
	labels?: [string]: string
	datasource?: {
		name?: string
	}
	spec: AdhocVariableSpec
}

ConditionalRenderingGroupKind: {
	kind: "ConditionalRenderingGroup"
	spec: ConditionalRenderingGroupSpec
}

ConditionalRenderingGroupSpec: {
	visibility: "show" | "hide"
	condition:  "and" | "or"
	items: [...ConditionalRenderingVariableKind | ConditionalRenderingDataKind | ConditionalRenderingTimeRangeSizeKind]
}

// Conditional rendering group of a panel query. Same as ConditionalRenderingGroupKind without the data item, which
// cannot be evaluated for a query since it would depend on the data that the query produces.
QueryConditionalRenderingGroupKind: {
	kind: "ConditionalRenderingGroup"
	spec: QueryConditionalRenderingGroupSpec
}

QueryConditionalRenderingGroupSpec: {
	visibility: "show" | "hide"
	condition:  "and" | "or"
	items: [...ConditionalRenderingVariableKind | ConditionalRenderingTimeRangeSizeKind]
}

ConditionalRenderingVariableKind: {
	kind: "ConditionalRenderingVariable"
	spec: ConditionalRenderingVariableSpec
}

ConditionalRenderingVariableSpec: {
	variable: string
	operator: "equals" | "notEquals" | "matches" | "notMatches"
	value:    string
}

ConditionalRenderingDataKind: {
	kind: "ConditionalRenderingData"
	spec: ConditionalRenderingDataSpec
}

ConditionalRenderingDataSpec: {
	value: bool
}

ConditionalRenderingTimeRangeSizeKind: {
	kind: "ConditionalRenderingTimeRangeSize"
	spec: ConditionalRenderingTimeRangeSizeSpec
}

ConditionalRenderingTimeRangeSizeSpec: {
	value: string
}

// Dashboard specific preferences (applied per dashboard = all users using the dashboard)
Preferences: {
	// default layout template to be used when new containers are created
	layout?: AutoGridLayoutKind | GridLayoutKind
}
