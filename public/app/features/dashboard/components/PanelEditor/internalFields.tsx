import { isEmpty } from 'lodash';
import { createContext, type ReactNode, useContext, useMemo } from 'react';

import {
  cacheFieldDisplayNames,
  type DataFrame,
  type DataTransformerConfig,
  DataTransformerID,
  type FieldMatcher,
  getFieldDisplayName,
} from '@grafana/data';
import { type VizPanel } from '@grafana/scenes';

const InternalFieldsContext = createContext<FieldMatcher | undefined>(undefined);

interface InternalFieldsProviderProps {
  panel: VizPanel;
  children: ReactNode;
}

export function InternalFieldsProvider({ panel, children }: InternalFieldsProviderProps) {
  panel.useState();

  return (
    <InternalFieldsContext.Provider value={panel.getPlugin()?.isInternalField}>
      {children}
    </InternalFieldsContext.Provider>
  );
}

export function omitInternalFields(frames: DataFrame[], isInternalField?: FieldMatcher): DataFrame[] {
  if (!isInternalField) {
    return frames;
  }

  cacheFieldDisplayNames(frames);

  return frames.map((frame) => ({
    ...frame,
    fields: frame.fields.filter((field) => !isInternalField(field, frame, frames)),
  }));
}

export function usesInternalField(frames: DataFrame[], options: unknown, isInternalField?: FieldMatcher): boolean {
  if (!isInternalField) {
    return false;
  }

  const usedNames = new Set(collectStrings(options));

  return frames.some((frame) =>
    frame.fields.some(
      (field) =>
        isInternalField(field, frame, frames) &&
        (usedNames.has(field.name) || usedNames.has(getFieldDisplayName(field, frame, frames)))
    )
  );
}

export function useTransformationEditorInput(input: DataFrame[], transformation: DataTransformerConfig): DataFrame[] {
  const isInternalField = useContext(InternalFieldsContext);
  const listedInput = useMemo(() => omitInternalFields(input, isInternalField), [input, isInternalField]);
  const needsInternalFields = useMemo(
    () =>
      savesListedFields(transformation) ||
      transformation.id === DataTransformerID.extractFields ||
      usesInternalField(input, getUsedNames(transformation), isInternalField),
    [input, transformation, isInternalField]
  );

  return needsInternalFields ? input : listedInput;
}

function savesListedFields({ id, options }: DataTransformerConfig): boolean {
  return id === DataTransformerID.filterFieldsByName || !isEmpty(options?.includeByName);
}

function getUsedNames({ options }: DataTransformerConfig): unknown {
  return [options, Object.keys({ ...options?.excludeByName, ...options?.renameByName, ...options?.fields })];
}

function collectStrings(value: unknown): string[] {
  if (typeof value === 'string') {
    return [value];
  }

  return value !== null && typeof value === 'object' ? Object.values(value).flatMap(collectStrings) : [];
}
