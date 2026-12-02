import { isEqual } from 'lodash';

import { t } from '@grafana/i18n';
import { type PluginSettingsObject } from '@grafana/runtime/internal';
import { AnnoKeyMessage, AnnoKeyUpdatedBy, AnnoKeyUpdatedTimestamp } from 'app/features/apiserver/types';

import { buildInitialValues } from '../formState';
import { type SettingsField, type SettingsModel } from '../model';
import { getIn, getOwn, setIn, type Values } from '../paths';
import { managerName, readProvenance } from '../provenance';

export interface ValueChange {
  field: SettingsField;
  from: unknown;
  to: unknown;
}

export interface SettingsVersion {
  /** `metadata.generation` */
  version: number;
  updatedBy?: string;
  updatedTimestamp?: string;
  message?: string;
  jsonData: Values;
  /** Titles of the fields changed since the version before */
  changed: string[];
}

/** The fields whose values differ as the form shows them, schema defaults included */
function diffJsonData(model: SettingsModel, from: Values, to: Values): ValueChange[] {
  const before = buildInitialValues(model, from);
  const after = buildInitialValues(model, to);
  return model.fields
    .map((field) => ({ field, from: getIn(before, field.path), to: getIn(after, field.path) }))
    .filter((change) => !isEqual(change.from, change.to));
}

/** "Behavior › Retries": the field's title with its section's */
export function changeLabel(model: SettingsModel, change: ValueChange): string {
  const section = model.sections.find((candidate) => candidate.id === change.field.sectionId);
  return section?.title ? `${section.title} › ${change.field.title}` : change.field.title;
}

/**
 * The version log, newest first. Versions that share a generation changed only metadata and fold into one row,
 * which shows the write that changed the values: the oldest of them.
 */
export function versionLog(model: SettingsModel, versions: PluginSettingsObject[]): SettingsVersion[] {
  const folded: PluginSettingsObject[] = [];
  for (const version of versions) {
    if (folded.length > 0 && folded[folded.length - 1].generation === version.generation) {
      folded[folded.length - 1] = version;
    } else {
      folded.push(version);
    }
  }
  return folded.map((version, index) => {
    const previous = folded[index + 1];
    return {
      version: version.generation ?? 0,
      updatedBy: version.annotations[AnnoKeyUpdatedBy],
      updatedTimestamp: version.annotations[AnnoKeyUpdatedTimestamp],
      message: version.annotations[AnnoKeyMessage],
      jsonData: version.jsonData,
      changed: previous ? diffJsonData(model, previous.jsonData, version.jsonData).map(({ field }) => field.title) : [],
    };
  });
}

export interface RevertPlan {
  version: number;
  jsonData: Values;
  /** The version of the current settings it is made from: the write answers 409 once they moved on */
  resourceVersion?: string;
  changes: ValueChange[];
  /** Managed values that differ in the version, kept as they are */
  kept: ValueChange[];
  manager?: string;
}

/**
 * A revert restores configuration only: the version's `jsonData` with the current value of every managed key,
 * which its manager owns. Enabled, pinned and secrets stay as they are.
 */
export function planRevert(model: SettingsModel, current: PluginSettingsObject, version: SettingsVersion): RevertPlan {
  const provenance = readProvenance(current.annotations);
  const managedKeys = provenance?.managedKeys ?? new Set<string>();
  let jsonData = version.jsonData;
  for (const key of managedKeys) {
    jsonData = setIn(jsonData, [key], getOwn(current.jsonData, key));
  }
  const changes = diffJsonData(model, current.jsonData, version.jsonData);
  const isManaged = (change: ValueChange) => managedKeys.has(change.field.path[0]);
  return {
    version: version.version,
    jsonData,
    resourceVersion: current.resourceVersion,
    changes: changes.filter((change) => !isManaged(change)),
    kept: changes.filter(isManaged),
    manager: provenance && managerName(provenance),
  };
}

/** An entry of the IAM display API, `/apis/iam.grafana.app/v0alpha1/namespaces/<ns>/display?key=…` */
export interface IdentityDisplay {
  identity: { type: string; name: string };
  displayName: string;
  avatarURL?: string;
}

/** Who wrote a version: a user by name, Grafana's own services as Grafana, an identity the lookup missed by key */
export function authorOf(key: string, display: IdentityDisplay[]): { name: string; avatarUrl?: string } {
  // The display API calls them "Access policy"
  if (key.startsWith('access-policy:')) {
    return { name: t('unified-settings.history.author-grafana', 'Grafana') };
  }
  const entry = display.find(({ identity }) => `${identity.type}:${identity.name}` === key);
  return entry ? { name: entry.displayName, avatarUrl: entry.avatarURL } : { name: key };
}
