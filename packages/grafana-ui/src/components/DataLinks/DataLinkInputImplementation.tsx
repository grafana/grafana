import { memo } from 'react';

import { CodeMirrorInlineInput } from '../CodeMirror/InlineInput/InlineInput';

import { type DataLinkInputProps } from './DataLinkInput';
import { dataLinkVariableCompletionOptions } from './codemirrorUtils';

export const DataLinkInputImplementation = memo(
  ({
    value,
    onChange,
    suggestions,
    placeholder = 'http://your-grafana.com/d/000000010/annotations',
    ['aria-labelledby']: ariaLabelledby,
    id = 'data-link-input',
    interpolationMode = 'url',
    monospace = true,
  }: DataLinkInputProps) => {
    return (
      <CodeMirrorInlineInput
        id={id}
        value={value}
        // CodeMirrorInlineInput only ever calls onChange(value); the optional
        // callback in DataLinkInput's onChange is never invoked, so passing it
        // straight through is safe.
        onChange={onChange}
        placeholder={placeholder}
        monospace={monospace}
        aria-labelledby={ariaLabelledby}
        variableSuggestions={suggestions}
        variableCompletionOptions={dataLinkVariableCompletionOptions[interpolationMode]}
      />
    );
  }
);

DataLinkInputImplementation.displayName = 'DataLinkInputImplementation';
