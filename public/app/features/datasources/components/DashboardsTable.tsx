import { useMemo, useState } from 'react';
import { useAsync } from 'react-use';

import { type SelectableValue } from '@grafana/data';
import { Trans, t } from '@grafana/i18n';
import { getDataSourceInstanceList, getDefaultDataSourceInstanceListItem } from '@grafana/runtime';
import { Button, Icon, Select, Stack, Text, TextLink, Tooltip } from '@grafana/ui';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';
import { type PluginDashboard, type PluginDashboardDataSource } from 'app/types/plugins';

/** Names of the data sources chosen for a dashboard, keyed by the name of the dashboard's input */
export type DataSourceSelection = Record<string, string>;

export interface Props {
  // List of plugin dashboards to show in the table
  dashboards: PluginDashboard[];
  // Callback used when the user clicks on importing a dashboard
  onImport: (dashboard: PluginDashboard, overwrite: boolean, selectedDataSources?: DataSourceSelection) => void;
  // Callback used when the user clicks on removing a dashboard
  onRemove: (dashboard: PluginDashboard) => void;
}

function DashboardsTable({ dashboards, onImport, onRemove }: Props) {
  const nativeDashboards = dashboards.filter((d) => !d.dataSources?.length);
  const crossSourceDashboards = dashboards.filter((d) => d.dataSources?.length);

  // Plugins whose dashboards only use their own data source keep the flat list
  if (crossSourceDashboards.length === 0) {
    return <Table dashboards={dashboards} onImport={onImport} onRemove={onRemove} />;
  }

  return (
    <Stack direction="column" gap={4}>
      {nativeDashboards.length > 0 && (
        <section>
          <SectionHeader
            title={t('datasources.dashboards-table.native-title', 'Built for this data source')}
            count={nativeDashboards.length}
          />
          <Table dashboards={nativeDashboards} onImport={onImport} onRemove={onRemove} />
        </section>
      )}
      <section>
        <SectionHeader
          title={t('datasources.dashboards-table.cross-source-title', 'For this data source, using other data sources')}
          count={crossSourceDashboards.length}
        />
        <Text color="secondary" variant="bodySmall">
          <Trans i18nKey="datasources.dashboards-table.cross-source-description">
            Uses data from another data source. Choose one in the row, then import.
          </Trans>
        </Text>
        <CrossSourceTable dashboards={crossSourceDashboards} onImport={onImport} onRemove={onRemove} />
      </section>
    </Stack>
  );
}

function SectionHeader({ title, count }: { title: string; count: number }) {
  return (
    <Stack alignItems="baseline" gap={1.5}>
      <Text element="h3" variant="h5">
        {title}
      </Text>
      <Text color="secondary" variant="bodySmall">
        <Trans
          i18nKey="datasources.dashboards-table.count"
          count={count}
          tOptions={{ defaultValue_one: '{{count}} dashboard', defaultValue_other: '{{count}} dashboards' }}
        >
          {'{{count}}'} dashboards
        </Trans>
      </Text>
    </Stack>
  );
}

// Looks up the data sources the dashboards need before showing them
function CrossSourceTable(props: Props) {
  const compatible = useCompatibleDataSources(props.dashboards);
  return <Table {...props} compatible={compatible} />;
}

interface CompatibleDataSources {
  loaded: boolean;
  byType: Record<string, DataSourceOption[]>;
}

function Table({
  dashboards,
  onImport,
  onRemove,
  compatible = { loaded: true, byType: {} },
}: Props & { compatible?: CompatibleDataSources }) {
  // data source names the user picked, keyed by dashboard path and input name
  const [picked, setPicked] = useState<Record<string, DataSourceSelection>>({});

  // The data source selection is only passed on for dashboards that need other data sources
  function runImport(dashboard: PluginDashboard, overwrite: boolean, selection: DataSourceSelection) {
    if (dashboard.dataSources?.length) {
      onImport(dashboard, overwrite, selection);
    } else {
      onImport(dashboard, overwrite);
    }
  }

  function buttonText(dashboard: PluginDashboard) {
    return dashboard.revision !== dashboard.importedRevision ? 'Update' : 'Re-import';
  }

  return (
    <table className="filter-table">
      <tbody>
        {dashboards.map((dashboard, index) => {
          const requirements = dashboard.dataSources ?? [];
          const options = requirements.map((requirement) => ({
            requirement,
            list: compatible.byType[requirement.pluginId] ?? [],
          }));
          // Import needs the loaded lists: without a selection the named inputs are dropped and the plugin's own
          // data source would fill the slots. The warning itself only shows once loaded, so rows do not flash it.
          const blocked = options.length > 0 && (!compatible.loaded || options.some((o) => o.list.length === 0));
          const selection = resolveSelection(options, picked[dashboard.path]);

          return (
            <tr key={`${dashboard.dashboardId}-${index}`}>
              <td className="width-1">
                <Icon name="apps" />
              </td>
              <td>
                {dashboard.imported ? (
                  <a href={dashboard.importedUrl}>{dashboard.title}</a>
                ) : (
                  <span>{dashboard.title}</span>
                )}
                {options.map(({ requirement, list }) => (
                  <DataSourceChoice
                    key={requirement.name}
                    requirement={requirement}
                    list={list}
                    loaded={compatible.loaded}
                    value={selection[requirement.name]}
                    onChange={(name) =>
                      setPicked((p) => ({ ...p, [dashboard.path]: { ...p[dashboard.path], [requirement.name]: name } }))
                    }
                  />
                ))}
              </td>
              <td style={{ textAlign: 'right' }}>
                {!dashboard.imported ? (
                  <Button
                    variant="secondary"
                    size="sm"
                    disabled={blocked}
                    onClick={() => runImport(dashboard, false, selection)}
                  >
                    <Trans i18nKey="datasources.dashboards-table.import">Import</Trans>
                  </Button>
                ) : (
                  <Button
                    variant="secondary"
                    size="sm"
                    disabled={blocked}
                    onClick={() => runImport(dashboard, true, selection)}
                  >
                    {buttonText(dashboard)}
                  </Button>
                )}
                {dashboard.imported && (
                  <Button
                    aria-label={t('datasources.dashboards-table.aria-label-delete-dashboard', 'Delete dashboard')}
                    icon="trash-alt"
                    variant="destructive"
                    size="sm"
                    onClick={() => onRemove(dashboard)}
                  />
                )}
              </td>
            </tr>
          );
        })}
      </tbody>
    </table>
  );
}

interface DataSourceOption {
  name: string;
  isDefault: boolean;
}

/** Loads the data sources of every type the dashboards ask for, with the org default flagged */
function useCompatibleDataSources(dashboards: PluginDashboard[]) {
  const pluginIds = useMemo(
    () =>
      [...new Set(dashboards.flatMap((d) => d.dataSources ?? []).map((requirement) => requirement.pluginId))].sort(),
    [dashboards]
  );
  const state = useAsync(async () => {
    const byType: Record<string, DataSourceOption[]> = {};
    for (const type of pluginIds) {
      // Built-in data sources such as "-- Grafana --" are in the list but never usable as a dashboard's data source
      const items = (await getDataSourceInstanceList({ type })).filter((item) => !item.meta?.builtIn);
      const defaultItem = await getDefaultDataSourceInstanceListItem(items);
      byType[type] = items.map((item) => ({ name: item.name, isDefault: item.uid === defaultItem?.uid }));
    }
    return byType;
  }, [pluginIds]);

  return { loaded: !state.loading && !state.error, byType: state.value ?? {} };
}

/** The user's pick if it is still available, else the default data source, else the first one */
function resolveSelection(
  options: Array<{ requirement: PluginDashboardDataSource; list: DataSourceOption[] }>,
  picked: DataSourceSelection = {}
): DataSourceSelection {
  const selection: DataSourceSelection = {};
  for (const { requirement, list } of options) {
    const choice =
      list.find((ds) => ds.name === picked[requirement.name]) ?? list.find((ds) => ds.isDefault) ?? list[0];
    if (choice) {
      selection[requirement.name] = choice.name;
    }
  }
  return selection;
}

interface DataSourceChoiceProps {
  requirement: PluginDashboardDataSource;
  list: DataSourceOption[];
  loaded: boolean;
  value?: string;
  onChange: (name: string) => void;
}

function DataSourceChoice({ requirement, list, loaded, value, onChange }: DataSourceChoiceProps) {
  const typeName = requirement.pluginName ?? requirement.pluginId;
  const canAdd = contextSrv.hasPermission(AccessControlAction.DataSourcesCreate);
  const selectOptions: Array<SelectableValue<string>> = useMemo(
    () => list.map((ds) => ({ label: ds.isDefault ? `${ds.name} (default)` : ds.name, value: ds.name })),
    [list]
  );

  return (
    <Stack alignItems="center" gap={1}>
      <Text color="secondary" variant="bodySmall">
        <Trans i18nKey="datasources.dashboards-table.data-from">Data from</Trans>
      </Text>
      {loaded && list.length === 0 && (
        <>
          <Text color="warning" variant="bodySmall">
            {t('datasources.dashboards-table.requires', 'Requires {{typeName}}', { typeName })}
          </Text>
          <Tooltip
            interactive
            content={
              canAdd ? (
                <>
                  {t('datasources.dashboards-table.none-configured', 'No {{typeName}} data source is configured.', {
                    typeName,
                  })}{' '}
                  <TextLink href="/connections/datasources/new" inline>
                    <Trans i18nKey="datasources.dashboards-table.add-data-source">Add a data source</Trans>
                  </TextLink>
                </>
              ) : (
                t(
                  'datasources.dashboards-table.none-configured-ask-admin',
                  'No {{typeName}} data source is configured. Ask an admin to add one.',
                  { typeName }
                )
              )
            }
          >
            <Icon name="exclamation-triangle" tabIndex={0} />
          </Tooltip>
        </>
      )}
      {list.length === 1 && <Text variant="bodySmall">{list[0].name}</Text>}
      {list.length > 1 && (
        <Select
          width={32}
          options={selectOptions}
          value={value}
          onChange={(v) => v.value && onChange(v.value)}
          aria-label={t('datasources.dashboards-table.aria-label-select', '{{typeName}} data source', { typeName })}
        />
      )}
    </Stack>
  );
}

export default DashboardsTable;
