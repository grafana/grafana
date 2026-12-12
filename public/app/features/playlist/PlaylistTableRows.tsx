import { css, cx } from '@emotion/css';
import { Draggable, type DraggableProvided } from '@hello-pangea/dnd';
import pluralize from 'pluralize';
import { type KeyboardEvent, type ReactNode, useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { type Control, type FieldArrayWithId, type FieldErrors, type UseFormRegister, useWatch } from 'react-hook-form';

import { type GrafanaTheme2, urlUtil } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { Trans, t } from '@grafana/i18n';
import { getBackendSrv } from '@grafana/runtime';
import {
  Button,
  Field,
  Icon,
  IconButton,
  Input,
  LinkButton,
  RadioButtonGroup,
  Spinner,
  Text,
  TextLink,
  Tooltip,
  useStyles2,
  type IconButtonVariant,
  type IconName,
} from '@grafana/ui';
import { TagBadge } from 'app/core/components/TagFilter/TagBadge';

import { type PlaylistSpec } from '../../api/clients/playlist/v1';
import { type DashboardQueryResult } from '../search/service/types';

import {
  addPlaylistCustomViewContext,
  createPlaylistCustomViewToken,
  getPlaylistCustomViewChannelName,
  isPlaylistCustomViewMessage,
} from './customView';
import { type PlaylistItemUI } from './types';
import { itemKey } from './usePlaylistItems';
import { getPlaylistShortLinkUid, isValidInterval, normalizeDashboardViewQueryString } from './utils';

interface Props {
  fields: Array<FieldArrayWithId<PlaylistSpec, 'items'>>;
  dashboards: Record<string, DashboardQueryResult[]>;
  control: Control<PlaylistSpec>;
  register: UseFormRegister<PlaylistSpec>;
  errors: FieldErrors<PlaylistSpec>;
  defaultInterval: string;
  playlistTitle?: string;
  onDelete: (index: number) => void;
  onDuplicate: (index: number) => void;
  onUpdateDashboardView: (index: number, queryString: string) => void;
  onDashboardViewPendingChange: (itemId: string, pending: boolean) => void;
}

export const PlaylistTableRows = ({
  fields,
  dashboards,
  control,
  register,
  errors,
  defaultInterval,
  playlistTitle,
  onDelete,
  onDuplicate,
  onUpdateDashboardView,
  onDashboardViewPendingChange,
}: Props) => {
  const styles = useStyles2(getStyles);
  const globalInterval = useWatch({ control, name: 'interval' }) || defaultInterval;

  if (!fields.length) {
    return (
      <div>
        <em>
          <Trans i18nKey="playlist-edit.form.table-empty">Playlist is empty. Add dashboards below.</Trans>
        </em>
      </div>
    );
  }

  const renderItem = (item: PlaylistItemUI) => {
    let icon: IconName = item.type === 'dashboard_by_tag' ? 'apps' : 'tag-alt';
    const info: ReactNode[] = [];

    const first = item.dashboards?.[0];
    if (!item.dashboards) {
      info.push(<Spinner key="spinner" />);
    } else if (item.type === 'dashboard_by_tag') {
      info.push(<TagBadge key={item.value} label={item.value} removeIcon={false} count={0} />);
      if (!first) {
        icon = 'exclamation-triangle';
        info.push(
          <span key="no-dashboards">
            &nbsp;{' '}
            <span key="info">
              <Trans i18nKey="playlist.playlist-table-rows.no-dashboards-found">No dashboards found</Trans>
            </span>
          </span>
        );
      } else {
        info.push(<span key="info">&nbsp; {pluralize('dashboard', item.dashboards.length, true)}</span>);
      }
    } else if (first) {
      info.push(
        item.dashboards.length > 1 ? (
          <span key="multiple-dashboards">
            &nbsp;{' '}
            <span key="info">
              <Trans
                i18nKey="playlist.playlist-table-rows.multiple-dashboards-found"
                values={{ items: item.value }}
                tOptions={{ interpolation: { escapeValue: false } }}
              >
                Multiple items found: {'{{items}}'}
              </Trans>
            </span>
          </span>
        ) : (
          <span key="info" className={styles.dashboardTitle}>
            <TextLink href={getDashboardUrl(item) ?? first.url} external inline={false}>
              <Text element="p" truncate>
                {first.name ?? item.value}
              </Text>
            </TextLink>
          </span>
        )
      );
    } else {
      icon = 'exclamation-triangle';
      info.push(
        <span key="not-found">
          &nbsp;{' '}
          <span key="info">
            <Trans
              i18nKey="playlist.playlist-table-rows.not-found"
              values={{ items: item.value }}
              tOptions={{ interpolation: { escapeValue: false } }}
            >
              Not found: {'{{items}}'}
            </Trans>
          </span>
        </span>
      );
    }
    return (
      <>
        <Icon name={icon} className={styles.rightMargin} key="icon" />
        {info}
      </>
    );
  };

  return (
    <>
      {fields.map((field, index) => (
        <PlaylistTableRow
          key={field.id}
          field={field}
          dashboards={dashboards[itemKey(field)]}
          control={control}
          register={register}
          index={index}
          playlistTitle={playlistTitle}
          styles={styles}
          renderItem={renderItem}
          onDelete={onDelete}
          onDuplicate={onDuplicate}
          globalInterval={globalInterval}
          intervalInvalid={!!errors.items?.[index]?.interval}
          onUpdateDashboardView={onUpdateDashboardView}
          onDashboardViewPendingChange={onDashboardViewPendingChange}
        />
      ))}
    </>
  );
};

interface RowProps extends Omit<Props, 'fields' | 'dashboards' | 'defaultInterval' | 'errors'> {
  field: FieldArrayWithId<PlaylistSpec, 'items'>;
  dashboards?: DashboardQueryResult[];
  index: number;
  globalInterval: string;
  intervalInvalid: boolean;
  styles: ReturnType<typeof getStyles>;
  renderItem: (item: PlaylistItemUI) => ReactNode;
}

function PlaylistTableRow({
  field,
  dashboards,
  control,
  register,
  index,
  globalInterval,
  intervalInvalid,
  playlistTitle,
  styles,
  renderItem,
  onDelete,
  onDuplicate,
  onUpdateDashboardView,
  onDashboardViewPendingChange,
}: RowProps) {
  const dashboardView = useWatch({ control, name: `items.${index}.dashboardView` });
  const item = { ...field, dashboards, dashboardView: dashboardView?.queryString ? dashboardView : undefined };

  const [optionsOpen, setOptionsOpen] = useState(false);
  const [deleteConfirmationOpen, setDeleteConfirmationOpen] = useState(false);
  const [dashboardStateError, setDashboardStateError] = useState<string>();
  const [resolvingDashboardState, setResolvingDashboardState] = useState(false);
  const [pasteLinkOpen, setPasteLinkOpen] = useState(false);
  const [clearViewConfirmationOpen, setClearViewConfirmationOpen] = useState(false);
  const [dashboardLinkDraft, setDashboardLinkDraft] = useState('');
  const [customViewToken] = useState(createPlaylistCustomViewToken);
  const customViewChannel = useRef<BroadcastChannel | undefined>(undefined);
  const currentIndex = useRef(index);
  const mounted = useRef(true);
  const pendingShortLink = useRef<symbol | undefined>(undefined);
  const optionsId = useId();
  const isTagItem = item.type === 'dashboard_by_tag';
  const dashboardUrl = getDashboardUrl(item);
  const invalidMessage = t(
    'playlist.playlist-table-rows.invalid-interval',
    'Invalid interval. Use a duration such as 30s, 5m or 1h.'
  );
  const intervalHelp = t(
    'playlist.playlist-table-rows.interval-help',
    'Dashboard interval, e.g. 30s, 5m or 1h. Blank uses the playlist interval.'
  );

  useLayoutEffect(() => {
    currentIndex.current = index;
  }, [index]);

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      customViewChannel.current?.close();
      if (pendingShortLink.current) {
        pendingShortLink.current = undefined;
        onDashboardViewPendingChange(field.id, false);
      }
    };
  }, [field.id, onDashboardViewPendingChange]);

  const cancelShortLinkResolution = () => {
    if (pendingShortLink.current) {
      pendingShortLink.current = undefined;
      setResolvingDashboardState(false);
      onDashboardViewPendingChange(field.id, false);
    }
  };

  const closeDashboardLinkEditor = () => {
    cancelShortLinkResolution();
    setDashboardStateError(undefined);
    setDashboardLinkDraft('');
    setPasteLinkOpen(false);
  };

  const configureCustomViewUrl = dashboardUrl
    ? addPlaylistCustomViewContext(dashboardUrl, customViewToken, playlistTitle)
    : undefined;
  const beginCustomViewConfiguration = () => {
    customViewChannel.current?.close();
    const channel = new BroadcastChannel(getPlaylistCustomViewChannelName(customViewToken));
    channel.onmessage = (event) => {
      if (!mounted.current || !isPlaylistCustomViewMessage(event.data) || event.data.token !== customViewToken) {
        return;
      }

      closeDashboardLinkEditor();
      setClearViewConfirmationOpen(false);
      onUpdateDashboardView(currentIndex.current, normalizeDashboardViewQueryString(event.data.queryString) ?? '');
      channel.close();
      window.focus();
    };
    customViewChannel.current = channel;
  };

  const applyDashboardLink = async () => {
    const dashboardLink = dashboardLinkDraft.trim();
    if (!dashboardLink) {
      return;
    }

    setDashboardStateError(undefined);

    const shortLinkUid = getPlaylistShortLinkUid(dashboardLink);
    if (!shortLinkUid) {
      const dashboardState = normalizeDashboardViewQueryString(dashboardLink);
      if (!dashboardState) {
        setDashboardStateError(
          t('playlist.playlist-table-rows.dashboard-state-empty-link', 'This link has no custom dashboard state')
        );
        return;
      }
      onUpdateDashboardView(currentIndex.current, dashboardState);
      closeDashboardLinkEditor();
      return;
    }

    const request = Symbol();
    pendingShortLink.current = request;
    setResolvingDashboardState(true);
    onDashboardViewPendingChange(field.id, true);
    try {
      const shortLink = await getBackendSrv().get<{ path: string }>(
        `/api/short-urls/${encodeURIComponent(shortLinkUid)}`
      );
      if (pendingShortLink.current !== request) {
        return;
      }
      const dashboardState = normalizeDashboardViewQueryString(shortLink.path);
      if (!dashboardState) {
        setDashboardStateError(
          t('playlist.playlist-table-rows.dashboard-state-empty-link', 'This link has no custom dashboard state')
        );
        return;
      }
      onUpdateDashboardView(currentIndex.current, dashboardState);
      closeDashboardLinkEditor();
    } catch {
      if (pendingShortLink.current === request) {
        setDashboardStateError(
          t(
            'playlist.playlist-table-rows.dashboard-state-short-link-error',
            'Could not resolve this short link. Paste the full dashboard URL instead.'
          )
        );
      }
    } finally {
      if (pendingShortLink.current === request) {
        cancelShortLinkResolution();
      }
    }
  };

  return (
    <Draggable draggableId={field.id} index={index}>
      {(provided: DraggableProvided) => (
        <div
          className={cx(styles.row, optionsOpen && styles.selectedRow, intervalInvalid && styles.rowInvalid)}
          ref={provided.innerRef}
          {...provided.draggableProps}
          role="row"
        >
          <div
            className={styles.itemInfo}
            role="cell"
            aria-label={t(
              'playlist.playlist-table-rows.aria-label-playlist-item',
              'Playlist item, {{itemType}}, {{itemValue}}',
              { itemType: item.type, itemValue: item.value, interpolation: { escapeValue: false } }
            )}
          >
            {renderItem(item)}
          </div>
          <div className={styles.rowActions}>
            {!optionsOpen && item.dashboardView && (
              <Text variant="bodySmall" color="secondary">
                <Trans i18nKey="playlist.playlist-table-rows.dashboard-state-summary">Custom view</Trans>
              </Text>
            )}
            <Tooltip
              content={intervalInvalid ? invalidMessage : intervalHelp}
              theme={intervalInvalid ? 'error' : 'info'}
              placement="top"
            >
              {/* Tooltip overrides its child's ref, which would drop the one react-hook-form registers. */}
              <div>
                {intervalInvalid && (
                  <span id={`${field.id}-interval-message`} hidden>
                    {invalidMessage}
                  </span>
                )}
                <Input
                  aria-describedby={intervalInvalid ? `${field.id}-interval-message` : undefined}
                  width={16}
                  type="text"
                  prefix={<Icon name="clock-nine" />}
                  {...register(`items.${index}.interval`, {
                    setValueAs: (value: string) => value.trim(),
                    validate: (value) => !value || isValidInterval(value) || invalidMessage,
                  })}
                  defaultValue={field.interval ?? ''}
                  placeholder={t('playlist.playlist-table-rows.interval-placeholder', 'Default ({{interval}})', {
                    interval: globalInterval,
                  })}
                  invalid={intervalInvalid}
                  suffix={
                    intervalInvalid ? <Icon name="exclamation-circle" className={styles.invalidIcon} /> : undefined
                  }
                  aria-label={t('playlist.playlist-table-rows.aria-label-item-interval', 'Interval for {{itemValue}}', {
                    itemValue: item.value,
                  })}
                />
              </div>
            </Tooltip>
            <PlaylistActionIconButton
              name="copy"
              label={t('playlist.playlist-table-rows.duplicate-item', 'Duplicate playlist item')}
              tooltip={t('playlist.playlist-table-rows.duplicate-item-tooltip', 'Duplicate')}
              triggerClassName={styles.iconAction}
              buttonClassName={styles.duplicateButton}
              onClick={() => onDuplicate(index)}
            />
            <PlaylistActionIconButton
              name="cog"
              label={t('playlist.playlist-table-rows.settings', 'Settings')}
              variant={optionsOpen ? 'primary' : 'secondary'}
              expanded={optionsOpen}
              controls={optionsId}
              triggerClassName={styles.iconAction}
              buttonClassName={styles.settingsButton}
              onClick={() => {
                if (optionsOpen && pendingShortLink.current) {
                  closeDashboardLinkEditor();
                }
                setOptionsOpen(!optionsOpen);
              }}
            />
            <div className={styles.deleteAction}>
              {deleteConfirmationOpen ? (
                <div className={styles.deleteConfirmation}>
                  <Button autoFocus fill="text" size="sm" onClick={() => setDeleteConfirmationOpen(false)}>
                    <Trans i18nKey="playlist-edit.form.table-cancel-delete">Cancel</Trans>
                  </Button>
                  <Button
                    size="sm"
                    variant="destructive"
                    onClick={() => {
                      cancelShortLinkResolution();
                      onDelete(index);
                    }}
                  >
                    <Trans i18nKey="playlist-edit.form.table-confirm-delete">Delete</Trans>
                  </Button>
                </div>
              ) : (
                <PlaylistActionIconButton
                  name="trash-alt"
                  label={t('playlist-edit.form.table-delete', 'Delete playlist item')}
                  tooltip={t('playlist.playlist-table-rows.delete-item-tooltip', 'Delete')}
                  variant="destructive"
                  buttonClassName={styles.deleteButton}
                  testId={selectors.pages.PlaylistForm.itemDelete}
                  triggerClassName={styles.iconAction}
                  onClick={() => setDeleteConfirmationOpen(true)}
                />
              )}
            </div>
            <div {...provided.dragHandleProps} aria-label={t('playlist-edit.form.table-drag', 'Reorder playlist item')}>
              <Icon
                title={t('playlist-edit.form.table-drag', 'Reorder playlist item')}
                name="draggabledots"
                size="md"
              />
            </div>
          </div>
          {optionsOpen && isTagItem && (
            <div className={styles.tagOptions} id={optionsId}>
              <TagStackSettings
                item={item}
                onClearDashboardView={() => onUpdateDashboardView(currentIndex.current, '')}
                styles={styles}
              />
            </div>
          )}
          {optionsOpen && !isTagItem && (
            <div className={styles.options} id={optionsId}>
              <Field
                noMargin
                label={t('playlist.playlist-table-rows.custom-view-label', 'Custom view')}
                invalid={!!dashboardStateError}
                error={dashboardStateError}
                loading={resolvingDashboardState}
              >
                <div className={styles.customViewEditor}>
                  {!clearViewConfirmationOpen && (
                    <div className={styles.customViewActions}>
                      <RadioButtonGroup
                        aria-label={t('playlist.playlist-table-rows.custom-view-method', 'Custom view method')}
                        options={[
                          { label: t('playlist.playlist-table-rows.manual-view', 'On dashboard'), value: false },
                          {
                            label: t(
                              'playlist.playlist-table-rows.paste-dashboard-link',
                              'Paste a link to this dashboard'
                            ),
                            value: true,
                          },
                        ]}
                        value={pasteLinkOpen}
                        onChange={(pasteLink) => {
                          closeDashboardLinkEditor();
                          if (pasteLink) {
                            customViewChannel.current?.close();
                          }
                          setPasteLinkOpen(pasteLink);
                        }}
                      />
                      {!pasteLinkOpen && (
                        <LinkButton
                          size="md"
                          variant="secondary"
                          href={configureCustomViewUrl ?? ''}
                          target="_blank"
                          rel="noreferrer"
                          disabled={!configureCustomViewUrl}
                          onClick={beginCustomViewConfiguration}
                        >
                          <Trans i18nKey="playlist.playlist-table-rows.configure-view">Configure</Trans>
                        </LinkButton>
                      )}
                    </div>
                  )}
                  {pasteLinkOpen && !clearViewConfirmationOpen && (
                    <div className={styles.dashboardLinkEditor}>
                      <Input
                        autoFocus
                        type="text"
                        value={dashboardLinkDraft}
                        placeholder={t(
                          'playlist.playlist-table-rows.dashboard-state-placeholder',
                          'Paste dashboard link'
                        )}
                        title={t(
                          'playlist.playlist-table-rows.dashboard-state-title',
                          'Paste a link to this dashboard or enter its URL state'
                        )}
                        aria-label={t(
                          'playlist.playlist-table-rows.aria-label-item-dashboard-state',
                          'Dashboard state for {{itemValue}}',
                          { itemValue: item.value }
                        )}
                        loading={resolvingDashboardState}
                        onChange={(event) => {
                          cancelShortLinkResolution();
                          setDashboardStateError(undefined);
                          setDashboardLinkDraft(event.currentTarget.value);
                        }}
                        onKeyDown={(event: KeyboardEvent<HTMLInputElement>) => {
                          if (event.key === 'Escape') {
                            event.preventDefault();
                            closeDashboardLinkEditor();
                            return;
                          }
                          if (event.key === 'Enter') {
                            event.preventDefault();
                            if (!resolvingDashboardState) {
                              void applyDashboardLink();
                            }
                          }
                        }}
                      />
                      <Button size="md" variant="secondary" onClick={closeDashboardLinkEditor}>
                        <Trans i18nKey="playlist.playlist-table-rows.cancel-dashboard-link">Cancel</Trans>
                      </Button>
                      <Button
                        size="md"
                        disabled={!dashboardLinkDraft.trim() || resolvingDashboardState}
                        onClick={applyDashboardLink}
                      >
                        <Trans i18nKey="playlist.playlist-table-rows.apply-dashboard-link">Apply</Trans>
                      </Button>
                    </div>
                  )}
                  <div className={styles.customViewStatus}>
                    {clearViewConfirmationOpen ? (
                      <div className={styles.clearViewConfirmation}>
                        <Text variant="bodySmall">
                          <Trans i18nKey="playlist.playlist-table-rows.confirm-clear-view">Clear custom view?</Trans>
                        </Text>
                        <Button fill="text" size="md" onClick={() => setClearViewConfirmationOpen(false)}>
                          <Trans i18nKey="playlist.playlist-table-rows.cancel-clear-view">Cancel</Trans>
                        </Button>
                        <Button
                          size="md"
                          variant="destructive"
                          onClick={() => {
                            setClearViewConfirmationOpen(false);
                            setDashboardStateError(undefined);
                            setDashboardLinkDraft('');
                            setPasteLinkOpen(false);
                            onUpdateDashboardView(currentIndex.current, '');
                          }}
                        >
                          <Trans i18nKey="playlist.playlist-table-rows.confirm-clear-view-action">Clear</Trans>
                        </Button>
                      </div>
                    ) : (
                      <>
                        <Text variant="bodySmall" color="secondary">
                          {item.dashboardView ? (
                            <Tooltip
                              placement="top-start"
                              content={
                                <CustomViewTooltipContent
                                  queryString={item.dashboardView.queryString}
                                  styles={styles}
                                />
                              }
                            >
                              <button
                                type="button"
                                className={styles.configuredStatus}
                                aria-label={t(
                                  'playlist.playlist-table-rows.show-custom-view-options',
                                  'Show custom view options'
                                )}
                              >
                                <Icon name="check-circle" size="sm" />
                                <span className={styles.configuredStatusText}>
                                  {t('playlist.playlist-table-rows.custom-view-configured', 'Configured')}
                                </span>
                              </button>
                            </Tooltip>
                          ) : (
                            t('playlist.playlist-table-rows.custom-view-default', 'Uses dashboard defaults')
                          )}
                        </Text>
                        {item.dashboardView && (
                          <PlaylistActionIconButton
                            name="times"
                            label={t('playlist.playlist-table-rows.clear-view', 'Clear custom view')}
                            triggerClassName={styles.iconAction}
                            buttonClassName={styles.customViewIconButton}
                            disabled={resolvingDashboardState}
                            onClick={() => setClearViewConfirmationOpen(true)}
                          />
                        )}
                      </>
                    )}
                  </div>
                </div>
              </Field>
            </div>
          )}
        </div>
      )}
    </Draggable>
  );
}

interface TagStackSettingsProps {
  item: PlaylistItemUI;
  onClearDashboardView: () => void;
  styles: ReturnType<typeof getStyles>;
}

function TagStackSettings({ item, onClearDashboardView, styles }: TagStackSettingsProps) {
  const dashboards = item.dashboards;

  return (
    <>
      <div className={styles.tagStackDetails}>
        {item.dashboardView && (
          <div className={styles.tagCustomViewNotice}>
            <Icon name="info-circle" />
            <div>
              <Text variant="bodySmall" weight="medium">
                <Trans i18nKey="playlist.playlist-table-rows.tag-stack-shared-view-title">Shared custom view</Trans>
              </Text>
              <Text variant="bodySmall" color="secondary">
                <Trans i18nKey="playlist.playlist-table-rows.tag-stack-shared-view-description">
                  This existing view applies to every dashboard in the group.
                </Trans>
              </Text>
            </div>
            <Button fill="text" size="sm" onClick={onClearDashboardView}>
              <Trans i18nKey="playlist.playlist-table-rows.tag-stack-clear-shared-view">Clear custom view</Trans>
            </Button>
          </div>
        )}
        <div className={styles.tagStackHeading}>
          <div>
            <Text variant="bodySmall" weight="medium">
              {dashboards ? (
                <Trans
                  i18nKey="playlist.playlist-table-rows.tag-stack-title"
                  count={dashboards.length}
                  tOptions={{
                    defaultValue_one: '{{count}} dashboard currently matches',
                    defaultValue_other: '{{count}} dashboards currently match',
                  }}
                >
                  {'{{count}}'} dashboards currently match
                </Trans>
              ) : (
                <Trans i18nKey="playlist.playlist-table-rows.tag-stack-loading">Loading matching dashboards…</Trans>
              )}
            </Text>
            <Text variant="bodySmall" color="secondary">
              <Trans i18nKey="playlist.playlist-table-rows.tag-stack-description">
                This group updates automatically as dashboards gain or lose the tag.
              </Trans>
            </Text>
          </div>
          <Text variant="bodySmall" color="secondary">
            <Trans i18nKey="playlist.playlist-table-rows.tag-stack-interval-help">
              The interval applies to each dashboard in the group.
            </Trans>
          </Text>
        </div>
        {dashboards?.length ? (
          <ol
            className={styles.tagDashboardList}
            aria-label={t('playlist.playlist-table-rows.tag-stack-dashboard-list', 'Dashboards in this tag group')}
          >
            {dashboards.map((dashboard, dashboardIndex) => (
              <li className={styles.tagDashboard} key={`${dashboard.url}/${dashboardIndex}`}>
                <span className={styles.tagDashboardIndex}>{dashboardIndex + 1}</span>
                <TextLink href={dashboard.url} external inline={false}>
                  <Text element="span" truncate>
                    {dashboard.name ?? dashboard.url}
                  </Text>
                </TextLink>
              </li>
            ))}
          </ol>
        ) : dashboards ? (
          <Text variant="bodySmall" color="secondary">
            <Trans i18nKey="playlist.playlist-table-rows.tag-stack-empty">
              No dashboards currently match this tag.
            </Trans>
          </Text>
        ) : null}
      </div>
    </>
  );
}

interface CustomViewTooltipContentProps {
  queryString: string;
  styles: ReturnType<typeof getStyles>;
}

function CustomViewTooltipContent({ queryString, styles }: CustomViewTooltipContentProps) {
  const params = new URLSearchParams(queryString);
  const from = params.get('from');
  const to = params.get('to');
  const variables = new Map<string, string[]>();
  const options: Array<[string, string]> = [];

  params.forEach((value, key) => {
    if (key.startsWith('var-')) {
      const name = key.slice(4);
      variables.set(name, [...(variables.get(name) ?? []), value]);
    } else if (key !== 'from' && key !== 'to') {
      options.push([key, value]);
    }
  });

  return (
    <div className={styles.customViewTooltip}>
      <Text variant="bodySmall" weight="medium">
        <Trans i18nKey="playlist.playlist-table-rows.custom-view-tooltip-title">Custom view options</Trans>
      </Text>
      {(from || to) && (
        <CustomViewTooltipRow
          label={t('playlist.playlist-table-rows.custom-view-time-range', 'Time range')}
          value={`${from ?? t('playlist.playlist-table-rows.custom-view-default-time', 'Dashboard default')} → ${
            to ?? t('playlist.playlist-table-rows.custom-view-default-time', 'Dashboard default')
          }`}
          styles={styles}
        />
      )}
      {[...variables].map(([name, values]) => (
        <CustomViewTooltipRow
          key={`variable-${name}`}
          label={t('playlist.playlist-table-rows.custom-view-variable', 'Variable: {{name}}', { name })}
          value={values.join(', ')}
          styles={styles}
        />
      ))}
      {options.map(([name, value], index) => (
        <CustomViewTooltipRow key={`option-${name}-${index}`} label={name} value={value} styles={styles} />
      ))}
    </div>
  );
}

interface CustomViewTooltipRowProps {
  label: string;
  value: string;
  styles: ReturnType<typeof getStyles>;
}

function CustomViewTooltipRow({ label, value, styles }: CustomViewTooltipRowProps) {
  return (
    <div className={styles.customViewTooltipRow}>
      <span className={styles.customViewTooltipLabel}>{label}</span>
      <span>{value}</span>
    </div>
  );
}

function getDashboardUrl(item: PlaylistItemUI): string | undefined {
  const dashboard = item.dashboards?.length === 1 ? item.dashboards[0] : undefined;
  if (!dashboard) {
    return undefined;
  }

  return urlUtil.renderUrl(dashboard.url.split('?')[0], {
    ...urlUtil.parseKeyValue(dashboard.url.split('?')[1] ?? ''),
    ...urlUtil.parseKeyValue(normalizeDashboardViewQueryString(item.dashboardView?.queryString) ?? ''),
  });
}

interface PlaylistActionIconButtonProps {
  name: IconName;
  label: string;
  tooltip?: string;
  onClick: () => void;
  triggerClassName: string;
  buttonClassName?: string;
  variant?: IconButtonVariant;
  expanded?: boolean;
  controls?: string;
  testId?: string;
  disabled?: boolean;
}

function PlaylistActionIconButton({
  name,
  label,
  tooltip,
  onClick,
  triggerClassName,
  buttonClassName,
  variant,
  expanded,
  controls,
  testId,
  disabled,
}: PlaylistActionIconButtonProps) {
  const [tooltipOpen, setTooltipOpen] = useState(false);

  return (
    <div
      className={triggerClassName}
      onMouseEnter={() => setTooltipOpen(true)}
      onMouseLeave={() => setTooltipOpen(false)}
      onFocusCapture={() => setTooltipOpen(true)}
      onBlurCapture={() => setTooltipOpen(false)}
    >
      <Tooltip content={tooltip ?? label} placement="top" show={tooltipOpen}>
        <IconButton
          name={name}
          size="md"
          variant={variant}
          className={buttonClassName}
          aria-label={label}
          aria-expanded={expanded}
          aria-controls={controls}
          data-testid={testId}
          disabled={disabled}
          onClick={() => {
            setTooltipOpen(false);
            onClick();
          }}
        />
      </Tooltip>
    </div>
  );
}

function getStyles(theme: GrafanaTheme2) {
  return {
    row: css({
      padding: theme.spacing(1),
      background: theme.colors.background.secondary,
      borderRadius: theme.shape.radius.default,
      display: 'grid',
      gridTemplateColumns: 'minmax(0, 1fr) auto',
      columnGap: theme.spacing(1),
      alignItems: 'center',
      marginBottom: theme.spacing(0.5),

      border: `1px solid ${theme.colors.border.medium}`,
      '&:hover': {
        border: `1px solid ${theme.colors.border.strong}`,
      },
      [theme.breakpoints.down('sm')]: {
        gridTemplateColumns: 'minmax(0, 1fr)',
      },
    }),
    selectedRow: css({
      boxShadow: `inset 2px 0 ${theme.visualization.getColorByName('orange')}`,
    }),
    rowInvalid: css({
      borderColor: theme.colors.error.border,
      '&:hover': { borderColor: theme.colors.error.border },
    }),
    invalidIcon: css({
      color: theme.colors.error.text,
    }),
    rightMargin: css({
      marginRight: '5px',
    }),
    itemInfo: css({
      alignItems: 'center',
      display: 'flex',
      minWidth: 0,
    }),
    dashboardTitle: css({
      flex: 1,
      minWidth: 0,
      overflow: 'hidden',
      '& > a': {
        alignItems: 'baseline',
        display: 'flex',
        maxWidth: '100%',
        width: 'fit-content',
      },
      '& p': {
        minWidth: 0,
      },
      '& svg': {
        flexShrink: 0,
        transform: 'translateY(2px)',
        [theme.breakpoints.down('md')]: {
          display: 'none',
        },
      },
    }),
    rowActions: css({
      alignItems: 'center',
      display: 'flex',
      gap: theme.spacing(0.5),
      [theme.breakpoints.down('sm')]: {
        justifyContent: 'flex-end',
      },
    }),
    iconAction: css({
      alignItems: 'center',
      display: 'flex',
      '& svg': {
        // Keep the button as one uninterrupted tooltip trigger when the pointer
        // moves from its hit area onto the decorative icon.
        pointerEvents: 'none',
      },
    }),
    settingsButton: css({
      '& svg': {
        transform: 'translateY(1px)',
      },
    }),
    duplicateButton: css({
      '& svg': {
        transform: 'translateY(1px)',
      },
    }),
    deleteAction: css({
      alignItems: 'center',
      borderLeft: `1px solid ${theme.colors.border.weak}`,
      display: 'flex',
      minHeight: theme.spacing(3),
      padding: theme.spacing(0, 0.5, 0, 1),
    }),
    deleteButton: css({
      margin: 0,
    }),
    deleteConfirmation: css({
      alignItems: 'center',
      display: 'flex',
      gap: theme.spacing(0.5),
    }),
    customViewEditor: css({
      display: 'grid',
      gap: theme.spacing(0.5),
    }),
    customViewActions: css({
      alignItems: 'center',
      display: 'flex',
      flexWrap: 'wrap',
      gap: theme.spacing(0.5),
      minHeight: theme.spacing(4),
    }),
    customViewStatus: css({
      alignItems: 'center',
      display: 'flex',
      gap: theme.spacing(0.5),
      minHeight: theme.spacing(4),
      transform: 'translateY(1px)',
    }),
    customViewIconButton: css({
      height: theme.spacing(4),
      margin: 0,
      width: theme.spacing(4),
    }),
    clearViewConfirmation: css({
      alignItems: 'center',
      display: 'flex',
      gap: theme.spacing(0.5),
    }),
    configuredStatus: css({
      alignItems: 'center',
      background: 'transparent',
      border: 0,
      color: 'inherit',
      cursor: 'help',
      display: 'inline-flex',
      font: 'inherit',
      gap: theme.spacing(0.5),
      padding: 0,
      transform: 'translateY(1px)',
      '&:focus-visible': {
        borderRadius: theme.shape.radius.default,
        outline: `2px solid ${theme.colors.primary.border}`,
        outlineOffset: 2,
      },
    }),
    configuredStatusText: css({
      borderBottom: `1px dotted ${theme.colors.text.secondary}`,
    }),
    dashboardLinkEditor: css({
      alignItems: 'center',
      display: 'grid',
      gap: theme.spacing(0.5),
      gridTemplateColumns: 'minmax(0, 1fr) auto auto',
      [theme.breakpoints.down('sm')]: {
        gridTemplateColumns: 'minmax(0, 1fr) auto auto',
      },
    }),
    customViewTooltip: css({
      display: 'grid',
      gap: theme.spacing(0.5),
      minWidth: 220,
      padding: theme.spacing(0.5),
    }),
    customViewTooltipRow: css({
      display: 'grid',
      gap: theme.spacing(1),
      gridTemplateColumns: 'minmax(88px, auto) minmax(0, 1fr)',
    }),
    customViewTooltipLabel: css({
      color: theme.colors.text.secondary,
    }),
    tagOptions: css({
      display: 'grid',
      gridColumn: '1 / -1',
      gridTemplateColumns: 'minmax(0, 1fr)',
      gap: theme.spacing(2),
      marginTop: theme.spacing(1.5),
      [theme.breakpoints.down('sm')]: {
        gridTemplateColumns: 'minmax(0, 1fr)',
      },
    }),
    tagStackDetails: css({
      display: 'grid',
      gap: theme.spacing(1),
      minWidth: 0,
    }),
    tagCustomViewNotice: css({
      alignItems: 'center',
      background: theme.colors.background.primary,
      borderRadius: theme.shape.radius.default,
      display: 'grid',
      gap: theme.spacing(1),
      gridTemplateColumns: 'auto minmax(0, 1fr) auto',
      padding: theme.spacing(0.5, 1),
      '& > div': {
        display: 'grid',
      },
      [theme.breakpoints.down('sm')]: {
        alignItems: 'start',
        gridTemplateColumns: 'auto minmax(0, 1fr)',
        '& > button': {
          gridColumn: '2',
          justifySelf: 'start',
        },
      },
    }),
    tagStackHeading: css({
      alignItems: 'end',
      display: 'flex',
      flexWrap: 'wrap',
      gap: theme.spacing(2),
      justifyContent: 'space-between',
      '& > div': {
        display: 'grid',
      },
      [theme.breakpoints.down('sm')]: {
        alignItems: 'start',
        flexDirection: 'column',
        gap: theme.spacing(0.5),
      },
    }),
    tagDashboardList: css({
      display: 'grid',
      gap: theme.spacing(0.25),
      listStyle: 'none',
      margin: 0,
      maxHeight: 176,
      overflowY: 'auto',
      padding: 0,
    }),
    tagDashboard: css({
      alignItems: 'center',
      background: theme.colors.background.primary,
      borderRadius: theme.shape.radius.default,
      display: 'grid',
      gap: theme.spacing(1),
      gridTemplateColumns: '24px minmax(0, 1fr)',
      minHeight: theme.spacing(4),
      padding: theme.spacing(0.5, 1),
      '& > a': {
        alignItems: 'baseline',
        display: 'flex',
        minWidth: 0,
        width: 'fit-content',
      },
      '& > a > span': {
        minWidth: 0,
      },
    }),
    tagDashboardIndex: css({
      color: theme.colors.text.secondary,
      fontSize: theme.typography.bodySmall.fontSize,
      textAlign: 'right',
    }),
    options: css({
      display: 'grid',
      gridColumn: '1 / -1',
      gridTemplateColumns: 'minmax(0, 1fr)',
      gap: theme.spacing(2),
      marginTop: theme.spacing(1.5),
      [theme.breakpoints.down('sm')]: {
        gridTemplateColumns: 'minmax(0, 1fr)',
      },
    }),
  };
}
