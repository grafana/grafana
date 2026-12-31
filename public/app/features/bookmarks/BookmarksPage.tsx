import { css } from '@emotion/css';

import { type GrafanaTheme2, type NavModelItem } from '@grafana/data';
import { Trans, t } from '@grafana/i18n';
import { EmptyState, useStyles2 } from '@grafana/ui';
import { usePinnedItems } from 'app/core/components/AppChrome/MegaMenu/hooks';
import { NavLandingPageCard } from 'app/core/components/NavLandingPage/NavLandingPageCard';
import { Page } from 'app/core/components/Page/Page';
import { CORE_KINDS } from 'app/core/kinds/coreKinds';
import { NavID, STARRED_ID_PREFIX } from 'app/core/navtree/constants';
import { useNavTree } from 'app/core/navtree/useNavTree';
import { findNavByUrl } from 'app/core/navtree/utils';

export function BookmarksPage() {
  const styles = useStyles2(getStyles);
  const { pinnedItems } = usePinnedItems();
  const navTree = useNavTree();

  const bookmarkedPages = pinnedItems.reduce((acc: NavModelItem[], url) => {
    const item = findNavByUrl(navTree, (itemUrl) => itemUrl === url);
    if (item) {
      acc.push(item);
    }
    return acc;
  }, []);
  // Starred dashboards and folders belong here too: Bookmarks is the one place for what you come back to.
  const bookmarkedUrls = new Set(bookmarkedPages.map((item) => item.url));
  const starred = (navTree.find((item) => item.id === NavID.starred)?.children ?? []).filter(
    (item) => !bookmarkedUrls.has(item.url)
  );
  const validItems = [
    ...bookmarkedPages,
    ...starred.map((item) => ({
      ...item,
      // Starred items' ids are `starred/<search kind>/<uid>`.
      subTitle: item.id?.startsWith(`${STARRED_ID_PREFIX}${CORE_KINDS.folder.searchKind}/`)
        ? t('bookmarks-page.starred-folder', 'Starred folder')
        : t('bookmarks-page.starred-dashboard', 'Starred dashboard'),
    })),
  ];

  return (
    <Page navId="bookmarks">
      <Page.Contents>
        {validItems.length === 0 ? (
          <EmptyState
            variant="call-to-action"
            message={t('bookmarks-page.empty.message', 'It looks like you haven’t bookmarked or starred anything yet')}
          >
            <Trans i18nKey="bookmarks-page.empty.tip">
              Hover over any item in the nav menu and click on the bookmark icon, or star a dashboard or folder, to add
              it here.
            </Trans>
          </EmptyState>
        ) : (
          <section className={styles.grid}>
            {validItems.map((item) => {
              return (
                <NavLandingPageCard
                  key={item.id || item.url}
                  description={item.subTitle}
                  text={item.text}
                  url={item.url ?? ''}
                />
              );
            })}
          </section>
        )}
      </Page.Contents>
    </Page>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  grid: css({
    display: 'grid',
    gap: theme.spacing(3),
    gridTemplateColumns: 'repeat(auto-fill, minmax(300px, 1fr))',
    gridAutoRows: '138px',
    padding: theme.spacing(2, 0),
  }),
});

export default BookmarksPage;
