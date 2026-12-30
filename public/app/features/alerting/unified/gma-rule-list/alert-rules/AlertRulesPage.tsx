import { css } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';
import { Trans, t } from '@grafana/i18n';
import { useChromeHeaderHeight } from '@grafana/runtime';
import { Dropdown, EmptyState, LinkButton, Menu, Stack, useStyles2 } from '@grafana/ui';

import { AlertingPageWrapper } from '../../components/AlertingPageWrapper';
import MoreButton from '../../components/MoreButton';
import { useGlobalRuleAbility } from '../../hooks/abilities/rules/ruleAbilities';
import { RuleAction } from '../../hooks/abilities/types';
import { useAlertRulesNav } from '../../navigation/useAlertRulesNav';
import { grafanaRulesNav } from '../../utils/navigation';
import { createRelativeUrl } from '../../utils/url';
import { withPageErrorBoundary } from '../../withPageErrorBoundary';
import { FilterSidebarLayout } from '../rule-search/FilterSidebar';
import { RuleListModeToggle } from '../rule-search/RuleListModeToggle';
import { RuleSearchInput } from '../rule-search/RuleSearchInput';
import { type RuleListMode, useRuleListSearchState } from '../rule-search/useRuleListSearchState';
import { RuleSequenceDrawerProvider } from '../rule-sequences/RuleSequenceDrawer';
import { RuleListSavedSearchIndicator, RuleListSavedSearches } from '../saved-searches/RuleListSavedSearches';
import { useRuleListSavedSearches } from '../saved-searches/useRuleListSavedSearches';
import { withSavedSearchesSetup } from '../saved-searches/withSavedSearchesSetup';
import { useTrackRuleListPageView } from '../shared/analytics';

import { AlertRulesFilterSidebar } from './AlertRulesFilterSidebar';
import { AlertRulesFoldersView } from './AlertRulesFoldersView';
import { AlertRulesListView } from './AlertRulesListView';
import { type AlertRuleFilter, alertRuleSearchSchema } from './alertRuleFilters';
import { useAlertRuleSearchRejection } from './alertRuleSearch';

function AlertRulesPage() {
  const { navId, pageNav } = useAlertRulesNav();
  const { query, filter, parseIssues, filterHelp, mode, hasNonFolderFilters, applyQuery, setMode } =
    useRuleListSearchState(alertRuleSearchSchema);
  const rejectionIssues = useAlertRuleSearchRejection(filter, { parseIssues, mode });
  const issues = parseIssues.length > 0 ? parseIssues : rejectionIssues;

  const savedSearches = useRuleListSavedSearches('alert');

  useTrackRuleListPageView('alert', mode);

  const headerHeight = useChromeHeaderHeight() ?? 0;
  const styles = useStyles2(getStyles, headerHeight);

  return (
    <AlertingPageWrapper navId={navId} pageNav={pageNav} actions={<AlertRulesPageHeader />}>
      <Stack direction="column" gap={1}>
        <div className={styles.searchRow}>
          <RuleSearchInput
            query={query}
            onApply={applyQuery}
            filterHelp={filterHelp}
            issues={issues}
            appliedSavedSearch={
              <RuleListSavedSearchIndicator
                query={query}
                schema={alertRuleSearchSchema}
                savedSearches={savedSearches.savedSearches}
              />
            }
            trailing={
              <Stack direction="row" gap={1} alignItems="center">
                <RuleListSavedSearches kind="alert" savedSearches={savedSearches} />
                <RuleListModeToggle mode={mode} onChange={setMode} foldersDisabled={hasNonFolderFilters} />
              </Stack>
            }
          />
        </div>
        <FilterSidebarLayout sidebar={<AlertRulesFilterSidebar query={query} filter={filter} onApply={applyQuery} />}>
          <RuleSequenceDrawerProvider>
            <AlertRulesBody hasIssues={issues.length > 0} mode={mode} filter={filter} />
          </RuleSequenceDrawerProvider>
        </FilterSidebarLayout>
      </Stack>
    </AlertingPageWrapper>
  );
}

export default withPageErrorBoundary(withSavedSearchesSetup('alert', AlertRulesPage));

function AlertRulesPageHeader() {
  const { granted: createAllowed } = useGlobalRuleAbility(RuleAction.Create);
  const canCreate = createAllowed;

  const moreMenu = (
    <Menu>
      <Menu.Item
        label={t('alerting.gma-rule-list.header.export-rule-definition', 'Export rule definition')}
        icon="file-export"
        url={createRelativeUrl('/alerting/export-new-rule', { kind: 'alert' })}
      />
      <Menu.Item
        label={t('alerting.gma-rule-list.header.design-for-provisioning', 'Design rule for provisioning')}
        icon="download-alt"
        url={grafanaRulesNav.designForProvisioningLink()}
      />
    </Menu>
  );

  return (
    <Stack direction="row" gap={1} alignItems="center">
      {canCreate && (
        <LinkButton href={grafanaRulesNav.newAlertRuleLink()} icon="plus" variant="primary">
          <Trans i18nKey="alerting.gma-rule-list.header.new-alert-rule">New alert rule</Trans>
        </LinkButton>
      )}
      <Dropdown overlay={moreMenu}>
        <MoreButton />
      </Dropdown>
    </Stack>
  );
}

interface AlertRulesBodyProps {
  hasIssues: boolean;
  mode: RuleListMode;
  filter: AlertRuleFilter;
}

function AlertRulesBody({ hasIssues, mode, filter }: AlertRulesBodyProps) {
  if (hasIssues) {
    return (
      <EmptyState
        variant="not-found"
        message={t('alerting.gma-rule-list.alert-rules.search-issues', 'Change the search to see results')}
      />
    );
  }
  if (mode === 'folders') {
    return (
      <AlertRulesFoldersView
        key={JSON.stringify([filter.folder, filter.folderUids])}
        scope={{ folder: filter.folder, folderUids: filter.folderUids }}
      />
    );
  }
  return <AlertRulesListView filter={filter} />;
}

const getStyles = (theme: GrafanaTheme2, headerHeight: number) => ({
  // Rows scroll under the search row, so it needs an opaque background and a spot below the app top bar.
  searchRow: css({
    position: 'sticky',
    top: headerHeight,
    zIndex: theme.zIndex.navbarFixed,
    background: theme.colors.background.page,
    paddingBottom: theme.spacing(1),
  }),
});
