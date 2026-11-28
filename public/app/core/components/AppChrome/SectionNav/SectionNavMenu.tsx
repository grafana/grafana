import { css } from '@emotion/css';
import { Fragment, type ReactNode, useState } from 'react';

import { type GrafanaTheme2, type NavModelItem } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Dropdown, Icon, Menu, useStyles2 } from '@grafana/ui';
import { getFocusStyles } from '@grafana/ui/internal';

import { isNavContainer } from './SectionNav';

interface Props {
  label: string;
  groups: NavModelItem[];
  activeId?: string;
  /** Wraps the dropdown, for something that belongs with it inside the same panel (the search box) */
  wrap?: (menu: ReactNode) => ReactNode;
}

interface MenuGroup {
  id: string;
  label: string;
  items: NavModelItem[];
}

// The menu is one level deep. A plugin's pages become groups of their own, named after the plugin and the
// section, so the headings of the panel survive
const visibleChildren = (item: NavModelItem) => (item.children ?? []).filter((child) => !child.hideFromTabs);

function toMenuGroups(group: NavModelItem): MenuGroup[] {
  const groupId = group.id ?? group.text;
  const plain = visibleChildren(group).filter((item) => !isNavContainer(item));
  const result: MenuGroup[] = [{ id: groupId, label: group.text, items: plain }];
  for (const container of visibleChildren(group).filter(isNavContainer)) {
    const own = visibleChildren(container).filter((item) => !isNavContainer(item));
    if (own.length > 0) {
      result.push({ id: `${groupId}/${container.id}`, label: container.text, items: own });
    }
    for (const heading of visibleChildren(container).filter(isNavContainer)) {
      result.push({
        id: `${groupId}/${container.id}/${heading.id}`,
        label: `${container.text} · ${heading.text}`,
        items: visibleChildren(heading),
      });
    }
  }
  return result.filter((menuGroup) => menuGroup.items.length > 0);
}

export function SectionNavMenu({ label, groups, activeId, wrap }: Props) {
  const styles = useStyles2(getStyles);
  const [isOpen, setIsOpen] = useState(false);
  const menuGroups = groups.flatMap(toMenuGroups);
  const active = menuGroups.flatMap((group) => group.items).find((item) => item.id === activeId);

  const menu = (
    <Menu ariaLabel={label}>
      {menuGroups.map((group, index) => (
        <Fragment key={group.id}>
          {index > 0 && <Menu.Divider />}
          <Menu.Group label={group.label}>
            {group.items.map((item) => (
              <Menu.Item
                key={item.id ?? item.url}
                url={item.url}
                label={item.text}
                icon={item.icon}
                active={item.id === activeId}
              />
            ))}
          </Menu.Group>
        </Fragment>
      ))}
    </Menu>
  );

  const dropdown = (
    <Dropdown overlay={menu} placement="bottom-start" onVisibleChange={setIsOpen}>
      <button type="button" className={styles.trigger} aria-haspopup="menu" aria-expanded={isOpen}>
        <span className={styles.text}>
          <span className={styles.section}>{t('navigation.section-nav-menu.label', 'Menu')}</span>
          {active && <span className={styles.current}>{active.text}</span>}
        </span>
        <Icon name={isOpen ? 'angle-up' : 'angle-down'} />
      </button>
    </Dropdown>
  );

  return wrap ? wrap(dropdown) : dropdown;
}

const getStyles = (theme: GrafanaTheme2) => ({
  trigger: css({
    alignItems: 'center',
    background: theme.colors.background.primary,
    border: `1px solid ${theme.colors.border.weak}`,
    borderRadius: theme.shape.radius.default,
    color: theme.colors.text.primary,
    cursor: 'pointer',
    display: 'flex',
    gap: theme.spacing(1),
    justifyContent: 'space-between',
    padding: theme.spacing(1, 1.5),
    textAlign: 'left',
    width: '100%',

    '&:hover': {
      background: theme.colors.action.hover,
    },

    '&:focus-visible': getFocusStyles(theme),
  }),
  text: css({
    alignItems: 'baseline',
    display: 'flex',
    flexWrap: 'wrap',
    gap: theme.spacing(0, 1),
    minWidth: 0,
  }),
  section: css({
    fontWeight: theme.typography.fontWeightMedium,
  }),
  current: css({
    color: theme.colors.text.secondary,
    overflow: 'hidden',
    textOverflow: 'ellipsis',
    whiteSpace: 'nowrap',
  }),
});
