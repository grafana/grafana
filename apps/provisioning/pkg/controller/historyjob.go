package controller

import (
	"context"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/client-go/tools/cache"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana-app-sdk/operator"
	"github.com/grafana/grafana-app-sdk/resource"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	client "github.com/grafana/grafana/apps/provisioning/pkg/generated/clientset/versioned/typed/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
)

const (
	historyJobControllerLoggerName = "provisioning-historyjob-controller"
)

// HistoryJobController manages the cleanup of old HistoryJob entries.
type HistoryJobController struct {
	client         client.ProvisioningV0alpha1Interface
	logger         logging.Logger
	expirationTime time.Duration
}

// NewHistoryJobController creates a new HistoryJobController.
func NewHistoryJobController(
	provisioningClient client.ProvisioningV0alpha1Interface,
	expirationTime time.Duration,
) *HistoryJobController {
	return &HistoryJobController{
		client:         provisioningClient,
		logger:         logging.DefaultLogger.With("logger", historyJobControllerLoggerName),
		expirationTime: expirationTime,
	}
}

// EventHandler returns the informer event handlers for the controller. Register
// it with the HistoricJobs informer so resync events trigger cleanup of expired jobs.
// Deletes run under ctx, so cancelling it aborts in-flight requests on shutdown.
func (c *HistoryJobController) EventHandler(ctx context.Context) cache.ResourceEventHandlerFuncs {
	return cache.ResourceEventHandlerFuncs{
		AddFunc: func(obj interface{}) {
			c.cleanupListedJob(ctx, obj)
		},
		UpdateFunc: func(oldObj, newObj interface{}) {
			c.cleanupListedJob(ctx, newObj)
		},
	}
}

// Watcher handles the HistoricJobs delivered by the SDK periodic informer.
func (c *HistoryJobController) Watcher() operator.ResourceWatcher {
	return &operator.SimpleWatcher{
		AddFunc: func(ctx context.Context, obj resource.Object) error {
			c.cleanupJob(ctx, obj)
			return nil
		},
	}
}

func (c *HistoryJobController) cleanupListedJob(ctx context.Context, obj any) {
	job, ok := obj.(*provisioning.HistoricJob)
	if !ok {
		c.logger.Error("unexpected object type - expected HistoricJob", "type", obj)
		return
	}

	c.cleanupJob(ctx, job)
}

func (c *HistoryJobController) cleanupJob(ctx context.Context, job metav1.Object) {
	age := time.Since(job.GetCreationTimestamp().Time)

	// Only cleanup jobs older than expiration time
	if age <= c.expirationTime {
		return
	}

	logger := c.logger.With(
		"job", job.GetName(),
		"namespace", job.GetNamespace(),
		"age", age,
	)

	logger.Debug("start cleanup expired historic job")

	namespace := job.GetNamespace()
	ctx, _, err := identity.WithProvisioningIdentity(ctx, namespace)
	if err != nil {
		logger.Error("failed to set provisioning identity", "error", err)
		return
	}

	ctx = request.WithNamespace(ctx, namespace)
	err = c.client.HistoricJobs(job.GetNamespace()).Delete(ctx, job.GetName(), metav1.DeleteOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			logger.Debug("historic job already deleted")
			return
		}
		if ctx.Err() != nil {
			logger.Debug("historic job cleanup cancelled", "error", err)
			return
		}
		logger.Error("failed to delete expired historic job", "error", err)
		return
	}

	logger.Info("deleted expired historic job")
}
