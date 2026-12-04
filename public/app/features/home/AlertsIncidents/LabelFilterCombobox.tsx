import { useCallback, useMemo } from 'react';

import { type ComboboxOption } from '@grafana/ui';

import { FooterFilterCombobox } from '../FooterActions';
import { getYourTeamsOption } from '../teamScope/yourTeamsOption';

import { ALL_SCOPE, type FilterSelection, type ListScope, offersAll, resolveFilterScope } from './filterSelection';

/**
 * Loads the label options a filter offers, each valued with encodeFilterLabel and with `group`
 * set to render a header above the options sharing it.
 */
export type LoadFilterOptions = () => Promise<Array<ComboboxOption<string>>>;

const collator = new Intl.Collator();

const getAllOption = (label: string, value: string): ComboboxOption<string> => ({ label, value });

// Single sort site for both tabs, so neither data hook has to. Grouped options stay
// together under their header; ungrouped ones sort ahead of them.
function sortOptions(options: Array<ComboboxOption<string>>): Array<ComboboxOption<string>> {
  const sorted = [...options].sort(
    (a, b) => collator.compare(a.group ?? '', b.group ?? '') || collator.compare(a.label ?? '', b.label ?? '')
  );
  // A lone header is noise, e.g. for an org whose only incident label is `team`,
  // so headers only appear with several groups.
  const singleGroup = new Set(sorted.map((option) => option.group)).size <= 1;
  return singleGroup ? sorted.map(({ group, ...option }) => option) : sorted;
}

interface Props {
  /** Called each time the dropdown opens and as the user types. */
  loadOptions: LoadFilterOptions;
  /** '' is the default scope, ALL_SCOPE the org-wide pick, anything else an option value. */
  selected: FilterSelection;
  onChange: (selection: FilterSelection) => void;
  /**
   * What the list holds while no label is picked. It decides the default option, "Your teams" or
   * everything, and whether everything can be picked at all.
   */
  scope: ListScope;
  /** Label of the unfiltered option, e.g. "All alerts" or "All incidents". */
  allOptionLabel: string;
  ariaLabel: string;
}

/**
 * Dropdown to filter a homepage view by one label value. Presentational: the caller supplies
 * the options and owns the selection.
 */
export function LabelFilterCombobox({ loadOptions, selected, onChange, scope, allOptionLabel, ariaLabel }: Props) {
  const defaultsToYourTeams = scope !== 'everything';
  // Only a "your teams" default needs a distinct sentinel for org-wide; otherwise '' already means all.
  const allOption = useMemo(
    () => getAllOption(allOptionLabel, defaultsToYourTeams ? ALL_SCOPE : ''),
    [allOptionLabel, defaultsToYourTeams]
  );

  // Async Combobox needs the full option (not just the value) to show a label.
  // Must be memoized: a new object every render makes downshift think the
  // selection changed, which wipes the input while the user is typing.
  const valueOption = useMemo(() => {
    const filterScope = resolveFilterScope(selected, scope);
    switch (filterScope.kind) {
      case 'all':
        return allOption;
      case 'label':
        // Built from the selection alone, so a pick whose option is gone (e.g. archived) still shows.
        return { label: filterScope.label.value, value: selected };
      case 'default':
        // Without a "your teams" scope the default already means everything, so show that.
        return defaultsToYourTeams ? getYourTeamsOption() : allOption;
    }
  }, [selected, scope, defaultsToYourTeams, allOption]);

  const searchOptions = useCallback(
    async (inputValue: string): Promise<Array<ComboboxOption<string>>> => {
      const options = sortOptions(await loadOptions());
      const query = inputValue.toLowerCase();
      // Typing a field name (the group header) lists everything under it.
      const matching = options.filter(
        (option) => option.label?.toLowerCase().includes(query) || option.group?.toLowerCase().includes(query)
      );
      // The scope options only belong on the unfiltered default list.
      const scopeOptions = [
        ...(defaultsToYourTeams ? [getYourTeamsOption()] : []),
        ...(offersAll(scope) ? [allOption] : []),
      ];
      return inputValue ? matching : [...scopeOptions, ...matching];
    },
    [loadOptions, scope, defaultsToYourTeams, allOption]
  );

  return (
    <FooterFilterCombobox
      label={valueOption.label ?? valueOption.value}
      options={searchOptions}
      value={valueOption}
      onChange={(option) => {
        // Re-selecting the current value is a no-op so the parent doesn't re-render.
        if (option.value !== selected) {
          onChange(option.value);
        }
      }}
      aria-label={ariaLabel}
    />
  );
}
