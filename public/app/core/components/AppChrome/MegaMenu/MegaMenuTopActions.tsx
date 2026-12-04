import { css } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';
import { useStyles2 } from '@grafana/ui';

import { QuickAdd } from '../QuickAdd/QuickAdd';
import { TopSearchBarCommandPaletteTrigger } from '../TopBar/TopSearchBarCommandPaletteTrigger';

export function MegaMenuTopActions() {
  const styles = useStyles2(getStyles);

  return (
    <div className={styles.container}>
      <div className={styles.search}>
        <TopSearchBarCommandPaletteTrigger fullWidth />
      </div>
      <div className={styles.new}>
        <QuickAdd inMenu />
      </div>
    </div>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  container: css({
    alignItems: 'center',
    display: 'flex',
    flexShrink: 0,
    gap: theme.spacing(1),
    // Puts the search icon over the navigation icons, which start inside the pinned box's margin, and New over the
    // expand arrows at the other end
    padding: theme.spacing(1, 1.25, 0.5, 1.375),
  }),
  // Keeps New at the right edge, with the search box taking all the space between
  new: css({
    display: 'flex',
    flexShrink: 0,
    marginLeft: 'auto',
  }),
  search: css({
    display: 'flex',
    flex: 1,
    minWidth: 0,
  }),
});
