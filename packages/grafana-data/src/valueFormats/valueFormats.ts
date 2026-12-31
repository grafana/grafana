import { type ValueFormatCategory, type ValueFormatterIndex, type ValueFormatter } from '../types/valueFormats';

import { booleanValueFormatter, createLocaleFormatter, simpleCountUnit, toFixedUnit } from './baseFormatters';
import { getCategories } from './categories';
import { toDateTimeValueFormatter } from './dateTimeFormatters';
import { getOffsetFromSIPrefix, SIPrefix, currency, fullCurrency } from './symbolFormatters';

// Globals & formats cache
let categories: ValueFormatCategory[] = [];
const index: ValueFormatterIndex = {};
let hasBuiltIndex = false;

function buildFormats() {
  categories = getCategories();

  for (const cat of categories) {
    for (const format of cat.formats) {
      index[format.id] = format.fn;
    }
  }

  // Resolve units pointing to old IDs
  [{ from: 'farenheit', to: 'fahrenheit' }].forEach((alias) => {
    const f = index[alias.to];
    if (f) {
      index[alias.from] = f;
    }
  });

  hasBuiltIndex = true;
}

export function getValueFormat(id?: string | null): ValueFormatter {
  if (!id) {
    return toFixedUnit('');
  }

  if (!hasBuiltIndex) {
    buildFormats();
  }

  if (id.startsWith('locale:')) {
    const [, tag, ...unit] = id.split(':');
    return localizedUnit(tag, unit.join(':') || 'none');
  }

  return getUnitFormat(id);
}

function localizedUnit(tag: string, unit: string): ValueFormatter {
  const locale = tag === 'auto' ? undefined : tag;
  if (locale !== undefined) {
    try {
      if (!Intl.NumberFormat.supportedLocalesOf(locale).length) {
        return getUnitFormat(unit);
      }
    } catch {
      // A malformed language tag in dashboard JSON must not break the panel.
      return getUnitFormat(unit);
    }
  }

  const format = getUnitFormat(unit, locale);
  // Financial currency already uses Intl. Some other formats can produce digit-only labels.
  if (
    unit.startsWith('currency:financial:') ||
    unit.startsWith('time:') ||
    unit.startsWith('bool') ||
    ['locale', 'string', 'hex', 'hex0x', 'ordinal'].includes(unit)
  ) {
    return format;
  }

  const formatFixed = createLocaleFormatter(locale);
  return (...args) => {
    const result = format(...args);
    if (!/^-?\d+(?:\.\d+)?$/.test(result.text)) {
      return result;
    }

    // The unit has already scaled and rounded the value. Keep its exact decimal places.
    const point = result.text.indexOf('.');
    const digits = point < 0 ? 0 : result.text.length - point - 1;
    return { ...result, text: formatFixed(Number(result.text), digits) };
  };
}

function getUnitFormat(id: string, locale?: string): ValueFormatter {
  const fmt = Object.hasOwn(index, id) ? index[id] : undefined;

  if (!fmt) {
    let idx = id.indexOf(':');

    if (idx > 0) {
      const key = id.substring(0, idx);
      const sub = id.substring(idx + 1);

      if (key === 'prefix') {
        return toFixedUnit(sub, true);
      }

      if (key === 'suffix') {
        return toFixedUnit(sub, false);
      }

      if (key === 'time') {
        return toDateTimeValueFormatter(sub);
      }

      if (key === 'si') {
        const offset = getOffsetFromSIPrefix(sub.charAt(0));
        const unit = offset === 0 ? sub : sub.substring(1);
        return SIPrefix(unit, offset);
      }

      if (key === 'count') {
        return simpleCountUnit(sub);
      }

      // Supported formats:
      // currency:$           -> scaled currency ($1.2K)
      // currency:financial:$ -> full currency ($1,234)
      // currency:financial:€:suffix -> full currency with suffix (1,234€)
      if (key === 'currency') {
        const keySplit = sub.split(':');

        if (keySplit[0] === 'financial' && keySplit.length >= 2) {
          const symbol = keySplit[1];
          if (!symbol) {
            return toFixedUnit(''); // fallback for empty symbol
          }
          const asSuffix = keySplit[2] === 'suffix';
          return fullCurrency(symbol, asSuffix, locale);
        } else {
          return currency(sub);
        }
      }

      if (key === 'bool') {
        idx = sub.indexOf('/');
        if (idx >= 0) {
          const t = sub.substring(0, idx);
          const f = sub.substring(idx + 1);
          return booleanValueFormatter(t, f);
        }
        return booleanValueFormatter(sub, '-');
      }
    }

    return toFixedUnit(id);
  }

  return fmt;
}

export function getValueFormatterIndex(): ValueFormatterIndex {
  if (!hasBuiltIndex) {
    buildFormats();
  }

  return index;
}

export function getValueFormats() {
  if (!hasBuiltIndex) {
    buildFormats();
  }

  return categories.map((cat) => {
    return {
      text: cat.name,
      submenu: cat.formats.map((format) => {
        return {
          text: format.name,
          value: format.id,
        };
      }),
    };
  });
}
