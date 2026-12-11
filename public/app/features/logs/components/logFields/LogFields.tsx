import { css } from '@emotion/css';
import { useMemo, useState } from 'react';

import { Stack, useStyles2 } from '@grafana/ui';

import { type FieldWithStats } from '../fieldSelector/FieldSelector';

import { DisplayedFields } from './DisplayedFields';
import { LogFieldGroups } from './LogFieldGroups';
import { LogFieldsHeader, type LogFieldsView } from './LogFieldsHeader';
import { groupLogFields } from './groupLogFields';

interface LogFieldsProps {
  activeFields: string[];
  collapse(): void;
  fields: FieldWithStats[];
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
  fields,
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
  // Same condition as the level checkbox in the current field selector
  const hasLevel = logLevelActive !== undefined && toggleLevel !== undefined;
  const groups = useMemo(() => groupLogFields(fields, suggestedFields, hasLevel), [fields, hasLevel, suggestedFields]);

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
          <LogFieldGroups
            activeFields={activeFields}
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
