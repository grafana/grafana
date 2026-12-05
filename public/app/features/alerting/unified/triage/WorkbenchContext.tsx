import React, { createContext, useContext } from 'react';

import { type SceneQueryRunner } from '@grafana/scenes';

import { type Domain } from './types';

interface WorkbenchContextValue {
  leftColumnWidth: number;
  rightColumnWidth: number;
  domain: Domain;
  queryRunner: SceneQueryRunner;
}

const WorkbenchContext = createContext<WorkbenchContextValue | undefined>(undefined);

export function useWorkbenchContext(): WorkbenchContextValue {
  const context = useContext(WorkbenchContext);
  if (!context) {
    throw new Error('useWorkbenchContext must be used within a WorkbenchProvider');
  }
  return context;
}

interface WorkbenchProviderProps {
  leftColumnWidth: number;
  rightColumnWidth: number;
  domain: Domain;
  queryRunner: SceneQueryRunner;
  children: React.ReactNode;
}

export function WorkbenchProvider({
  leftColumnWidth,
  rightColumnWidth,
  domain,
  queryRunner,
  children,
}: WorkbenchProviderProps) {
  return (
    <WorkbenchContext.Provider value={{ leftColumnWidth, rightColumnWidth, domain, queryRunner }}>
      {children}
    </WorkbenchContext.Provider>
  );
}
