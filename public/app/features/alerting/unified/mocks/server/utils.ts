import { type DefaultBodyType, HttpResponse, type HttpResponseResolver, type PathParams } from 'msw';

import { base64UrlEncode } from '@grafana/alerting';
import { type PromRuleGroupDTO, type PromRulesResponse } from 'app/types/unified-alerting-dto';

/** Helper method to help generate a kubernetes-style response with a list of items */
export const getK8sResponse = <T>(kind: string, items: T[]) => {
  return {
    kind,
    apiVersion: 'notifications.alerting.grafana.app/v1beta1',
    metadata: {},
    items,
  };
};

/** Expected base URL for our k8s APIs */
export const ALERTING_API_SERVER_BASE_URL = '/apis/notifications.alerting.grafana.app/v1beta1';

export function paginatedHandlerFor(
  groups: PromRuleGroupDTO[],
  { groupsPerPage }: { groupsPerPage?: number } = {}
): HttpResponseResolver<PathParams, DefaultBodyType, PromRulesResponse> {
  return ({ request }) => {
    const { searchParams } = new URL(request.url);
    const groupLimitParam = searchParams.get('group_limit');
    const groupNextToken = searchParams.get('group_next_token');

    const orderedGroupsWithCursor = groups
      .filter((group) => matchesServerFilters(group, searchParams))
      .map((group) => ({
        ...group,
        id: base64UrlEncode(`${group.file}-${group.name}`),
      }));

    const groupLimit = groupsPerPage ?? (groupLimitParam ? parseInt(groupLimitParam, 10) : undefined);

    const startIndex = groupNextToken ? orderedGroupsWithCursor.findIndex((group) => group.id === groupNextToken) : 0;
    const endIndex = groupLimit ? startIndex + groupLimit : orderedGroupsWithCursor.length;

    const groupsResult = orderedGroupsWithCursor.slice(startIndex, endIndex);
    const nextToken =
      groupLimit && orderedGroupsWithCursor.length > endIndex ? orderedGroupsWithCursor.at(endIndex)?.id : undefined;

    return HttpResponse.json<PromRulesResponse>({
      status: 'success',
      data: { groups: groupsResult, groupNextToken: nextToken },
    });
  };
}

function matchesServerFilters(group: PromRuleGroupDTO, searchParams: URLSearchParams) {
  const folderUid = searchParams.get('folder_uid');
  const ruleGroup = searchParams.get('rule_group');
  const groupSearch = searchParams.get('search.rule_group') ?? '';
  return (
    (!folderUid || ('folderUid' in group && group.folderUid === folderUid)) &&
    (!ruleGroup || group.name === ruleGroup) &&
    matchesServerTextSearch(group.file, searchParams.get('search.folder') ?? '') &&
    // Rules outside any group get a placeholder group each, which a group-name search never matches.
    (!groupSearch || (!group.name.startsWith('no_group_for_rule_') && matchesServerTextSearch(group.name, groupSearch)))
  );
}

/** Mirrors the backend's TextMatcher. */
function matchesServerTextSearch(text: string, search: string) {
  let from = 0;
  for (const word of search.toLowerCase().split(/\s+/).filter(Boolean)) {
    const index = text.toLowerCase().indexOf(word, from);
    if (index === -1) {
      return false;
    }
    from = index + word.length;
  }
  return true;
}
