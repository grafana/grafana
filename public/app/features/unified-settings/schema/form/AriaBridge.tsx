import { useLayoutEffect } from 'react';

interface Props {
  /** DOM id of the focusable element inside a third party control */
  inputId: string;
  describedBy?: string;
  required?: boolean;
}

/**
 * Some controls (Combobox, Slider, the data source picker) expose `id` but forward no `aria-describedby` or
 * `aria-required`. Without them the field description is never announced when the control is focused, so the
 * attributes are applied to the element directly. React does not manage these attributes on that element.
 */
export function AriaBridge({ inputId, describedBy, required }: Props) {
  useLayoutEffect(() => {
    const element = document.getElementById(inputId);
    if (!element) {
      return undefined;
    }
    if (describedBy) {
      element.setAttribute('aria-describedby', describedBy);
    }
    if (required) {
      element.setAttribute('aria-required', 'true');
    }
    return () => {
      element.removeAttribute('aria-describedby');
      element.removeAttribute('aria-required');
    };
  }, [inputId, describedBy, required]);
  return null;
}
