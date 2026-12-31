import { Navigate, useLocation, useParams } from 'react-router-dom-v5-compat';

import { METRICS_DRILLDOWN_APP_ID } from 'app/core/appPluginIds';
import { getRouteForAppPlugin } from 'app/features/plugins/routes';

/**
 * Navigate to the drilldown app with the remaining path parameters and search params
 */
const RedirectToDrilldownApp = () => {
  const { '*': remainingPath } = useParams();
  const location = useLocation();
  const appPath = getRouteForAppPlugin(METRICS_DRILLDOWN_APP_ID).path.replaceAll('*', '');
  const newPath = `${appPath}${remainingPath}${location.search}`;

  return <Navigate replace to={newPath} />;
};

export default RedirectToDrilldownApp;
