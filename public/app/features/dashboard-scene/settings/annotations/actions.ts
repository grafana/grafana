import { isEqual } from 'lodash';

import { t } from '@grafana/i18n';
import { type dataLayers } from '@grafana/scenes';
import { type AnnotationPanelFilter } from '@grafana/schema/dist/esm/index.gen';

import { addElement } from '../../actions/element/addElement';
import { duplicateElement } from '../../actions/element/duplicateElement';
import { removeElement } from '../../actions/element/removeElement';
import { edit } from '../../actions/utils/edit';
import { type DashboardAnnotationsDataLayer } from '../../scene/DashboardAnnotationsDataLayer';
import { DashboardDataLayerSet } from '../../scene/DashboardDataLayerSet';

type DataLayer = dataLayers.AnnotationsDataLayer | DashboardAnnotationsDataLayer;

export const annotationEditActions = {
  addAnnotation({ source, addedObject }: { addedObject: DataLayer; source: DashboardDataLayerSet }) {
    const layersBeforeAddition = [...source.state.annotationLayers];

    addElement({
      meta: { actionId: 'annotation.add' },
      source,
      addedObject,
      perform() {
        source.setState({ annotationLayers: [...layersBeforeAddition, addedObject] });
      },
      undo() {
        source.setState({ annotationLayers: layersBeforeAddition });
      },
    });
  },
  duplicateAnnotation(layer: DataLayer) {
    const dataLayerSet = layer.parent;
    if (!(dataLayerSet instanceof DashboardDataLayerSet)) {
      return;
    }

    const layersBefore = [...dataLayerSet.state.annotationLayers];

    duplicateElement({
      meta: { actionId: 'annotation.duplicate' },
      duplicatedObject: layer,
      source: dataLayerSet,
      cloneState: { name: `${layer.state.name} - Copy` },
      perform: (copy) => dataLayerSet.setState({ annotationLayers: [...layersBefore, copy] }),
      undo: () => dataLayerSet.setState({ annotationLayers: layersBefore }),
    });
  },
  removeAnnotation({ source, removedObject }: { removedObject: DataLayer; source: DashboardDataLayerSet }) {
    const layersBeforeRemoval = [...source.state.annotationLayers];

    removeElement({
      meta: { actionId: 'annotation.remove' },
      source,
      removedObject,
      perform() {
        source.setState({ annotationLayers: layersBeforeRemoval.filter((layer) => layer !== removedObject) });
      },
      undo() {
        source.setState({ annotationLayers: layersBeforeRemoval });
      },
    });
  },
  changeAnnotationName({ source, oldValue, newValue }: { source: DataLayer; oldValue: string; newValue: string }) {
    if (oldValue === newValue) {
      return;
    }

    edit({
      meta: { actionId: 'annotation.changeName' },
      description: t(
        'dashboard-scene.annotation-edit-actions.description.change-annotation-name',
        'Change annotation name'
      ),
      source,
      perform() {
        source.setState({
          name: newValue,
          query: {
            ...source.state.query,
            name: newValue,
          },
        });
      },
      undo() {
        source.setState({
          name: oldValue,
          query: {
            ...source.state.query,
            name: oldValue,
          },
        });
      },
    });
  },
  changeAnnotationDescription({
    source,
    oldValue,
    newValue,
  }: {
    source: DataLayer;
    oldValue?: string;
    newValue?: string;
  }) {
    if (oldValue === newValue) {
      return;
    }

    edit({
      meta: { actionId: 'annotation.changeDescription' },
      description: t(
        'dashboard-scene.annotation-edit-actions.description.change-annotation-description',
        'Change annotation description'
      ),
      source,
      perform() {
        source.setState({ query: { ...source.state.query, description: newValue } });
      },
      undo() {
        source.setState({ query: { ...source.state.query, description: oldValue } });
      },
    });
  },
  changeAnnotationEnabled({ source, oldValue, newValue }: { source: DataLayer; oldValue: boolean; newValue: boolean }) {
    edit({
      meta: { actionId: 'annotation.changeEnabled' },
      description: t(
        'dashboard-scene.annotation-edit-actions.description.change-annotation-enabled-state',
        'Change annotation enabled state'
      ),
      source,
      perform() {
        source.setState({
          isEnabled: newValue,
          query: {
            ...source.state.query,
            enable: newValue,
          },
        });
      },
      undo() {
        source.setState({
          isEnabled: oldValue,
          query: {
            ...source.state.query,
            enable: oldValue,
          },
        });
      },
    });
  },
  changeAnnotationColor({ source, oldValue, newValue }: { source: DataLayer; oldValue: string; newValue: string }) {
    edit({
      meta: { actionId: 'annotation.changeColor' },
      description: t(
        'dashboard-scene.annotation-edit-actions.description.change-annotation-color',
        'Change annotation color'
      ),
      source,
      perform() {
        source.setState({
          query: {
            ...source.state.query,
            iconColor: newValue,
          },
        });
        source.runLayer();
      },
      undo() {
        source.setState({
          query: {
            ...source.state.query,
            iconColor: oldValue,
          },
        });
        source.runLayer();
      },
    });
  },
  changeAnnotationControlsDisplay({
    source,
    oldValue,
    newValue,
  }: {
    source: DataLayer;
    oldValue: { isHidden: boolean; placement?: 'inControlsMenu' };
    newValue: { isHidden: boolean; placement?: 'inControlsMenu' };
  }) {
    const forceReRender = () => {
      // force parent DashboardDataLayerSet to update its state so components that filter
      // annotationLayers (like DashboardDataLayerControls and DashboardControlsMenu) re-render
      const dataLayerSet = source.parent;
      if (dataLayerSet instanceof DashboardDataLayerSet) {
        dataLayerSet.setState({ annotationLayers: [...dataLayerSet.state.annotationLayers] });
      }
    };

    edit({
      meta: { actionId: 'annotation.changeDisplay' },
      description: t(
        'dashboard-scene.annotation-edit-actions.description.change-annotation-controls-display',
        'Change annotation controls display'
      ),
      source,
      perform() {
        source.setState({
          isHidden: newValue.isHidden,
          placement: newValue.placement,
          query: {
            ...source.state.query,
            hide: newValue.isHidden,
            placement: newValue.placement,
          },
        });
        forceReRender();
      },
      undo() {
        source.setState({
          isHidden: oldValue.isHidden,
          placement: oldValue.placement,
          query: {
            ...source.state.query,
            hide: oldValue.isHidden,
            placement: oldValue.placement,
          },
        });
        forceReRender();
      },
    });
  },
  changeAnnotationQuery({
    source,
    oldValue,
    newValue,
    scope,
  }: {
    source: DataLayer;
    oldValue: DataLayer['state']['query'];
    newValue: DataLayer['state']['query'];
    scope: 'query-editor' | 'query-library';
  }) {
    if (isEqual(oldValue, newValue)) {
      return;
    }

    // The query editor applies changes live, so the query may already be set when the change is recorded
    const setQuery = (query: DataLayer['state']['query']) => {
      if (source.state.query !== query) {
        source.setState({ query });
        source.runLayer();
      }
    };

    edit({
      meta: { actionId: 'annotation.changeQuery', scope },
      description: t(
        'dashboard-scene.annotation-edit-actions.description.change-annotation-query',
        'Change annotation query'
      ),
      source,
      perform: () => setQuery(newValue),
      undo: () => setQuery(oldValue),
    });
  },
  changeAnnotationPanelFilter({
    source,
    oldValue,
    newValue,
  }: {
    source: DataLayer;
    oldValue?: AnnotationPanelFilter;
    newValue?: AnnotationPanelFilter;
  }) {
    edit({
      meta: { actionId: 'annotation.changePanelFilter' },
      description: t(
        'dashboard-scene.annotation-edit-actions.description.change-annotation-panel-filter',
        'Change annotation panel filter'
      ),
      source,
      perform() {
        source.setState({
          query: {
            ...source.state.query,
            filter: newValue,
          },
        });
        source.runLayer();
      },
      undo() {
        source.setState({
          query: {
            ...source.state.query,
            filter: oldValue,
          },
        });
        source.runLayer();
      },
    });
  },
};
