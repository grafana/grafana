import { FieldMatcherID } from './ids';

type OptionsCheck = (options: unknown) => boolean;

const anyOptions: OptionsCheck = () => true;
const isString: OptionsCheck = (options) => typeof options === 'string';

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

// The matchers read a null names list or pattern as absent.
function isOptionalStringArray(value: unknown): boolean {
  return value == null || (Array.isArray(value) && value.every((item) => typeof item === 'string'));
}

// Keyed by every FieldMatcherID, so a new matcher cannot be added without deciding its options shape.
const optionsChecks: Record<FieldMatcherID, OptionsCheck> = {
  [FieldMatcherID.numeric]: anyOptions,
  [FieldMatcherID.time]: anyOptions,
  [FieldMatcherID.first]: anyOptions,
  [FieldMatcherID.firstTimeField]: anyOptions,
  [FieldMatcherID.byType]: isString,
  // Takes a Set, which saved JSON cannot hold.
  [FieldMatcherID.byTypes]: (options) => options instanceof Set,
  [FieldMatcherID.byName]: isString,
  [FieldMatcherID.byNames]: (options) => isRecord(options) && isOptionalStringArray(options.names),
  [FieldMatcherID.byRegexp]: isString,
  [FieldMatcherID.byRegexpOrNames]: (options) =>
    options == null ||
    (isRecord(options) &&
      (options.pattern == null || typeof options.pattern === 'string') &&
      isOptionalStringArray(options.names)),
  // Clearing the refId picker saves no options; the matcher then compares against a missing refId.
  [FieldMatcherID.byFrameRefID]: (options) => options == null || isString(options),
  [FieldMatcherID.byValue]: (options) => isRecord(options) && typeof options.reducer === 'string',
};

/**
 * Whether saved matcher options have the shape the field matcher reads.
 * Ids that are not registered return true; callers handle unknown ids separately.
 *
 * @internal
 */
export function hasValidFieldMatcherOptions(id: string, options: unknown): boolean {
  if (!isFieldMatcherId(id)) {
    return true;
  }
  return optionsChecks[id](options);
}

function isFieldMatcherId(id: string): id is FieldMatcherID {
  return Object.hasOwn(optionsChecks, id);
}
