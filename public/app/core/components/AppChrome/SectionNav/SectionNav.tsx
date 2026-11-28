import { css } from '@emotion/css';
import { type ReactNode, useEffect, useRef, useState } from 'react';

import { type GrafanaTheme2, type NavModelItem } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Button, Icon, Link, useStyles2 } from '@grafana/ui';

interface Props {
  label: string;
  groups: NavModelItem[];
  activeId?: string;
  /** Shown above the list, inside the same navigation landmark (the search box and its results) */
  header?: ReactNode;
  /** Leaves the list out while the header shows something in its place (search results) */
  listHidden?: boolean;
}

export function SectionNav({ label, groups, activeId, header, listHidden }: Props) {
  const styles = useStyles2(getStyles);
  const nav = useRef<HTMLElement>(null);
  const pendingFocus = useRef<string | undefined>(undefined);
  const activeContainer = groups
    .flatMap((group) => group.children ?? [])
    .find((item) => isNavContainer(item) && containsId(item, activeId));
  // The container whose pages the person stepped out of with "All settings". It holds until the current page is
  // in another container, or they pick a container again
  const [rootFor, setRootFor] = useState<string>();
  if (rootFor !== undefined && (activeContainer && containerKey(activeContainer)) !== rootFor) {
    setRootFor(undefined);
  }
  const scoped = activeContainer && containerKey(activeContainer) !== rootFor ? activeContainer : undefined;

  // Back in the root list, keyboard users are on the row they came from
  useEffect(() => {
    if (rootFor !== undefined && pendingFocus.current === rootFor) {
      pendingFocus.current = undefined;
      nav.current
        ?.querySelectorAll<HTMLAnchorElement>('a[data-container-id]')
        .forEach((row) => row.dataset.containerId === rootFor && row.focus());
    }
  }, [rootFor]);

  const list = scoped ? (
    <div className={styles.group}>
      <Button
        className={styles.back}
        variant="secondary"
        fill="text"
        size="sm"
        icon="arrow-left"
        onClick={() => {
          pendingFocus.current = containerKey(scoped);
          setRootFor(containerKey(scoped));
        }}
      >
        {t('navigation.section-nav.all-settings', 'All settings')}
      </Button>
      <h2 className={styles.scopedHeading}>
        <SectionNavMark item={scoped} />
        {scoped.text}
      </h2>
      <ul className={styles.list}>
        <SectionNavNested items={scoped.children ?? []} activeId={activeId} />
      </ul>
    </div>
  ) : (
    groups.map((group) => (
      <SectionNavGroup
        key={group.id ?? group.text}
        group={group}
        activeId={activeId}
        onContainerClick={() => setRootFor(undefined)}
      />
    ))
  );

  return (
    <nav ref={nav} aria-label={label} className={styles.nav}>
      {header}
      {!listHidden && list}
    </nav>
  );
}

// A group longer than this shows its first items and a way to the rest. Administration's own groups are far
// shorter; this is for the groups that plugins fill, which on a busy stack run to dozens
export const SECTION_NAV_GROUP_LIMIT = 12;

const containerKey = (item: NavModelItem) => item.id ?? item.text;

// A link with pages under it and no page of its own. Headings inside it have the same shape
export const isNavContainer = (item: NavModelItem) => !item.url && Boolean(item.children?.length);

const containsId = (item: NavModelItem, id: string | undefined): boolean =>
  id !== undefined && (item.id === id || Boolean(item.children?.some((child) => containsId(child, id))));

export const firstDescendantUrl = (item: NavModelItem): string | undefined =>
  item.url ?? item.children?.map(firstDescendantUrl).find(Boolean);

function SectionNavGroup({
  group,
  activeId,
  onContainerClick,
}: {
  group: NavModelItem;
  activeId?: string;
  onContainerClick: () => void;
}) {
  const styles = useStyles2(getStyles);
  const [expanded, setExpanded] = useState(false);
  const items = (group.children ?? []).filter((item) => !item.hideFromTabs);
  const collapsible = items.length > SECTION_NAV_GROUP_LIMIT;
  // The current page stays listed whatever the fold, so the panel always shows where you are
  const visible =
    collapsible && !expanded
      ? items.filter((item, index) => index < SECTION_NAV_GROUP_LIMIT || containsId(item, activeId))
      : items;
  const hidden = items.length - visible.length;

  return (
    <div className={styles.group}>
      <h2 className={styles.heading}>{group.text}</h2>
      <ul className={styles.list}>
        {visible.map((item) =>
          isNavContainer(item) ? (
            <SectionNavContainerRow key={item.id ?? item.text} item={item} onClick={onContainerClick} />
          ) : (
            <SectionNavLink key={item.id ?? item.url} item={item} isActive={item.id === activeId} />
          )
        )}
      </ul>
      {collapsible && (hidden > 0 || expanded) && (
        <Button
          className={styles.more}
          variant="secondary"
          fill="text"
          size="sm"
          icon={expanded ? 'angle-up' : 'angle-down'}
          aria-expanded={expanded}
          onClick={() => setExpanded(!expanded)}
        >
          {expanded
            ? t('navigation.section-nav.show-fewer', 'Show fewer')
            : t('navigation.section-nav.show-more', '', {
                count: hidden,
                defaultValue_one: 'Show {{count}} more',
                defaultValue_other: 'Show {{count}} more',
              })}
        </Button>
      )}
    </div>
  );
}

// A plugin with pages of its own. It leads to its first page, where the panel shows the plugin's pages
function SectionNavContainerRow({ item, onClick }: { item: NavModelItem; onClick: () => void }) {
  const styles = useStyles2(getStyles);

  return (
    <li>
      <Link
        href={firstDescendantUrl(item) ?? '#'}
        className={styles.link}
        data-container-id={containerKey(item)}
        onClick={onClick}
      >
        <SectionNavMark item={item} />
        {item.text}
        <Icon name="angle-right" className={styles.drillMarker} />
      </Link>
    </li>
  );
}

function SectionNavNested({ items, activeId }: { items: NavModelItem[]; activeId?: string }) {
  const styles = useStyles2(getStyles);
  return (
    <>
      {items
        .filter((child) => !child.hideFromTabs)
        .map((child) =>
          isNavContainer(child) ? (
            <li key={child.id ?? child.text}>
              <h3 className={styles.subheading}>{child.text}</h3>
              <ul className={styles.list}>
                <SectionNavNested items={child.children ?? []} activeId={activeId} />
              </ul>
            </li>
          ) : (
            <SectionNavLink key={child.id ?? child.url} item={child} isActive={child.id === activeId} />
          )
        )}
    </>
  );
}

function SectionNavMark({ item }: { item: NavModelItem }) {
  const styles = useStyles2(getStyles);
  if (item.img) {
    return <img className={styles.img} src={item.img} alt="" />;
  }
  return item.icon ? <Icon name={item.icon} size="md" /> : null;
}

function SectionNavLink({ item, isActive }: { item: NavModelItem; isActive: boolean }) {
  const styles = useStyles2(getStyles);
  const ref = useRef<HTMLAnchorElement>(null);

  // The panel scrolls on its own, and long groups put the current page below the fold
  useEffect(() => {
    if (isActive) {
      ref.current?.scrollIntoView?.({ block: 'nearest' });
    }
  }, [isActive]);

  return (
    <li>
      <Link
        ref={ref}
        href={item.url ?? '#'}
        className={isActive ? styles.linkActive : styles.link}
        aria-current={isActive ? 'page' : undefined}
      >
        <SectionNavMark item={item} />
        {item.text}
      </Link>
    </li>
  );
}

const getStyles = (theme: GrafanaTheme2) => {
  const row = {
    alignItems: 'center',
    borderRadius: theme.shape.radius.default,
    display: 'flex',
    gap: theme.spacing(1),
    padding: theme.spacing(0.75, 1),
  } as const;

  return {
    nav: css({
      padding: theme.spacing(2),
    }),
    group: css({
      marginTop: theme.spacing(2),

      '&:first-child': {
        marginTop: 0,
      },
    }),
    heading: css({
      ...theme.typography.sm,
      color: theme.colors.text.secondary,
      fontWeight: theme.typography.fontWeightRegular,
      margin: theme.spacing(0, 1, 1),
    }),
    list: css({
      listStyle: 'none',
      margin: 0,
      padding: 0,
    }),
    link: css(row, {
      color: theme.colors.text.primary,

      '&:hover': {
        background: theme.colors.action.hover,
        color: theme.colors.text.maxContrast,
      },
    }),
    subheading: css({
      ...theme.typography.bodySmall,
      color: theme.colors.text.secondary,
      fontWeight: theme.typography.fontWeightRegular,
      margin: theme.spacing(1, 1, 0.5),
    }),
    drillMarker: css({
      color: theme.colors.text.secondary,
      marginLeft: 'auto',
    }),
    back: css({
      marginBottom: theme.spacing(1),
    }),
    scopedHeading: css({
      ...theme.typography.h5,
      alignItems: 'center',
      display: 'flex',
      gap: theme.spacing(1),
      margin: theme.spacing(0, 1, 1),
    }),
    more: css({
      marginTop: theme.spacing(0.5),
    }),
    img: css({
      width: theme.spacing(2),
      height: theme.spacing(2),
      objectFit: 'contain',
    }),
    linkActive: css(row, {
      background: theme.colors.action.selected,
      color: theme.colors.text.maxContrast,
    }),
  };
};
