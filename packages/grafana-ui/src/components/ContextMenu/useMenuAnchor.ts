import { useMemo } from 'react';

export interface MenuAnchor {
  clientX: number;
  clientY: number;
  contextElement?: Element;
}

export function useMenuAnchor(anchor: MenuAnchor | undefined) {
  return useMemo(() => {
    if (!anchor) {
      return undefined;
    }
    const { clientX, clientY, contextElement } = anchor;
    const initialRect = contextElement?.getBoundingClientRect();
    let lastPosition = { x: clientX, y: clientY };
    return {
      contextElement,
      getBoundingClientRect() {
        if (contextElement?.isConnected && initialRect) {
          const rect = contextElement.getBoundingClientRect();
          lastPosition = {
            x: clientX + rect.left - initialRect.left,
            y: clientY + rect.top - initialRect.top,
          };
        }
        const { x, y } = lastPosition;
        return { x, y, left: x, top: y, right: x, bottom: y, width: 0, height: 0 };
      },
    };
  }, [anchor]);
}
