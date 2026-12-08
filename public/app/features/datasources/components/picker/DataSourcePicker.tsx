import { css } from '@emotion/css';
import { autoUpdate, offset, size, useFloating } from '@floating-ui/react';
import { useDialog } from '@react-aria/dialog';
import { FocusScope } from '@react-aria/focus';
import { useOverlay } from '@react-aria/overlays';
import { debounce, uniqueId } from 'lodash';
import { useCallback, useEffect, useId, useRef, useState, useMemo } from 'react';
import * as React from 'react';
import { type Observable } from 'rxjs';

import { type DataSourceInstanceListItem, type GrafanaTheme2, type ScopedVars } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { Trans, t } from '@grafana/i18n';
import {
  type FavoriteDatasources,
  getTemplateSrv,
  reportInteraction,
  useDataSourceInstanceList,
  useDataSourceInstanceListItem,
  useFavoriteDatasources,
} from '@grafana/runtime';
import { type DataSourceRef } from '@grafana/schema';
import {
  Button,
  floatingUtils,
  Icon,
  IconButton,
  Input,
  ModalsController,
  Portal,
  ScrollContainer,
  Spinner,
  useStyles2,
} from '@grafana/ui';
import { useKeyNavigationListener } from 'app/features/search/hooks/useSearchKeyboardSelection';

import { DataSourceList } from './DataSourceList';
import { DataSourceLogo, DataSourceLogoPlaceHolder } from './DataSourceLogo';
import { DataSourceModal } from './DataSourceModal';
import { type DataSourceListFilterProps, dataSourceLabel, getListFilters, isDataSourceMatch } from './utils';

export const INTERACTION_EVENT_NAME = 'dashboards_dspicker_clicked';
export const INTERACTION_ITEM = {
  SEARCH: 'search',
  OPEN_DROPDOWN: 'open_dspicker',
  SELECT_DS: 'select_ds',
  OPEN_ADVANCED_DS_PICKER: 'open_advanced_ds_picker',
  CONFIG_NEW_DS_EMPTY_STATE: 'config_new_ds_empty_state',
  TOGGLE_FAVORITE: 'toggle_favorite',
};

export interface DataSourcePickerProps extends DataSourceListFilterProps {
  onChange: (ds: DataSourceInstanceListItem) => void;
  current?: DataSourceInstanceListItem | string | DataSourceRef | null;
  recentlyUsed?: string[];
  hideTextValue?: boolean;
  width?: number;
  inputId?: string;
  noDefault?: boolean;
  disabled?: boolean;
  placeholder?: string;
  invalid?: boolean;
  isLoading?: boolean;
  /** When provided, a clear button is shown while a data source is selected */
  onClear?: () => void;
  /** When provided, used to resolve variable expressions (e.g. section-level datasource variables) */
  scopedVars?: ScopedVars;
  /**
   * Where the picker is rendered, for the datasource_picker_select CUJ. Only needed where the URL
   * doesn't identify the surface (e.g. the dashboard edit pane); otherwise it is derived from the URL.
   */
  journeySurface?: 'variable_editor' | 'annotation_editor';
  filter?: (ds: DataSourceInstanceListItem) => boolean;
}

function getNameOrUid(current: DataSourcePickerProps['current']): string | undefined {
  return (typeof current === 'string' ? current : current?.uid) ?? undefined;
}

/**
 * The legacy `getInstanceSettings` returns a template variable ref with the variable as its uid and name. Keep that,
 * so the picker shows `${ds}` and not the data source it resolves to, and matches the variable entry in the list.
 * Only a ref that interpolation changes is a variable: a data source name can also contain `$`.
 */
function withTemplatedIdentity(
  current: DataSourcePickerProps['current'],
  item: DataSourceInstanceListItem | undefined,
  scopedVars: ScopedVars | undefined
): DataSourceInstanceListItem | undefined {
  const nameOrUid = getNameOrUid(current);
  if (!item || !nameOrUid?.includes('$') || getTemplateSrv().replace(nameOrUid, scopedVars) === nameOrUid) {
    return item;
  }
  return { ...item, uid: nameOrUid, name: nameOrUid };
}

export function DataSourcePicker(props: DataSourcePickerProps) {
  const {
    current,
    onChange,
    hideTextValue = false,
    width,
    inputId,
    noDefault = false,
    disabled = false,
    placeholder = 'Select data source',
    invalid = false,
    isLoading = false,
    onClear,
    journeySurface,
    ...restProps
  } = props;

  const styles = useStyles2(getStylesDropdown, props);
  const [isOpen, setOpen] = useState(false);
  const [inputHasFocus, setInputHasFocus] = useState(false);
  const [filterTerm, setFilterTerm] = useState<string>('');
  const listboxId = useId();
  const [activeItemId, setActiveItemId] = useState<string>();
  // Show the focus ring only when the keyboard is used, same as Select and Combobox
  const [showFocusRing, setShowFocusRing] = useState(false);
  const { onKeyDown, keyboardEvents } = useKeyNavigationListener();
  const ref = useRef<HTMLDivElement>(null);
  const debouncedTrackSearch = useMemo(
    () =>
      debounce((q) => {
        reportInteraction(INTERACTION_EVENT_NAME, {
          item: INTERACTION_ITEM.SEARCH,
          query: q,
          creator_team: 'grafana_plugins_catalog',
          schema_version: '1.0.0',
        });
      }, 300),
    []
  );

  // Used to position the popper correctly and to bring back the focus when navigating from footer to input
  const [markerElement, setMarkerElement] = useState<HTMLInputElement | null>();
  // Used to move the focus to the footer when tabbing from the input
  const [footerRef, setFooterRef] = useState<HTMLElement | null>();
  const {
    item: resolvedItem,
    isLoading: isCurrentItemLoading,
    error: currentItemError,
  } = useDataSourceInstanceListItem(current, props.scopedVars);
  const currentItem = useMemo(
    () => withTemplatedIdentity(current, resolvedItem, props.scopedVars),
    [current, resolvedItem, props.scopedVars]
  );
  const showsNoValue = !current && noDefault;
  const currentValue = showsNoValue ? undefined : currentItem;
  // The hook keeps the previous item while it re-fetches, so only the first lookup or a failed one has nothing to show
  const isCurrentUnresolved = !showsNoValue && !currentItem && (isCurrentItemLoading || Boolean(currentItemError));
  const isCurrentLoading = isCurrentUnresolved && isCurrentItemLoading;
  // A failed lookup still shows which data source the ref points to
  const unresolvedLabel = currentItemError && !currentItem ? getNameOrUid(current) : undefined;
  const prefixIcon =
    filterTerm && isOpen ? <DataSourceLogoPlaceHolder /> : <DataSourceLogo dataSource={currentValue} />;

  // Only the static flags: a `filter` callback is a new function on most renders, and each new reference would make
  // the hook fetch again. The list components apply `filter` themselves.
  const {
    items: dataSources,
    isLoading: isListLoading,
    error: listError,
  } = useDataSourceInstanceList(getListFilters(props));

  // Until the lookup resolves, the list and the reselect check use the list entry the ref names, so picking it again
  // does not call onChange. Callers pass a uid or a name.
  const listCurrent = useMemo(() => {
    if (currentValue || !isCurrentUnresolved) {
      return currentValue;
    }
    const nameOrUid = getNameOrUid(current);
    return dataSources.find((ds) => ds.uid === nameOrUid || ds.name === nameOrUid) ?? current;
  }, [currentValue, isCurrentUnresolved, current, dataSources]);

  const reportOpenDropdown = useCallback((totalConfigured: number) => {
    reportInteraction(INTERACTION_EVENT_NAME, {
      item: INTERACTION_ITEM.OPEN_DROPDOWN,
      creator_team: 'grafana_plugins_catalog',
      schema_version: '1.0.0',
      total_configured: totalConfigured,
    });
  }, []);
  // An open before the list has loaded is reported once the count is known.
  const openReportPendingRef = useRef(false);
  useEffect(() => {
    if (!isListLoading && openReportPendingRef.current) {
      openReportPendingRef.current = false;
      reportOpenDropdown(dataSources.length);
    }
  }, [isListLoading, dataSources.length, reportOpenDropdown]);
  const favoriteDataSources = useFavoriteDatasources();
  const placement = 'bottom-start';

  // the order of middleware is important!
  const middleware = [
    offset(4),
    size({
      apply({ availableHeight, elements }) {
        const margin = 20;
        const minSize = 200;
        elements.floating.style.maxHeight = `${Math.max(minSize, availableHeight - margin)}px`;
        elements.floating.style.minHeight = `${minSize}px`;
      },
    }),
    ...floatingUtils.getPositioningMiddleware(placement),
  ];

  const {
    refs: { setFloating, setReference },
    floatingStyles,
  } = useFloating({
    open: isOpen,
    placement,
    onOpenChange: setOpen,
    middleware,
    whileElementsMounted: autoUpdate,
    strategy: 'fixed',
  });

  const handleReference = useCallback(
    (element: HTMLInputElement | null) => {
      setReference(element);
      setMarkerElement(element);
    },
    [setReference]
  );

  const closeDropdown = useCallback(() => {
    setFilterTerm('');
    setOpen(false);
    markerElement?.focus();
  }, [setOpen, markerElement]);

  // The open dropdown's cycle ID, for the datasource_picker_select CUJ. Events carry it so a late
  // event from one picker can't end the journey of another picker opened in the meantime.
  const cycleIdRef = useRef<string | null>(null);
  // Kept after handing off to the advanced modal, whose selection comes back through onChange.
  const modalCycleIdRef = useRef<string | null>(null);

  // Ends the open cycle, reporting how it ended. Without an interaction name the cycle is handed off
  // to select_ds, which the journey already listens to.
  const endCycle = useCallback(
    (interaction?: string, properties: Record<string, unknown> = {}) => {
      // A pending search belongs to this cycle, so send it before the cycle ends
      debouncedTrackSearch.flush();
      const cycleId = cycleIdRef.current;
      cycleIdRef.current = null;
      modalCycleIdRef.current = null;
      if (cycleId && interaction) {
        reportInteraction(interaction, { ...properties, cycle_id: cycleId }, { silent: true });
      }
    },
    [debouncedTrackSearch]
  );

  // Every close that isn't a choice (click outside, Escape, Tab out) is a dismissal.
  const onClose = useCallback(() => {
    endCycle('dashboards_dspicker_dismissed');
    closeDropdown();
  }, [endCycle, closeDropdown]);

  const closeHandedOff = useCallback(() => {
    endCycle();
    closeDropdown();
  }, [endCycle, closeDropdown]);

  const handOffToModal = useCallback(() => {
    debouncedTrackSearch.flush();
    modalCycleIdRef.current = cycleIdRef.current;
    cycleIdRef.current = null;
    closeDropdown();
  }, [debouncedTrackSearch, closeDropdown]);

  useEffect(() => () => endCycle('dashboards_dspicker_dismissed', { reason: 'unmount' }), [endCycle]);

  // Like Combobox, the clear control renders next to the dropdown indicator instead of replacing it
  const suffix = (
    <>
      {onClear && currentValue && !isLoading && (
        <IconButton
          name="times"
          aria-label={t('datasources.data-source-picker.clear-button', 'Clear data source')}
          onClick={(e) => {
            // Don't let the click bubble up to the trigger, which would open the dropdown
            e.stopPropagation();
            onClose();
            onClear();
          }}
        />
      )}
      {isLoading || isListLoading || isCurrentLoading ? (
        <Spinner inline />
      ) : (
        <Icon name={isOpen ? 'search' : 'angle-down'} />
      )}
    </>
  );

  const { overlayProps, underlayProps } = useOverlay(
    {
      onClose: onClose,
      isDismissable: true,
      isOpen,
      shouldCloseOnInteractOutside: (element) => {
        return markerElement ? !markerElement.isSameNode(element) : false;
      },
    },
    ref
  );
  const { dialogProps } = useDialog(
    {
      'aria-label': 'Opened data source picker list',
    },
    ref
  );

  function openDropdown() {
    if (!cycleIdRef.current) {
      // Module-wide rather than useId(), which is only unique within one React root
      const cycleId = uniqueId('dspicker-');
      cycleIdRef.current = cycleId;
      modalCycleIdRef.current = null;
      reportInteraction(
        'dashboards_dspicker_opened',
        { surface: journeySurface ?? '', cycle_id: cycleId },
        { silent: true }
      );
    }
    setOpen(true);
    markerElement?.focus();
  }

  function onKeyDownInput(keyEvent: React.KeyboardEvent<HTMLInputElement>) {
    setShowFocusRing(true);
    // From the input, it navigates to the footer
    if (keyEvent.key === 'Tab' && !keyEvent.shiftKey && isOpen) {
      keyEvent.preventDefault();
      footerRef?.focus();
    }
    // From the input, if we navigate back, it closes the dropdown
    if (keyEvent.key === 'Tab' && keyEvent.shiftKey && isOpen) {
      onClose();
    }
    onKeyDown(keyEvent);
  }

  function onNavigateOutsiteFooter(e: React.KeyboardEvent<HTMLButtonElement>) {
    // When navigating back, the dropdown keeps open and the input element is focused.
    if (e.shiftKey) {
      e.preventDefault();
      markerElement?.focus();
      // When navigating forward, the dropdown closes and the element next to the input element is focused.
    } else {
      onClose();
    }
  }

  useEffect(() => {
    const sub = keyboardEvents.subscribe({
      next: (keyEvent) => {
        switch (keyEvent?.code) {
          case 'ArrowDown':
            openDropdown();
            keyEvent.preventDefault();
            break;
          case 'ArrowUp':
            openDropdown();
            keyEvent.preventDefault();
            break;
          case 'Escape':
            onClose();
            keyEvent.preventDefault();
            break;
        }
      },
    });
    return () => sub.unsubscribe();
  });

  return (
    <div className={styles.container} data-testid={selectors.components.DataSourcePicker.container}>
      {/* This clickable div is just extending the clickable area on the input element to include the prefix and suffix. */}
      {/* eslint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-static-element-interactions */}
      <div
        className={styles.trigger}
        onClick={() => {
          setShowFocusRing(false);
          openDropdown();
          if (isListLoading) {
            openReportPendingRef.current = true;
          } else {
            reportOpenDropdown(dataSources.length);
          }
        }}
      >
        <Input
          id={inputId || 'data-source-picker'}
          className={inputHasFocus ? undefined : styles.input}
          data-testid={selectors.components.DataSourcePicker.inputV2}
          aria-label={t('datasources.data-source-picker.aria-label-select-a-data-source', 'Select a data source')}
          role="combobox"
          aria-expanded={isOpen}
          aria-controls={listboxId}
          aria-autocomplete="list"
          aria-activedescendant={isOpen ? activeItemId : undefined}
          autoComplete="off"
          prefix={currentValue ? prefixIcon : undefined}
          suffix={suffix}
          invalid={invalid}
          placeholder={
            hideTextValue || isCurrentLoading ? '' : dataSourceLabel(currentValue) || unresolvedLabel || placeholder
          }
          onFocus={() => {
            setInputHasFocus(true);
          }}
          onBlur={() => {
            setInputHasFocus(false);
          }}
          onKeyDown={onKeyDownInput}
          value={filterTerm}
          onChange={(e) => {
            openDropdown();
            setFilterTerm(e.currentTarget.value);
            if (e.currentTarget.value) {
              debouncedTrackSearch(e.currentTarget.value);
            }
          }}
          ref={handleReference}
          disabled={disabled}
        ></Input>
      </div>
      {isOpen ? (
        <Portal>
          <div {...underlayProps} />
          <div ref={ref} {...overlayProps} {...dialogProps}>
            <PickerContent
              {...restProps}
              style={floatingStyles}
              ref={setFloating}
              footerRef={setFooterRef}
              current={listCurrent}
              filterTerm={filterTerm}
              keyboardEvents={keyboardEvents}
              showFocusRing={showFocusRing}
              onChange={(ds: DataSourceInstanceListItem) => {
                if (!isDataSourceMatch(ds, listCurrent)) {
                  closeHandedOff();
                  // Reported before onChange so the journey still ends if onChange throws or navigates
                  reportInteraction(INTERACTION_EVENT_NAME, {
                    item: INTERACTION_ITEM.SELECT_DS,
                    ds_type: ds.type,
                    is_favorite: favoriteDataSources.enabled
                      ? favoriteDataSources.isFavoriteDatasource(ds.uid)
                      : undefined,
                  });
                  onChange(ds);
                } else {
                  // A selection in the advanced modal comes back here after the dropdown handed off its cycle
                  cycleIdRef.current ??= modalCycleIdRef.current;
                  endCycle('dashboards_dspicker_current_reselected', { ds_type: ds.type });
                  closeDropdown();
                }
              }}
              onClose={handOffToModal}
              onListRendered={(listedCount, searched) => {
                if (cycleIdRef.current) {
                  reportInteraction(
                    'dashboards_dspicker_list_rendered',
                    { total_listed: listedCount, searched, cycle_id: cycleIdRef.current },
                    { silent: true }
                  );
                }
              }}
              onNavigateOutsiteFooter={onNavigateOutsiteFooter}
              dataSources={dataSources}
              isListLoading={isListLoading}
              listError={listError}
              favoriteDataSources={favoriteDataSources}
              listboxId={listboxId}
              onActiveItemChange={setActiveItemId}
            />
          </div>
        </Portal>
      ) : null}
    </div>
  );
}

function getStylesDropdown(theme: GrafanaTheme2, props: DataSourcePickerProps) {
  return {
    container: css({
      position: 'relative',
      cursor: props.disabled ? 'not-allowed' : 'pointer',
      width: theme.spacing(props.width || 'auto'),
    }),
    trigger: css({
      cursor: 'pointer',
      pointerEvents: props.disabled ? 'none' : 'auto',
    }),
    input: css({
      cursor: 'pointer',
      'input::placeholder': {
        color: props.disabled ? theme.colors.action.disabledText : theme.colors.text.primary,
      },
    }),
  };
}

interface PickerContentProps extends DataSourcePickerProps {
  keyboardEvents: Observable<React.KeyboardEvent>;
  style: React.CSSProperties;
  filterTerm?: string;
  /** Closes the dropdown to hand off to the advanced modal */
  onClose: () => void;
  onListRendered: (listedCount: number, searched: boolean) => void;
  footerRef: (element: HTMLElement | null) => void;
  onNavigateOutsiteFooter: (e: React.KeyboardEvent<HTMLButtonElement>) => void;
  dataSources: DataSourceInstanceListItem[];
  isListLoading: boolean;
  listError?: Error;
  favoriteDataSources: FavoriteDatasources;
  listboxId: string;
  onActiveItemChange: (id: string | undefined) => void;
  showFocusRing: boolean;
}

const PickerContent = React.forwardRef<HTMLDivElement, PickerContentProps>((props, ref) => {
  const {
    filterTerm,
    onChange,
    current,
    filter,
    dataSources,
    isListLoading,
    listError,
    favoriteDataSources,
    keyboardEvents,
    listboxId,
    onActiveItemChange,
    showFocusRing,
  } = props;
  const scrollRef = useRef<HTMLDivElement>(null);

  const changeCallback = useCallback(
    (ds: DataSourceInstanceListItem) => {
      onChange(ds);
    },
    [onChange]
  );

  const styles = useStyles2(getStylesPickerContent);

  return (
    <div style={props.style} ref={ref} className={styles.container}>
      <ScrollContainer showScrollIndicators ref={scrollRef}>
        <DataSourceList
          favoriteDataSources={favoriteDataSources}
          keyboardEvents={keyboardEvents}
          listboxId={listboxId}
          onActiveItemChange={onActiveItemChange}
          showFocusRing={showFocusRing}
          enableKeyboardNavigation
          className={styles.dataSourceList}
          current={current}
          onChange={changeCallback}
          searchTerm={filterTerm ?? ''}
          nonSearchFilter={filter}
          onClickEmptyStateCTA={() =>
            reportInteraction(INTERACTION_EVENT_NAME, {
              item: INTERACTION_ITEM.CONFIG_NEW_DS_EMPTY_STATE,
            })
          }
          dataSources={dataSources}
          isLoading={isListLoading}
          error={listError}
          scrollRef={scrollRef}
          onRendered={props.onListRendered}
        ></DataSourceList>
      </ScrollContainer>
      <FocusScope>
        <Footer {...props} onChange={changeCallback} onNavigateOutsiteFooter={props.onNavigateOutsiteFooter} />
      </FocusScope>
    </div>
  );
});
PickerContent.displayName = 'PickerContent';

function getStylesPickerContent(theme: GrafanaTheme2) {
  const visualRefreshEnabled = theme.flags.visualDesignRefresh;
  return {
    container: css(
      {
        display: 'flex',
        flexDirection: 'column',
        background: theme.colors.background.elevated,
        borderRadius: theme.shape.radius.default,
        boxShadow: theme.shadows.z3,
        overflow: 'hidden',
        // floating-ui's size() middleware sets the actual max height, but only after the first render. Without an
        // initial bound the list would be as tall as all its rows when the virtualizer first measures it, and every
        // row would get rendered.
        maxHeight: '100vh',
        minWidth: calculateMinWidth('97vw'),
        [theme.breakpoints.up('md')]: {
          minWidth: calculateMinWidth('80vw'),
        },
        [theme.breakpoints.up('lg')]: {
          minWidth: calculateMinWidth('60vw'),
        },
        [theme.breakpoints.up('xl')]: {
          minWidth: calculateMinWidth('50vw'),
        },
        [theme.breakpoints.up('xxl')]: {
          minWidth: calculateMinWidth('40vw'),
        },
      },
      visualRefreshEnabled && {
        boxShadow: theme.shadows.z2,
        border: `1px solid ${theme.colors.border.weak}`,
        borderRadius: theme.shape.radius.lg,
      }
    ),
    picker: css({
      background: theme.colors.background.secondary,
    }),
    dataSourceList: css({
      flex: 1,
    }),
    footer: css({
      flex: 0,
      display: 'flex',
      flexDirection: 'row-reverse',
      justifyContent: 'space-between',
      padding: theme.spacing(1.5),
      borderTop: `1px solid ${theme.colors.border.weak}`,
      backgroundColor: theme.colors.background.secondary,
    }),
  };
}

function calculateMinWidth(width: string): string {
  return `min(700px, ${width})`;
}

interface FooterProps extends PickerContentProps {}

function Footer({ onClose, onChange, ...props }: FooterProps) {
  const styles = useStyles2(getStylesFooter);

  const onKeyDownLastButton = (e: React.KeyboardEvent<HTMLButtonElement>) => {
    if (e.key === 'Tab') {
      props.onNavigateOutsiteFooter(e);
    }
  };

  return (
    <div className={styles.footer}>
      <ModalsController>
        {({ showModal, hideModal }) => (
          <Button
            size="sm"
            variant="secondary"
            fill="text"
            onClick={() => {
              onClose();
              showModal(DataSourceModal, {
                ...getListFilters(props),
                reportedInteractionFrom: 'ds_picker',
                filter: props.filter,
                current: props.current,
                onDismiss: hideModal,
                onChange: (ds) => {
                  onChange(ds);
                  hideModal();
                },
                // The modal keeps the props it opened with, so a list that is still loading would never update there.
                // Without a list the modal fetches its own, which also retries a list that failed to load.
                dataSources: props.isListLoading || props.listError ? undefined : props.dataSources,
              });
              reportInteraction(INTERACTION_EVENT_NAME, { item: INTERACTION_ITEM.OPEN_ADVANCED_DS_PICKER });
            }}
            ref={props.footerRef}
            onKeyDown={onKeyDownLastButton}
          >
            <Trans i18nKey="data-source-picker.open-advanced-button">Open advanced data source picker</Trans>
            <Icon name="arrow-right" />
          </Button>
        )}
      </ModalsController>
    </div>
  );
}

function getStylesFooter(theme: GrafanaTheme2) {
  return {
    footer: css({
      flex: 0,
      display: 'flex',
      flexDirection: 'row-reverse',
      justifyContent: 'space-between',
      padding: theme.spacing(1.5),
      borderTop: `1px solid ${theme.colors.border.weak}`,
      backgroundColor: theme.colors.background.secondary,
    }),
  };
}
