import { css } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';
import { useStyles2 } from '@grafana/ui';

import { useTemplateAdoption } from '../lifecycle/templateAdoption';

import { PlanBuildingOverlay } from './PlanBuildingOverlay';

/**
 * The building screen over the page area while a template the Assistant is turning into a draft
 * opens (see templateAdoption.ts). The app chrome renders it, outside the routes, so one screen
 * stays up from the click to the draft: the route changes, loaders and first renders of the pages
 * in between happen under it, and its animation never restarts. The pages under it load, render
 * and report as they do uncovered.
 */
export function TemplateAdoptionCover() {
  const styles = useStyles2(getStyles);
  const adoption = useTemplateAdoption();

  if (!adoption) {
    return null;
  }

  return (
    <div className={styles.cover} data-testid="dashboard-template-adoption-cover">
      <PlanBuildingOverlay />
    </div>
  );
}

function getStyles(theme: GrafanaTheme2) {
  return {
    cover: css({
      position: 'absolute',
      inset: 0,
      // Above the dashboard page, whose container sits at 3 to stay above the mega menu, and below the
      // top bar and the extension sidebar, so the Assistant building the draft stays in view.
      zIndex: 4,
      display: 'flex',
      flexDirection: 'column',
      overflow: 'auto',
      background: theme.colors.background.canvas,
    }),
  };
}
