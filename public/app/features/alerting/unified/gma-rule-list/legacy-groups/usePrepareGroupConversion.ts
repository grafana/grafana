import { skipToken } from '@reduxjs/toolkit/query';
import { useMemo } from 'react';

import { useListFolderSearchV1Beta1Query } from '@grafana/api-clients/rtkq/folder/v1beta1';
import { generatedAPI as rulesAPI } from '@grafana/api-clients/rtkq/rules.alerting/v0alpha1';
import { useGetFolderAccessQuery } from 'app/api/clients/folder/v1beta1';
import { AccessControlAction } from 'app/types/accessControl';
import { type GrafanaPromRuleDTO, type GrafanaPromRuleGroupDTO, PromRuleType } from 'app/types/unified-alerting-dto';

import { prometheusApi } from '../../api/prometheusApi';
import { getRulesPermissions } from '../../utils/access-control';
import { isImportedResource, isProvisionedResource } from '../../utils/k8s/utils';
import { getRulePluginOrigin } from '../../utils/rules';
import { membershipSearchArg, toMembershipEntries } from '../rule-sequences/ruleSequenceMembership';
import { type RuleKind } from '../shared/ruleKind';

export type NonConvertibleReason =
  | 'provisioned'
  | 'imported'
  | 'plugin'
  | 'sequence'
  | 'sequence-unknown'
  | 'permission';

/** Whether one rule can move into the subfolder, and why not when it can't. */
type MoveCheck = { canMove: true } | { canMove: false; reason: NonConvertibleReason };

export interface ConversionPlan {
  /** The rules move into a subfolder of the group's folder titled after the group. */
  subfolderTitle: string;
  /** That subfolder, when a folder with its title already exists; otherwise the run creates it. */
  existingSubfolderUid?: string;
  /** "General" is reserved for the root folder, so the group can't become a folder. */
  reservedTitle: boolean;
  convertible: GrafanaPromRuleDTO[];
  nonConvertible: Array<{ rule: GrafanaPromRuleDTO; reason: NonConvertibleReason }>;
}

type RuleSplit = Pick<ConversionPlan, 'convertible' | 'nonConvertible'>;

/** Which rules of the group can move into a subfolder named after it, and that subfolder if it already exists. */
export function usePrepareGroupConversion(group: GrafanaPromRuleGroupDTO) {
  const subfolderTitle = group.name.trim();
  const reservedTitle = subfolderTitle.toLowerCase() === 'general';

  // Read again on open: the list may be minutes old, and a rule moved or deleted since must not be moved back.
  const latest = prometheusApi.useGetGrafanaGroupsQuery(
    { folderUid: group.folderUid, groupName: group.name, limitAlerts: 0 },
    { refetchOnMountOrArgChange: true }
  );
  const current = useMemo(
    () => (latest.currentData ? (latest.currentData.data.groups[0] ?? { ...group, rules: [] }) : group),
    [latest.currentData, group]
  );

  const folderAccess = useGetFolderAccessQuery({ name: group.folderUid });
  const subfolder = useListFolderSearchV1Beta1Query(
    reservedTitle
      ? skipToken
      : {
          searchQuery: {
            apiVersion: 'search.grafana.app/v0alpha1',
            kind: 'SearchQuery',
            where: {
              and: [
                { filter: { field: 'folder', operator: 'In', values: [group.folderUid] } },
                { filter: { field: 'title', operator: 'In', values: [subfolderTitle] } },
              ],
            },
            // Titles are not unique; the first match is the target.
            limit: 1,
          },
        },
    { refetchOnMountOrArgChange: true }
  );
  const existingSubfolderUid = subfolder.currentData?.items[0]?.resource.name;
  const targetAccess = useGetFolderAccessQuery(existingSubfolderUid ? { name: existingSubfolderUid } : skipToken);

  const alertMembers = useSequenceMembers('alert', current.rules);
  const recordingMembers = useSequenceMembers('recording', current.rules);

  const checking =
    latest.isFetching ||
    folderAccess.isLoading ||
    // Fetching, not loading: a cached search from before an earlier conversion may miss the folder it created.
    subfolder.isFetching ||
    targetAccess.isLoading ||
    alertMembers.isLoading ||
    recordingMembers.isLoading;
  const checkError = latest.error ?? folderAccess.error ?? subfolder.error ?? targetAccess.error;

  const plan = useMemo((): ConversionPlan => {
    const hasPermission = canMoveRulesBetween(
      folderAccess.currentData?.accessControl,
      existingSubfolderUid ? targetAccess.currentData?.accessControl : 'new-folder'
    );
    const sequenceStatus = new Map<string, SequenceStatus>([
      ...[...alertMembers.unknown, ...recordingMembers.unknown].map((uid) => [uid, 'unknown'] as const),
      ...[...alertMembers.members, ...recordingMembers.members].map((uid) => [uid, 'in-sequence'] as const),
    ]);
    return {
      subfolderTitle,
      existingSubfolderUid,
      reservedTitle,
      ...splitRules(current.rules, { hasPermission, sequenceStatus }),
    };
  }, [
    current,
    folderAccess.currentData,
    targetAccess.currentData,
    existingSubfolderUid,
    subfolderTitle,
    reservedTitle,
    alertMembers,
    recordingMembers,
  ]);

  return { plan, checking, checkError };
}

/** A rule missing from the map is in no sequence; 'unknown' means the lookup failed. */
type SequenceStatus = 'in-sequence' | 'unknown';

interface RuleLookups {
  /** The user may move rules from the group's folder into the subfolder. */
  hasPermission: boolean;
  sequenceStatus: Map<string, SequenceStatus>;
}

function splitRules(rules: GrafanaPromRuleDTO[], lookups: RuleLookups): RuleSplit {
  const split: RuleSplit = { convertible: [], nonConvertible: [] };
  for (const rule of rules) {
    const moveCheck = checkRule(rule, lookups);
    if (moveCheck.canMove) {
      split.convertible.push(rule);
    } else {
      split.nonConvertible.push({ rule, reason: moveCheck.reason });
    }
  }
  return split;
}

function checkRule(rule: GrafanaPromRuleDTO, { hasPermission, sequenceStatus }: RuleLookups): MoveCheck {
  // Plugin first, matching the origin badge.
  if (getRulePluginOrigin({ labels: rule.labels })) {
    return { canMove: false, reason: 'plugin' };
  }
  // The scheduler evaluates a group holding imported rules in order, as Prometheus does.
  if (isImportedResource(rule.provenance)) {
    return { canMove: false, reason: 'imported' };
  }
  if (isProvisionedResource(rule.provenance)) {
    return { canMove: false, reason: 'provisioned' };
  }
  switch (sequenceStatus.get(rule.uid)) {
    case 'in-sequence':
      return { canMove: false, reason: 'sequence' };
    case 'unknown':
      return { canMove: false, reason: 'sequence-unknown' };
  }
  return hasPermission ? { canMove: true } : { canMove: false, reason: 'permission' };
}

type FolderAccess = Record<string, boolean> | undefined;

/**
 * The rules API checks a folder move as a delete from the group's folder and a create in the subfolder.
 */
function canMoveRulesBetween(source: FolderAccess, target: FolderAccess | 'new-folder'): boolean {
  const rules = getRulesPermissions('grafana');
  const canReadRulesInGroupFolder = Boolean(source?.[AccessControlAction.FoldersRead] && source?.[rules.read]);
  const canDeleteFromGroupFolder = Boolean(source?.[rules.delete]);
  // A new subfolder gets no creator permissions; it inherits the group's folder.
  const canCreateInSubfolder =
    target === 'new-folder'
      ? Boolean(source?.[AccessControlAction.FoldersCreate] && source?.[rules.create])
      : Boolean(target?.[rules.create]);
  return canReadRulesInGroupFolder && canDeleteFromGroupFolder && canCreateInSubfolder;
}

function useSequenceMembers(kind: RuleKind, rules: GrafanaPromRuleDTO[]) {
  const uids = useMemo(
    () =>
      rules.filter((rule) => (rule.type === PromRuleType.Recording) === (kind === 'recording')).map((rule) => rule.uid),
    [kind, rules]
  );
  const { currentData, isLoading, error } = rulesAPI.useListRuleSequenceSearchV0Alpha1Query(
    uids.length > 0 ? membershipSearchArg(kind, uids) : skipToken
  );
  const members = useMemo(() => {
    // One entry per UID, in order; none when the response is unreadable.
    const entries = toMembershipEntries(kind, uids, currentData);
    return uids.filter((_uid, index) => (entries[index]?.value.items.length ?? 0) > 0);
  }, [kind, uids, currentData]);
  return { members, unknown: error ? uids : [], isLoading };
}
