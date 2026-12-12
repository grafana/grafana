import { useCallback, useId, useMemo, useRef, useState } from 'react';
import {
  type Control,
  type FieldErrors,
  type UseFormGetValues,
  type UseFormRegister,
  type UseFormSetValue,
  useFieldArray,
  useWatch,
} from 'react-hook-form';

import { selectors } from '@grafana/e2e-selectors';
import { Trans, t } from '@grafana/i18n';
import { config } from '@grafana/runtime';
import { Box, Button, Field, FieldSet, Input, LinkButton, Stack } from '@grafana/ui';
import { type RepositoryView } from 'app/api/clients/provisioning/v0alpha1';
import { Form } from 'app/core/components/Form/Form';
import { DashboardPicker, type DashboardPickerDTO } from 'app/core/components/Select/DashboardPicker';
import { TagFilter } from 'app/core/components/TagFilter/TagFilter';
import { RepositorySelect } from 'app/features/provisioning/components/Shared/RepositorySelect';
import { getManagerIdentity, isManagedByRepository } from 'app/features/provisioning/utils/managedResource';

import { type Playlist, type PlaylistSpec } from '../../api/clients/playlist/v1';
import { getGrafanaSearcher } from '../search/service/searcher';

import { PlaylistTable } from './PlaylistTable';
import { usePlaylistItems } from './usePlaylistItems';
import { isValidInterval, normalizeDashboardViewQueryString } from './utils';

const DEFAULT_INTERVAL = '5m';

// Stable reference: a fresh array each render would make TagFilter refetch its options.
const NO_TAGS: string[] = [];

interface Props {
  onSubmit: (playlist: Playlist) => void | Promise<void>;
  playlist: Playlist;
  /** Renders a repository selector at the top of the form. */
  showRepositorySelect?: boolean;
  /** Repositories to choose from (may be empty). */
  repositories?: RepositoryView[];
  /** Selected repository name. Empty string = "no repository" (save to Grafana). */
  selectedRepository?: string;
  onRepositoryChange?: (repositoryName: string) => void;
  /**
   * Locks the repository selector (the repository can't be changed after creation). The displayed
   * value is then derived from the playlist itself rather than `selectedRepository`.
   */
  disableRepositorySelect?: boolean;
}

interface ItemsSectionProps {
  control: Control<PlaylistSpec>;
  register: UseFormRegister<PlaylistSpec>;
  errors: FieldErrors<PlaylistSpec>;
  getValues: UseFormGetValues<PlaylistSpec>;
  setValue: UseFormSetValue<PlaylistSpec>;
  onDashboardViewPendingChange: (itemId: string, pending: boolean) => void;
  /** Interval shown on rows without an override, until the global interval is edited. */
  defaultInterval: string;
}

// Owns the field array so rows keep their interval (and validation) when reordered or removed.
const PlaylistItemsSection = ({
  control,
  register,
  errors,
  defaultInterval,
  getValues,
  setValue,
  onDashboardViewPendingChange,
}: ItemsSectionProps) => {
  const { fields, append, insert, remove, move } = useFieldArray({ control, name: 'items' });
  const playlistTitle = useWatch({ control, name: 'title' });
  const dashboards = usePlaylistItems(fields);
  const tagOptions = useMemo(() => {
    return () => getGrafanaSearcher().tags({ kind: ['dashboard'] });
  }, []);

  const addByUID = (dashboard?: DashboardPickerDTO) => {
    if (dashboard) {
      append({ type: 'dashboard_by_uid', value: dashboard.uid });
    }
  };

  const addByTag = (tags: string[]) => {
    const tag = tags[0];
    if (tag && !fields.some((item) => item.value === tag)) {
      append({ type: 'dashboard_by_tag', value: tag });
    }
  };

  const duplicateItem = (index: number) => {
    insert(index + 1, getValues(`items.${index}`), { shouldFocus: false });
  };

  const updateDashboardView = (index: number, queryString: string) => {
    setValue(`items.${index}.dashboardView`, { queryString }, { shouldDirty: true });
  };

  const moveItem = (src: number, dst: number) => {
    if (src !== dst && fields[src]) {
      move(src, dst);
    }
  };

  return (
    <>
      <PlaylistTable
        fields={fields}
        dashboards={dashboards}
        register={register}
        errors={errors}
        deleteItem={remove}
        duplicateItem={duplicateItem}
        playlistTitle={playlistTitle}
        updateDashboardView={updateDashboardView}
        onDashboardViewPendingChange={onDashboardViewPendingChange}
        moveItem={moveItem}
        control={control}
        defaultInterval={defaultInterval}
      />

      <FieldSet label={t('playlist-edit.form.heading', 'Add dashboards')}>
        <Box display="flex" direction="column" gap={2} paddingBottom={2}>
          <Field label={t('playlist-edit.form.add-title-label', 'Add by title')} noMargin>
            <DashboardPicker id="dashboard-picker" onChange={addByUID} key={fields.length} />
          </Field>

          <Field label={t('playlist-edit.form.add-tag-label', 'Add by tag')} noMargin>
            <TagFilter
              isClearable
              tags={NO_TAGS}
              hideValues
              tagOptions={tagOptions}
              onChange={addByTag}
              placeholder={t('playlist-edit.form.add-tag-placeholder', 'Select a tag')}
            />
          </Field>
        </Box>
      </FieldSet>
    </>
  );
};

export const PlaylistForm = ({
  onSubmit,
  playlist,
  showRepositorySelect,
  repositories = [],
  selectedRepository,
  onRepositoryChange,
  disableRepositorySelect,
}: Props) => {
  const [saving, setSaving] = useState(false);
  const [resolvingDashboardView, setResolvingDashboardView] = useState(false);
  const pendingDashboardViews = useRef(new Set<string>());
  const onDashboardViewPendingChange = useCallback((itemId: string, pending: boolean) => {
    if (pending) {
      pendingDashboardViews.current.add(itemId);
    } else {
      pendingDashboardViews.current.delete(itemId);
    }
    setResolvingDashboardView(pendingDashboardViews.current.size > 0);
  }, []);
  const playlistNameId = useId();
  const playlistIntervalId = useId();
  const { title: name, interval, items: propItems } = playlist.spec || {};

  // When the selector is locked the repository can't be changed, so derive the value from the
  // playlist (its managing repository, or "no repository" when unmanaged). Otherwise it's controlled.
  const repositoryFieldValue = disableRepositorySelect
    ? isManagedByRepository(playlist)
      ? (getManagerIdentity(playlist) ?? '')
      : ''
    : selectedRepository; // undefined leaves nothing selected (placeholder)

  const doSubmit = async (specUpdates: Playlist['spec']) => {
    if (pendingDashboardViews.current.size > 0) {
      return;
    }
    setSaving(true);
    // A cleared per-item interval means "use the playlist interval", so don't persist an empty string.
    const apiItems = (specUpdates?.items ?? []).map((item) => {
      const queryString = normalizeDashboardViewQueryString(item.dashboardView?.queryString);
      return {
        ...item,
        interval: item.interval || undefined,
        dashboardView: queryString ? { queryString } : undefined,
      };
    });
    try {
      // The direct-save path navigates away; the provisioned path returns after opening the drawer,
      // so reset `saving` here or the Save button would keep spinning behind the drawer.
      await onSubmit({
        ...playlist,
        spec: {
          ...specUpdates,
          interval: specUpdates?.interval ?? DEFAULT_INTERVAL,
          title: specUpdates?.title ?? '',
          items: apiItems,
        },
      });
    } finally {
      setSaving(false);
    }
  };

  return (
    <Form<PlaylistSpec>
      onSubmit={doSubmit}
      onSubmitCapture={(event) => {
        if (pendingDashboardViews.current.size > 0) {
          event.preventDefault();
          event.stopPropagation();
        }
      }}
      validateOn="onChange"
      defaultValues={{ title: name, items: propItems ?? [] }}
      maxWidth={800}
    >
      {({ register, errors, watch, control, getValues, setValue }) => {
        const isDisabled = !watch('items')?.length || Object.keys(errors).length > 0 || resolvingDashboardView;
        return (
          <>
            <Box display="flex" direction="column" gap={2} marginBottom={2}>
              <Field
                label={t('playlist-edit.form.name-label', 'Name')}
                invalid={!!errors.title}
                error={errors?.title?.message}
                noMargin
              >
                <Input
                  type="text"
                  {...register('title', { required: t('playlist-edit.form.name-required', 'Name is required') })}
                  placeholder={t('playlist-edit.form.name-placeholder', 'Name')}
                  defaultValue={name}
                  data-testid={selectors.pages.PlaylistForm.name}
                  id={playlistNameId}
                />
              </Field>
              <Field
                label={t('playlist-edit.form.interval-label', 'Interval')}
                invalid={!!errors.interval}
                error={errors?.interval?.message}
                noMargin
              >
                <Input
                  type="text"
                  {...register('interval', {
                    required: t('playlist-edit.form.interval-required', 'Interval is required'),
                    validate: (value) =>
                      isValidInterval(value) ||
                      t('playlist-edit.form.interval-invalid', 'Invalid interval, e.g. 30s, 5m or 1h'),
                  })}
                  placeholder={t('playlist-edit.form.interval-placeholder', '5m')}
                  defaultValue={interval ?? '5m'}
                  data-testid={selectors.pages.PlaylistForm.interval}
                  id={playlistIntervalId}
                />
              </Field>
            </Box>

            {showRepositorySelect && (
              // RepositorySelect uses noMargin (shared component); add bottom spacing to match the
              // surrounding fields and keep it from butting against the "Add dashboards" section.
              <Box marginBottom={2}>
                <RepositorySelect
                  repositories={repositories}
                  value={repositoryFieldValue}
                  // readOnly already disables the Combobox, so onChange can't fire when locked.
                  onChange={onRepositoryChange ?? (() => {})}
                  readOnly={disableRepositorySelect}
                />
              </Box>
            )}

            <PlaylistItemsSection
              control={control}
              register={register}
              errors={errors}
              defaultInterval={interval || DEFAULT_INTERVAL}
              getValues={getValues}
              setValue={setValue}
              onDashboardViewPendingChange={onDashboardViewPendingChange}
            />

            <Stack>
              <Button type="submit" variant="primary" disabled={isDisabled} icon={saving ? 'spinner' : undefined}>
                <Trans i18nKey="playlist-edit.form.save">Save</Trans>
              </Button>
              <LinkButton variant="secondary" href={`${config.appSubUrl}/playlists`}>
                <Trans i18nKey="playlist-edit.form.cancel">Cancel</Trans>
              </LinkButton>
            </Stack>
          </>
        );
      }}
    </Form>
  );
};
