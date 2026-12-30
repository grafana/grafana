//go:build wireinject

package wireext

import (
	"github.com/google/wire"
	sdkhttpclient "github.com/grafana/grafana-plugin-sdk-go/backend/httpclient"

	"github.com/grafana/grafana/pkg/api"
	"github.com/grafana/grafana/pkg/infra/httpclient"
	"github.com/grafana/grafana/pkg/infra/httpclient/httpclientprovider"
	"github.com/grafana/grafana/pkg/infra/leaderelection"
	ngmetrics "github.com/grafana/grafana/pkg/services/ngalert/metrics"
	"github.com/grafana/grafana/pkg/services/oauthtoken"
	"github.com/grafana/grafana/pkg/services/preference/prefimpl"
	"github.com/grafana/grafana/pkg/storage/legacysql/legacywatch"
)

// APITestsSet supplies the owned resources and providers shared by both test injectors.
var APITestsSet = wire.NewSet(
	httpclientprovider.NewForConfig,
	wire.Bind(new(httpclient.Provider), new(*sdkhttpclient.Provider)),
	wire.Value(api.ServerOptions{}),
	legacywatch.ProvideDisabledPublisher,
	leaderelection.NewDefaultElector,
	wire.Bind(new(leaderelection.Elector), new(*leaderelection.DefaultElector)),
	oauthtoken.ProvideService,
	wire.Bind(new(oauthtoken.OAuthTokenService), new(*oauthtoken.Service)),
	ngmetrics.ProvideService,
	prefimpl.ProvideService,
)
