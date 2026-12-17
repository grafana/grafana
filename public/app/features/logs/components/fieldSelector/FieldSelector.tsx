import { css } from '@emotion/css';
import { startTransition, useCallback, useMemo, useState } from 'react';

import { type DataFrame, fuzzySearch, type GrafanaTheme2 } from '@grafana/data';
import { useStyles2 } from '@grafana/ui';
import { defaultOptions } from 'app/plugins/panel/logstable/panelcfg.gen';

import { type LogFieldValueFilters } from '../logFields/LogFieldValues';
import { LogFields } from '../logFields/LogFields';
import { newLogFieldsComponent } from '../logFields/constants';
import { reportInteractionOnce } from '../panel/analytics';

import { FieldList } from './FieldList';
import { FieldSearch } from './FieldSearch';

const FIELD_SELECTOR_DEFAULT_WIDTH = 220;
export const FIELD_SELECTOR_MIN_WIDTH = 20;
export const getDefaultFieldSelectorWidth = () => {
  return defaultOptions.fieldSelectorWidth ?? FIELD_SELECTOR_DEFAULT_WIDTH;
};

interface FieldStats {
  percentOfLinesWithLabel: number;
}

export interface FieldWithStats {
  name: string;
  stats: FieldStats;
}

export interface FieldSelectorProps {
  activeFields: string[];
  clear(): void;
  collapse(): void;
  dataFrames?: DataFrame[];
  fields: FieldWithStats[];
  filters?: LogFieldValueFilters;
  logLevelActive?: boolean;
  reorder(fields: string[]): void;
  storageKey?: string;
  suggestedFields: FieldWithStats[];
  toggle: (key: string) => void;
  toggleLevel?: () => void;
}

export const FieldSelector = ({
  activeFields,
  clear,
  collapse,
  dataFrames,
  fields,
  filters,
  logLevelActive,
  reorder,
  storageKey,
  suggestedFields,
  toggle,
  toggleLevel,
}: FieldSelectorProps) => {
  const [searchValue, setSearchValue] = useState<string>('');
  const styles = useStyles2(getStyles);

  const onSearchInputChange = useCallback((e?: React.FormEvent<HTMLInputElement>) => {
    if (e === undefined) {
      setSearchValue('');
      return;
    }
    startTransition(() => {
      setSearchValue(e.currentTarget.value);
    });
    reportInteractionOnce('logs_field_selector_text_search');
  }, []);

  const filteredFields = useMemo(() => {
    if (!searchValue) {
      return fields;
    }
    const idxs = fuzzySearch(
      fields.map((field) => field.name),
      searchValue
    );
    return fields.filter((_, index) => idxs.includes(index));
  }, [fields, searchValue]);

  const filteredSuggestedFields = useMemo(() => {
    if (!searchValue) {
      return suggestedFields;
    }
    const idxs = fuzzySearch(
      suggestedFields.map((field) => field.name),
      searchValue
    );
    return suggestedFields.filter((_, index) => idxs.includes(index));
  }, [searchValue, suggestedFields]);

  if (newLogFieldsComponent) {
    return (
      <LogFields
        activeFields={activeFields}
        collapse={collapse}
        dataFrames={dataFrames}
        fields={fields}
        filters={filters}
        logLevelActive={logLevelActive}
        onReorderFields={reorder}
        onResetFields={clear}
        storageKey={storageKey}
        onToggleField={toggle}
        suggestedFields={suggestedFields}
        toggleLevel={toggleLevel}
      />
    );
  }

  return (
    <section className={styles.sidebar}>
      <FieldSearch collapse={collapse} onChange={onSearchInputChange} value={searchValue} />
      <FieldList
        activeFields={activeFields}
        clear={clear}
        fields={filteredFields}
        logLevelActive={logLevelActive}
        reorder={reorder}
        suggestedFields={filteredSuggestedFields}
        toggle={toggle}
        toggleLevel={toggleLevel}
      />
    </section>
  );
};

function getStyles(theme: GrafanaTheme2) {
  return {
    sidebar: css({
      fontSize: theme.typography.pxToRem(11),
      paddingRight: theme.spacing(3),
      height: '100%',
      display: 'flex',
      flexDirection: 'column',
      position: 'relative',
    }),
  };
}
