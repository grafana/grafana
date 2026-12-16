import { type VariableType } from '@grafana/data';
import { reportInteraction } from '@grafana/runtime';
import { isDashboardNewLayoutsEnabled } from 'app/features/dashboard/api/utils';

import { type GroupConditionConditionType } from '../conditional-rendering/group/types';
import { type DashboardMode } from '../scene/dashboardModes';
import {
  type DashboardTrackingInfo,
  type DynamicDashboardsTrackingInformation,
} from '../serialization/DashboardSceneSerializer';
import { type DashboardPageKind } from '../sidebar/create-page/types';

import { type GlobalVariablesMode, type PredefinedVariableScope } from './crossDashboardVariablesSelection';
import {
  type DashboardEditPeriodOutcome,
  type DashboardEditSessionTracking,
  type DashboardModeTrigger,
} from './dashboardModeTracking';

let isScenesContextSet = false;

type DashboardLibraryTrackingInfo = {
  pluginId?: string;
  sourceEntryPoint?: string;
  libraryItemId?: string;
  creationOrigin?: string;
};

export const DashboardInteractions = {
  // Dashboard interactions:
  dashboardInitialized: (
    properties: {
      theme: undefined;
      duration: number | undefined;
      isScene: boolean;
      hasEditPermissions?: boolean;
      hasSavePermissions?: boolean;
    } & Partial<DashboardTrackingInfo> &
      Partial<DynamicDashboardsTrackingInformation> &
      Partial<{ version_before_migration: number | undefined }>
  ) => {
    reportDashboardInteraction('init_dashboard_completed', properties);
  },

  textPanelUsage: (properties: {
    mermaid_count: number;
    handlebars_count: number;
    data_macro_count: number;
    per_row_count: number;
    dashboard_uid?: string;
  }) => {
    reportDashboardInteraction('text_panel_usage', properties);
  },

  tablePanelUsage: (properties: { dashboard_uid?: string; table_panel_count: number }) => {
    reportDashboardInteraction('table_panel_usage', properties);
  },

  dashboardCopied: (
    properties: { name: string; url: string; diff_count?: number } & Partial<DashboardEditSessionTracking>
  ) => {
    reportInteraction('grafana_dashboard_copied', properties);
  },

  dashboardCreatedOrSaved: (
    isNew: boolean | undefined,
    properties: (
      | ({
          name: string;
          url: string;
          uid: string;
          numPanels: number;
          numRows: number;
        } & DashboardLibraryTrackingInfo)
      | ({
          name: string;
          url: string;
          numPanels: number;
          numTabs: number;
          numRows: number;
          uid: string;
          conditionalRenderRules: number;
          autoLayoutCount: number;
          customGridLayoutCount: number;
          panelsByDatasourceType: Record<string, number>;
        } & DashboardLibraryTrackingInfo)
    ) & {
      // size of the saved edit (diffs between the initial and saved models); scene save path only
      diff_count?: number;
    } & Partial<DashboardEditSessionTracking>
  ) => {
    reportDashboardInteraction(isNew ? 'created' : 'saved', properties, 'grafana_dashboard');
  },

  // dashboards_draft_created
  // when a dashboard is first saved with the draft lifecycle label
  draftCreated: (properties: { dashboardUid: string; createdFrom: DraftCreatedFrom }) => {
    reportDashboardInteraction('draft_created', properties);
  },

  // dashboards_created_without_draft_label
  // when a dashboard is created while draft mode is on, but is saved without the draft lifecycle label
  createdWithoutDraftLabel: (properties: {
    dashboardUid: string;
    createdFrom: DraftCreatedFrom;
    reason: CreatedWithoutDraftLabelReason;
  }) => {
    reportDashboardInteraction('created_without_draft_label', properties);
  },

  // dashboards_draft_published
  // when a draft dashboard is published
  draftPublished: (properties: { dashboardUid: string; publishedFrom: DraftPublishedFrom }) => {
    reportDashboardInteraction('draft_published', properties);
  },

  // grafana_dashboards_edit_button_clicked
  // when a user clicks the ‘edit’ or ‘make editable’ button in a dashboard view mode
  editButtonClicked: (properties: { outlineExpanded: boolean; dashboardUid?: string }) => {
    reportDashboardInteraction('edit_button_clicked', properties);
  },

  // grafana_dashboards_exit_edit_button_clicked
  // when a user clicks the ‘Exit edit’ or ‘Exit Edit mode’ button in a dashboard edit mode
  exitEditButtonClicked: () => {
    reportDashboardInteraction('exit_edit_button_clicked');
  },

  // grafana_dashboards_edit_discarded
  // when a user discards changes by confirming exit from edit mode without saving
  dashboardEditDiscarded: () => {
    reportDashboardInteraction('edit_discarded');
  },

  // grafana_dashboards_outline_clicked
  // when a user opens the outline view
  dashboardOutlineClicked: () => {
    reportDashboardInteraction('outline_clicked');
  },

  // grafana_dashboards_create_page_clicked
  // when a user asks Grafana Assistant for a Page made from the dashboard. Whether a Page gets built is up to the
  // conversation that follows, which the Assistant reports on its own.
  createPageClicked: (properties: { kind: DashboardPageKind }) => {
    reportDashboardInteraction('create_page_clicked', properties);
  },

  // grafana_dashboards_outline_item_clicked
  // when a user clicks on an element of the outline
  outlineItemClicked: (props: { index: number; depth: number; isEditing?: boolean }) => {
    reportDashboardInteraction('outline_item_clicked', {
      index: props.index,
      depth: props.depth,
      mode: props.isEditing ? 'edit' : 'view',
    });
  },

  // dashboards_add_variable_button_clicked
  // when a user clicks on ‘Add Variable’ or ‘New Variable’
  addVariableButtonClicked: (properties: { source: 'edit_pane' | 'settings_pane' | 'variable_controls' }) => {
    reportDashboardInteraction('add_variable_button_clicked', properties);
  },

  addLinkButtonClicked: (properties: { source: 'edit_pane' | 'variable_controls' }) => {
    reportDashboardInteraction('add_link_button_clicked', properties);
  },

  addFilterButtonClicked: (properties: { source: 'edit_pane' | 'variable_controls' }) => {
    reportDashboardInteraction('add_filter_button_clicked', properties);
  },

  addSectionFilterButtonClicked: (properties: { source: 'edit_pane' }) => {
    reportDashboardInteraction('add_section_filter_button_clicked', properties);
  },

  // dashboards_add_question_button_clicked
  // when a user adds a question to the dashboard, a row, or a tab
  addQuestionButtonClicked: (properties: { source: 'edit_pane' | 'variable_controls'; scope: QuestionScope }) => {
    reportDashboardInteraction('add_question_button_clicked', properties);
  },

  // dashboards_questions_reordered
  // when a user drags and drops a question in the sidebar list
  questionsReordered: (properties: { source: 'edit_pane'; scope: QuestionScope }) => {
    reportDashboardInteraction('questions_reordered', properties);
  },

  // dashboards_questions_usage
  // the questions a dashboard holds when it loads or is saved. Counts only: question texts and titles are typed by users.
  questionsUsage: (properties: {
    trigger: 'load' | 'save';
    dashboard_uid?: string;
    dashboard_question_count: number;
    row_question_count: number;
    tab_question_count: number;
    with_title_count: number;
    with_sources_count: number;
  }) => {
    reportDashboardInteraction('questions_usage', properties);
  },

  // dashboards_new_variable_type_selected
  // when a user selects a variable type when creating a new variable
  variableTypeSelected: (properties: { type: string }) => {
    reportDashboardInteraction('new_variable_type_selected', properties);
  },

  variableTypeChanged: (properties: { old: VariableType; new: VariableType }) => {
    reportDashboardInteraction('variable_type_changed', properties);
  },

  // dashboards_scoped_variable_created
  // when a user creates a global or folder variable from the new-variable editor
  scopedVariableCreated: (properties: { scope: PredefinedVariableScope; type: string }) => {
    reportDashboardInteraction('scoped_variable_created', properties);
  },

  // dashboards_new_section_variable_type_selected
  // when a user selects a variable type when creating a new section (row/tab) variable
  sectionVariableTypeSelected: (properties: { type: string; sectionOwner: 'row' | 'tab' | undefined }) => {
    reportDashboardInteraction('new_section_variable_type_selected', properties);
  },

  // duplicate_variable_button_clicked & delete_variable_button_clicked
  // when a user performs an action on a variable
  variableActionButtonClicked: (action: 'duplicate' | 'delete', properties: { type: string }) => {
    reportDashboardInteraction(`${action}_variable_button_clicked`, properties);
  },

  // dashboards_variables_reordered
  // when a user drags and drops a variable in the content outline
  variablesReordered: (properties: { source: 'edit_pane' }) => {
    reportDashboardInteraction('variables_reordered', properties);
  },

  // dashboards_predefined_variables_loaded
  // after global/folder variables are resolved for a V2 dashboard load
  predefinedVariablesLoaded: (properties: {
    global_count: number;
    folder_count: number;
    total_count: number;
    mode?: GlobalVariablesMode;
  }) => {
    reportDashboardInteraction('predefined_variables_loaded', properties);
  },

  // dashboards_predefined_variable_toggled
  // when a user checks or unchecks a global or folder variable on the dashboard.
  // Do not send variable names — they are customer-authored (cardinality + leak).
  predefinedVariableToggled: (properties: { scope: PredefinedVariableScope; checked: boolean }) => {
    reportDashboardInteraction('predefined_variable_toggled', properties);
  },

  // dashboards_add_annotation_button_clicked
  // when a user clicks on 'Add annotation'
  addAnnotationButtonClicked: (properties: { source: 'edit_pane' | 'variable_controls' }) => {
    reportDashboardInteraction('add_annotation_button_clicked', properties);
  },
  // dashboards_annotations_reordered
  // when a user drags and drops an annotation in the content outline
  annotationsReordered: (properties: { source: 'edit_pane' }) => {
    reportDashboardInteraction('annotations_reordered', properties);
  },

  panelActionClicked(
    item: PanelActionClickedItem,
    id: number,
    // actions_popover_menu: the panel menu, opened from "More actions" in the panel actions popover.
    source:
      | 'panel'
      | 'edit_pane'
      | 'edit_popover'
      | 'actions_popover'
      | 'actions_popover_menu'
      | 'keyboard'
      | 'panel_editor',
    panelType: string,
    // Set by the panel actions popover and its menu, which show in every dashboard mode.
    mode?: DashboardMode
  ) {
    reportDashboardInteraction('panel_action_clicked', { item, id, source, panelType, ...(mode && { mode }) });
  },

  // Panel styles copy/paste interactions
  panelStylesMenuClicked(action: 'copy' | 'paste', panelType: string, panelId: number, error?: boolean) {
    reportDashboardInteraction('panel_styles_menu_clicked', { action, panelType, panelId, error });
  },

  // Dashboard edit item actions
  // dashboards_edit_action_clicked: when user adds, removes or changes an item in edit mode
  // props: { item: string } - item is one of: add_panel, group_row, group_tab, ungroup, paste_panel, remove_row, remove_tab,
  // or a PanelSettingItem
  trackAddPanelClick(
    source: 'sidebar' | 'canvas' = 'canvas',
    target?: 'row' | 'tab' | 'dashboard',
    action: 'drop' | 'click' = 'click'
  ) {
    reportDashboardInteraction('edit_action_clicked', { item: 'add_panel', source, target, action });
  },
  trackGroupRowClick(source: 'canvas' | 'edit_pane' | 'edit_popover' | 'actions_popover') {
    reportDashboardInteraction('edit_action_clicked', { item: 'group_row', source });
  },
  trackGroupTabClick(source: 'canvas' | 'edit_pane' | 'edit_popover' | 'actions_popover') {
    reportDashboardInteraction('edit_action_clicked', { item: 'group_tab', source });
  },
  trackUngroupClick() {
    reportDashboardInteraction('edit_action_clicked', { item: 'ungroup' });
  },
  trackPastePanelClick(
    source: 'sidebar' | 'canvas' | 'editPaneHeader' | 'keyboard' = 'canvas',
    target?: 'row' | 'tab' | 'dashboard',
    action: 'drop' | 'click' | 'keyboard' = 'click'
  ) {
    reportDashboardInteraction('edit_action_clicked', { item: 'paste_panel', source, target, action });
  },
  trackDeleteDashboardElement(elementType: string, source: 'edit_pane' | 'edit_popover' | 'actions_popover') {
    reportDashboardInteraction('edit_action_clicked', { item: `remove_${elementType.toLowerCase()}`, source });
  },
  trackDashboardSectionAction(
    action: 'settings' | 'copy' | 'duplicate',
    elementType: 'row' | 'tab',
    source: 'edit_pane' | 'edit_popover'
  ) {
    reportDashboardInteraction('edit_action_clicked', { item: `${action}_${elementType}`, source });
  },
  trackQuestionAction(action: 'settings' | 'duplicate', scope: QuestionScope, source: 'edit_pane' | 'edit_popover') {
    reportDashboardInteraction('edit_action_clicked', { item: `${action}_question`, scope, source });
  },
  // A question setting was changed. Never add the setting's value here: question texts and titles are typed by users.
  questionSettingChanged(
    properties: { scope: QuestionScope; source: 'edit_pane' } & (
      | { item: 'change_question_text' }
      | { item: 'change_question_title'; has_title: boolean }
      | { item: 'change_question_sources'; sources_count: number }
    )
  ) {
    reportDashboardInteraction('edit_action_clicked', properties);
  },
  // A panel setting was changed. Never add the setting's value here: titles, descriptions and links are typed by users.
  panelSettingChanged(
    properties: {
      item: PanelSettingItem;
      source: PanelSettingSource;
      panel_type: string;
      panel_id: number;
    } & PanelSettingDetails
  ) {
    reportDashboardInteraction('edit_action_clicked', properties);
  },
  panelLinkClicked: (properties?: Record<string, unknown>) => {
    reportDashboardInteraction('panelheader_datalink_clicked', properties);
  },
  panelStatusMessageClicked: (properties?: Record<string, unknown>) => {
    reportDashboardInteraction('panelheader_statusmessage_clicked', properties);
  },
  panelCancelQueryClicked: (properties?: Record<string, unknown>) => {
    reportDashboardInteraction('panelheader_cancelquery_clicked', properties);
  },

  //Conditional rendering
  // track when user clicks on Add and Remove rules button in conditional rendering
  clickAddConditionalRuleButton: (properties: { ruleId: GroupConditionConditionType }) => {
    reportDashboardInteraction('click_add_conditional_rule_button', properties);
  },
  clickRemoveConditionalRuleButton: (properties: { ruleId: GroupConditionConditionType }) => {
    reportDashboardInteraction('click_remove_conditional_rule_button', properties);
  },

  // Dashboard interactions from toolbar
  toolbarFavoritesClick: () => {
    reportDashboardInteraction('toolbar_actions_clicked', { item: 'favorites' });
  },
  toolbarSettingsClick: () => {
    reportDashboardInteraction('toolbar_actions_clicked', { item: 'settings' });
  },
  toolbarShareClick: () => {
    reportDashboardInteraction('toolbar_actions_clicked', { item: 'share' });
  },
  toolbarAddClick: () => {
    reportDashboardInteraction('toolbar_actions_clicked', { item: 'add' });
  },
  // Sharing interactions:
  toolbarShareDropdownClick: () => {
    reportDashboardInteraction('toolbar_actions_clicked', { item: 'share_dropdown' });
  },
  // clicking on a specific share option in the toolbar share button dropdown
  toolbarShareDropdownOptionClick: (option: string) => {
    reportDashboardInteraction('toolbar_share_option_clicked', { item: 'share_dropdown_option', option });
  },
  sharingCategoryClicked: (properties?: Record<string, unknown>) => {
    reportSharingInteraction('sharing_category_clicked', properties);
  },
  shareLinkCopied: (properties?: Record<string, unknown>) => {
    reportSharingInteraction('sharing_link_copy_clicked', properties);
  },
  embedSnippetCopy: (properties?: Record<string, unknown>) => {
    reportSharingInteraction('sharing_embed_copy_clicked', properties);
  },
  generatePanelImageClicked: (properties?: Record<string, unknown>) => {
    reportSharingInteraction('sharing_link_generate_image_clicked', properties);
  },
  downloadPanelImageClicked: (properties?: Record<string, unknown>) => {
    reportSharingInteraction('sharing_link_download_image_clicked', properties);
  },
  publishSnapshotClicked: (properties?: Record<string, unknown>) => {
    reportSharingInteraction('sharing_snapshot_publish_clicked', properties);
  },
  publishSnapshotLocalClicked: (properties?: Record<string, unknown>) => {
    reportSharingInteraction('sharing_snapshot_local_clicked', properties);
  },
  exportDownloadJsonClicked: (properties?: Record<string, unknown>) => {
    reportSharingInteraction('sharing_export_download_json_clicked', properties);
  },
  exportCopyJsonClicked: (properties?: Record<string, unknown>) => {
    reportSharingInteraction('sharing_export_copy_json_clicked', properties);
  },
  generatePublicDashboardUrlClicked: (properties?: Record<string, unknown>) => {
    reportSharingInteraction('sharing_public_generate_url_clicked', properties);
  },
  revokePublicDashboardEmailClicked: (properties?: Record<string, unknown>) => {
    reportSharingInteraction('sharing_public_email_revoke_clicked', properties);
  },
  resendPublicDashboardEmailClicked: (properties?: Record<string, unknown>) => {
    reportSharingInteraction('sharing_public_email_resend_clicked', properties);
  },
  publicDashboardEmailInviteClicked: (properties?: Record<string, unknown>) => {
    reportSharingInteraction('sharing_public_email_invite_clicked', properties);
  },
  publicDashboardShareTypeChange: (properties?: Record<string, unknown>) => {
    reportSharingInteraction('sharing_public_can_view_clicked', properties);
  },
  publicDashboardTimeSelectionChanged: (properties?: Record<string, unknown>) => {
    reportSharingInteraction('sharing_public_time_picker_clicked', properties);
  },
  publicDashboardAnnotationsSelectionChanged: (properties?: Record<string, unknown>) => {
    reportSharingInteraction('sharing_public_annotations_clicked', properties);
  },
  publicDashboardUrlCopied: (properties?: Record<string, unknown>) => {
    reportSharingInteraction('sharing_public_copy_url_clicked', properties);
  },
  publicDashboardPauseSharingClicked: (properties?: Record<string, unknown>) => {
    reportSharingInteraction('sharing_public_pause_clicked', properties);
  },
  revokePublicDashboardClicked: (properties?: Record<string, unknown>) => {
    reportSharingInteraction('sharing_public_revoke_clicked', properties);
  },

  // Empty dashboard state interactions:
  emptyDashboardButtonClicked: (properties?: Record<string, unknown>) => {
    reportDashboardInteraction('emptydashboard_clicked', properties);
  },

  // Toolbar interactions
  toolbarAddButtonClicked: (properties?: Record<string, unknown>) => {
    reportDashboardInteraction('toolbar_add_clicked', properties);
  },
  setScenesContext: () => {
    isScenesContextSet = true;

    return () => {
      isScenesContextSet = false;
    };
  },

  // Dashboards versions interactions
  versionRestoreClicked: (properties: { version: number; index?: number; confirm: boolean; version_date?: Date }) => {
    reportDashboardInteraction('version_restore_clicked', properties);
  },
  showMoreVersionsClicked: () => {
    reportDashboardInteraction('show_more_versions_clicked');
  },

  // Image export interactions
  generateDashboardImageClicked: (properties?: Record<string, unknown>) => {
    reportDashboardInteraction('dashboard_image_generated', properties);
  },
  downloadDashboardImageClicked: (properties?: Record<string, unknown>) => {
    reportDashboardInteraction('dashboard_image_downloaded', properties);
  },
  copyImageUrlClicked: (properties?: Record<string, unknown>) => {
    reportDashboardInteraction('dashboard_image_url_copied', properties);
  },

  // move item interactions
  trackMoveItem: (item: 'panel' | 'row' | 'tab', action: 'drag' | 'drop', context: { isCrossLayout: boolean }) => {
    const properties = { item, action, context };
    reportDashboardInteraction('move_item', properties);
  },

  // fired when the dashboard scene enters edit mode; source = how it was opened (Edit button vs assistant)
  editSessionStarted: (properties: { dashboard_uid?: string; source: 'assistant' | 'user' }) => {
    reportDashboardInteraction('edit_session_started', properties);
  },

  editPeriodStarted: (properties: {
    dashboard_uid?: string;
    source: 'assistant' | 'user';
    edit_session_id: string;
  }) => {
    reportDashboardInteraction('edit_period_started', properties);
  },

  editPeriodEnded: (
    properties: Partial<DashboardEditSessionTracking> & {
      edit_session_id: string;
      outcome: DashboardEditPeriodOutcome;
      has_unsaved_changes?: boolean;
    }
  ) => {
    reportDashboardInteraction('edit_period_ended', properties);
  },

  editActorFirstChange: (properties: { edit_session_id: string; actor: 'user' | 'assistant'; mode: DashboardMode }) => {
    reportDashboardInteraction('edit_actor_first_change', properties);
  },

  modePickerShown: (properties: { dashboard_uid?: string; mode: DashboardMode }) => {
    reportDashboardInteraction('mode_picker_shown', properties);
  },

  modePickerOpened: (properties: {
    dashboard_uid?: string;
    mode: DashboardMode;
    edit_session_id?: string;
    first_open: boolean;
  }) => {
    reportDashboardInteraction('mode_picker_opened', properties);
  },

  modeChanged: (properties: {
    dashboard_uid?: string;
    edit_session_id?: string;
    previous_mode: DashboardMode;
    mode: DashboardMode;
    trigger: DashboardModeTrigger;
    has_unsaved_changes: boolean;
  }) => {
    reportDashboardInteraction('mode_changed', properties);
  },

  // click "Take me there" button from the dashboard settings for annotations, variables, links or the JSON model
  takeMeToSidebarClicked: (properties: { item: 'annotations' | 'variables' | 'links' | 'json-model' }) => {
    reportDashboardInteraction('take_me_to_sidebar_clicked', properties);
  },

  // dashboards_code_pane_opened
  // when a user opens the "Edit as code" sidebar pane from the sidebar button
  codePaneOpened: () => {
    reportDashboardInteraction('code_pane_opened');
  },

  // dashboards_code_pane_action_clicked
  // when a user clicks an action in the "Edit as code" sidebar pane
  codePaneActionClicked: (properties: {
    action: 'apply' | 'copy_as_resource' | 'show_diff' | 'hide_diff' | 'expand';
    format: 'json' | 'yaml';
    success?: boolean;
  }) => {
    reportDashboardInteraction('code_pane_action_clicked', properties);
  },

  viewPanelAction: (properties: { action?: string; value: string }) => {
    reportDashboardInteraction('view_panel_action', properties);
  },

  // Quick edits in the panel edit popover; their changes report through setVisualOption with ui 'quick-edits'.
  // `mode` is the dashboard's mode as they are used, as the first change from view mode switches to edit mode.
  panelQuickEditsShown: (properties: { panel_type: string; panel_id: number; mode: DashboardMode }) => {
    reportDashboardInteraction('panel_quick_edits_shown', properties);
  },
  panelQuickEditOpened: (properties: {
    quick_edit: string;
    panel_type: string;
    panel_id: number;
    mode: DashboardMode;
  }) => {
    reportDashboardInteraction('panel_quick_edit_opened', properties);
  },

  setVisualOption: (properties?: {
    // text-panel-editor: the Text panel's own editor, which writes its options directly.
    ui: 'panel-edit' | 'view-panel' | 'text-panel-editor' | 'quick-edits';
    option: string;
    // Only set when the value cannot be free text; see getReportableOptionValue.
    value?: string;
    value_type: string;
    panel_type: string;
    panel_id: number;
  }) => {
    reportDashboardInteraction('set_visualization_option', properties);
  },

  // Panels with options set from a variable, with grafana.panelOptionInterpolation
  panelOptionVariableUsage: (properties: {
    trigger: 'load' | 'save';
    panel_count: number;
    field_config_count: number;
    threshold_count: number;
    value_mapping_count: number;
    // Saves only: the option ids set from variables with how many panels set each, as `min:2,unit:1`
    options?: string;
    dashboard_uid?: string;
  }) => {
    reportDashboardInteraction('panel_option_variable_usage', properties);
  },

  // tracks attempts to resize a panel that is managed by auto layout
  autoLayoutResizeIntercepted: (properties: { scope: AutoLayoutScope; trigger: 'hover' | 'drag' }) => {
    reportDashboardInteraction('auto_layout_resize_intercepted', properties);
  },

  // track the action a user took after being intercepted. `switch_to_custom` vs `edit_auto_layout`
  autoLayoutResizeInterceptAction: (properties: {
    scope: AutoLayoutScope;
    action: 'edit_auto_layout' | 'switch_to_custom' | 'dismissed';
  }) => {
    reportDashboardInteraction('auto_layout_resize_intercept_action', properties);
  },
};

export type AutoLayoutScope = 'dashboard' | 'row' | 'tab';

/** Where a dashboard create came from. `unknown` is a create whose caller does not say. */
export type DraftCreatedFrom = 'new_dashboard' | 'template' | 'save_as_copy' | 'pending_changes' | 'import' | 'unknown';

/**
 * Why a create while draft mode is on was saved without the draft label:
 * `published` when the user chose to save it published, `label_missing` when the draft label was requested but the
 * created dashboard does not have it.
 */
export type CreatedWithoutDraftLabelReason = 'published' | 'label_missing';

/** Where a draft was published from. The values may change with the UI design decision for the publish action. */
export type DraftPublishedFrom = 'save_menu' | 'save_drawer' | 'badge_popover' | 'banner';

/** Where a question is saved: on the dashboard, or on a row or tab. */
export type QuestionScope = 'dashboard' | 'row' | 'tab';

export type PanelActionClickedItem =
  | 'configure'
  | 'configure_dropdown'
  | 'edit'
  | 'settings'
  | 'copy'
  | 'duplicate'
  | 'delete'
  | 'view'
  | 'restore'
  | 'explore'
  | 'more_actions'
  | 'group_by'
  | 'use_library_panel'
  | 'save_library_panel'
  | 'unlink_library_panel'
  | 'replace_library_panel'
  | 'new_library_panel'
  | 'rename_library_panel';

export type PanelSettingItem =
  | 'change_panel_title'
  | 'change_panel_description'
  | 'toggle_panel_subtitle'
  | 'change_panel_background'
  | 'change_panel_repeat'
  | 'change_panel_repeat_direction'
  | 'change_panel_max_per_row'
  | 'add_panel_link'
  | 'remove_panel_link'
  | 'edit_panel_link'
  | 'reorder_panel_links'
  | 'add_override'
  | 'remove_override'
  | 'change_override_matcher'
  | 'add_override_property'
  | 'change_override_property'
  | 'remove_override_property'
  | 'change_query_option';

/**
 * Ids that say which part of a setting changed. All come from code (matcher and option registries, query option
 * names), never from what a user typed.
 */
export type PanelSettingDetails = {
  matcher_id?: string;
  property_id?: string;
  option?: QueryOptionName;
  editor?: 'classic' | 'next';
};

export type QueryOptionName =
  | 'max_data_points'
  | 'min_interval'
  | 'cache_timeout'
  | 'query_caching_ttl'
  | 'relative_time'
  | 'time_shift'
  | 'hide_time_info';

// genai: a title generated with the AI button in the panel editor.
export type PanelSettingSource = 'edit_pane' | 'panel_editor' | 'outline' | 'genai';

const reportDashboardInteraction = (
  name: string,
  properties?: Record<string, unknown>,
  interactionPrefix = 'dashboards'
) => {
  const meta = isScenesContextSet ? { scenesView: true } : {};
  const isDynamicDashboard = isDashboardNewLayoutsEnabled();

  if (properties) {
    reportInteraction(`${interactionPrefix}_${name}`, { ...properties, ...meta, isDynamicDashboard });
  } else {
    reportInteraction(`${interactionPrefix}_${name}`, { isDynamicDashboard });
  }
};

const reportSharingInteraction: typeof reportInteraction = (name, properties) => {
  const meta = isScenesContextSet ? { scenesView: true } : {};

  if (properties) {
    reportInteraction(`dashboards_${name}`, { ...properties, ...meta });
  } else {
    reportInteraction(`dashboards_${name}`);
  }
};
