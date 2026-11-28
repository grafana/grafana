import { css } from '@emotion/css';
import { useState } from 'react';

import { type GrafanaTheme2, type NavModelItem } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Button, Icon, Link, useStyles2 } from '@grafana/ui';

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

function SectionNavGroup({ group, activeId }: { group: NavModelItem; activeId?: string }) {
  const styles = useStyles2(getStyles);
  const [expanded, setExpanded] = useState(false);
  const items = group.children ?? [];
  const collapsible = items.length > SECTION_NAV_GROUP_LIMIT;
  // The current page stays listed whatever the fold, so the panel always shows where you are
  const visible =
    collapsible && !expanded
      ? items.filter((item, index) => index < SECTION_NAV_GROUP_LIMIT || item.id === activeId)
      : items;
  const hidden = items.length - visible.length;

  return (
    <div className={styles.group}>
      <h2 className={styles.heading}>{group.text}</h2>
      <ul className={styles.list}>
        {visible.map((item) => (
          <SectionNavLink key={item.id ?? item.url} item={item} isActive={item.id === activeId} />
        ))}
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

function SectionNavLink({ item, isActive }: { item: NavModelItem; isActive: boolean }) {
  const styles = useStyles2(getStyles);

  return (
    <li>
      <Link
        href={item.url ?? '#'}
        className={isActive ? styles.linkActive : styles.link}
        aria-current={isActive ? 'page' : undefined}
      >
        {item.img ? (
          <img className={styles.img} src={item.img} alt="" />
        ) : (
          item.icon && <Icon name={item.icon} size="md" />
        )}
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
