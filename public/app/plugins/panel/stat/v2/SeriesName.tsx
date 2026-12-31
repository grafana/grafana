import { css } from '@emotion/css';
import * as React from 'react';
import { useEffect, useMemo, useState } from 'react';
import useKey from 'react-use/lib/useKey';

import { type DisplayValue, formattedValueToString, type GrafanaTheme2 } from '@grafana/data';
import { Popover, useStyles2 } from '@grafana/ui';
import { getTooltipContainerStyles } from '@grafana/ui/internal';

interface SeriesNameProps {
  name?: string;
  value: DisplayValue;
  linked: boolean;
  children: (labelRef: React.Ref<HTMLDivElement>) => React.ReactNode;
}

const isNode = (target: EventTarget): target is Node => 'nodeType' in target;

function isCutOff(label: HTMLElement): boolean {
  const text = label.ownerDocument.createRange();
  text.selectNodeContents(label);
  return text.getBoundingClientRect().width > label.getBoundingClientRect().width;
}

export function SeriesName({ name, value, linked, children }: SeriesNameProps) {
  const styles = useStyles2(getStyles);
  const [label, labelRef] = useState<HTMLElement | null>(null);
  const [truncated, setTruncated] = useState(false);
  const [hovered, setHovered] = useState<HTMLElement | null>(null);
  const [focused, setFocused] = useState<HTMLElement | null>(null);
  const content = useMemo(() => children(labelRef), [children]);

  useEffect(() => {
    if (!label) {
      return;
    }
    const observer = new ResizeObserver(() => setTruncated(isCutOff(label)));
    observer.observe(label);
    return () => observer.disconnect();
  }, [label, name]);

  const hiddenName = !label || truncated ? name : undefined;
  const card = hovered ?? focused;
  const hide = () => {
    setHovered(null);
    setFocused(null);
  };
  const showOnHover = ({ currentTarget, target }: React.MouseEvent<HTMLElement>) =>
    isNode(target) && currentTarget.contains(target) ? setHovered(currentTarget) : hide();
  const showOnKeyboardFocus = ({ currentTarget, target }: React.FocusEvent<HTMLElement>) => {
    if (!currentTarget.contains(target)) {
      hide();
    } else if (target.matches(':focus-visible')) {
      setFocused(currentTarget);
    }
  };
  const focusProps =
    hiddenName && !linked
      ? { role: 'group', 'aria-label': `${hiddenName} ${formattedValueToString(value)}`, tabIndex: 0 }
      : { tabIndex: linked ? undefined : -1 };

  return (
    <div
      {...focusProps}
      className={styles.card}
      onMouseEnter={showOnHover}
      onMouseLeave={() => setHovered(null)}
      onFocus={showOnKeyboardFocus}
      onBlur={hide}
    >
      {content}
      {hiddenName && card && <SeriesNameTooltip name={hiddenName} card={card} onDismiss={hide} />}
    </div>
  );
}

function SeriesNameTooltip({ name, card, onDismiss }: { name: string; card: HTMLElement; onDismiss: () => void }) {
  const styles = useStyles2(getStyles);
  useKey('Escape', onDismiss, { target: card.ownerDocument, options: { capture: true } });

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

const getStyles = (theme: GrafanaTheme2) => ({
  card: css({
    '&:focus-visible': { outline: 'none' },
    '&:focus-visible > [data-layout], a:focus-visible > [data-layout], [data-layout]:focus-visible': {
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
