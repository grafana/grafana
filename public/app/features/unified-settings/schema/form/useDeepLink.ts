import { useEffect, useRef, useState } from 'react';

import { locationService } from '@grafana/runtime';

import { type SettingsModel } from '../model';
import { getOwn, type Values } from '../paths';
import { SECTION_ANCHOR_PREFIX } from '../search';
import { isFieldVisible } from '../validation';

import { fieldInputId } from './SettingsFieldRow';
import { fieldDomId, sectionDomId } from './ids';

const HIGHLIGHT_MS = 2500;

function decodeHash(hash: string): string | undefined {
  if (!hash || hash === '#') {
    return undefined;
  }
  try {
    return decodeURIComponent(hash.slice(1));
  } catch {
    return undefined;
  }
}

/**
 * `#fieldKey` in the URL scrolls to that field, focuses it and highlights it for a moment. Works for the hash set
 * when the page opens and for hash changes while it is open. Collapsed sections that hold the field are opened.
 * A field its condition hides right now (search lists it all the same) leads to its section instead.
 */
export function useDeepLink(
  model: SettingsModel,
  values: Values,
  openSection: (sectionId: string) => void
): string | undefined {
  const [hash, setHash] = useState(() => locationService.getLocation().hash);
  const [highlightKey, setHighlightKey] = useState<string | undefined>();
  // Read when the hash changes, not on every edit
  const valuesRef = useRef(values);
  useEffect(() => {
    valuesRef.current = values;
  }, [values]);

  useEffect(() => locationService.getHistory().listen((location) => setHash(location.hash)), []);

  const key = decodeHash(hash);

  useEffect(() => {
    if (!key) {
      return undefined;
    }
    const linked = getOwn(model.fieldsByKey, key);
    const sectionId = linked
      ? linked.sectionId
      : key.startsWith(SECTION_ANCHOR_PREFIX)
        ? key.slice(SECTION_ANCHOR_PREFIX.length)
        : '';
    if (!linked && !model.sections.some((section) => section.id === sectionId)) {
      return undefined;
    }
    const field = linked && isFieldVisible(linked, valuesRef.current) ? linked : undefined;
    openSection(sectionId);

    // Wait for the section to render open before measuring
    const frame = requestAnimationFrame(() => {
      setHighlightKey(field?.key);
      if (field) {
        const anchor = document.getElementById(fieldDomId(field.key));
        anchor?.scrollIntoView?.({ block: 'center' });
        // A configured secret's input is disabled until Reset, which is then the field's control
        const input = document.getElementById(fieldInputId(field));
        const control =
          (input?.matches(':disabled') ? null : input) ??
          anchor?.querySelector<HTMLElement>('input:not([disabled]), textarea, button:not([disabled])');
        control?.focus?.({ preventScroll: true });
        return;
      }
      // A titled section is focusable itself; an untitled one has no anchor, so its first visible field stands in
      const section = document.getElementById(sectionDomId(sectionId));
      section?.scrollIntoView?.({ block: 'center' });
      if (linked) {
        (section ?? firstControlOfSection(model, sectionId, valuesRef.current))?.focus?.({ preventScroll: true });
      }
    });
    const timer = setTimeout(() => setHighlightKey(undefined), HIGHLIGHT_MS);
    return () => {
      cancelAnimationFrame(frame);
      clearTimeout(timer);
    };
  }, [key, model, openSection]);

  return highlightKey;
}

/** Untitled sections have no anchor: the first visible field in them stands in for the hidden one */
function firstControlOfSection(model: SettingsModel, sectionId: string, values: Values): HTMLElement | null {
  const visible = model.sections
    .find((section) => section.id === sectionId)
    ?.fields.find((field) => isFieldVisible(field, values));
  return visible ? document.getElementById(fieldInputId(visible)) : null;
}
