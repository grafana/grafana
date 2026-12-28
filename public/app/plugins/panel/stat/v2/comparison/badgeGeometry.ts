export interface BadgeGeometry {
  /** Space above the badge when it sits on its own row. */
  marginTop: number;
  /** Padding on each side of the pill. */
  paddingX: number;
  /** Between the icon and the badge text. */
  iconGap: number;
  /** Between the pill and the basis text. */
  basisGap: number;
  iconSize: number;
  /** The font size of the badge and basis text. */
  fontSize: number;
}

/**
 * The badge's dimensions in pixels at a given height. The badge renders with these and the fit calculation measures
 * with them, so a styling change reaches both.
 */
export function getBadgeGeometry(height: number): BadgeGeometry {
  return {
    marginTop: 4,
    paddingX: 6,
    iconGap: 4,
    basisGap: 8,
    iconSize: Math.round(height * 0.5),
    fontSize: Math.round(height * 0.7),
  };
}
