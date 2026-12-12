import { createContext, type MouseEventHandler } from 'react';

// For menu renderers that forward action callbacks but cannot forward item props.
export const MenuLabelTooltipContext = createContext<ReadonlySet<MouseEventHandler<HTMLElement>> | undefined>(
  undefined
);
