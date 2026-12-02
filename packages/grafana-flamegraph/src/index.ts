export { default as FlameGraph, type Props } from './FlameGraphContainer';
export { checkFields, getMessageCheckFieldsResult } from './FlameGraph/dataTransform';
export { data } from './FlameGraph/testData/dataNestedSet';

// Experimental ground-up redesign. See flamegraph-v2.md. Exposed under a namespace so it can coexist with the v1
// FlameGraph export during the experiment.
export * as v2 from './v2';
