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
  const groups = useMemo(() => {
    const allGroups = groupLogFields(fields, suggestedFields, hasLevel);
    if (view === 'all') {
      return allGroups;
    }
    return allGroups
      .map((group) => ({
        ...group,
        fields: group.fields.filter((field) =>
          field.type === 'level' ? logLevelActive : activeFields.includes(field.name)
        ),
      }))
      .filter((group) => group.fields.length > 0);
  }, [activeFields, fields, hasLevel, logLevelActive, suggestedFields, view]);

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
            <Text color="secondary">{t('logs.log-fields.no-displayed-fields', 'No fields are displayed')}</Text>
          )}
          <LogFieldGroups
            activeFields={activeFields}
            dataFrames={dataFrames}
            filters={filters}
            groups={groups}
            levelActive={Boolean(logLevelActive)}
            onToggleField={onToggleField}
            onToggleLevel={toggleLevel}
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
