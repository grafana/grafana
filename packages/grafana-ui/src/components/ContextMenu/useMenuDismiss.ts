import { useDismiss, type UseDismissProps } from '@floating-ui/react';
import { useEffect } from 'react';

export function useMenuDismiss(context: Parameters<typeof useDismiss>[0], options: UseDismissProps = {}) {
  const { open, elements, onOpenChange } = context;
  const reference = elements.reference;
  const element =
    reference &&
    ('contextElement' in reference ? reference.contextElement : 'ownerDocument' in reference ? reference : undefined);

  useEffect(() => {
    if (!open || !element || options.enabled === false || options.ancestorScroll === false) {
      return;
    }
    // Virtualized rows can disappear without an ancestor scroll event.
    const observer = new MutationObserver(() => {
      if (!element.isConnected) {
        onOpenChange(false);
      }
    });
    observer.observe(element.ownerDocument, { childList: true, subtree: true });
    return () => observer.disconnect();
  }, [open, element, onOpenChange, options.enabled, options.ancestorScroll]);

  return useDismiss(context, { ancestorScroll: true, ...options });
}
