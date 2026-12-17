import { css } from '@emotion/css';
import { useMemo, useState } from 'react';

import { type DataFrame } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Stack, Text, useStyles2 } from '@grafana/ui';

import { type FieldWithStats } from '../fieldSelector/FieldSelector';

import { DisplayedFields } from './DisplayedFields';
import { LogFieldGroups } from './LogFieldGroups';
import { type LogFieldValueFilters } from './LogFieldValues';
import { LogFieldsHeader, type LogFieldsView } from './LogFieldsHeader';
import { getFieldValueStats } from './getFieldValueStats';
import { groupLogFields } from './groupLogFields';

interface LogFieldsProps {
  activeFields: string[];
  collapse(): void;
  dataFrames?: DataFrame[];
  fields: FieldWithStats[];
  filters?: LogFieldValueFilters;
  logLevelActive?: boolean;
  onReorderFields(fields: string[]): void;
  onResetFields(): void;
  onToggleField(field: string): void;
  storageKey?: string;
  suggestedFields: FieldWithStats[];
  toggleLevel?: () => void;
}

export const LogFields = ({
  activeFields,
  collapse,
  dataFrames,
  fields,
  filters,
  logLevelActive,
  onReorderFields,
  onResetFields,
  onToggleField,
  storageKey,
  suggestedFields,
  toggleLevel,
}: LogFieldsProps) => {
  const styles = useStyles2(getStyles);
  const [searchValue, setSearchValue] = useState('');
  const [view, setView] = useState<LogFieldsView>('all');
  // The Displayed view is disabled without displayed fields, so leave it when the last one is removed
  if (view === 'displayed' && activeFields.length === 0) {
    setView('all');
  }
  // Same condition as the level checkbox in the current field selector
  const hasLevel = logLevelActive !== undefined && toggleLevel !== undefined;
  const query = searchValue.trim().toLowerCase();
  // Lowercased values per field, built when a search starts and reused while it is typed
  const hasQuery = query !== '';
  const valuesIndex = useMemo(() => {
    if (!hasQuery || !dataFrames) {
      return undefined;
    }
    const index = new Map<string, string[]>();
    [...fields, ...suggestedFields].forEach(({ name }) => {
      index.set(
        name,
        getFieldValueStats(dataFrames, name).map(({ value }) => value.toLowerCase())
      );
    });
    return index;
  }, [dataFrames, fields, hasQuery, suggestedFields]);
  const groups = useMemo(() => {
    const hasMatchingValue = (name: string) => valuesIndex?.get(name)?.some((value) => value.includes(query)) ?? false;
    return groupLogFields(fields, suggestedFields, hasLevel)
      .map((group) => ({
        ...group,
        fields: group.fields.filter((field) => {
          if (view === 'displayed' && !(field.type === 'level' ? logLevelActive : activeFields.includes(field.name))) {
            return false;
          }
          return (
            !query ||
            field.label.toLowerCase().includes(query) ||
            (field.type === 'field' && hasMatchingValue(field.name))
          );
        }),
      }))
      .filter((group) => group.fields.length > 0);
  }, [activeFields, fields, hasLevel, logLevelActive, query, suggestedFields, valuesIndex, view]);

  return (
    <Stack direction="column" gap={1} height="100%">
      <LogFieldsHeader
        allCount={fields.length}
        displayedCount={activeFields.length}
        onCollapse={collapse}
        onSearchChange={setSearchValue}
        onViewChange={setView}
        searchValue={searchValue}
        view={view}
      />
      <div className={styles.scroll}>
        <Stack direction="column" gap={1}>
          {activeFields.length > 0 && (
            <DisplayedFields
              fields={activeFields}
              onRemove={onToggleField}
              onReorder={onReorderFields}
              onReset={onResetFields}
            />
          )}
          {groups.length === 0 && (
            <Text color="secondary">
              {query
                ? t('logs.log-fields.no-matching-fields', 'No fields match your search')
                : t('logs.log-fields.no-displayed-fields', 'No fields are displayed')}
            </Text>
          )}
          <LogFieldGroups
            activeFields={activeFields}
            dataFrames={dataFrames}
            filters={filters}
            groups={groups}
            levelActive={Boolean(logLevelActive)}
            onToggleField={onToggleField}
            onToggleLevel={toggleLevel}
            query={query}
            storageKey={storageKey}
          />
        </Stack>
      </div>
    </Stack>
  );
};

function getStyles() {
  return {
    // minHeight lets the flex item shrink below its content, so the overflow scrolls
    scroll: css({
      flex: 1,
      minHeight: 0,
      overflowY: 'auto',
      scrollbarWidth: 'thin',
    }),
  };
}
