import { useMemo, useState } from 'react';

import { Stack } from '@grafana/ui';

import { type FieldWithStats } from '../fieldSelector/FieldSelector';

import { DisplayedFields } from './DisplayedFields';
import { LogFieldGroups } from './LogFieldGroups';
import { LogFieldsHeader, type LogFieldsView } from './LogFieldsHeader';
import { groupLogFields } from './groupLogFields';

interface LogFieldsProps {
  activeFields: string[];
  collapse(): void;
  fields: FieldWithStats[];
  onRemoveField(field: string): void;
  onResetFields(): void;
}

export const LogFields = ({ activeFields, collapse, fields, onRemoveField, onResetFields }: LogFieldsProps) => {
  const [searchValue, setSearchValue] = useState('');
  const [view, setView] = useState<LogFieldsView>('all');
  const groups = useMemo(() => groupLogFields(fields), [fields]);

  return (
    <Stack direction="column" gap={1}>
      <LogFieldsHeader
        allCount={fields.length}
        displayedCount={activeFields.length}
        onCollapse={collapse}
        onSearchChange={setSearchValue}
        onViewChange={setView}
        searchValue={searchValue}
        view={view}
      />
      {activeFields.length > 0 && (
        <DisplayedFields fields={activeFields} onRemove={onRemoveField} onReset={onResetFields} />
      )}
      <LogFieldGroups groups={groups} />
    </Stack>
  );
};
