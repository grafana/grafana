import { APIVersionResolver } from '../../../../utils/apiVersionResolver';
import { getAPIBaseURL } from '../../../../utils/utils';

export const DASHBOARD_API_GROUP = 'dashboard.grafana.app' as const;

export type DashboardV1APIVersion = 'v1' | 'v1beta1';

export const dashboardV1APIVersionResolver = new APIVersionResolver<DashboardV1APIVersion>(
  DASHBOARD_API_GROUP,
  'v1',
  'v1beta1'
);

export async function getDashboardV1APIBaseURL(): Promise<string> {
  const version = await dashboardV1APIVersionResolver.resolve();
  return getAPIBaseURL(DASHBOARD_API_GROUP, version);
}
