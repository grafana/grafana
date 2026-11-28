import { useEffect, useState } from 'react';

import { locationService } from '@grafana/runtime';

import { type SettingsModel } from '../model';
import { getOwn } from '../paths';
import { SECTION_ANCHOR_PREFIX } from '../search';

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
 */
export function useDeepLink(
  model: SettingsModel,
  ready: boolean,
  openSection: (sectionId: string) => void
): string | undefined {
  const [hash, setHash] = useState(() => locationService.getLocation().hash);
  const [highlightKey, setHighlightKey] = useState<string | undefined>();

  useEffect(() => locationService.getHistory().listen((location) => setHash(location.hash)), []);

  const key = decodeHash(hash);

  useEffect(() => {
    if (!ready || !key) {
      return undefined;
    }
    const field = getOwn(model.fieldsByKey, key);
    const sectionId = field
      ? field.sectionId
      : key.startsWith(SECTION_ANCHOR_PREFIX)
        ? key.slice(SECTION_ANCHOR_PREFIX.length)
        : '';
    if (!field && !model.sections.some((section) => section.id === sectionId)) {
      return undefined;
    }
    openSection(sectionId);

    // Wait for the section to render open before measuring
    const frame = requestAnimationFrame(() => {
      setHighlightKey(field ? key : undefined);
      const anchor = document.getElementById(field ? fieldDomId(key) : sectionDomId(sectionId));
      anchor?.scrollIntoView?.({ block: 'center' });
      if (field) {
        const control =
          document.getElementById(fieldInputId(field)) ??
          anchor?.querySelector<HTMLElement>('input:not([disabled]), textarea, button:not([disabled])');
        control?.focus?.({ preventScroll: true });
      }
    });
    const timer = setTimeout(() => setHighlightKey(undefined), HIGHLIGHT_MS);
    return () => {
      cancelAnimationFrame(frame);
      clearTimeout(timer);
    };
  }, [ready, key, model, openSection]);

  return highlightKey;
}
