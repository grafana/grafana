package folders

import (
	"context"

	claims "github.com/grafana/authlib/types"
	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"
	clientrest "k8s.io/client-go/rest"

	foldersv1 "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/nats"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/operators/folder"
	"github.com/grafana/grafana/pkg/operators/inprocess"
	keysapi "github.com/grafana/grafana/pkg/services/apiserver/keys"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// FolderControllerServiceName is the module name of [FolderControllerService].
const FolderControllerServiceName = "folder-controller"

// FolderControllerService runs the folder cascade-delete controller in the Grafana process. It is
// the in-process counterpart of the standalone folder-controller operator, so like it, it deletes
// child folders and dashboards but not alert rules or library elements.
type FolderControllerService struct {
	*inprocess.Service
}

// ProvideFolderControllerService is called by Wire. It is disabled unless the async cascade toggle
// is on at startup, and by disable_controllers.
func ProvideFolderControllerService(
	cfg *setting.Cfg,
	features featuremgmt.FeatureToggles,
	builder *FolderAPIBuilder,
	subscriber nats.Subscriber,
	registry prometheus.Registerer,
	tracer tracing.Tracer,
	unified resource.ResourceClient,
) *FolderControllerService {
	// Only the startup value counts; a later change needs a restart.
	asyncCascadeDelete := features.IsEnabledGlobally(featuremgmt.FlagFolderAsyncCascadeDeleteThroughController) //nolint:staticcheck
	opts := inprocess.Options{
		Tracer:     tracer,
		Subscriber: subscriber,
		Disabled:   cfg.DisableControllers || !asyncCascadeDelete || builder.cascadeConfigProvider == nil,
	}
	// The loopback config serves every API group, dashboards included, with the server's credentials.
	awaitStart := func(ctx context.Context) (*clientrest.Config, error) {
		return builder.cascadeConfigProvider.GetRestConfig(ctx)
	}
	op := folder.NewInProcess(folder.InProcessDeps{
		Search: serviceIdentitySearch{unified},
		Keys:   keysapi.NewGRPCLister(unified, foldersv1.FolderResourceInfo.GroupVersionResource()),
	})
	op.Name = FolderControllerServiceName
	return &FolderControllerService{Service: inprocess.New(op, cfg, registry, awaitStart, opts)}
}

// serviceIdentitySearch runs searches as the namespace's service identity. The server's client
// takes no token the way the standalone one does, and a call with no identity finds nothing.
type serviceIdentitySearch struct {
	resourcepb.ResourceIndexClient
}

func (s serviceIdentitySearch) Search(ctx context.Context, in *resourcepb.ResourceSearchRequest, opts ...grpc.CallOption) (*resourcepb.ResourceSearchResponse, error) {
	ns, err := claims.ParseNamespace(in.GetOptions().GetKey().GetNamespace())
	if err != nil {
		return nil, err
	}
	return s.ResourceIndexClient.Search(identity.WithServiceIdentityContext(ctx, ns.OrgID), in, opts...)
}
