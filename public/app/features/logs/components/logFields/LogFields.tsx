import { useState } from 'react';

import { Stack } from '@grafana/ui';

import { DisplayedFields } from './DisplayedFields';
import { LogFieldsHeader, type LogFieldsView } from './LogFieldsHeader';

interface LogFieldsProps {
  activeFields: string[];
  allFieldsCount: number;
  collapse(): void;
  onRemoveField(field: string): void;
  onResetFields(): void;
}

export const LogFields = ({ activeFields, allFieldsCount, collapse, onRemoveField, onResetFields }: LogFieldsProps) => {
  const [searchValue, setSearchValue] = useState('');
  const [view, setView] = useState<LogFieldsView>('all');

  return (
    <Stack direction="column" gap={1}>
      <LogFieldsHeader
        allCount={allFieldsCount}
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
    </Stack>
  );
};
