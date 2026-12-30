import { Suspense, useCallback } from 'react';

import { DataTransformerID, type DataTransformerConfig, type DataFrame } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { t } from '@grafana/i18n';
import { ErrorBoundaryAlert, LoadingPlaceholder } from '@grafana/ui';
import { useTransformationEditorInput } from 'app/features/dashboard/components/PanelEditor/internalFields';

import { NoOptionsIndicator } from './NoOptionsIndicator';
import { type Transformation } from './types';

interface TransformationEditorProps {
  transformation: Transformation;
  inputData: DataFrame[];
  onUpdate: (oldConfig: DataTransformerConfig, newConfig: DataTransformerConfig) => void;
}

export function TransformationEditor({ transformation, inputData, onUpdate }: TransformationEditorProps) {
  const { registryItem, transformConfig } = transformation;
  const editorInput = useTransformationEditorInput(inputData, transformConfig);

  const handleChange = useCallback(
    (opts: Record<string, unknown>) => {
      const updatedConfig = { ...transformConfig, options: opts };
      onUpdate(transformConfig, updatedConfig);
    },
    [transformConfig, onUpdate]
  );

  const showNoOptions =
    transformConfig.id === DataTransformerID.seriesToRows ||
    (transformConfig.id === DataTransformerID.merge && inputData.length > 1);

  const Editor = registryItem!.editor!;

  return (
    <div data-testid={selectors.components.TransformTab.transformationEditor(registryItem?.name || '')}>
      {/*
        Adding boundary here prevents editor from taking down surrounding pane.
        Keying on config still allows interaction with filters or header actions while editor is errored.
      */}
      <ErrorBoundaryAlert boundaryName="transformation-editor" dependencies={[transformConfig]}>
        <Suspense
          fallback={<LoadingPlaceholder text={t('transformers.transformation-editor.loading', 'Loading editor...')} />}
        >
          <Editor
            input={editorInput}
            onChange={handleChange}
            options={{ ...registryItem!.defaultOptions, ...transformConfig.options }}
          />
        </Suspense>
      </ErrorBoundaryAlert>
      {showNoOptions && <NoOptionsIndicator name={registryItem?.name ?? ''} />}
    </div>
  );
}
