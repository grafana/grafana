import { type ValueFormatCategory, type ValueFormatterIndex, type ValueFormatter } from '../types/valueFormats';

import {
  booleanValueFormatter,
  createLocaleFormatter,
  formatLocaleNumber,
  simpleCountUnit,
  toFixedUnit,
} from './baseFormatters';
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

  const { unit, tag } = parseUnit(id);
  const { format, localize } = getUnitFormatters(unit, tag);
  if (!localize) {
    return format;
  }

  return (...args) => {
    const result = format(...args);
    return { ...result, text: localize(result.text) };
  };
}

export function parseUnit(id: string) {
  if (!id.startsWith('locale:')) {
    return { unit: id, tag: undefined };
  }

  const [, tag, ...parts] = id.split(':');
  const unit = parts.join(':') || 'none';
  try {
    if (tag === 'auto' || Intl.NumberFormat.supportedLocalesOf(tag).length > 0) {
      return { unit, tag };
    }
  } catch {
    // A malformed language tag in dashboard JSON must not break the panel.
  }
  return { unit, tag: undefined };
}

interface UnitFormatters {
  format: ValueFormatter;
  localize?: (text: string) => string;
}

export function getUnitFormatters(unit: string, tag?: string): UnitFormatters {
  if (!hasBuiltIndex) {
    buildFormats();
  }

  const locale = tag === 'auto' ? undefined : tag;
  const format = getUnitFormat(unit, locale);
  // Financial currency already uses Intl. Some other formats can produce digit-only labels.
  if (
    !tag ||
    unit.startsWith('currency:financial:') ||
    unit.startsWith('time:') ||
    unit.startsWith('dateTime') ||
    unit.startsWith('bool') ||
    ['locale', 'string', 'hex', 'hex0x', 'ordinal'].includes(unit)
  ) {
    return { format };
  }

  const formatFixed = createLocaleFormatter(locale);
  return {
    format,
    localize(text) {
      if (!/^-?\d+(?:\.\d+)?$/.test(text)) {
        return text;
      }

      // The unit has already scaled and rounded the value. Keep its exact decimal places.
      const point = text.indexOf('.');
      const digits = point < 0 ? 0 : text.length - point - 1;
      return formatFixed(Number(text), digits);
    },
  };
}

function getUnitFormat(id: string, locale?: string): ValueFormatter {
  if (id === 'locale' && locale) {
    return (value, decimals) => formatLocaleNumber(value, decimals, locale);
  }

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
