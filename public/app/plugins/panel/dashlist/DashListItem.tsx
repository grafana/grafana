import { reportInteraction } from '@grafana/runtime';
import { Card, Icon, Link, Stack, Text, useStyles2 } from '@grafana/ui';
import { DescriptionTooltip } from 'app/features/search/components/DescriptionTooltip';
import { type LocationInfo, type SearchRow } from 'app/features/search/service/types';
import { StarToolbarButton } from 'app/features/stars/StarToolbarButton';
import { findStarredKindBySearchKind } from 'app/features/stars/kinds';

import { ListRow } from './ListRow';
import { getStyles } from './styles';

interface Props {
  dashboard: SearchRow;
  url: string;
  showFolderNames: boolean;
  locationInfo?: LocationInfo;
  layoutMode: 'list' | 'card';
  source: string; // for rudderstack analytics to track which page DashListItem click from
  order?: number; // for rudderstack analytics to track position in cards
}
export function DashListItem({ dashboard, url, showFolderNames, locationInfo, layoutMode, order, source }: Props) {
  const css = useStyles2(getStyles);

  // Rows can be folders too; the star targets the row's own kind, and a kind nobody can star gets none
  const starredKind = findStarredKindBySearchKind(dashboard.kind);
  const starButton = starredKind ? (
    <StarToolbarButton title={dashboard.name} group={starredKind.group} kind={starredKind.kind} id={dashboard.uid} />
  ) : null;
  // A kind outside folders has no folder to name; its objects live in the kind's own list, under the kind's icon
  const inKindList = starredKind !== undefined && !starredKind.folderScoped;
  const location = inKindList ? starredKind.getPluralLabel() : locationInfo?.name;

  const onCardLinkClick = () => {
    reportInteraction('grafana_browse_dashboards_page_click_list_item', {
      itemKind: dashboard.kind,
      source,
      uid: dashboard.uid,
      cardOrder: order,
    });
  };

  return (
    <>
      {layoutMode === 'list' ? (
        <ListRow
          title={dashboard.name}
          subtitle={showFolderNames ? location : undefined}
          href={url}
          onClick={onCardLinkClick}
          trailing={
            dashboard.description ? (
              <Stack gap={0.5} alignItems="center">
                <DescriptionTooltip description={dashboard.description} />
                {starButton}
              </Stack>
            ) : (
              starButton
            )
          }
        />
      ) : (
        <Card noMargin isCompact className={css.dashlistCardContainer}>
          <Stack justifyContent="space-between" alignItems="start" height="100%">
            <Link
              className={css.dashlistCard}
              href={url}
              aria-label={dashboard.name}
              title={dashboard.name}
              onClick={onCardLinkClick}
            >
              <div className={css.dashlistCardLink}>{dashboard.name}</div>

              {showFolderNames && location && (
                <Stack alignItems="start" direction="row" gap={0.5}>
                  <Icon
                    name={inKindList ? starredKind.icon : 'folder'}
                    size="sm"
                    className={css.dashlistCardIcon}
                    aria-hidden="true"
                  />
                  <div className={css.dashlistCardFolder}>
                    <Text color="secondary" variant="bodySmall" element="p" aria-label={location} title={location}>
                      {location}
                    </Text>
                  </div>
                </Stack>
              )}
            </Link>

            {starButton}
          </Stack>
        </Card>
      )}
    </>
  );
}
