import { type PanelPlugin, type PluginError, type PluginMeta } from '@grafana/data';

export interface PluginDashboard {
  dashboardId: number;
  description: string;
  imported: boolean;
  importedRevision: number;
  importedUri: string;
  importedUrl: string;
  path: string;
  pluginId: string;
  removed: boolean;
  revision: number;
  slug: string;
  title: string;
  uid: string;
  /** Data sources, other than the plugin's own, the dashboard needs. Declared in the dashboard's __inputs. */
  dataSources?: PluginDashboardDataSource[];
}

export interface PluginDashboardDataSource {
  /** Name of the __inputs entry, used as the input name when importing */
  name: string;
  label?: string;
  /** Plugin id of the required data source, for example "cloudwatch" */
  pluginId: string;
  pluginName?: string;
}

interface PanelPluginsIndex {
  [id: string]: PanelPlugin;
}

export interface PluginsState {
  plugins: PluginMeta[];
  errors: PluginError[];
  searchQuery: string;
  hasFetched: boolean;
  dashboards: PluginDashboard[];
  isLoadingPluginDashboards: boolean;
  panels: PanelPluginsIndex;
}
