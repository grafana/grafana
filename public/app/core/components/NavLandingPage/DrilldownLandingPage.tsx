import { usePluginComponent } from '@grafana/runtime';
import { Page } from 'app/core/components/Page/Page';

import { NavLandingPage } from './NavLandingPage';

export const DRILLDOWN_HOMEPAGE_COMPONENT_ID = 'grafana-drilldown-app/homepage/v1';

const DRILLDOWN_NAV_ID = 'drilldown';

/**
 * The Drilldown section's landing page. Renders the homepage exposed by the Drilldown app when it is installed,
 * and otherwise the generic nav landing page that lists the section's apps.
 */
export function DrilldownLandingPage() {
  const { component: Homepage, isLoading } = usePluginComponent(DRILLDOWN_HOMEPAGE_COMPONENT_ID);

  if (isLoading) {
    return null;
  }

  if (!Homepage) {
    return <NavLandingPage navId={DRILLDOWN_NAV_ID} />;
  }

  return (
    <Page navId={DRILLDOWN_NAV_ID}>
      <Page.Contents>
        <Homepage />
      </Page.Contents>
    </Page>
  );
}
