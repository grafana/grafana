import { groupBy, isEmpty } from 'lodash';
import { useMemo, useState } from 'react';

import { Trans, t } from '@grafana/i18n';
import { Dropdown, Icon, LinkButton, Menu, Stack, TextLink } from '@grafana/ui';
import { type GrafanaRuleGroupIdentifier, GrafanaRulesSourceSymbol } from 'app/types/unified-alerting';
import { type GrafanaPromRuleGroupDTO, type PromRuleGroupDTO } from 'app/types/unified-alerting-dto';

import MoreButton from '../components/MoreButton';
import { WithReturnButton } from '../components/WithReturnButton';
import { GrafanaRuleGroupExporter } from '../components/export/GrafanaRuleGroupExporter';
import { FolderActionsButton } from '../components/folder-actions/FolderActionsButton';
import { GrafanaNoRulesCTA } from '../components/rules/NoRulesCTA';
import { AlertingAction, useAlertingAbility } from '../hooks/useAbilities';
import { GRAFANA_RULES_SOURCE_NAME } from '../utils/constants';
import { makeFolderAlertsLink } from '../utils/misc';
import { groups } from '../utils/navigation';
import { getPromGroupReadOnlyStatus, isUngroupedRuleGroup } from '../utils/rules';

import { GrafanaGroupLoader } from './GrafanaGroupLoader';
import { GrafanaRuleListItem } from './GrafanaRuleListItem';
import { DataSourceManagedRulesInlineNotice } from './components/DataSourceManagedRulesNotice';
import { DataSourceSection } from './components/DataSourceSection';
import { GroupIntervalIndicator } from './components/GroupIntervalMetadata';
import { ListGroup } from './components/ListGroup';
import { ListSection } from './components/ListSection';
import { LoadMoreButton } from './components/LoadMoreButton';
import { NoRulesFound } from './components/NoRulesFound';
import { getGrafanaFilter, hasGrafanaClientSideFilters } from './hooks/grafanaFilter';
import { toIndividualRuleGroups, useGrafanaGroupsGenerator } from './hooks/prometheusGroupsGenerator';
import { useDataSourceLoadingReporter } from './hooks/useDataSourceLoadingReporter';
import { type DataSourceLoadState } from './hooks/useDataSourceLoadingStates';
import { useLazyLoadPrometheusGroups } from './hooks/useLazyLoadPrometheusGroups';
import { FRONTED_GROUPED_PAGE_SIZE, getApiGroupPageSize } from './paginationLimits';

interface LoaderProps {
  groupFilter?: string;
  namespaceFilter?: string;
  onLoadingStateChange?: (uid: string, state: DataSourceLoadState) => void;
  collapsible?: boolean;
}

export function PaginatedGrafanaLoader({
  groupFilter,
  namespaceFilter,
  onLoadingStateChange,
  collapsible,
}: LoaderProps) {
  const [refreshKey, setRefreshKey] = useState(0);
  const key = `${groupFilter}-${namespaceFilter}-${refreshKey}`;

  // Reset the pagination generator when filters change or folder rules are deleted.
  return (
    <PaginatedGroupsLoader
      key={key}
      onRulesDeleted={() => setRefreshKey((value) => value + 1)}
      groupFilter={groupFilter}
      namespaceFilter={namespaceFilter}
      onLoadingStateChange={onLoadingStateChange}
      collapsible={collapsible}
    />
  );
}

function PaginatedGroupsLoader({
  groupFilter,
  namespaceFilter,
  onLoadingStateChange,
  collapsible,
  onRulesDeleted,
}: LoaderProps & { onRulesDeleted: () => void }) {
  // When backend filters are enabled, groupFilter is handled on the backend
  const filterState = { namespace: namespaceFilter, groupName: groupFilter };
  const { backendFilter } = getGrafanaFilter(filterState);

  const hasFilters = Boolean(groupFilter || namespaceFilter);
  const needsClientSideFiltering = hasGrafanaClientSideFilters(filterState);

  // If there are filters, we don't want to populate the cache to avoid performance issues
  // Filtering may trigger multiple HTTP requests, which would populate the cache with a lot of groups hurting performance
  const grafanaGroupsGenerator = useGrafanaGroupsGenerator({
    populateCache: needsClientSideFiltering ? false : true,
    limitAlerts: 0,
  });

  // If there are no filters we can match one frontend page to one API page.
  // However, if there are filters, we need to fetch more groups from the API to populate one frontend page
  const apiGroupPageSize = getApiGroupPageSize(needsClientSideFiltering);

  const filterFn = useMemo(() => {
    const { frontendFilter } = getGrafanaFilter({
      namespace: namespaceFilter,
      groupName: groupFilter,
      freeFormWords: [],
      ruleName: '',
      labels: [],
      ruleType: undefined,
      ruleState: undefined,
      ruleHealth: undefined,
      dashboardUid: undefined,
      dataSourceNames: [],
      plugins: undefined,
      contactPoint: undefined,
      ruleSource: undefined,
    });
    return (group: PromRuleGroupDTO) => frontendFilter.groupMatches(group);
  }, [namespaceFilter, groupFilter]);

  const { isLoading, groups, hasMoreGroups, fetchMoreGroups, error } = useLazyLoadPrometheusGroups(
    () => toIndividualRuleGroups(grafanaGroupsGenerator({ groupLimit: apiGroupPageSize }, backendFilter)),
    FRONTED_GROUPED_PAGE_SIZE,
    filterFn
  );

  // Report state changes to parent using custom hook
  useDataSourceLoadingReporter(
    GRAFANA_RULES_SOURCE_NAME,
    { isLoading, rulesCount: groups.length, error },
    onLoadingStateChange
  );

  const groupsByFolder = useMemo(() => groupBy(groups, 'folderUid'), [groups]);
  const hasNoRules = isEmpty(groups) && !isLoading;

  // if we are loading and there are filters configured – we shouldn't show any data source headers
  // until we have at least one result. This will provide a cleaner UI whent he user wants to find a specific folder or group.
  if (hasFilters && isEmpty(groups)) {
    return null;
  }

  return (
    <DataSourceSection
      name="Grafana-managed"
      application="grafana"
      uid={GrafanaRulesSourceSymbol}
      isLoading={isLoading}
      error={error}
      actions={<DataSourceManagedRulesInlineNotice />}
      collapsible={collapsible}
    >
      <Stack direction="column" gap={0}>
        {Object.entries(groupsByFolder).map(([folderUid, groups]) => {
          // Groups are grouped by folder, so we can use the first group to get the folder name
          const folderName = groups[0].file;

          return (
            <ListSection
              key={folderUid}
              title={
                <Stack direction="row" gap={1} alignItems="center">
                  <Icon name="folder" />{' '}
                  <WithReturnButton
                    title={t('alerting.rule-list.return-button.title', 'Alert rules')}
                    component={
                      <TextLink href={makeFolderAlertsLink(folderUid, folderName)} inline={false} color="primary">
                        {folderName}
                      </TextLink>
                    }
                  />
                </Stack>
              }
              actions={<FolderActionsButton folderUID={folderUid} onRulesDeleted={onRulesDeleted} />}
            >
              {groups.map((group) => (
                <GrafanaRuleGroupListItem
                  key={`grafana-ns-${folderUid}-${group.name}`}
                  group={group}
                  namespaceName={folderName}
                />
              ))}
            </ListSection>
          );
        })}
        {/* only show the CTA if the user has no rules and this isn't the result of a filter / search query */}
        {hasNoRules && !hasFilters && <GrafanaNoRulesCTA />}
        {hasNoRules && hasFilters && <NoRulesFound />}
        {hasMoreGroups && (
          // this div will make the button not stretch
          <div>
            <LoadMoreButton loading={isLoading} onClick={fetchMoreGroups} />
          </div>
        )}
      </Stack>
    </DataSourceSection>
  );
}

interface GrafanaRuleGroupListItemProps {
  group: GrafanaPromRuleGroupDTO;
  namespaceName: string;
}

export function GrafanaRuleGroupListItem({ group, namespaceName }: GrafanaRuleGroupListItemProps) {
  const groupIdentifier: GrafanaRuleGroupIdentifier = useMemo(
    () => ({
      groupName: group.name,
      namespace: {
        uid: group.folderUid,
      },
      groupOrigin: 'grafana',
    }),
    [group.name, group.folderUid]
  );

  if (isUngroupedRuleGroup(group.name)) {
    // Each `no_group_for_rule_<uid>` group carries exactly one rule by construction on the backend.
    const rule = group.rules.at(0);
    if (!rule) {
      return null;
    }
    return (
      <GrafanaRuleListItem
        rule={rule}
        groupIdentifier={groupIdentifier}
        namespaceName={namespaceName}
        showLocation={false}
        evalIntervalSeconds={group.interval}
      />
    );
  }

  const detailsLink = groups.detailsPageLink(GRAFANA_RULES_SOURCE_NAME, group.folderUid, group.name);

  return (
    <ListGroup
      key={group.name}
      name={group.name}
      metaRight={<GroupIntervalIndicator seconds={group.interval} />}
      actions={
        <GrafanaGroupActions
          folderUid={group.folderUid}
          groupName={group.name}
          readOnly={getPromGroupReadOnlyStatus(group).readOnly}
        />
      }
      href={detailsLink}
      isOpen={false}
    >
      <GrafanaGroupLoader groupIdentifier={groupIdentifier} namespaceName={namespaceName} />
    </ListGroup>
  );
}

interface GrafanaGroupActionsProps {
  folderUid: string;
  groupName: string;
  readOnly: boolean;
}

function GrafanaGroupActions({ folderUid, groupName, readOnly }: GrafanaGroupActionsProps) {
  const [showExportDrawer, setShowExportDrawer] = useState(false);

  const [editRuleSupported, editRuleAllowed] = useAlertingAbility(AlertingAction.UpdateAlertRule);
  const [exportRulesSupported, exportRulesAllowed] = useAlertingAbility(AlertingAction.ExportGrafanaManagedRules);

  const canEdit = editRuleSupported && editRuleAllowed && !readOnly;
  const canExport = exportRulesSupported && exportRulesAllowed;

  if (!canEdit && !canExport) {
    return null;
  }

  const editLink = groups.editPageLink(GRAFANA_RULES_SOURCE_NAME, folderUid, groupName);

  return (
    <Stack gap={0} alignItems="center">
      {canEdit && (
        <LinkButton
          title={t('alerting.rule-list.edit-group', 'Edit')}
          size="sm"
          variant="secondary"
          fill="text"
          href={editLink}
        >
          <Trans i18nKey="common.edit">Edit</Trans>
        </LinkButton>
      )}
      {canExport && (
        <>
          <Dropdown
            overlay={
              <Menu>
                <Menu.Item
                  label={t('alerting.rule-list.export-group', 'Export rules group')}
                  icon="download-alt"
                  onClick={() => setShowExportDrawer(true)}
                />
              </Menu>
            }
          >
            <MoreButton fill="text" size="sm" />
          </Dropdown>
          {showExportDrawer && (
            <GrafanaRuleGroupExporter
              folderUid={folderUid}
              groupName={groupName}
              onClose={() => setShowExportDrawer(false)}
            />
          )}
        </>
      )}
    </Stack>
  );
}
