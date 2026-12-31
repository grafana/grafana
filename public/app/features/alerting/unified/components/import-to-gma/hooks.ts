import { isEmpty } from 'lodash';
import { useCallback, useEffect, useMemo, useState } from 'react';

import { type ComboboxOption } from '@grafana/ui';
import { getGrafanaSearcher } from 'app/features/search/service/searcher';
import { type DashboardQueryResult } from 'app/features/search/service/types';
import { type RulerCloudRulesConfigDTO, type RulerRulesConfigDTO } from 'app/types/unified-alerting-dto';

import { logError } from '../../Analytics';
import { alertRuleApi } from '../../api/alertRuleApi';
import { GRAFANA_RULER_CONFIG } from '../../api/featureDiscoveryApi';
import { useAsync } from '../../hooks/useAsync';
import { type Folder } from '../../types/rule-form';
import { stringifyErrorLike } from '../../utils/misc';
import { useGetNameSpacesByDatasourceName, useGetRulerRules } from '../rule-editor/useAlertRuleSuggestions';

import { filterRulerRulesConfig } from './rulesFilter';
import { parseYamlFileToRulerRulesConfigDTO } from './yamlToRulerConverter';

const NO_FOLDERS: DashboardQueryResult[] = [];
const NOTHING_CHECKED = { rulesThatMightBeOverwritten: {}, lookupFailed: false };

function useGetNestedFolders(folderUID: string, skip: boolean, attempt: number) {
  // The list remembers its folder, so a list found for the previous folder is never returned for the new one.
  const [found, setFound] = useState({ folderUID, folders: NO_FOLDERS, failed: false });

  useEffect(() => {
    let cancelled = false;

    (async () => {
      try {
        const searcher = getGrafanaSearcher();
        const nestedFoldersIn = skip
          ? []
          : (
              await searcher.search({
                kind: ['folder'],
                location: folderUID,
              })
            ).view.toArray();
        if (!cancelled) {
          setFound({ folderUID, folders: nestedFoldersIn, failed: false });
        }
      } catch (error) {
        logError(new Error(stringifyErrorLike(error)));
        if (!cancelled) {
          setFound({ folderUID, folders: NO_FOLDERS, failed: true });
        }
      }
    })();

    return () => {
      cancelled = true;
    };
  }, [folderUID, skip, attempt]);

  const isCurrent = found.folderUID === folderUID;
  return { nestedFolders: isCurrent ? found.folders : NO_FOLDERS, searchFailed: isCurrent && found.failed };
}

export function useGetRulesThatMightBeOverwritten(
  skip: boolean,
  targetFolder: Folder | undefined,
  rulesToBeImported: RulerRulesConfigDTO
) {
  const [attempt, setAttempt] = useState(0);
  const retryOverwriteCheck = useCallback(() => setAttempt((count) => count + 1), []);

  const { nestedFolders, searchFailed } = useGetNestedFolders(targetFolder?.uid || '', skip, attempt);
  const skipFiltering = skip || nestedFolders.length === 0;
  const { rulesThatMightBeOverwritten, lookupFailed } = useFilterRulesThatMightBeOverwritten(
    nestedFolders,
    rulesToBeImported,
    skipFiltering,
    attempt
  );

  return {
    rulesThatMightBeOverwritten,
    // Without a successful check, no warning does not mean nothing would be overwritten.
    overwriteCheckFailed: searchFailed || lookupFailed,
    retryOverwriteCheck,
  };
}

export function useGetRulesToBeImported(skip: boolean, selectedDatasourceName: string | undefined) {
  // we need to skip fetching and filtering if the modal is not open
  const dataSourceToFetch = !skip ? selectedDatasourceName : undefined;
  const { rulerRules: rulesToBeImported, isLoading: isloadingCloudRules } = useGetRulerRules(dataSourceToFetch);

  return { rulesToBeImported, isloadingCloudRules };
}

const EMPTY_RULER_CONFIG: RulerCloudRulesConfigDTO = {};

interface UseRulesToImportArgs {
  rulesSource: 'datasource' | 'yaml';
  rulesDatasourceName: string | null | undefined;
  rulesYamlFile: File | null;
  namespace: string | undefined;
  ruleGroup: string | undefined;
  targetFolder: Folder | undefined;
}

/** The rules the rules step will import, from the chosen source, and the ones in the target folder they might replace. */
export function useRulesToImport({
  rulesSource,
  rulesDatasourceName,
  rulesYamlFile,
  namespace,
  ruleGroup,
  targetFolder,
}: UseRulesToImportArgs) {
  const { rulerRules: rulesFromDatasource } = useGetRulerRules(
    rulesSource === 'datasource' ? (rulesDatasourceName ?? undefined) : undefined
  );

  const yamlFile = rulesSource === 'yaml' ? rulesYamlFile : null;
  const [{ execute: parseYaml }, parseState] = useAsync(async (file: File) => ({
    file,
    config: await parseYamlFileToRulerRulesConfigDTO(file, file.name),
  }));

  useEffect(() => {
    if (yamlFile) {
      // A failed parse lands in parseState.error.
      parseYaml(yamlFile).catch(() => {});
    }
  }, [yamlFile, parseYaml]);

  // The file travels with its rules because the state keeps the previous result while the next one loads.
  const isCurrentYaml = Boolean(yamlFile) && parseState.result?.file === yamlFile;
  const rulesFromYaml = isCurrentYaml ? parseState.result!.config : EMPTY_RULER_CONFIG;
  const rulesError = yamlFile && parseState.status === 'error' ? parseState.error : undefined;
  const isLoadingRules = Boolean(yamlFile) && !isCurrentYaml && !rulesError;

  const { rulesToBeImported, someRulesAreSkipped } = useMemo(() => {
    if (rulesSource === 'datasource') {
      const { filteredConfig, someRulesAreSkipped } = filterRulerRulesConfig(rulesFromDatasource, namespace, ruleGroup);
      return { rulesToBeImported: filteredConfig, someRulesAreSkipped };
    }
    return { rulesToBeImported: rulesFromYaml, someRulesAreSkipped: false };
  }, [rulesSource, rulesFromDatasource, rulesFromYaml, namespace, ruleGroup]);

  const skipOverrideCheck = !targetFolder || isEmpty(rulesToBeImported);
  const overwriteCheck = useGetRulesThatMightBeOverwritten(skipOverrideCheck, targetFolder, rulesToBeImported);

  return { rulesToBeImported, someRulesAreSkipped, isLoadingRules, rulesError, ...overwriteCheck };
}

/** The namespace and group filter options of the chosen data source. */
export function useNamespaceGroupOptions(
  rulesSource: 'datasource' | 'yaml',
  rulesDatasourceName: string | null | undefined,
  namespace: string | undefined
) {
  const { namespaceGroups, isLoading: isLoadingNamespaces } = useGetNameSpacesByDatasourceName(
    rulesSource === 'datasource' ? (rulesDatasourceName ?? undefined) : undefined
  );

  const namespaceOptions: Array<ComboboxOption<string>> = useMemo(
    () => Array.from(namespaceGroups.keys()).map((ns) => ({ label: ns, value: ns })),
    [namespaceGroups]
  );

  const groupOptions: Array<ComboboxOption<string>> = useMemo(
    () => (namespace && namespaceGroups.get(namespace)?.map((group) => ({ label: group, value: group }))) || [],
    [namespace, namespaceGroups]
  );

  return { namespaceOptions, groupOptions, isLoadingNamespaces };
}

function useFilterRulesThatMightBeOverwritten(
  targetNestedFolders: DashboardQueryResult[],
  rulesToBeImported: RulerRulesConfigDTO,
  skip: boolean,
  attempt: number
) {
  const [fetchRulesByFolderUID] = alertRuleApi.endpoints.rulerNamespace.useLazyQuery();
  const [{ rulesThatMightBeOverwritten, lookupFailed }, setChecked] = useState<{
    rulesThatMightBeOverwritten: RulerRulesConfigDTO;
    lookupFailed: boolean;
  }>(NOTHING_CHECKED);

  useEffect(() => {
    if (skip || isEmpty(targetNestedFolders) || isEmpty(rulesToBeImported)) {
      setChecked(NOTHING_CHECKED);
      return;
    }
    // filter targetNestedFolders to only include folders that are in the rulesToBeImported
    const targetNestedFoldersFiltered = targetNestedFolders.filter((folder) => {
      return Object.keys(rulesToBeImported).includes(folder.name);
    });
    let cancelled = false;
    const fetchRules = async () => {
      const results: RulerRulesConfigDTO = {};
      let failed = false;

      await Promise.all(
        targetNestedFoldersFiltered.map(async (folder) => {
          const { data: rules, error } = await fetchRulesByFolderUID({
            namespace: folder.uid,
            rulerConfig: GRAFANA_RULER_CONFIG,
          });
          failed ||= Boolean(error);

          if (rules) {
            const folderWithParentTitle = Object.keys(rules)[0];
            if (folderWithParentTitle) {
              results[folderWithParentTitle] = rules[folderWithParentTitle] || [];
            }
          }
        })
      );

      if (!cancelled) {
        setChecked({ rulesThatMightBeOverwritten: results, lookupFailed: failed });
      }
    };

    fetchRules();

    return () => {
      cancelled = true;
    };
  }, [targetNestedFolders, rulesToBeImported, skip, attempt, fetchRulesByFolderUID]);

  return { rulesThatMightBeOverwritten, lookupFailed };
}
