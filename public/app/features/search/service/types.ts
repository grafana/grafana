import { type ManagedBy } from '@grafana/api-clients/rtkq/dashboard/v0alpha1';
import { type DataFrameView, type SelectableValue } from '@grafana/data';
import { type TermCount } from 'app/core/components/TagFilter/TagFilter';
import { type PermissionLevel } from 'app/types/acl';

import { type ManagerKind } from '../../apiserver/types';
interface FacetField {
  field: string;
  count?: number;
}

export interface SearchQuery {
  query?: string;
  location?: string; // folder!
  sort?: string;
  ds_uid?: string;
  ds_type?: string;
  tags?: string[];
  // Owner of the folder only supported with unified search. Currently, there can be only teams, so the format of each
  // ref is "iam.grafana.app/Team/{teamUID}"
  ownerReference?: string[];
  // Equates to resource type.
  kind?: string[];
  panel_type?: string;
  createdBy?: string;

  // Both name and UID translate to resource.name in k8s world
  name?: string[];
  uid?: string[];

  facet?: FacetField[];
  panelTitleSearch?: boolean;
  accessInfo?: boolean;
  limit?: number;
  // Used for pagination. See also offset param.
  from?: number;
  starred?: boolean;
  // `create` means the user can create dashboards in the folder
  permission?: PermissionLevel | 'create';
  deleted?: boolean;
  // Dashboard lifecycle filter. 'draft' returns only drafts; unset uses the server default
  lifecycle?: 'draft';
  // Same as from, but as we have 2 different searcher backends, one uses from and the other offset
  offset?: number;
}

export interface DashboardQueryResult {
  kind: string; // panel, dashboard, folder
  name: string;
  uid: string;
  url: string; // link to value (unique)
  panel_type: string;
  tags: string[];
  description?: string;
  location: string; // url that can be split
  ds_uid: string[];
  isDeleted?: boolean;
  // When the object was deleted, as an ISO timestamp. Only deleted results carry it.
  deletionTimestamp?: string;

  /**
   * Who manages this resource (e.g. provisioning). From unified search this is
   * the full object { kind, id }; from legacy or other paths it may be just the
   * kind string (ManagerKind). Use typeof item.managedBy === 'string' or
   * item.managedBy?.kind when normalizing.
   */
  managedBy?: ManagedBy | ManagerKind;

  // enterprise sends extra properties through for sorting (views, errors, etc)
  [key: string]: unknown;
}

/**
 * The fields of a search row that an object of any kind has a value for. A row of the dashboard search is one as
 * it stands.
 */
export type SearchRow = Pick<DashboardQueryResult, 'kind' | 'uid' | 'name' | 'url' | 'description' | 'location'>;

export interface LocationInfo {
  kind: string;
  name: string;
  url: string;
  /** UID of the parent folder. Unset for root-level folders and virtual locations. */
  parentUID?: string;
}

export interface SearchResultMeta {
  count: number;
  max_score: number;
  locationInfo: Record<string, LocationInfo>;
  sortBy?: string;
}

export interface QueryResponse {
  view: DataFrameView<DashboardQueryResult>;

  /** Supports lazy loading.  This will mutate the `view` object above, adding rows as needed */
  loadMoreItems: (stopIndex: number, pageSize?: number) => Promise<void>;

  /** Checks if a row in the view needs to be added */
  isItemLoaded: (index: number) => boolean;

  /** the total query results size */
  totalRows: number;
}

export interface GrafanaSearcher {
  search: (query: SearchQuery) => Promise<QueryResponse>;
  starred: (query: SearchQuery) => Promise<QueryResponse>;
  tags: (query: SearchQuery) => Promise<TermCount[]>;
  getSortOptions: () => Promise<SelectableValue[]>;
  sortPlaceholder?: string;
  getLocationInfo: () => Promise<Record<string, LocationInfo>>;
  reloadLocationInfo: () => Promise<Record<string, LocationInfo>>;
  /** Folder index (UID to title and parent UID) used to build the full path of a folder */
  getFolderPaths: () => Promise<Record<string, LocationInfo>>;

  /** Gets the default sort used for the Folder view */
  getFolderViewSort: () => string;
}

export interface NestedFolderDTO {
  uid: string;
  title: string;
  /**
   * Who manages this resource (e.g. provisioning). From unified search this is
   * the full object { kind, id }; from legacy or other paths it may be just the
   * kind string (ManagerKind). Use typeof item.managedBy === 'string' or
   * item.managedBy?.kind when normalizing.
   */
  managedBy?: ManagedBy | ManagerKind;
}
