import { DataLinkBuiltInVars, VariableOrigin } from '@grafana/data';

import { type VariableCompletionOptions } from '../CodeMirror/types';

export type DataLinkInterpolationMode = 'url' | 'text';

export const dataLinkVariableCompletionOptions: Record<DataLinkInterpolationMode, VariableCompletionOptions> = {
  url: {
    separators: ['='],
    getInsertText(suggestion) {
      if (suggestion.origin === VariableOrigin.Template && suggestion.value !== DataLinkBuiltInVars.includeVars) {
        return `\${${suggestion.value}:queryparam}`;
      }
      return `\${${suggestion.value}}`;
    },
  },
  text: {},
};
