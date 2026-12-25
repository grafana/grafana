import { useMemo } from 'react';

import { t } from '@grafana/i18n';
import { type GetRepositoryRefsApiResponse, type RepositoryView } from 'app/api/clients/provisioning/v0alpha1';

import { isKnownRef } from '../utils/workflow';

interface UseBranchDropdownOptionsParams {
  repository?: RepositoryView;
  prBranch?: string;
  lastBranch?: string;
  selectedBranch?: string;
  branchData?: GetRepositoryRefsApiResponse;
  canPushToConfiguredBranch?: boolean;
  canPushToNonConfiguredBranch?: boolean;
  /** The branch name rendered from the repository's template; '' or undefined when none applies. */
  templateBranch?: string;
  /** The template is enforced: only the configured branch, `templateBranch` and `prBranch` are offered. */
  lockBranch?: boolean;
}

interface BranchOption {
  label: string;
  value: string;
  description?: string;
  infoOption?: boolean; // this controls whether an option is just for info display (disabled)
}

function getBranchDescriptions() {
  return {
    configured: t(
      'provisioned-resource-form.save-or-delete-resource-shared-fields.suffix-configured-branch',
      'Synchronized branch'
    ),
    pr: t('provisioned-resource-form.save-or-delete-resource-shared-fields.suffix-pr-branch', 'Pull request branch'),
    lastUsed: t('provisioned-resource-form.save-or-delete-resource-shared-fields.suffix-last-used', 'Last branch'),
    newBranch: t('provisioned-resource-form.save-or-delete-resource-shared-fields.suffix-new-branch', 'New branch'),
    template: t(
      'provisioned-resource-form.save-or-delete-resource-shared-fields.suffix-template-branch',
      'Named by the branch template'
    ),
    disabledConfigured: t(
      'provisioned-resource-form.save-or-delete-resource-shared-fields.info-branch-disabled',
      'Push to configured branch is disabled'
    ),
    readOnlyLabel: t(
      'provisioned-resource-form.save-or-delete-resource-shared-fields.suffix-read-only-branch',
      ' (read-only)'
    ),
  };
}

/**
 * Hook to generate branch dropdown options with proper ordering and deduplication.
 * Order: Configured branch → Template branch → PR branch → Last used branch → Selected custom branch →
 * Other branches. A branch-first repository lists the template branch before the configured branch.
 * An enforced template offers only the configured branch, the template branch and the PR branch.
 */
export const useBranchDropdownOptions = ({
  repository,
  prBranch,
  lastBranch,
  selectedBranch,
  branchData,
  canPushToConfiguredBranch,
  canPushToNonConfiguredBranch,
  templateBranch,
  lockBranch,
}: UseBranchDropdownOptionsParams): BranchOption[] => {
  const descriptions = useMemo(() => getBranchDescriptions(), []);

  const options: BranchOption[] = [];
  const addedBranches = new Set<string>();

  const configuredBranch = repository?.branch;

  const addTemplateBranch = () => {
    if (templateBranch && canPushToNonConfiguredBranch && !addedBranches.has(templateBranch)) {
      options.push({ label: templateBranch, value: templateBranch, description: descriptions.template });
      addedBranches.add(templateBranch);
    }
  };

  // The repository lists its preferred workflow first, and the dropdown follows it.
  const branchFirst = repository?.workflows?.[0] === 'branch';
  if (branchFirst) {
    addTemplateBranch();
  }

  if (configuredBranch && !addedBranches.has(configuredBranch)) {
    options.push({
      label: `${configuredBranch}${canPushToConfiguredBranch ? '' : descriptions.readOnlyLabel}`,
      value: configuredBranch,
      description: canPushToConfiguredBranch ? descriptions.configured : descriptions.disabledConfigured,
      infoOption: !canPushToConfiguredBranch,
    });
    addedBranches.add(configuredBranch);
  }

  addTemplateBranch();

  if (!canPushToNonConfiguredBranch) {
    // only show the configured branch when non‑configured branches aren’t allowed.
    return options;
  }

  if (prBranch && !addedBranches.has(prBranch)) {
    options.push({
      label: prBranch,
      value: prBranch,
      description: descriptions.pr,
    });
    addedBranches.add(prBranch);
  }

  if (lockBranch) {
    // An enforced template names every new branch, and an existing branch is only offered when it is
    // the pull request's.
    return options;
  }

  if (lastBranch && !addedBranches.has(lastBranch)) {
    options.push({
      label: lastBranch,
      value: lastBranch,
      description: descriptions.lastUsed,
    });
    addedBranches.add(lastBranch);
  }

  const selectedExistsInRepository = isKnownRef(branchData, selectedBranch);
  if (selectedBranch && !selectedExistsInRepository && !addedBranches.has(selectedBranch)) {
    options.push({
      label: selectedBranch,
      value: selectedBranch,
      // Until the refs load, it is unknown whether the branch exists.
      description: branchData ? descriptions.newBranch : undefined,
    });
    addedBranches.add(selectedBranch);
  }

  if (branchData?.items) {
    for (const ref of branchData.items) {
      if (!addedBranches.has(ref.name)) {
        options.push({ label: ref.name, value: ref.name });
        addedBranches.add(ref.name);
      }
    }
  }

  return options;
};
