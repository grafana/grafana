import { css } from '@emotion/css';
import { type ReactNode, type SyntheticEvent, useCallback, useEffect, useState } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { Popover, useStyles2 } from '@grafana/ui';
import { getTooltipContainerStyles } from '@grafana/ui/internal';

export function SeriesName({ name, children }: { name?: string; children: ReactNode }) {
  const styles = useStyles2(getStyles);
  const [card, setCard] = useState<HTMLElement | null>(null);
  const hide = useCallback(() => setCard(null), []);

  const show = ({ currentTarget, target }: SyntheticEvent<HTMLElement>) => {
    const label = currentTarget.querySelector('[data-stat-label]');
    const readable = label && !isTruncated(label);
    setCard(!readable && target instanceof Node && currentTarget.contains(target) ? currentTarget : null);
  };

  return (
    <div
      className={styles.focusRing}
      onMouseEnter={show}
      onMouseLeave={hide}
      onFocus={(event) => (event.target.matches(':focus-visible') ? show(event) : hide())}
      onBlur={hide}
    >
      {children}
      {name && card && <SeriesNameTooltip name={name} card={card} onDismiss={hide} />}
    </div>
  );
}

function SeriesNameTooltip({ name, card, onDismiss }: { name: string; card: HTMLElement; onDismiss: () => void }) {
  const styles = useStyles2(getStyles);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        onDismiss();
      }
    };
    document.addEventListener('keydown', onKeyDown, true);
    return () => document.removeEventListener('keydown', onKeyDown, true);
  }, [onDismiss]);

  return (
    <Popover
      show
      role="tooltip"
      placement="top"
      content={name}
      referenceElement={card}
      wrapperClassName={styles.tooltip}
    />
  );
}

export function useTruncatedLabel() {
  const [truncated, setTruncated] = useState(false);
  const labelRef = useCallback((label: HTMLElement | null) => {
    if (!label) {
      return;
    }
    const observer = new ResizeObserver(() => setTruncated(isTruncated(label)));
    observer.observe(label);
    return () => observer.disconnect();
  }, []);
  return { labelRef, truncated };
}

function isTruncated(element: Element): boolean {
  return element.scrollWidth > element.clientWidth;
}

const getStyles = (theme: GrafanaTheme2) => ({
  focusRing: css({
    '[data-layout]:focus-visible, a:focus-visible > [data-layout]': {
      outline: `2px solid ${theme.colors.primary.main}`,
      outlineOffset: '-2px',
      boxShadow: `inset 0 0 0 3px ${theme.colors.background.canvas}`,
    },
  }),
  tooltip: css({
    ...getTooltipContainerStyles(theme),
    overflowWrap: 'anywhere',
    pointerEvents: 'none',
  }),
});
