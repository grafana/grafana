import { css } from '@emotion/css';
import { cloneDeep } from 'lodash';

import { type GrafanaTheme2, type NavModelItem } from '@grafana/data';
import { Menu, MenuItem, useStyles2 } from '@grafana/ui';

import { enrichWithInteractionTracking } from '../MegaMenu/utils';

export interface TopNavBarMenuProps {
  node: NavModelItem;
  /** A further line under the node's sub title in the header. */
  detail?: string;
  children?: React.ReactNode;
}

export function TopNavBarMenu({ node: nodePlain, detail, children }: TopNavBarMenuProps) {
  const styles = useStyles2(getStyles);
  const node = enrichWithInteractionTracking(cloneDeep(nodePlain), false);

  if (!node) {
    return null;
  }

  return (
    <Menu
      header={
        // this is needed to prevent bubbling the event to `Menu` and then closing when highlighting header text
        // see https://github.com/jsx-eslint/eslint-plugin-jsx-a11y/blob/main/docs/rules/no-static-element-interactions.md#case-the-event-handler-is-only-being-used-to-capture-bubbled-events
        // eslint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-static-element-interactions
        <div onClick={(e) => e.stopPropagation()} className={styles.header}>
          <div>{node.text}</div>
          {node.subTitle && <div className={styles.subTitle}>{node.subTitle}</div>}
          {detail && <div className={styles.subTitle}>{detail}</div>}
        </div>
      }
    >
      {node.children?.map((item) => (
        <NavMenuItem item={item} key={item.id} />
      ))}
      {children}
    </Menu>
  );
}

/** A menu row for a nav node: a link when it has a url, otherwise a button running its onClick. */
export function NavMenuItem({ item }: { item: NavModelItem }) {
  return item.url ? (
    <MenuItem url={item.url} label={item.text} icon={item.icon} target={item.target} onClick={item.onClick} />
  ) : (
    <MenuItem icon={item.icon} onClick={item.onClick} label={item.text} />
  );
}

const getStyles = (theme: GrafanaTheme2) => {
  return {
    header: css({
      fontSize: theme.typography.h5.fontSize,
      fontWeight: theme.typography.h5.fontWeight,
      padding: theme.spacing(0.5, 1),
      whiteSpace: 'nowrap',
    }),
    subTitle: css({
      color: theme.colors.text.secondary,
      fontSize: theme.typography.bodySmall.fontSize,
    }),
  };
};
