import { CompletionContext, type CompletionResult } from '@codemirror/autocomplete';
import { EditorState } from '@codemirror/state';
import { EditorView } from '@codemirror/view';

import { DataLinkBuiltInVars, VariableOrigin, type VariableSuggestion } from '@grafana/data';

import { createVariableCompletionSource } from '../CodeMirror/variableCompletion';

import { dataLinkVariableCompletionOptions, type DataLinkInterpolationMode } from './codemirrorUtils';

const mockSuggestions: VariableSuggestion[] = [
  {
    value: DataLinkBuiltInVars.seriesName,
    label: '__series.name',
    documentation: 'Series name',
    origin: VariableOrigin.Series,
  },
  {
    value: DataLinkBuiltInVars.fieldName,
    label: '__field.name',
    documentation: 'Field name',
    origin: VariableOrigin.Field,
  },
  {
    value: 'myVar',
    label: 'myVar',
    documentation: 'Custom variable',
    origin: VariableOrigin.Template,
  },
  {
    value: DataLinkBuiltInVars.includeVars,
    label: '__all_variables',
    documentation: 'Include all variables',
    origin: VariableOrigin.Template,
  },
];

describe('codemirrorUtils', () => {
  let container: HTMLDivElement;

  beforeEach(() => {
    container = document.createElement('div');
    document.body.appendChild(container);
  });

  afterEach(() => {
    document.body.removeChild(container);
  });

  function createEditor(text: string) {
    const state = EditorState.create({ doc: text });
    return new EditorView({ state, parent: container });
  }

  function createMockContext(text: string, pos: number): CompletionContext {
    return new CompletionContext(EditorState.create({ doc: text }), pos, false);
  }

  // Triggering, filtering and option metadata are `createVariableCompletionSource`'s
  // behaviour and are covered by its own tests. What is data-link-specific, and
  // tested here, is which separator and which encoding each mode wires up.
  describe('dataLinkVariableCompletionOptions', () => {
    function createSource(mode: DataLinkInterpolationMode = 'url') {
      return createVariableCompletionSource(mockSuggestions, dataLinkVariableCompletionOptions[mode]);
    }

    function applyOption(doc: string, pos: number, result: CompletionResult, label: string): string {
      const view = createEditor(doc);
      const option = result.options.find((o) => o.label === label);
      if (!option || typeof option.apply !== 'function') {
        throw new Error(`no applicable option labelled ${label}`);
      }

      option.apply(view, option, result.from, result.to ?? pos);
      return view.state.doc.toString();
    }

    function complete(doc: string, mode?: DataLinkInterpolationMode) {
      const result = createSource(mode)(createMockContext(doc, doc.length));
      if (!result) {
        throw new Error(`no completion offered for ${doc}`);
      }
      return result;
    }

    function completeAndApply(doc: string, label: string, mode?: DataLinkInterpolationMode): string {
      return applyOption(doc, doc.length, complete(doc, mode), label);
    }

    describe("mode: 'url'", () => {
      it('encodes a template variable for a query string', () => {
        expect(completeAndApply('url?p=$myV', 'myVar')).toBe('url?p=${myVar:queryparam}');
      });

      it('leaves built-in variables unencoded', () => {
        expect(completeAndApply('url?p=$ser', '__series.name')).toBe('url?p=${__series.name}');
        expect(completeAndApply('url?p=$all', '__all_variables')).toBe('url?p=${__all_variables}');
      });

      it('opens after the query-param separator and preserves it', () => {
        expect(completeAndApply('url?param=', 'myVar')).toBe('url?param=${myVar:queryparam}');
      });

      it('preserves the separator once a filter prefix has been typed', () => {
        // Regression: `=fo` once had `from` at the `=`, swallowing it on apply.
        expect(completeAndApply('url?param=myV', 'myVar')).toBe('url?param=${myVar:queryparam}');
      });

      it('replaces a reference the cursor sits inside rather than doubling its brace', () => {
        const doc = 'url?p=${myVar:queryparam}';
        const pos = 'url?p=${myV'.length;
        const result = createSource()(createMockContext(doc, pos));

        expect(applyOption(doc, pos, result!, 'myVar')).toBe('url?p=${myVar:queryparam}');
      });
    });

    describe("mode: 'text'", () => {
      it('does not treat = as a separator', () => {
        expect(createSource('text')(createMockContext('param=', 6))).toBeNull();
      });

      it('inserts a plain ${var} with no query encoding', () => {
        expect(completeAndApply('$myV', 'myVar', 'text')).toBe('${myVar}');
        expect(completeAndApply('$ser', '__series.name', 'text')).toBe('${__series.name}');
      });

      it('replaces a reference the cursor sits inside rather than doubling its brace', () => {
        const doc = 'title ${myVar} tail';
        const pos = 'title ${myV'.length;
        const result = createSource('text')(createMockContext(doc, pos));

        expect(applyOption(doc, pos, result!, 'myVar')).toBe('title ${myVar} tail');
      });
    });
  });
});
