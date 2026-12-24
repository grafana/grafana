import {
  CustomVariable,
  DataSourceVariable,
  type MultiValueVariable,
  QueryVariable,
  type VariableValue,
} from '@grafana/scenes';

import { isDashboardSceneLike } from '../../scene/types/dashboard';

function valueOnClear(
  variable: Pick<MultiValueVariable, 'state' | 'parent' | 'getRoot' | 'getOptionsForSelect'>,
  value: VariableValue,
  isUserAction: boolean
): VariableValue {
  if (!isUserAction || !variable.state.isMulti || !Array.isArray(value) || value.length !== 0) {
    return value;
  }

  // A section variable may shadow a dashboard variable with the same name.
  const dashboard = variable.getRoot();
  if (!isDashboardSceneLike(dashboard) || dashboard.state.$variables !== variable.parent) {
    return value;
  }

  // Read the saved model at the time of the clear so URL overrides and unsaved selections
  // don't become defaults, and saving a new default takes effect without a reload.
  const model = dashboard.getInitialSaveModel();
  const { name, type } = variable.state;
  let saved: string | string[] | undefined;
  if (model && 'elements' in model) {
    const definition = model.variables?.find((v) => v.spec.name === name);
    if (
      (type === 'custom' && definition?.kind === 'CustomVariable') ||
      (type === 'query' && definition?.kind === 'QueryVariable') ||
      (type === 'datasource' && definition?.kind === 'DatasourceVariable')
    ) {
      saved = definition.spec.current?.value;
    }
  } else {
    saved = model?.templating?.list?.find((v) => v.name === name && v.type === type)?.current?.value;
  }

  if (saved === undefined || saved === '') {
    return value;
  }

  const defaults = Array.isArray(saved) ? saved : [saved];
  const available = new Set(variable.getOptionsForSelect(false).map((option) => option.value));
  return defaults.every((item) => available.has(item)) ? [...defaults] : value;
}

export class DashboardCustomVariable extends CustomVariable {
  override changeValueTo(value: VariableValue, text?: VariableValue, isUserAction = false) {
    super.changeValueTo(valueOnClear(this, value, isUserAction), text, isUserAction);
  }
}

export class DashboardQueryVariable extends QueryVariable {
  override changeValueTo(value: VariableValue, text?: VariableValue, isUserAction = false) {
    super.changeValueTo(valueOnClear(this, value, isUserAction), text, isUserAction);
  }
}

export class DashboardDataSourceVariable extends DataSourceVariable {
  override changeValueTo(value: VariableValue, text?: VariableValue, isUserAction = false) {
    super.changeValueTo(valueOnClear(this, value, isUserAction), text, isUserAction);
  }
}
