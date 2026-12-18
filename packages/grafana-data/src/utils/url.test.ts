import { urlUtil } from './url';

describe('toUrlParams', () => {
  it('should encode object properties as url parameters', () => {
    const url = urlUtil.toUrlParams({
      server: 'backend-01',
      hasSpace: 'has space',
      many: ['1', '2', '3'],
      true: true,
      number: 20,
      isNull: null,
      isUndefined: undefined,
    });
    expect(url).toBe(
      'server=backend-01&hasSpace=has%20space&many=1&many=2&many=3&true=true&number=20&isNull=&isUndefined='
    );
  });
  it('should encode the same way as angularjs', () => {
    const url = urlUtil.toUrlParams({
      server: ':@',
    });
    expect(url).toBe('server=:@');
  });

  it('should keep booleans', () => {
    const url = urlUtil.toUrlParams({
      bool1: true,
      bool2: false,
    });
    expect(url).toBe('bool1=true&bool2=false');
  });
  it("should encode the following special characters [!'()*]", () => {
    const url = urlUtil.toUrlParams({
      datasource: "testDs[!'()*]",
    });
    expect(url).toBe('datasource=testDs%5B%21%27%28%29%2A%5D');
  });
  it('should encode object properties as url parameters', () => {
    const params = urlUtil.serializeParams({
      server: 'backend-01',
      hasSpace: 'has space',
      many: ['1', '2', '3'],
      true: true,
      number: 20,
      isNull: null,
      isUndefined: undefined,
      oneMore: false,
    });
    expect(params).toBe(
      'server=backend-01&hasSpace=has%20space&many=1&many=2&many=3&true=true&number=20&isNull=&isUndefined=&oneMore=false'
    );
  });

  it('should not encode special character the same way as angular js', () => {
    const params = urlUtil.serializeParams({
      server: ':@',
    });
    expect(params).not.toBe('server=:@');
  });

  it('should keep booleans', () => {
    const url = urlUtil.serializeParams({
      bool1: true,
      bool2: false,
    });
    expect(url).toBe('bool1=true&bool2=false');
  });
});

describe('parseKeyValue', () => {
  it('should parse url search params to object', () => {
    const obj = urlUtil.parseKeyValue('param=value&param2=value2&kiosk');
    expect(obj).toEqual({ param: 'value', param2: 'value2', kiosk: true });
  });

  it('should parse same url key multiple times to array', () => {
    const obj = urlUtil.parseKeyValue('servers=A&servers=B');
    expect(obj).toEqual({ servers: ['A', 'B'] });
  });

  it('should parse numeric params', () => {
    const obj = urlUtil.parseKeyValue('num1=12&num2=12.2');
    expect(obj).toEqual({ num1: '12', num2: '12.2' });
  });

  it('should not parse empty string as number', () => {
    const obj = urlUtil.parseKeyValue('num1=&num2=12.2');
    expect(obj).toEqual({ num1: '', num2: '12.2' });
  });

  it('should parse boolean params', () => {
    const obj = urlUtil.parseKeyValue('bool1&bool2=true&bool3=false');
    expect(obj).toEqual({ bool1: true, bool2: true, bool3: false });
  });

  it('should parse number like params as strings', () => {
    const obj = urlUtil.parseKeyValue('custom=&custom1=001&custom2=002&custom3');
    expect(obj).toEqual({ custom: '', custom1: '001', custom2: '002', custom3: true });
  });
});

describe('getUrlSearchParams', () => {
  const win: typeof globalThis = window;
  const { location } = win;
  // @ts-ignore
  delete win.location;

  win.location = {
    ...location,
    hash: '#hash',
    host: 'www.domain.com:9877',
    hostname: 'www.domain.com',
    href: 'http://www.domain.com:9877/path/b?var1=a&var2=b&var2=c&var2=d&var3=a&var3=d&z#hash',
    origin: 'http://www.domain.com:9877',
    pathname: '/path/b',
    port: '9877',
    protocol: 'http:',
    search: '?var1=a&var2=b&var2=c&var2=d&var3=a&var3=d&z',
  };

  let expectedParams = {
    var1: ['a'],
    var2: ['b', 'c', 'd'],
    var3: ['a', 'd'],
    z: true,
  };

  it('should take into account multi-value and boolean parameters', () => {
    const params = urlUtil.getUrlSearchParams();
    expect(params).toStrictEqual(expectedParams);
  });

  describe('repeated keys mixing boolean and valued params', () => {
    const originalSearch = win.location.search;

    afterEach(() => {
      win.location.search = originalSearch;
    });

    it('should not throw when a boolean param is followed by the same param with a value', () => {
      win.location.search = '?production&dh_stamp&dh_stamp=%22payments%22';

      expect(urlUtil.getUrlSearchParams()).toStrictEqual({
        production: true,
        dh_stamp: ['"payments"'],
      });
    });

    it('should keep collecting values after a boolean param was replaced by a valued one', () => {
      win.location.search = '?a&a=1&a=2';

      expect(urlUtil.getUrlSearchParams()).toStrictEqual({ a: ['1', '2'] });
    });

    it('should keep values when a valued param is followed by the same param as boolean', () => {
      win.location.search = '?a=1&a&a=2';

      expect(urlUtil.getUrlSearchParams()).toStrictEqual({ a: ['1', '2'] });
    });

    it.each(['?a&a=1', '?a=1&a'])('should keep the value regardless of order for %s', (search) => {
      win.location.search = search;

      expect(urlUtil.getUrlSearchParams()).toStrictEqual({ a: ['1'] });
    });
  });

  describe('values containing equals signs', () => {
    const originalSearch = win.location.search;

    afterEach(() => {
      win.location.search = originalSearch;
    });

    it('should keep everything after the first equals sign as the value', () => {
      win.location.search = '?var=expr=a=b';

      expect(urlUtil.getUrlSearchParams()).toStrictEqual({ var: ['expr=a=b'] });
    });

    it('should keep equals signs in repeated values', () => {
      win.location.search = '?var=a=b&var=c=d&flag';

      expect(urlUtil.getUrlSearchParams()).toStrictEqual({
        var: ['a=b', 'c=d'],
        flag: true,
      });
    });

    it('should keep an empty value', () => {
      win.location.search = '?var=';

      expect(urlUtil.getUrlSearchParams()).toStrictEqual({ var: [''] });
    });
  });
});
