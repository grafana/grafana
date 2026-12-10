package operators

import (
	"github.com/grafana/grafana/pkg/operators/folder"
	"github.com/grafana/grafana/pkg/operators/provisioning"
	"github.com/grafana/grafana/pkg/operators/standalone"
)

func init() {
	standalone.Register(folder.Operator)
	standalone.Register(provisioning.RepoOperator)
	standalone.Register(provisioning.ConnectionOperator)
	standalone.Register(provisioning.JobsOperator)
	standalone.Register(provisioning.JobQueueOperator)
}
