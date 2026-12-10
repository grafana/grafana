import { canonicalZoneName, findTimeZoneAt, getTimeZonesAt } from './easytz_lookup';

// Fixed timestamps so DST-dependent results are deterministic.
const JAN = Date.UTC(2026, 0, 15); // northern winter / southern summer
const JUL = Date.UTC(2026, 6, 15); // northern summer / southern winter

describe('getTimeZonesAt', () => {
  it('memoizes augmented lists per hour bucket', () => {
    expect(getTimeZonesAt(JAN)).toBe(getTimeZonesAt(JAN + 1));
  });
});

describe('findTimeZoneAt', () => {
  it('returns DST-correct abbreviation and offset', () => {
    expect(findTimeZoneAt('America/New_York', JAN)).toMatchObject({ abbr: 'EST', offsetDisplay: '-05:00' });
    expect(findTimeZoneAt('America/New_York', JUL)).toMatchObject({ abbr: 'EDT', offsetDisplay: '-04:00' });
    expect(findTimeZoneAt('Europe/Paris', JAN)).toMatchObject({ abbr: 'CET', offsetDisplay: '+01:00' });
    expect(findTimeZoneAt('Europe/Paris', JUL)).toMatchObject({ abbr: 'CEST', offsetDisplay: '+02:00' });
  });

  it('inverts DST for the southern hemisphere', () => {
    expect(findTimeZoneAt('Australia/Sydney', JAN)).toMatchObject({ abbr: 'AEDT', offsetDisplay: '+11:00' });
    expect(findTimeZoneAt('Australia/Sydney', JUL)).toMatchObject({ abbr: 'AEST', offsetDisplay: '+10:00' });
  });

  it('handles zones without DST', () => {
    expect(findTimeZoneAt('Asia/Kolkata', JAN)).toMatchObject({ abbr: 'IST', offsetDisplay: '+05:30' });
    expect(findTimeZoneAt('Asia/Kolkata', JUL)).toMatchObject({ abbr: 'IST', offsetDisplay: '+05:30' });
  });

  it('labels Colombo as SLST without changing Kolkata', () => {
    const colombo = findTimeZoneAt('Asia/Colombo', JAN);

    expect(colombo).toMatchObject({
      name: 'Asia/Colombo',
      abbr: 'SLST',
      offset: 330,
      offsetDisplay: '+05:30',
    });
    expect(findTimeZoneAt('Asia/Colombo', JUL)).toMatchObject({ abbr: 'SLST', offset: 330, offsetDisplay: '+05:30' });
    expect(findTimeZoneAt('Asia/Kolkata', JAN)).toMatchObject({
      name: 'Asia/Kolkata',
      abbr: 'IST',
      offset: 330,
      offsetDisplay: '+05:30',
    });
    expect(getTimeZonesAt(JAN).find((tz) => tz.name === 'Asia/Colombo')).toBe(colombo);
  });

  it('resolves a legacy spelling to the canonical entry', () => {
    // easy-tz includes both spellings of its curated canonical/legacy pairs
    // regardless of which one the runtime's ICU lists; the lookup returns the
    // canonical entry for both.
    expect(findTimeZoneAt('Asia/Kolkata', JUL)).toMatchObject({ name: 'Asia/Kolkata', abbr: 'IST' });
    expect(findTimeZoneAt('Asia/Calcutta', JUL)).toBe(findTimeZoneAt('Asia/Kolkata', JUL));
  });

  it('returns cached instances within an hour bucket', () => {
    const info = findTimeZoneAt('America/New_York', JAN);

    expect(info).toBe(findTimeZoneAt('America/New_York', JAN + 1));
    expect(info).toBe(getTimeZonesAt(JAN).find((tz) => tz.name === 'America/New_York'));
    expect(Object.isFrozen(info)).toBe(true);
  });

  it('returns undefined for unknown zones', () => {
    expect(findTimeZoneAt('Foo/Bar', JUL)).toBeUndefined();
    expect(findTimeZoneAt('', JUL)).toBeUndefined();
  });
});

describe('canonicalZoneName', () => {
  it('maps legacy spellings to their canonical IANA id', () => {
    expect(canonicalZoneName('Asia/Calcutta')).toBe('Asia/Kolkata');
    expect(canonicalZoneName('Europe/Kiev')).toBe('Europe/Kyiv');
    expect(canonicalZoneName('America/Buenos_Aires')).toBe('America/Argentina/Buenos_Aires');
  });

  it('passes canonical and unknown names through unchanged', () => {
    expect(canonicalZoneName('Asia/Kolkata')).toBe('Asia/Kolkata');
    expect(canonicalZoneName('America/New_York')).toBe('America/New_York');
    expect(canonicalZoneName('Foo/Bar')).toBe('Foo/Bar');
  });
});

describe('zones that abolished DST in 2026 (tzdata 2026b-2026e)', () => {
  // BC, Alberta, NWT and Manitoba stay on their former DST offset after
  // 2026-11-01 instead of falling back; the years before keep the old cycle.
  it.each([
    ['America/Vancouver', '-08:00', '-07:00'],
    ['America/Edmonton', '-07:00', '-06:00'],
    ['America/Inuvik', '-07:00', '-06:00'],
    ['America/Winnipeg', '-06:00', '-05:00'],
  ])('%s stays on %s -> %s year-round from 2026-11', (zone, standard, permanent) => {
    expect(findTimeZoneAt(zone, Date.UTC(2025, 0, 15))?.offsetDisplay).toBe(standard);
    expect(findTimeZoneAt(zone, Date.UTC(2025, 6, 15))?.offsetDisplay).toBe(permanent);
    expect(findTimeZoneAt(zone, Date.UTC(2026, 11, 1, 12))?.offsetDisplay).toBe(permanent);
    expect(findTimeZoneAt(zone, Date.UTC(2027, 0, 15))?.offsetDisplay).toBe(permanent);
    expect(findTimeZoneAt(zone, Date.UTC(2027, 6, 15))?.offsetDisplay).toBe(permanent);
  });
});

describe('on runtimes that list only canonical zone ids (e.g. Firefox)', () => {
  it('still resolves persisted legacy spellings', async () => {
    // Node's ICU lists the legacy Asia/Calcutta (like Chrome). Simulate a
    // Firefox-like runtime where only the canonical Asia/Kolkata exists.
    const canonicalOnly = [...new Set([...Intl.supportedValuesOf('timeZone'), 'Asia/Kolkata'])]
      .filter((zone) => zone !== 'Asia/Calcutta')
      .sort();

    const spy = jest.spyOn(Intl, 'supportedValuesOf').mockReturnValue(canonicalOnly);

    try {
      // easytz snapshots the runtime zone list at module load, so evaluate a
      // fresh module registry under the mocked runtime.
      await jest.isolateModulesAsync(async () => {
        const lookup = await import('./easytz_lookup');

        // A dashboard saved on Chrome (or by an older, moment-based Grafana)
        // may have persisted the legacy spelling; it must still resolve, and
        // to the canonical entry.
        expect(lookup.findTimeZoneAt('Asia/Calcutta', JAN)).toMatchObject({
          name: 'Asia/Kolkata',
          abbr: 'IST',
          offsetDisplay: '+05:30',
        });
        expect(lookup.canonicalZoneName('Asia/Calcutta')).toBe('Asia/Kolkata');
      });
    } finally {
      spy.mockRestore();
    }
  });
});
