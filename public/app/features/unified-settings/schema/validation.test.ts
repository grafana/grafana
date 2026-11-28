import { parseSettingsSchema, type SettingsModel } from './model';
import { fixtures } from './testUtils';
import { mapServerErrors, validateSettings, type SecureState } from './validation';

const reference = parseSettingsSchema(fixtures.reference());
const nested = parseSettingsSchema(fixtures.llmNested());

function model(properties: Record<string, unknown>, required: string[] = []): SettingsModel {
  return parseSettingsSchema({ pluginId: 'p', name: 'P', placement: {}, schema: { spec: { required, properties } } });
}

describe('validateSettings', () => {
  it('requires required fields, including after clearing them', () => {
    expect(validateSettings(reference, {}, {})).toEqual({ url: 'This field is required' });
    expect(validateSettings(reference, { url: '' }, {})).toEqual({ url: 'This field is required' });
  });

  it('accepts a complete valid form', () => {
    expect(validateSettings(reference, { url: 'https://svc.example.com', timeout: '30s', maxRetries: 2 }, {})).toEqual(
      {}
    );
  });

  it.each([
    ['url', 'not a url', 'Enter a valid URL'],
    ['url', 'http://', 'Enter a valid URL'],
    ['timeout', '30 seconds', 'Enter a duration'],
    ['timeout', 30, 'Enter text'],
    ['maxRetries', 11, 'at most 10'],
    ['maxRetries', -1, 'at least 0'],
    ['maxRetries', 1.5, 'whole number'],
    ['maxRetries', 'two', 'Enter a number'],
    ['region', 'moon', 'available options'],
    ['notes', 'x'.repeat(501), 'at most 500'],
  ])('%s = %p fails with %s', (key, value, message) => {
    const errors = validateSettings(reference, { url: 'https://a.b', [key]: value }, {});
    expect(errors[key]).toContain(message);
  });

  it('applies minLength only to visible fields', () => {
    // username is visible only for basic auth
    const hidden = validateSettings(reference, { url: 'https://a.b', authMode: 'none', username: '' }, {});
    expect(hidden).toEqual({});
    const shown = validateSettings(reference, { url: 'https://a.b', authMode: 'basic', username: 'x'.repeat(65) }, {});
    expect(shown.username).toContain('at most 64');
  });

  it('skips hidden required fields', () => {
    const m = model(
      {
        mode: { type: 'string' },
        token: {
          type: 'string',
          'x-grafana-when': { visible: { properties: { mode: { const: 'x' } }, required: ['mode'] } },
        },
      },
      ['token']
    );
    expect(validateSettings(m, { mode: 'y' }, {})).toEqual({});
    expect(validateSettings(m, { mode: 'x' }, {})).toEqual({ token: 'This field is required' });
  });

  it('validates pattern, email and string length', () => {
    const m = model({
      code: { type: 'string', pattern: '^[A-Z]{3}$' },
      mail: { type: 'string', format: 'email' },
      name: { type: 'string', minLength: 3 },
    });
    expect(validateSettings(m, { code: 'abc', mail: 'nope', name: 'ab' }, {})).toEqual({
      code: 'Does not match the expected format',
      mail: 'Enter a valid email address',
      name: 'Use at least 3 characters',
    });
    expect(validateSettings(m, { code: 'ABC', mail: 'a@b.co', name: 'abc' }, {})).toEqual({});
  });

  it('leaves very long patterns and inputs to the server', () => {
    const evil = model({
      long: { type: 'string', pattern: `^(${'a'.repeat(300)})$` },
      short: { type: 'string', pattern: '^(a+)+$' },
    });
    expect(validateSettings(evil, { long: 'nope' }, {})).toEqual({});
    expect(validateSettings(evil, { short: `${'a'.repeat(5000)}!` }, {})).toEqual({});
    expect(validateSettings(evil, { short: 'aaa!' }, {})).toEqual({ short: 'Does not match the expected format' });
  });

  it.each([
    ['https://example.com', true],
    ['http://localhost:3000/a?b=c#d', true],
    ['custom+scheme://host', true],
    ['https://', false],
    ['https:///path', false],
    ['example.com', false],
    ['https://exa mple.com', false],
  ])('uri format %s -> valid: %s', (value, valid) => {
    const m = model({ u: { type: 'string', format: 'uri' } });
    expect(Object.keys(validateSettings(m, { u: value }, {}))).toEqual(valid ? [] : ['u']);
  });

  it('validates a long uri in linear time', () => {
    const m = model({ u: { type: 'string', format: 'uri' } });
    const started = Date.now();
    validateSettings(m, { u: `https://a${'b'.repeat(200000)} ` }, {});
    expect(Date.now() - started).toBeLessThan(500);
  });

  it('checks each member of a multi-select against the options', () => {
    expect(validateSettings(nested, { provider: 'openai', models: ['small', 'huge'] }, secure(true))).toEqual({
      models: 'Choose from the available options',
    });
  });

  describe('secrets', () => {
    // apiKey is required by secureValues in the nested fixture
    it('fails a required secret that is missing', () => {
      expect(validateSettings(nested, { provider: 'openai' }, secure(false))).toEqual({
        apiKey: 'This field is required',
      });
    });

    it('is satisfied by a configured secret', () => {
      expect(validateSettings(nested, { provider: 'openai' }, secure(true))).toEqual({});
    });

    it('requires a new value once a required secret was reset', () => {
      expect(validateSettings(nested, { provider: 'openai' }, { apiKey: { configured: true, reset: true } })).toEqual({
        apiKey: 'This field is required',
      });
      expect(
        validateSettings(
          nested,
          { provider: 'openai' },
          { apiKey: { configured: true, reset: true, value: 'REPLACE_ME' } }
        )
      ).toEqual({});
    });

    it('does not require an optional secret', () => {
      expect(
        validateSettings(reference, { url: 'https://a.b', authMode: 'apiKey' }, { apiKey: { configured: false } })
      ).toEqual({});
    });
  });

  describe('optional objects', () => {
    it('only requires nested fields once something inside the object is set', () => {
      expect(validateSettings(nested, { provider: 'custom' }, secure(true))).toEqual({});
      expect(validateSettings(nested, { provider: 'custom', openAI: { organization: 'acme' } }, secure(true))).toEqual({
        'openAI.apiPath': 'This field is required',
      });
    });
  });

  it('skips fields the user cannot edit', () => {
    expect(validateSettings(reference, {}, {}, { isEditable: (field) => field.key !== 'url' })).toEqual({});
  });

  it('never validates status or read only fields', () => {
    const m = model({ status: { type: 'string', readOnly: true, minLength: 5 } }, ['status']);
    expect(validateSettings(m, { status: 'x' }, {})).toEqual({});
  });
});

function secure(configured: boolean): SecureState {
  return { apiKey: { configured } };
}

describe('mapServerErrors', () => {
  const body = {
    message: 'Invalid settings',
    errors: [
      { path: 'jsonData.url', message: 'must be a valid URL' },
      { path: 'secureJsonData.apiKey', message: 'is required' },
      { path: 'jsonData.openAI.apiPath', message: 'too long' },
      { path: 'jsonData.models[1]', message: 'not an allowed value' },
      { path: 'jsonData.url', message: 'second message for the same field' },
      { path: 'jsonData.mystery', message: 'unknown to the form' },
    ],
  };

  it('strips the storage prefix and keeps the first message per field', () => {
    expect(mapServerErrors(body)).toEqual({
      message: 'Invalid settings',
      errors: {
        url: 'must be a valid URL',
        apiKey: 'is required',
        'openAI.apiPath': 'too long',
        'models.1': 'not an allowed value',
        mystery: 'unknown to the form',
      },
      unmatched: [],
    });
  });

  it('reads the body from a fetch error', () => {
    expect(mapServerErrors({ status: 422, data: body }).message).toBe('Invalid settings');
  });

  it('resolves child paths to their field and reports unknown paths as unmatched', () => {
    const mapped = mapServerErrors(
      {
        data: {
          message: 'Invalid',
          errors: [
            { path: 'jsonData.models[1]', message: 'not allowed' },
            { path: 'jsonData.mystery', message: 'unknown' },
            { path: 'secureJsonData.apiKey', message: 'required' },
          ],
        },
      },
      nested
    );
    expect(mapped.errors).toEqual({ models: 'not allowed', apiKey: 'required' });
    expect(mapped.unmatched).toEqual(['jsonData.mystery: unknown']);
  });

  it('tolerates anything else', () => {
    expect(mapServerErrors(undefined)).toEqual({ errors: {}, unmatched: [] });
    expect(mapServerErrors({ data: { errors: [null, { path: 1 }] } })).toEqual({ errors: {}, unmatched: [] });
    expect(mapServerErrors(new Error('network'))).toEqual({ message: 'network', errors: {}, unmatched: [] });
  });
});
