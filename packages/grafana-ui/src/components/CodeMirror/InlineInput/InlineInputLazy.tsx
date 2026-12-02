import { lazy, Suspense, useCallback } from 'react';

import { Input } from '../../Input/Input';

import { type CodeMirrorInlineInputProps } from './InlineInput';

const LazyInlineInput = lazy(() =>
  import('./InlineInput').then((module) => ({ default: module.CodeMirrorInlineInput }))
);

/** A single-line text input with optional Grafana variable suggestions. */
export function CodeMirrorInlineInput({ onChange, ...props }: CodeMirrorInlineInputProps) {
  const handleChange = useCallback((value: string) => onChange(value), [onChange]);

  return (
    <Suspense
      fallback={<Input value={props.value} placeholder={props.placeholder} readOnly tabIndex={-1} aria-hidden />}
    >
      <LazyInlineInput {...props} onChange={handleChange} />
    </Suspense>
  );
}
