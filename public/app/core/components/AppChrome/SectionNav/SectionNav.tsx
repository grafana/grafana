import { css, cx } from '@emotion/css';
import { useEffect, useId, useRef, useState } from 'react';

import { type GrafanaTheme2, type NavModelItem } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Button, Icon, Link, useStyles2 } from '@grafana/ui';
import { getFocusStyles } from '@grafana/ui/internal';

interface Props {
  label: string;
  groups: NavModelItem[];
  activeId?: string;
}

export function SectionNav({ label, groups, activeId }: Props) {
  const styles = useStyles2(getStyles);

  return (
    <nav aria-label={label} className={styles.nav}>
      {groups.map((group) => (
        <SectionNavGroup key={group.id ?? group.text} group={group} activeId={activeId} />
      ))}
    </nav>
  );
}

// A group longer than this shows its first items and a way to the rest. Administration's own groups are far
// shorter; this is for the groups that plugins fill, which on a busy stack run to dozens
export const SECTION_NAV_GROUP_LIMIT = 12;

// A link with pages under it and no page of its own. Headings inside it have the same shape
export const isNavContainer = (item: NavModelItem) => !item.url && Boolean(item.children?.length);

const containsId = (item: NavModelItem, id: string | undefined): boolean =>
  id !== undefined && (item.id === id || Boolean(item.children?.some((child) => containsId(child, id))));

export const firstDescendantUrl = (item: NavModelItem): string | undefined =>
  item.url ?? item.children?.map(firstDescendantUrl).find(Boolean);

function SectionNavGroup({ group, activeId }: { group: NavModelItem; activeId?: string }) {
  const styles = useStyles2(getStyles);
  const [expanded, setExpanded] = useState(false);
  const items = group.children ?? [];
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
            <SectionNavDisclosure key={item.id ?? item.text} item={item} activeId={activeId} />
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

// A plugin's pages, shown while the current page is one of them and on request otherwise
function SectionNavDisclosure({ item, activeId }: { item: NavModelItem; activeId?: string }) {
  const styles = useStyles2(getStyles);
  const listId = useId();
  const containsActive = containsId(item, activeId);
  // What the person chose holds until the current page changes, which brings the panel back to showing it
  const [chosen, setChosen] = useState<{ at: string | undefined; open: boolean }>();
  const expanded = chosen && chosen.at === activeId ? chosen.open : containsActive;

  return (
    <li>
      <div className={styles.containerRow}>
        <Link href={firstDescendantUrl(item) ?? '#'} className={cx(styles.link, styles.containerLink)}>
          <SectionNavMark item={item} />
          {item.text}
        </Link>
        <button
          type="button"
          className={styles.toggle}
          aria-expanded={expanded}
          aria-controls={listId}
          aria-label={t('navigation.section-nav.toggle-section', 'Toggle {{name}}', { name: item.text })}
          onClick={() => setChosen({ at: activeId, open: !expanded })}
        >
          <Icon name={expanded ? 'angle-down' : 'angle-right'} />
        </button>
      </div>
      <ul id={listId} className={styles.nested} hidden={!expanded}>
        {expanded && <SectionNavNested items={item.children ?? []} activeId={activeId} />}
      </ul>
    </li>
  );
}

function SectionNavNested({ items, activeId }: { items: NavModelItem[]; activeId?: string }) {
  const styles = useStyles2(getStyles);
  return (
    <>
      {items.map((child) =>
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
    containerRow: css({
      alignItems: 'center',
      display: 'flex',
      gap: theme.spacing(0.5),
    }),
    containerLink: css({
      flex: 1,
      minWidth: 0,
    }),
    toggle: css({
      alignItems: 'center',
      background: 'transparent',
      border: 'none',
      borderRadius: theme.shape.radius.default,
      color: theme.colors.text.secondary,
      cursor: 'pointer',
      display: 'flex',
      padding: theme.spacing(0.75),

      '&:hover': {
        background: theme.colors.action.hover,
        color: theme.colors.text.primary,
      },

      '&:focus-visible': getFocusStyles(theme),
    }),
    nested: css({
      listStyle: 'none',
      margin: theme.spacing(0.5, 0, 0.5, 2),
      padding: 0,
    }),
    subheading: css({
      ...theme.typography.bodySmall,
      color: theme.colors.text.secondary,
      fontWeight: theme.typography.fontWeightRegular,
      margin: theme.spacing(1, 1, 0.5),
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
