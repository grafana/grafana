import { css } from '@emotion/css';
import { type FormEvent, useCallback, useEffect, useReducer, useRef } from 'react';

import { type GrafanaTheme2, type SelectableValue } from '@grafana/data';
import { Trans, t } from '@grafana/i18n';
import { config } from '@grafana/runtime';
import { Button, Checkbox, Stack, RadioButtonGroup, useStyles2 } from '@grafana/ui';
import { SortPicker } from 'app/core/components/Select/SortPicker';
import { TagFilter, type TermCount } from 'app/core/components/TagFilter/TagFilter';
import { contextSrv } from 'app/core/services/context_srv';
import { getDraftDashboardExtension } from 'app/features/dashboard-scene/saving/enterprise-components/DraftDashboardExtension';

import { SearchLayout, type SearchState } from '../../types';
import { needsListLayout } from '../../utils';

import { OwnersFilter } from './OwnersFilter';

function getLayoutOptions() {
  return [
    {
      value: SearchLayout.Folders,
      icon: 'folder',
      description: t('search.actions.view-as-folders', 'View by folders'),
    },
    { value: SearchLayout.List, icon: 'list-ul', description: t('search.actions.view-as-list', 'View as list') },
  ];
}

interface ActionRowProps {
  state: SearchState;
  showStarredFilter?: boolean;
  showLayout?: boolean;
  sortPlaceholder?: string;

  onLayoutChange: (layout: SearchLayout) => void;
  onSortChange: (value?: string) => void;
  onStarredFilterChange?: (event: FormEvent<HTMLInputElement>) => void;
  onTagFilterChange: (tags: string[]) => void;
  getTagOptions: () => Promise<TermCount[]>;
  getSortOptions: () => Promise<SelectableValue[]>;
  onDatasourceChange: (ds?: string) => void;
  onPanelTypeChange: (pt?: string) => void;
  onSetIncludePanels: (v: boolean) => void;
  onCreatedByChange?: (createdBy?: string) => void;
  onOwnerReferenceChange?: (ownerReference: string[]) => void;
  onDraftsOnlyChange?: (draftsOnly: boolean) => void;
}

function getValidQueryLayout(q: SearchState): SearchLayout {
  const layout = q.layout ?? SearchLayout.Folders;

  // Folders is not valid when a query exists
  if (layout === SearchLayout.Folders && needsListLayout(q)) {
    return SearchLayout.List;
  }

  return layout;
}

export const ActionRow = ({
  state,
  showStarredFilter,
  showLayout,
  sortPlaceholder,
  onLayoutChange,
  onSortChange,
  onStarredFilterChange = () => {},
  onTagFilterChange,
  getTagOptions,
  getSortOptions,
  onDatasourceChange,
  onPanelTypeChange,
  onSetIncludePanels,
  onCreatedByChange,
  onOwnerReferenceChange,
  onDraftsOnlyChange,
}: ActionRowProps) => {
  const styles = useStyles2(getStyles);

  const layout = getValidQueryLayout(state);

  // Disabled folder layout option when query is present
  const disabledOptions = needsListLayout(state) ? [SearchLayout.Folders] : [];

  const createdByMe = `user:${contextSrv.user.uid}`;
  const isFilteredByMe = state.createdBy === createdByMe;

  const draftExtension = getDraftDashboardExtension();
  const DraftModeControl = onDraftsOnlyChange ? draftExtension?.DraftModeControl : undefined;
  // isEnabled() is not reactive, so re-render when the control changes draft mode
  const [, rerender] = useReducer((n: number) => n + 1, 0);
  // Stable, so a control can call it from an effect. Reads the filter when called, not at render.
  const latest = useRef({ draftsOnly: state.draftsOnly, onDraftsOnlyChange });
  useEffect(() => {
    latest.current = { draftsOnly: state.draftsOnly, onDraftsOnlyChange };
  });
  const onDraftModeChange = useCallback(() => {
    // Without draft mode the Drafts checkbox is hidden, so an active drafts filter could not be cleared
    if (!getDraftDashboardExtension()?.isEnabled() && latest.current.draftsOnly) {
      latest.current.onDraftsOnlyChange?.(false);
    }
    rerender();
  }, []);

  return (
    <Stack justifyContent="space-between" alignItems="center" wrap={true}>
      <Stack alignItems="center" wrap={true}>
        <TagFilter isClearable={false} tags={state.tag} tagOptions={getTagOptions} onChange={onTagFilterChange} />
        {onOwnerReferenceChange && (
          <OwnersFilter values={state.ownerReference ?? []} onChange={onOwnerReferenceChange} />
        )}
        {config.featureToggles.panelTitleSearch && (
          <Checkbox
            data-testid="include-panels"
            disabled={layout === SearchLayout.Folders}
            value={state.includePanels}
            onChange={() => onSetIncludePanels(!state.includePanels)}
            label={t('search.actions.include-panels', 'Include panels')}
          />
        )}

        {showStarredFilter && (
          <div className={styles.checkboxWrapper}>
            <Checkbox
              label={t('search.actions.starred', 'Starred')}
              onChange={onStarredFilterChange}
              value={state.starred}
            />
          </div>
        )}
        {onCreatedByChange && (
          <div className={styles.checkboxWrapper}>
            <Checkbox
              label={t('search.actions.created-by-me', 'Created by me')}
              // Make sure the checkbox is checked if the createdBy is the current user
              value={state.createdBy === `user:${contextSrv.user.uid}`}
              onChange={() => onCreatedByChange(isFilteredByMe ? undefined : createdByMe)}
            />
          </div>
        )}
        {onDraftsOnlyChange && draftExtension?.isEnabled() && (
          <div className={styles.checkboxWrapper}>
            <Checkbox
              label={t('search.actions.drafts-only', 'Drafts')}
              value={Boolean(state.draftsOnly)}
              onChange={() => onDraftsOnlyChange(!state.draftsOnly)}
            />
          </div>
        )}
        {DraftModeControl && <DraftModeControl onChange={onDraftModeChange} />}
        {state.datasource && (
          <Button icon="times" variant="secondary" onClick={() => onDatasourceChange(undefined)}>
            <Trans i18nKey="search.actions.remove-datasource-filter">
              Datasource: {{ datasource: state.datasource }}
            </Trans>
          </Button>
        )}
        {state.panel_type && (
          <Button icon="times" variant="secondary" onClick={() => onPanelTypeChange(undefined)}>
            <Trans i18nKey="search.action-row.panel-type" values={{ panel: state.panel_type }}>
              Panel: {'{{panel}}'}
            </Trans>
          </Button>
        )}
      </Stack>

      <Stack gap={2} wrap={true}>
        {showLayout && (
          <RadioButtonGroup
            options={getLayoutOptions()}
            disabledOptions={disabledOptions}
            onChange={onLayoutChange}
            value={layout}
          />
        )}
        <SortPicker
          onChange={(change) => onSortChange(change?.value)}
          value={state.sort}
          getSortOptions={getSortOptions}
          placeholder={sortPlaceholder || t('search.actions.sort-placeholder', 'Sort')}
          isClearable
          width={28}
        />
      </Stack>
    </Stack>
  );
};

ActionRow.displayName = 'ActionRow';

const getStyles = (theme: GrafanaTheme2) => {
  return {
    checkboxWrapper: css({
      // A block wrapper puts the inline-grid Checkbox on a text baseline, which drops it below the row's center
      display: 'flex',
      label: {
        lineHeight: '1.2',
      },
    }),
  };
};
