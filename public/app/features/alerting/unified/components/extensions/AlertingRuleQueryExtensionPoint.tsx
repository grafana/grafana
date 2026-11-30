import { type ReactElement, useState } from 'react';

import { type PluginExtensionLink, PluginExtensionPoints } from '@grafana/data';
// import { Trans, t } from '@grafana/i18n';
import { usePluginLinks } from '@grafana/runtime';
import { type DataQuery } from '@grafana/schema';
// import { Button } from '@grafana/ui';
import {
  HOSTED_TRACES_APP_ID,
  LOGS_DRILLDOWN_APP_ID,
  METRICS_DRILLDOWN_APP_ID,
  PYROSCOPE_APP_ID,
} from 'app/core/appPluginIds';

import { ConfirmNavigationModal } from './ConfirmationNavigationModal';
import { QuerylessAppsExtensions } from './QuerylessAppExtensions';

type Props = {
  extensionsToShow: 'queryless';
  query: DataQuery;
};

const QUERYLESS_APPS = [PYROSCOPE_APP_ID, LOGS_DRILLDOWN_APP_ID, HOSTED_TRACES_APP_ID, METRICS_DRILLDOWN_APP_ID];

// Map data source types to compatible queryless apps
const DATASOURCE_TO_QUERYLESS_APP: Record<string, string[]> = {
  prometheus: [METRICS_DRILLDOWN_APP_ID],
  loki: [LOGS_DRILLDOWN_APP_ID],
  // todo: add more data source types here
  // 'pyroscope': ['grafana-pyroscope-app'],
  // 'tempo': ['grafana-exploretraces-app'],
};

type PluginExtensionAlertingRuleContext = {
  targets: DataQuery[];
  // TODO: add rule form values for creating alerting rule from drilldown apps
};

export function AlertingRuleQueryExtensionPoint({ extensionsToShow, query }: Props): ReactElement | null {
  const [selectedExtension, setSelectedExtension] = useState<PluginExtensionLink | undefined>();
  const [isModalOpen, setIsModalOpen] = useState<boolean>(false);

  const context: PluginExtensionAlertingRuleContext = {
    targets: [query],
  };

  const { links } = usePluginLinks({
    extensionPointId: PluginExtensionPoints.AlertingRuleQueryEditor,
    context: context,
    limitPerPlugin: 3,
  });

  // filter the link so that the query data source matches the queryless app data source
  // we only want one link per query row editor for now
  // but we can show an array of links for more flexibility in the future
  const querylessLinks = links.filter((link) => {
    if (!QUERYLESS_APPS.includes(link.pluginId)) {
      return false;
    }

    // Get the data source type from the query
    const datasourceType = query.datasource?.type;
    if (!datasourceType) {
      return false;
    }

    // Check if this queryless app is compatible with the data source type
    const compatibleApps = DATASOURCE_TO_QUERYLESS_APP[datasourceType.toLowerCase()] || [];
    return compatibleApps.includes(link.pluginId);
  });

  return (
    <>
      {extensionsToShow === 'queryless' && (
        <QuerylessAppsExtensions
          links={querylessLinks}
          setSelectedExtension={(extension) => {
            setSelectedExtension(extension);
          }}
          setIsModalOpen={setIsModalOpen}
          isModalOpen={isModalOpen}
        />
      )}
      {/* TODO: add basic extensions */}
      {!!selectedExtension && !!selectedExtension.path && (
        <ConfirmNavigationModal
          path={selectedExtension.path}
          title={selectedExtension.title}
          onDismiss={() => setSelectedExtension(undefined)}
        />
      )}
    </>
  );
}
