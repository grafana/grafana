import { type DataSourceInstanceSettings, type DataSourceJsonData } from '@grafana/data';

import { getFeatureFlagClient } from '../internal/openFeature';
import { FlagKeys } from '../internal/openFeature/openfeature.gen';

interface JsonData extends DataSourceJsonData {
  oauthPassThru?: unknown; // we do not assume boolean, to be more robust
  azureCredentials?: {
    authType?: unknown;
  };
}

function isOauthEnabled(ds: DataSourceInstanceSettings<JsonData>): boolean {
  const oauth = ds.jsonData.oauthPassThru;
  // we are working with json-data here, the content may not necessarily be a boolean,
  // so we do this in a careful way.
  if (oauth === undefined) {
    return false;
  }

  if (oauth === false) {
    return false;
  }

  if (oauth === true) {
    return true;
  }

  // for us it is safer to assume true when there is some weird value used in the jsondata.
  return true;
}

type DSSettings = DataSourceInstanceSettings<JsonData>;

function isProblematicAzureAuth(ds: DSSettings): boolean {
  return ds.jsonData.azureCredentials?.authType === 'currentuser';
}

export function isDatasourceAuthCompatible(ds: DSSettings): boolean {
  const flags = getFeatureFlagClient();
  if (isProblematicAzureAuth(ds)) {
    return flags.getBooleanValue(FlagKeys.DatasourcesMtAzureCurrentUserFrontend, false);
  }
  return !isOauthEnabled(ds) || flags.getBooleanValue(FlagKeys.DatasourcesMtOAuthPassthroughFrontend, false);
}

type AllowedTypes = {
  types: string[];
};

// TODO: consider using a data-validation library
function parseAllowedTypes(data: unknown): AllowedTypes {
  // we want to be safe, this should never crash
  if (data != null && typeof data === 'object' && 'types' in data && Array.isArray(data.types)) {
    // typescript infers the array as any[], not unknown[], we need to correct this to have
    // typescript protect us.
    const types: unknown[] = data.types;

    if (types.every((x) => typeof x === 'string')) {
      return { types };
    } else {
      console.error('qscheck.parseFlags: non-string item in allowed');
      return { types: [] };
    }
  } else {
    console.error('qscheck.parseFlags: invalid data');
    return { types: [] };
  }
}

export function isQueryServiceCompatible(datasources: DSSettings[], allowedTypes: unknown) {
  if (datasources.length === 0) {
    // note: this probably means something went wrong,
    // we should not have no-queries. still,
    // in this case we take the safer choice,
    // and say no to query service.
    return false;
  }

  const at = parseAllowedTypes(allowedTypes);
  if (!areDataSourceTypesAllowed(datasources, new Set(at.types))) {
    return false;
  }

  for (const ds of datasources) {
    if (!isDatasourceAuthCompatible(ds)) {
      return false;
    }
  }
  return true;
}

// A streaming query is only safe when every datasource in a mixed request has
// been explicitly enabled. Query-service compatibility is checked separately.
export function areChunkedTypesAllowed(datasources: DSSettings[], allowedTypes: unknown): boolean {
  if (datasources.length === 0) {
    return false;
  }

  const at = parseAllowedTypes(allowedTypes);
  return areDataSourceTypesAllowed(datasources, new Set(at.types));
}

function areDataSourceTypesAllowed(datasources: DSSettings[], allowedTypes: Set<string>): boolean {
  for (const ds of datasources) {
    if (!allowedTypes.has(ds.type)) {
      return false;
    }
  }
  return true;
}
