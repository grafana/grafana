/**
 * A window with its sidebar open, the sidebar listing a few items, for the buttons that show, dock and close the mega
 * menu. Drawn here, as the icon set's sidebar glyph (`web-section-alt`) also marks the Assistant docked on the left.
 * It is drawn at the size of an `xl` icon, in the button's text colour.
 *
 * Every edge falls on a whole pixel: the 2px strokes are centred on whole units, and the items are 2px squares. So
 * the icon stays sharp at 1x, where a fractional stroke would blur, as well as at 2x.
 */
export function MegaMenuToggleIcon() {
  return (
    <svg width={24} height={24} viewBox="0 0 24 24" fill="none" aria-hidden focusable="false">
      <g stroke="currentColor" strokeWidth={2}>
        <rect x="3" y="5" width="18" height="14" rx="3" />
        <path d="M9 5v14" />
      </g>
      <g fill="currentColor">
        <rect x="5" y="8" width="2" height="2" rx="0.5" />
        <rect x="5" y="11" width="2" height="2" rx="0.5" />
        <rect x="5" y="14" width="2" height="2" rx="0.5" />
      </g>
    </svg>
  );
}
