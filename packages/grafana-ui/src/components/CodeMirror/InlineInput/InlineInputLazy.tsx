import { lazy, Suspense } from 'react';

import { Input } from '../../Input/Input';

import { type CodeMirrorInlineInputProps } from './InlineInput';

const LazyInlineInput = lazy(() =>
  import('./InlineInput').then((module) => ({ default: module.CodeMirrorInlineInput }))
);

/** A single-line text input with optional Grafana variable suggestions. */
export function CodeMirrorInlineInput(props: CodeMirrorInlineInputProps) {
  return (
    <Suspense
      fallback={<Input value={props.value} placeholder={props.placeholder} readOnly tabIndex={-1} aria-hidden />}
    >
      <LazyInlineInput {...props} />
    </Suspense>
  );
}
