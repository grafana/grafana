import { lastValueFrom } from 'rxjs';

import {
  SUPPORTED_EXTERNAL_RULE_SOURCE_TYPES,
  type SupportedExternalRulesSourceType,
  VICTORIA_LOGS_RULES_SOURCE_TYPE,
  isSupportedExternalRulesSourceType,
} from '@grafana/alerting/internal';
import { getBackendSrv, isFetchError } from '@grafana/runtime';
import {
  type AlertmanagerApiFeatures,
  type PromApiFeatures,
  PromApplication,
  type PromBuildInfoResponse,
} from 'app/types/unified-alerting-dto';

import { getDataSourcesForRules } from '../hooks/useDataSourcesForRules';
import { RULER_NOT_SUPPORTED_MSG } from '../utils/constants';
import { GRAFANA_RULES_SOURCE_NAME, getDataSourceByName } from '../utils/datasource';

import { fetchRules } from './prometheus';
import { type RulerApiSubtype, fetchTestRulerRulesGroup } from './ruler';

export async function discoverFeaturesByUid(dataSourceUid: string): Promise<PromApiFeatures> {
  if (dataSourceUid === GRAFANA_RULES_SOURCE_NAME) {
    return {
      application: 'grafana',
      features: {
        rulerApiEnabled: true,
      },
    } satisfies PromApiFeatures;
  }

  const dsConfig = (await getDataSourcesForRules()).find((ds) => ds.uid === dataSourceUid);
  if (!dsConfig) {
    throw new Error(`Cannot find data source configuration for ${dataSourceUid}`);
  }

  const { url, name, type } = dsConfig;
  if (!url) {
    throw new Error(`The data source url cannot be empty.`);
  }

  if (!isSupportedExternalRulesSourceType(type)) {
    throw new Error(
      `The build info request is not available for ${type}. Supported values are ${SUPPORTED_EXTERNAL_RULE_SOURCE_TYPES.join()}.`
    );
  }

  return discoverDataSourceFeatures({ name, url, type });
}

/**
 * This function will attempt to detect what type of system we are talking to; this could be
 * Prometheus (vanilla) | Cortex | Mimir
 *
 * Cortex and Mimir allow editing rules via their API, Prometheus does not.
 * Prometheus and Mimir expose a `buildinfo` endpoint, Cortex does not.
 * Mimir reports which "features" are enabled or available via the buildinfo endpoint, Prometheus does not.
 */
export async function discoverDataSourceFeatures(dsSettings: {
  url: string;
  name: string;
  type: SupportedExternalRulesSourceType;
}): Promise<PromApiFeatures> {
  const { url, name, type } = dsSettings;

  // VictoriaLogs serves vmalert rules read-only: vmalert loads rules from files and has no ruler API.
  // Its buildinfo lives at a non-Prometheus path, so requesting it would fail with a 400.
  if (type === VICTORIA_LOGS_RULES_SOURCE_TYPE) {
    const promRulesSupported = await hasPromRulesSupport(name);
    if (!promRulesSupported) {
      throw new Error(`Unable to fetch alert rules. Is the ${name} data source properly configured?`);
    }

    return {
      application: PromApplication.Prometheus,
      features: {
        rulerApiEnabled: false,
      },
    };
  }

  // The current implementation of Loki's build info endpoint is useless
  // because it doesn't provide information about Loki's available features (e.g. Ruler API)
  // It's better to skip fetching it for Loki and go the Cortex path (manual discovery)
  const buildInfoResponse = type === 'loki' ? undefined : await fetchPromBuildInfo(url);

  // check if the component returns buildinfo
  const hasBuildInfo = buildInfoResponse !== undefined;

  // we are dealing with a Cortex or Loki datasource since the response for buildinfo came up empty
  if (!hasBuildInfo) {
    // check if we can fetch rules via the prometheus compatible api
    const promRulesSupported = await hasPromRulesSupport(name);
    if (!promRulesSupported) {
      throw new Error(`Unable to fetch alert rules. Is the ${name} data source properly configured?`);
    }

    // check if the ruler is enabled
    const rulerSupported = await hasRulerSupport(name);

    return {
      // if we were not trying to discover ruler support for a "loki" type data source then assume it's Cortex.
      application: type === 'loki' ? 'Loki' : PromApplication.Cortex,
      features: {
        rulerApiEnabled: rulerSupported,
      },
    };
  }

  // if no features are reported but buildinfo was returned we're talking to Prometheus
  const { features } = buildInfoResponse.data;
  if (!features) {
    return {
      application: PromApplication.Prometheus,
      features: {
        rulerApiEnabled: false,
      },
    };
  }

  // if we have both features and buildinfo reported we're talking to Mimir
  const rulerConfigApiEnabled = features?.ruler_config_api === 'true';
  const rulerSupported = rulerConfigApiEnabled ? await hasRulerSupport(name, 'mimir') : false;

  return {
    application: PromApplication.Mimir,
    features: {
      rulerApiEnabled: rulerSupported,
    },
  };
}

export async function discoverAlertmanagerFeatures(amSourceName: string): Promise<AlertmanagerApiFeatures> {
  if (amSourceName === GRAFANA_RULES_SOURCE_NAME) {
    return { lazyConfigInit: false };
  }

  const dsConfig = getDataSourceConfig(amSourceName);

  const { url, type } = dsConfig;
  if (!url) {
    throw new Error(`The data source url cannot be empty.`);
  }

  if (type !== 'alertmanager') {
    throw new Error(
      `Alertmanager feature discovery is not available for ${type}. Only 'alertmanager' type is supported`
    );
  }

  return await discoverAlertmanagerFeaturesByUrl(url);
}

export async function discoverAlertmanagerFeaturesByUrl(url: string): Promise<AlertmanagerApiFeatures> {
  try {
    const buildInfo = await fetchPromBuildInfo(url);
    return { lazyConfigInit: buildInfo?.data?.application === 'Grafana Mimir' };
  } catch (e) {
    // If we cannot access the build info then we assume the lazy config is not available
    return { lazyConfigInit: false };
  }
}

function getDataSourceConfig(amSourceName: string) {
  const dsConfig = getDataSourceByName(amSourceName);
  if (!dsConfig) {
    throw new Error(`Cannot find data source configuration for ${amSourceName}`);
  }
  return dsConfig;
}

async function fetchPromBuildInfo(url: string): Promise<PromBuildInfoResponse | undefined> {
  const response = await lastValueFrom(
    getBackendSrv().fetch<PromBuildInfoResponse>({
      url: `${url}/api/v1/status/buildinfo`,
      showErrorAlert: false,
      showSuccessAlert: false,
    })
  ).catch((e) => {
    if ('status' in e && e.status === 404) {
      return undefined; // Cortex does not support buildinfo endpoint, we return an empty response
    }

    throw e;
  });

  return response?.data;
}

/**
 * Check if the component allows us to fetch rules
 */
async function hasPromRulesSupport(dataSourceName: string) {
  try {
    await fetchRules(dataSourceName);
    return true;
  } catch (e) {
    return false;
  }
}

/**
 * Attempt to check if the ruler API is enabled for Cortex, Prometheus does not support it and Mimir
 * reports this via the buildInfo "features"
 */
async function hasRulerSupport(dataSourceName: string, subtype?: RulerApiSubtype) {
  try {
    await fetchTestRulerRulesGroup(dataSourceName, subtype);
    return true;
  } catch (e) {
    if (errorIndicatesMissingRulerSupport(e, subtype)) {
      return false;
    }
    throw e;
  }
}

function getRulerSupportErrorMessage(error: unknown): string {
  if (isFetchError(error)) {
    return error.data.message ?? '';
  }

  return error instanceof Error ? error.message : '';
}

// these errors indicate that the ruler API might be disabled or not supported
function errorIndicatesMissingRulerSupport(error: unknown, subtype?: RulerApiSubtype) {
  const message = getRulerSupportErrorMessage(error);
  const mimirConfigApiProbeFailed = subtype === 'mimir' && isFetchError(error) && error.status === 400;

  return (
    mimirConfigApiProbeFailed ||
    message.includes('GetRuleGroup unsupported in rule local store') ||
    (message.includes('failed to load rule group') && message.includes('no such file or directory')) ||
    message.includes('page not found') ||
    message.includes(RULER_NOT_SUPPORTED_MSG) ||
    message.includes('404 from rules config endpoint')
  );
}
