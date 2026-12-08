import { useState } from 'react';

import { LogFieldsHeader, type LogFieldsView } from './LogFieldsHeader';

interface LogFieldsProps {
  activeFields: string[];
  allFieldsCount: number;
  collapse(): void;
}

export const LogFields = ({ activeFields, allFieldsCount, collapse }: LogFieldsProps) => {
  const [searchValue, setSearchValue] = useState('');
  const [view, setView] = useState<LogFieldsView>('all');

  return (
    <LogFieldsHeader
      allCount={allFieldsCount}
      displayedCount={activeFields.length}
      onCollapse={collapse}
      onSearchChange={setSearchValue}
      onViewChange={setView}
      searchValue={searchValue}
      view={view}
    />
  );
};
