import { type IconName } from '@grafana/data';

export const SERVICE_HEXAGON_CATEGORY_ICON = 'service-hexagon' as const;

type AttributeCategoryIcon = IconName | typeof SERVICE_HEXAGON_CATEGORY_ICON;

interface AttributeCategoryConfig {
  id: string;
  labelKey: string;
  defaultLabel: string;
  icon: AttributeCategoryIcon;
  prefixes: string[] | undefined;
  excludedPrefixes?: string[];
}

const ATTRIBUTE_CATEGORY_CONFIG: AttributeCategoryConfig[] = [
  {
    id: 'service',
    labelKey: 'explore.span-detail.attribute-category.service',
    defaultLabel: 'Service',
    icon: 'service-hexagon',
    prefixes: ['service'],
  },
  {
    id: 'kubernetes',
    labelKey: 'explore.span-detail.attribute-category.kubernetes',
    defaultLabel: 'Kubernetes',
    icon: 'kubernetes',
    prefixes: ['k8s'],
  },
  {
    id: 'host-os',
    labelKey: 'explore.span-detail.attribute-category.host-os',
    defaultLabel: 'Host / OS',
    icon: 'layer-group',
    prefixes: ['host', 'system', 'os'],
  },
  {
    id: 'container',
    labelKey: 'explore.span-detail.attribute-category.container',
    defaultLabel: 'Container',
    icon: 'cube',
    prefixes: ['container'],
  },
  {
    id: 'cloud',
    labelKey: 'explore.span-detail.attribute-category.cloud',
    defaultLabel: 'Cloud',
    icon: 'cloud-provider',
    prefixes: ['cloud', 'aws', 'gcp', 'azure', 'google'],
  },
  {
    id: 'deployment',
    labelKey: 'explore.span-detail.attribute-category.deployment',
    defaultLabel: 'Deployment',
    icon: 'rocket',
    prefixes: ['deployment'],
  },
  {
    id: 'process',
    labelKey: 'explore.span-detail.attribute-category.process',
    defaultLabel: 'Process',
    icon: 'process',
    prefixes: ['process'],
  },
  {
    id: 'runtime',
    labelKey: 'explore.span-detail.attribute-category.runtime',
    defaultLabel: 'Runtime-specific',
    icon: 'code-branch',
    prefixes: ['jvm', 'nodejs', 'go', 'dotnet'],
    excludedPrefixes: ['google'],
  },
  {
    id: 'frontend',
    labelKey: 'explore.span-detail.attribute-category.frontend',
    defaultLabel: 'Frontend',
    icon: 'frontend-observability',
    prefixes: ['browser', 'device', 'session', 'gf.feo11y'],
  },
  {
    id: 'telemetry-sdk',
    labelKey: 'explore.span-detail.attribute-category.telemetry-sdk',
    defaultLabel: 'Telemetry SDK',
    icon: 'brackets-curly',
    prefixes: ['telemetry'],
  },
  {
    id: 'http',
    labelKey: 'explore.span-detail.attribute-category.http',
    defaultLabel: 'HTTP',
    icon: 'globe',
    prefixes: ['http'],
  },
  {
    id: 'url',
    labelKey: 'explore.span-detail.attribute-category.url',
    defaultLabel: 'URL',
    icon: 'globe',
    prefixes: ['url'],
  },
  {
    id: 'network',
    labelKey: 'explore.span-detail.attribute-category.network',
    defaultLabel: 'Network',
    icon: 'globe',
    prefixes: ['network', 'net', 'server', 'client'],
  },
  {
    id: 'database',
    labelKey: 'explore.span-detail.attribute-category.database',
    defaultLabel: 'Database',
    icon: 'database',
    prefixes: ['db'],
  },
  {
    id: 'messaging',
    labelKey: 'explore.span-detail.attribute-category.messaging',
    defaultLabel: 'Messaging',
    icon: 'envelope',
    prefixes: ['messaging'],
  },
  {
    id: 'rpc',
    labelKey: 'explore.span-detail.attribute-category.rpc',
    defaultLabel: 'RPC',
    icon: 'exchange-alt',
    prefixes: ['rpc'],
  },
  {
    id: 'error',
    labelKey: 'explore.span-detail.attribute-category.error',
    defaultLabel: 'Error',
    icon: 'exclamation-circle',
    prefixes: ['error'],
  },
  {
    id: 'exception',
    labelKey: 'explore.span-detail.attribute-category.exception',
    defaultLabel: 'Exception',
    icon: 'exclamation-triangle',
    prefixes: ['exception'],
  },
  {
    id: 'other',
    labelKey: 'explore.span-detail.attribute-category.other',
    defaultLabel: 'Other',
    icon: 'tag-alt',
    prefixes: undefined,
  },
];

const SECTION_CATEGORY_PRIORITY = [
  'frontend',
  'service',
  'deployment',
  'database',
  'process',
  'runtime',
  'container',
  'kubernetes',
  'host-os',
  'cloud',
  'telemetry-sdk',
];

export interface OTelAttributeCategory {
  id: string;
  /** Missing for categories named after a registry namespace, whose label is not translated */
  labelKey?: string;
  defaultLabel: string;
  icon: AttributeCategoryIcon;
}

export interface GroupedOTelAttributes<T> {
  category: OTelAttributeCategory;
  items: T[];
}

const categoryLabelCollator = new Intl.Collator(undefined, { sensitivity: 'base' });

function matchesPrefixes(key: string, prefixes: string[]): boolean {
  const normalized = key.toLowerCase();

  return prefixes.some((prefix) => {
    const normalizedPrefix = prefix.toLowerCase();
    return normalized.startsWith(`${normalizedPrefix}.`) || normalized.startsWith(`${normalizedPrefix}_`);
  });
}

function toPublicCategory(config: AttributeCategoryConfig): OTelAttributeCategory {
  return {
    id: config.id,
    labelKey: config.labelKey,
    defaultLabel: config.defaultLabel,
    icon: config.icon,
  };
}

function getOrderedCategories(): AttributeCategoryConfig[] {
  const other = ATTRIBUTE_CATEGORY_CONFIG.find((category) => category.id === 'other');
  const withPrefixes = ATTRIBUTE_CATEGORY_CONFIG.filter((category) => category.id !== 'other');

  const priorityCategories = SECTION_CATEGORY_PRIORITY.map((id) =>
    withPrefixes.find((category) => category.id === id)
  ).filter((category) => category !== undefined);

  const remainingCategories = withPrefixes
    .filter((category) => !SECTION_CATEGORY_PRIORITY.includes(category.id))
    .sort((a, b) => categoryLabelCollator.compare(a.defaultLabel, b.defaultLabel));

  return other
    ? [...priorityCategories, ...remainingCategories, other]
    : [...priorityCategories, ...remainingCategories];
}

function findCategory(key: string): AttributeCategoryConfig {
  for (const category of ATTRIBUTE_CATEGORY_CONFIG) {
    if (category.prefixes === undefined) {
      continue;
    }
    if (category.excludedPrefixes && matchesPrefixes(key, category.excludedPrefixes)) {
      continue;
    }
    if (matchesPrefixes(key, category.prefixes)) {
      return category;
    }
  }

  return (
    ATTRIBUTE_CATEGORY_CONFIG.find((category) => category.prefixes === undefined) ??
    ATTRIBUTE_CATEGORY_CONFIG[ATTRIBUTE_CATEGORY_CONFIG.length - 1]
  );
}

// Loggers such as zap and zerolog store the message in a field with one of these names.
const BARE_ERROR_MESSAGE_KEYS = new Set(['error', 'err', 'exception']);

function normalizeAttributeKey(key: string): string {
  return key
    .replace(/([a-z0-9])([A-Z])/g, '$1_$2')
    .toLowerCase()
    .replace(/[-.]/g, '_');
}

function isErrorNamespaceKey(normalized: string): boolean {
  return (
    BARE_ERROR_MESSAGE_KEYS.has(normalized) ||
    normalized.startsWith('error_') ||
    normalized.startsWith('exception_') ||
    normalized.startsWith('err_')
  );
}

function isStacktraceAttributeKey(key: string): boolean {
  const normalized = normalizeAttributeKey(key);

  // OTel `code.*` attributes (code.stacktrace, code.function.name, ...) describe where the
  // telemetry was emitted, not an error, so they must not light up the error details.
  if (normalized.startsWith('code_')) {
    return false;
  }

  if (normalized.endsWith('stacktrace') || normalized.endsWith('stack_trace')) {
    return true;
  }

  // kube-apiserver statusStack and Pino err.stack do not use the stacktrace suffix.
  if (normalized === 'statusstack' || normalized === 'status_stack' || normalized === 'err_stack') {
    return true;
  }

  // Limit the "_stack" suffix to error, exception, and err so names like tech_stack are left alone.
  return normalized.endsWith('_stack') && isErrorNamespaceKey(normalized);
}

type ErrorAttributeKind = 'message' | 'stacktrace' | 'other';

function getErrorAttributeKind(key: string): ErrorAttributeKind | undefined {
  if (isStacktraceAttributeKey(key)) {
    return 'stacktrace';
  }

  const normalized = normalizeAttributeKey(key);
  if (!isErrorNamespaceKey(normalized)) {
    return undefined;
  }
  if (BARE_ERROR_MESSAGE_KEYS.has(normalized) || normalized.endsWith('_message')) {
    return 'message';
  }
  return 'other';
}

export function classifyErrorAttributes<T>(
  items: T[],
  getKey: (item: T) => string
): { messages: T[]; stacktraces: T[]; other: T[] } {
  const messages: T[] = [];
  const stacktraces: T[] = [];
  const other: T[] = [];

  for (const item of items) {
    const kind = getErrorAttributeKind(getKey(item));
    if (kind === 'message') {
      messages.push(item);
    } else if (kind === 'stacktrace') {
      stacktraces.push(item);
    } else if (kind === 'other') {
      other.push(item);
    }
  }

  return { messages, stacktraces, other };
}

const OTHER_CATEGORY_ID = 'other';
const OTHER_CATEGORY = ATTRIBUTE_CATEGORY_CONFIG.find((category) => category.id === OTHER_CATEGORY_ID)!;

function humanizeNamespace(namespace: string): string {
  const words = namespace.replace(/[_.]+/g, ' ');
  return words.charAt(0).toUpperCase() + words.slice(1);
}

/**
 * Registry categories are named after the semantic convention namespace. Only their icon is curated: it is borrowed
 * from the matching built-in category, if there is one.
 */
function toRegistryCategory(namespace: string): OTelAttributeCategory {
  const builtIn = findCategory(`${namespace}.`);
  return {
    id: namespace,
    defaultLabel: humanizeNamespace(namespace),
    icon: builtIn.prefixes ? builtIn.icon : 'tag-alt',
  };
}

/**
 * Groups attributes by category.
 *
 * `getNamespace` gives the semantic convention namespace the OTel Schema Registry has for an attribute: a namespace
 * names its category, null means the registry does not know the attribute so it goes to "Other", and undefined means
 * the registry is unavailable for it. In that case the built-in categories, guessed from the name prefix, are used.
 */
export function groupOTelAttributes<T>(
  items: T[],
  getKey: (item: T) => string,
  getNamespace?: (key: string) => string | null | undefined
): Array<GroupedOTelAttributes<T>> {
  if (!items.length) {
    return [];
  }

  const grouped = new Map<string, GroupedOTelAttributes<T>>();
  const registryIds = new Set<string>();

  for (const item of items) {
    const key = getKey(item);
    const namespace = getNamespace?.(key);
    const category =
      namespace === undefined
        ? toPublicCategory(findCategory(key))
        : namespace === null
          ? toPublicCategory(OTHER_CATEGORY)
          : toRegistryCategory(namespace);
    const existingGroup = grouped.get(category.id);

    if (existingGroup) {
      existingGroup.items.push(item);
    } else {
      grouped.set(category.id, { category, items: [item] });
      if (namespace) {
        registryIds.add(category.id);
      }
    }
  }

  const builtIn = getOrderedCategories()
    .filter((category) => category.id !== OTHER_CATEGORY_ID && !registryIds.has(category.id))
    .map((category) => grouped.get(category.id))
    .filter((group): group is GroupedOTelAttributes<T> => group !== undefined);
  const fromRegistry = [...registryIds]
    .map((id) => grouped.get(id))
    .filter((group): group is GroupedOTelAttributes<T> => group !== undefined)
    .sort((a, b) => categoryLabelCollator.compare(a.category.defaultLabel, b.category.defaultLabel));
  const other = grouped.get(OTHER_CATEGORY_ID);

  return [...builtIn, ...fromRegistry, ...(other ? [other] : [])];
}
