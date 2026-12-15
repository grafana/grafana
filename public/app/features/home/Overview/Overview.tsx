import { css } from '@emotion/css';
import { Fragment, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import Skeleton from 'react-loading-skeleton';
import { useLocation } from 'react-router-dom-v5-compat';

import { type GrafanaTheme2 } from '@grafana/data';
import { Trans, t } from '@grafana/i18n';
import { locationService } from '@grafana/runtime';
import { type IconName, Button, Icon, Stack, Text, Dropdown, Menu, useTheme2, useStyles2 } from '@grafana/ui';
import { useStoredString } from 'app/core/hooks/useStored';

import { ctaClicked } from '../analytics/main';
import { type OverviewSolution } from '../solutions/types';
import { useTeamScope } from '../teamScope/teamScope';

import { GetStarted } from './GetStarted';
import { SolutionGridSkeleton, Solutions } from './Solutions';
import { groupOverviewCards } from './solutionGroups';
import { useGuides } from './useGuides';
import { useOverviewPlacement } from './useOverviewPlacement';

const HOME_OVERVIEW_OPTION_LOCAL_STORAGE_KEY = 'grafana.home.overview.option';

const GET_STARTED_OPTION_VALUE = 'get-started';

interface Option {
  value: string;
  label: string;
  icon?: IconName;
  highlight?: boolean;
  content: ReactNode;
}

interface OverviewProps {
  solutions: OverviewSolution[];
}

/** What differs between an Overview of the whole stack and one kept to what the viewer's teams own. */
interface OverviewMode {
  /** Label of the view that holds every card. */
  allLabel: string;
  /** What that view says when it has no card. */
  allEmpty: string;
  /**
   * Whether solutions are offered for setup. An Overview that offers none has no Available view,
   * and its empty view says why it is empty: it opens on that view rather than on Get started, and
   * stays when it has nothing else to show.
   */
  offersSetup: boolean;
}

// Built per call: t() needs the loaded locale.
function overviewMode(teamScoped: boolean, unread: boolean): OverviewMode {
  if (!teamScoped) {
    return {
      allLabel: t('home.overview.options.all', 'All solutions'),
      allEmpty: t('home.overview.empty.all', 'No solutions were found.'),
      offersSetup: true,
    };
  }
  return {
    // Every card of an Overview kept to the viewer's teams is their own.
    allLabel: t('home.overview.options.own', 'Your solutions'),
    // A card that could not be read is no proof that nothing traces to the teams.
    allEmpty: unread
      ? t(
          'home.overview.empty.ownership-unknown',
          'The Knowledge Graph could not say what your teams own, so there is nothing to show. Reload the page to try again.'
        )
      : t(
          'home.overview.empty.nothing-owned',
          'Nothing on this stack is traced to your teams. A card shows here once a team of yours owns a namespace in the Knowledge Graph, or SLOs carry its name as their team label.'
        ),
    offersSetup: false,
  };
}

export function Overview({ solutions }: OverviewProps) {
  const teamScope = useTeamScope();
  // While the team scope is unknown, so is what the Overview holds: its cards wait, as skeletons.
  const { cards, pendingCount, unread } = useOverviewPlacement(solutions, teamScope.status === 'pending');
  const mode = useMemo(() => overviewMode(teamScope.status === 'on', unread), [teamScope.status, unread]);
  const theme = useTheme2();
  const styles = useStyles2(getStyles);
  const guides = useGuides();
  const groups = useMemo(() => groupOverviewCards(cards), [cards]);
  // Get started is offered while guides load and once any exist; settled-empty guides drop it.
  const guidesOffered = !guides || guides.length > 0;

  const options = useMemo<Option[]>(
    () => [
      {
        value: 'all-solutions',
        label: mode.allLabel,
        content: <Solutions cards={cards} pendingCount={pendingCount} emptyMessage={mode.allEmpty} />,
      },
      {
        value: 'needs-attention',
        label: t('home.overview.options.attention', 'Needs attention'),
        content: (
          <Solutions
            cards={groups.attention}
            pendingCount={pendingCount}
            emptyMessage={t('home.overview.empty.attention', 'No solutions need attention.')}
          />
        ),
      },
      {
        value: 'enabled-solutions',
        label: t('home.overview.options.enabled', 'Enabled solutions'),
        content: (
          <Solutions
            cards={groups.enabled}
            pendingCount={pendingCount}
            emptyMessage={t('home.overview.empty.enabled', 'No enabled solutions with recent activity were found.')}
          />
        ),
      },
      ...(mode.offersSetup
        ? [
            {
              value: 'available-solutions',
              label: t('home.overview.options.available', 'Available solutions'),
              content: (
                <Solutions
                  cards={groups.available}
                  pendingCount={pendingCount}
                  emptyMessage={t('home.overview.empty.available', 'No available solutions to show yet.')}
                />
              ),
            },
          ]
        : []),
      ...(guidesOffered
        ? [
            {
              value: GET_STARTED_OPTION_VALUE,
              label: t('home.overview.options.get-started', 'Get started'),
              icon: 'rocket' as const,
              highlight: true,
              content: <GetStarted guides={guides} />,
            },
          ]
        : []),
    ],
    [cards, pendingCount, groups, guides, guidesOffered, mode]
  );
  const [storedRaw, setStored] = useStoredString(HOME_OVERVIEW_OPTION_LOCAL_STORAGE_KEY, '');
  const settled = pendingCount === 0;
  const anyLive = cards.some((card) => card.kind === 'live');
  // The unset default is computed from settled cards and guides; keep the filter hidden until
  // then so its label never flips (e.g. All solutions → Get started) in front of the user.
  const optionsSettled = settled && guides !== undefined;
  // The unset default is knowable once a live card exists or every input behind it settled; until
  // then nothing renders, since offers painted now could flip to Get started, and Get started
  // painted now could flip to All solutions once guides settle empty.
  const decided = !!storedRaw || anyLive || optionsSettled;
  // Without a live card the default is Get started, unless the Overview offers nothing to set up:
  // its empty view then says why it is empty, which the guides would hide.
  const defaultView = mode.offersSetup && !anyLive && guidesOffered ? GET_STARTED_OPTION_VALUE : options[0].value;
  const option = options.find((o) => o.value === (storedRaw || defaultView)) ?? options[0];

  const ref = useRef<HTMLDivElement>(null);
  const location = useLocation();
  // Handle each hash value once: `options` rebuilds as cards and guides settle, and re-running
  // the match would re-scroll the page and override a filter the user picked in the meantime.
  const handledHash = useRef<string | undefined>(undefined);
  useEffect(() => {
    if (location.hash === handledHash.current) {
      return;
    }
    // Record even without a match so clearing the hash re-arms the same anchor for a later visit.
    handledHash.current = location.hash;
    const match = options.find((o) => o.value === location.hash.slice(1));
    if (match) {
      setStored(match.value);
      ref.current?.scrollIntoView({ behavior: 'smooth' });
    }
  }, [options, location.hash, setStored]);

  const menu = useMemo(
    () => (
      <Menu>
        {options.map(({ value, label, icon, highlight }) => (
          <Fragment key={value}>
            {highlight && <Menu.Divider />}
            <Menu.Item
              icon={icon}
              iconColor={
                highlight
                  ? theme.flags.visualDesignRefresh
                    ? theme.colors.accent.main
                    : theme.visualization.getColorByName('orange')
                  : undefined
              }
              className={highlight ? styles.highlight : undefined}
              label={label}
              onClick={() => {
                setStored(value);
                // The hash is a one-shot deep link and nothing else on this route reads
                // fragments, so an explicit pick clears whatever anchor is present — including
                // typo'd or outdated ones that would otherwise linger looking broken.
                const current = locationService.getLocation();
                if (current.hash) {
                  locationService.replace({ ...current, hash: '' });
                }
                ctaClicked({
                  surface: 'overview',
                  action: 'change_overview_filter',
                  placement: 'menu',
                  solution: value,
                });
              }}
              active={option.value === value}
            />
          </Fragment>
        ))}
      </Menu>
    ),
    [options, option.value, setStored, theme, styles]
  );
  const [open, setOpen] = useState(false);

  // Every placement settled without a card and the guides settled empty: nothing any filter could
  // show, so drop the section instead of a heading over an empty-state message. An Overview that
  // offers nothing to set up stays: its message is why there is no card.
  if (mode.offersSetup && settled && cards.length === 0 && !guidesOffered) {
    return null;
  }

  return (
    <Stack direction="column" gap={2} ref={ref}>
      <Stack direction="row" alignItems="center" justifyContent="space-between" columnGap={2} rowGap={1} wrap="wrap">
        <Text element="h2" variant="h5">
          <Trans i18nKey="home.overview.title">Your observability stack overview</Trans>
        </Text>

        {optionsSettled ? (
          <Dropdown overlay={menu} onVisibleChange={setOpen} placement="bottom-end">
            <Button variant="secondary" size="md">
              <Stack direction="row" alignItems="center" columnGap={1}>
                {option.icon && (
                  <Icon
                    name={option.icon}
                    color={
                      theme.flags.visualDesignRefresh
                        ? theme.colors.accent.main
                        : theme.visualization.getColorByName('orange')
                    }
                  />
                )}
                {option.label}
                <Icon name={open ? 'angle-up' : 'angle-down'} />
              </Stack>
            </Button>
          </Dropdown>
        ) : (
          <Skeleton width={140} height={32} />
        )}
      </Stack>

      {decided ? option.content : <SolutionGridSkeleton count={cards.length + pendingCount} />}
    </Stack>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  highlight: css({
    background: 'none',
    position: 'relative',
    isolation: 'isolate',
    overflow: 'hidden',

    '&::before': {
      content: '""',
      display: 'block',
      position: 'absolute',
      inset: 0,
      background: theme.colors.gradients.brandHorizontal,
      opacity: 0.125,
      pointerEvents: 'none',
      zIndex: -1,
    },
  }),
});
