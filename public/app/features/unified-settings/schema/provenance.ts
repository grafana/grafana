import { t } from '@grafana/i18n';

import { type SettingsModel } from './model';
import { createRecord, setOwn } from './paths';

export const ANNOTATION_MANAGED_BY = 'grafana.app/managedBy';
export const ANNOTATION_MANAGER_ID = 'grafana.app/managerId';
export const ANNOTATION_MANAGER_ALLOWS_EDITS = 'grafana.app/managerAllowsEdits';
export const ANNOTATION_MANAGED_KEYS = 'settings.grafana.app/managed-keys';
export const ANNOTATION_MANAGED_SECRETS = 'settings.grafana.app/managed-secrets';

/** Who set a value on the stored settings object, read from its annotations */
export interface Provenance {
  managerKind: string;
  managerId?: string;
  allowsEdits: boolean;
  /** Top-level `jsonData` keys the manager set */
  managedKeys: Set<string>;
  managedSecrets: Set<string>;
}

/** How one field is managed. Kept per field and stable, so memoised rows do not re-render. */
export interface FieldManagement {
  /** Short name of the manager (`Grafana Cloud`, `Terraform`, `provisioning (file.yaml)`) */
  manager: string;
  /** The field cannot be changed here; otherwise the user may, and takes the value over */
  locked: boolean;
}

function parseKeyList(raw: string | undefined): Set<string> {
  if (!raw) {
    return new Set();
  }
  try {
    const parsed: unknown = JSON.parse(raw);
    return new Set(Array.isArray(parsed) ? parsed.filter((key): key is string => typeof key === 'string') : []);
  } catch {
    // A malformed list locks nothing rather than everything: the server enforces the locks anyway
    return new Set();
  }
}

/** Undefined unless a manager is recorded; without `managedBy` nothing is locked, whatever the lists say */
export function readProvenance(annotations: Record<string, string> | undefined): Provenance | undefined {
  const managerKind = annotations?.[ANNOTATION_MANAGED_BY];
  if (!managerKind) {
    return undefined;
  }
  return {
    managerKind,
    managerId: annotations[ANNOTATION_MANAGER_ID] || undefined,
    allowsEdits: annotations[ANNOTATION_MANAGER_ALLOWS_EDITS] === 'true',
    managedKeys: parseKeyList(annotations[ANNOTATION_MANAGED_KEYS]),
    managedSecrets: parseKeyList(annotations[ANNOTATION_MANAGED_SECRETS]),
  };
}

/** Manager ids that stand for Grafana Cloud itself: its stack state service, and the provisioning file hgrun writes */
const CLOUD_MANAGER_IDS = new Set(['stack-state-service', 'hosted-grafana.yaml']);

/** Short name of who manages the object, for "Managed by …" and "Set by …". Read from the annotations alone. */
export function managerName(provenance: Provenance): string {
  const { managerKind, managerId } = provenance;
  if (managerId && CLOUD_MANAGER_IDS.has(managerId)) {
    return t('unified-settings.provenance.name-cloud', 'Grafana Cloud');
  }
  switch (managerKind) {
    case 'file-provisioning':
      return managerId
        ? t('unified-settings.provenance.name-provisioning-id', 'provisioning ({{managerId}})', { managerId })
        : t('unified-settings.provenance.name-provisioning', 'provisioning');
    case 'terraform':
      return t('unified-settings.provenance.name-terraform', 'Terraform');
    case 'kubectl':
      return t('unified-settings.provenance.name-kubectl', 'kubectl');
    case 'plugin':
      return managerId
        ? t('unified-settings.provenance.name-plugin-id', 'the plugin {{managerId}}', { managerId })
        : t('unified-settings.provenance.name-plugin', 'the plugin');
    case 'grafana':
      return t('unified-settings.provenance.name-grafana', 'Grafana');
    default:
      return managerId ? `${managerKind} (${managerId})` : managerKind;
  }
}

/** "Managed by …", for a whole object or a locked field */
export function managerLabel(provenance: Provenance): string {
  return t('unified-settings.provenance.managed-by', 'Managed by {{manager}}', { manager: managerName(provenance) });
}

/**
 * Management of every field the manager set, by field key. A managed key is locked unless its schema marks it
 * `cloud-optional` or the manager allows edits; then it is editable and only badged.
 */
export function buildFieldManagement(
  model: SettingsModel,
  provenance: Provenance | undefined
): Record<string, FieldManagement> {
  const result = createRecord<FieldManagement>();
  if (!provenance) {
    return result;
  }
  const manager = managerName(provenance);
  for (const field of model.fields) {
    const managed = field.secret ? provenance.managedSecrets.has(field.key) : provenance.managedKeys.has(field.path[0]);
    if (!managed) {
      continue;
    }
    // Secrets have no `x-grafana-managed`, so a managed one is always locked
    const locked = (field.secret || field.managed !== 'cloud-optional') && !provenance.allowsEdits;
    setOwn(result, field.key, { manager, locked });
  }
  return result;
}
