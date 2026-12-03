import { useId } from 'react';

/**
 * The Assistant's AI gradient, from bottom left to top right: its violet, purple, brand orange and amber, the first,
 * second and last with their chroma raised by 1.6. Keep in sync with `AI_GRADIENT_COLORS` in grafana-assistant-app.
 */
const AI_GRADIENT_STOPS = [
  'oklch(60.6% 0.1861 292.72)',
  'oklch(71.4% 0.1794 305.5)',
  'oklch(83.39% 0.1259 67.47)',
  'oklch(82.8% 0.1762 84.429)',
];

/**
 * Composer's `ai-select` icon in the AI gradient, drawn exactly as the Assistant draws it on a page's Edit button, so
 * Composer's buttons look the same on dashboards and pages.
 */
export function ComposerGradientIcon() {
  // useId returns colons, which a url(#…) paint reference does not reliably resolve.
  const gradientId = `composer-gradient-icon-${useId().replace(/[^a-zA-Z0-9-]/g, '')}`;
  const paint = `url(#${gradientId})`;

  return (
    // The test id Grafana's Icon gives `ai-select`.
    <svg
      viewBox="0 0 24 24"
      width={16}
      height={16}
      fill="none"
      aria-hidden
      focusable="false"
      data-testid="icon-ai-select"
    >
      <defs>
        <linearGradient id={gradientId} x1="0" y1="1" x2="1" y2="0">
          {AI_GRADIENT_STOPS.map((color, index) => (
            <stop key={color} offset={index / (AI_GRADIENT_STOPS.length - 1)} stopColor={color} />
          ))}
        </linearGradient>
      </defs>
      <path
        d="M15 3h3a3 3 0 0 1 3 3v3M3 15v3a3 3 0 0 0 3 3h3"
        stroke={paint}
        strokeWidth={2}
        strokeLinecap="round"
        strokeLinejoin="round"
      />
      <path d="M6 1c.7 3.3 1.7 4.3 5 5-3.3.7-4.3 1.7-5 5-.7-3.3-1.7-4.3-5-5 3.3-.7 4.3-1.7 5-5Z" fill={paint} />
      <path d="M11 11l11 4-5 2-2 5Z" fill={paint} stroke={paint} strokeWidth={1} strokeLinejoin="round" />
    </svg>
  );
}
