// Package foldercontroller hosts the folder cascade-delete controller in the Grafana server. It is
// apart from the folders package, which pkg/services/folder/folderimpl imports, because the controller
// reaches unified storage and the authz service, and those import packages that import folderimpl.
package foldercontroller

import (
	"context"

	claims "github.com/grafana/authlib/types"
	"github.com/open-feature/go-sdk/openfeature"
	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"
	clientrest "k8s.io/client-go/rest"

	foldersv1 "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/nats"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/operators/folder"
	"github.com/grafana/grafana/pkg/operators/inprocess"
	"github.com/grafana/grafana/pkg/registry/apis/folders"
	"github.com/grafana/grafana/pkg/services/apiserver"
	keysapi "github.com/grafana/grafana/pkg/services/apiserver/keys"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// ServiceName is the module name of [Service].
const ServiceName = "folder-controller"

// Service runs the folder cascade-delete controller in the Grafana process. It is the in-process
// counterpart of the standalone folder-controller operator. It deletes child folders, dashboards,
// alert rules and library panels, the last two from the server's own database.
type Service struct {
	*inprocess.Service
}

// ProvideService is called by Wire. It is disabled unless the async cascade toggle is on at startup,
// and by disable_controllers. The builder orders it after the folder API is registered.
func ProvideService(
	cfg *setting.Cfg,
	_ *folders.FolderAPIBuilder,
	restConfigProvider apiserver.RestConfigProvider,
	subscriber nats.Subscriber,
	registry prometheus.Registerer,
	tracer tracing.Tracer,
	unified resource.ResourceClient,
	sqlStore db.DB,
) *Service {
	// Evaluated like the delete API does, so the controller starts whenever finalizers can be stamped.
	// Only the startup value counts; a later change needs a restart.
	ctx := context.Background()
	asyncCascadeDelete := openfeature.NewDefaultClient().Boolean(ctx, featuremgmt.FlagFolderAsyncCascadeDeleteThroughController, false, openfeature.TransactionContext(ctx))
	opts := inprocess.Options{
		Tracer:     tracer,
		Subscriber: subscriber,
		Disabled:   cfg.DisableControllers || !asyncCascadeDelete || restConfigProvider == nil,
	}
	// The loopback config serves every API group, dashboards included, with the server's credentials.
	awaitStart := func(ctx context.Context) (*clientrest.Config, error) {
		return restConfigProvider.GetRestConfig(ctx)
	}
	op := folder.NewInProcess(folder.InProcessDeps{
		Search:   serviceIdentitySearch{unified},
		Keys:     keysapi.NewGRPCLister(unified, foldersv1.FolderResourceInfo.GroupVersionResource()),
		LegacyDB: legacysql.NewDatabaseProvider(sqlStore),
	})
	op.Name = ServiceName
	return &Service{Service: inprocess.New(op, cfg, registry, awaitStart, opts)}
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
