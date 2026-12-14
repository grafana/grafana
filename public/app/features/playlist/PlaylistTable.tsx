import { DragDropContext, Droppable, type DropResult } from '@hello-pangea/dnd';
import { type Control, type FieldArrayWithId, type FieldErrors, type UseFormRegister } from 'react-hook-form';

import { t } from '@grafana/i18n';
import { FieldSet } from '@grafana/ui';

import { type PlaylistSpec } from '../../api/clients/playlist/v1';
import { type DashboardQueryResult } from '../search/service/types';

import { PlaylistTableRows } from './PlaylistTableRows';

interface Props {
  fields: Array<FieldArrayWithId<PlaylistSpec, 'items'>>;
  dashboards: Record<string, DashboardQueryResult[]>;
  register: UseFormRegister<PlaylistSpec>;
  errors: FieldErrors<PlaylistSpec>;
  deleteItem: (idx: number) => void;
  duplicateItem: (index: number) => void;
  playlistTitle?: string;
  updateDashboardView: (index: number, queryString: string) => void;
  onDashboardViewPendingChange: (itemId: string, pending: boolean) => void;
  moveItem: (src: number, dst: number) => void;
  control: Control<PlaylistSpec>;
  /** Placeholder for blank per-item intervals until the global interval is edited. */
  defaultInterval: string;
}

export const PlaylistTable = ({
  fields,
  dashboards,
  register,
  errors,
  deleteItem,
  duplicateItem,
  playlistTitle,
  updateDashboardView,
  onDashboardViewPendingChange,
  moveItem,
  control,
  defaultInterval,
}: Props) => {
  const onDragEnd = (d: DropResult) => {
    if (d.destination) {
      moveItem(d.source.index, d.destination?.index);
    }
  };

  return (
    <FieldSet label={t('playlist-edit.form.table-heading', 'Dashboards')}>
      <DragDropContext onDragEnd={onDragEnd}>
        <Droppable droppableId="playlist-list" direction="vertical">
          {(provided) => {
            return (
              <div ref={provided.innerRef} {...provided.droppableProps}>
                <PlaylistTableRows
                  fields={fields}
                  dashboards={dashboards}
                  register={register}
                  errors={errors}
                  onDelete={deleteItem}
                  onDuplicate={duplicateItem}
                  playlistTitle={playlistTitle}
                  onUpdateDashboardView={updateDashboardView}
                  onDashboardViewPendingChange={onDashboardViewPendingChange}
                  control={control}
                  defaultInterval={defaultInterval}
                />
                {provided.placeholder}
              </div>
            );
          }}
        </Droppable>
      </DragDropContext>
    </FieldSet>
  );
};
