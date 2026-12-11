package checkscheduler

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"time"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/k8s"
	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/grafana/grafana-plugin-sdk-go/backend/gtime"
	advisorv0alpha1 "github.com/grafana/grafana/apps/advisor/pkg/apis/advisor/v0alpha1"
	"github.com/grafana/grafana/apps/advisor/pkg/app/checkregistry"
	"github.com/grafana/grafana/apps/advisor/pkg/app/checks"
	"github.com/grafana/grafana/apps/advisor/pkg/app/checktyperegisterer"
	"github.com/grafana/grafana/pkg/infra/leaderelection"
	"github.com/grafana/grafana/pkg/services/org"
	"golang.org/x/time/rate"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/metadata"
)

const defaultEvaluationInterval = 7 * 24 * time.Hour // 7 days
const defaultMaxHistory = 10

var (
	waitInterval                = 5 * time.Second
	waitMaxRetries              = 3
	evalIntervalRandomVariation = 1 * time.Hour
)

// Runner is a "runnable" app used to be able to expose and API endpoint
// with the existing checks types. This does not need to be a CRUD resource, but it is
// the only way existing at the moment to expose the check types.
type Runner struct {
	checkRegistry       checkregistry.CheckService
	checksClient        resource.Client
	checksMetadata      metadata.Getter
	typesClient         resource.Client
	checkTypeSyncer     checktyperegisterer.CheckTypeSyncer
	defaultEvalInterval time.Duration
	maxHistory          int
	log                 logging.Logger
	orgService          org.Service
	stackID             string
	leaderElector       leaderelection.Elector
	// mtNamespaceRate caps how many namespaces per second the MT scheduler
	// starts work for. Zero means defaultMTNamespaceRate.
	mtNamespaceRate rate.Limit
}

// NewRunner creates a new Runner.
func New(cfg app.Config, log logging.Logger, checkTypeSyncer checktyperegisterer.CheckTypeSyncer) (app.Runnable, error) {
	// Read config
	specificConfig, ok := cfg.SpecificConfig.(checkregistry.AdvisorAppConfig)
	if !ok {
		return nil, fmt.Errorf("invalid config type")
	}
	checkRegistry := specificConfig.CheckRegistry
	orgService := specificConfig.OrgService
	evalInterval, err := getEvaluationInterval(specificConfig.PluginConfig)
	if err != nil {
		return nil, err
	}
	maxHistory, err := getMaxHistory(specificConfig.PluginConfig)
	if err != nil {
		return nil, err
	}

	// Prepare storage client
	clientGenerator := k8s.NewClientRegistry(cfg.KubeConfig, k8s.ClientConfig{})
	client, err := clientGenerator.ClientFor(advisorv0alpha1.CheckKind())
	if err != nil {
		return nil, err
	}
	typesClient, err := clientGenerator.ClientFor(advisorv0alpha1.CheckTypeKind())
	if err != nil {
		return nil, err
	}
	metadataClient, err := metadata.NewForConfig(&cfg.KubeConfig)
	if err != nil {
		return nil, err
	}
	checkGVR := schema.GroupVersionResource{
		Group:    advisorv0alpha1.CheckKind().Group(),
		Version:  advisorv0alpha1.CheckKind().Version(),
		Resource: advisorv0alpha1.CheckKind().Plural(),
	}
	checksMetadata := metadataClient.Resource(checkGVR)

	return &Runner{
		checkRegistry:       checkRegistry,
		checksClient:        client,
		typesClient:         typesClient,
		checksMetadata:      checksMetadata,
		checkTypeSyncer:     checkTypeSyncer,
		defaultEvalInterval: evalInterval,
		maxHistory:          maxHistory,
		log:                 log.With("runner", "advisor.checkscheduler"),
		orgService:          orgService,
		stackID:             specificConfig.StackID,
		leaderElector:       specificConfig.LeaderElector,
		mtNamespaceRate:     defaultMTNamespaceRate,
	}, nil
}

// isMT reports whether the runner has neither a stack ID nor an org
// service configured. In that mode the scheduler discovers namespaces from
// the apiserver (see runMT in mtcheckscheduler.go) instead of resolving them
// from local config.
func (r *Runner) isMT() bool {
	return r.stackID == "" && r.orgService == nil
}

func (r *Runner) Run(ctx context.Context) error {
	logger := r.log.WithContext(ctx)
	if r.isMT() {
		if r.leaderElector != nil {
			return r.runMTAsLeader(ctx, logger)
		}
		return r.runMT(ctx, logger)
	}
	return r.runST(ctx, logger)
}

// runST runs the single-tenant scheduler loop, where namespaces are resolved
// from the configured stack ID or org service and work is done serially.
func (r *Runner) runST(ctx context.Context, logger logging.Logger) error {
	// We still need the context to eventually be cancelled to exit this function
	// but we don't want the requests to fail because of it
	ctxWithoutCancel := context.WithoutCancel(ctx)

	// Determine namespaces based on StackID or OrgID
	namespaces, err := checks.GetNamespaces(ctxWithoutCancel, r.stackID, r.orgService)
	if err != nil {
		return fmt.Errorf("failed to get namespaces: %w", err)
	}

	logger.Debug("Scheduling checks", "namespaces", len(namespaces))

	// Get the last created time for this specific namespace
	lastCreatedMap, err := r.checkLastCreated(ctx, logger, namespaces)
	if err != nil {
		logger.Error("Error getting last check creation time", "error", err)
		return err
	}

	// If there are checks already created, run an initial cleanup
	for _, namespace := range namespaces {
		nsLogger := logger.With("namespace", namespace)
		lastCreated := lastCreatedMap[namespace]

		if !lastCreated.IsZero() {
			err = r.cleanupChecks(ctx, nsLogger, namespace)
			if err != nil {
				nsLogger.Error("Error cleaning up old check reports", "error", err)
				return err
			}
			err = r.markUnprocessedChecks(ctx, nsLogger, namespace)
			if err != nil {
				nsLogger.Error("Error marking unprocessed checks", "error", err)
				return err
			}
		}
	}

	nextEvalTime := r.getNextEvalTime(r.defaultEvalInterval, lastCreatedMap)
	ticker := time.NewTicker(nextEvalTime)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			// Get the current last created time for this namespace
			lastCreatedMap, err := r.checkLastCreated(ctx, logger, namespaces)
			if err != nil {
				logger.Error("Error getting last check creation time", "error", err)
				return err
			}

			for _, namespace := range namespaces {
				nsLogger := logger.With("namespace", namespace)
				lastCreated := lastCreatedMap[namespace]

				// If there are checks already created and they are older than the evaluation interval
				// then we can automatically create more
				if !lastCreated.IsZero() && lastCreated.Before(time.Now().Add(-r.defaultEvalInterval)) {
					if err := r.waitForCheckTypesRegistered(ctx, nsLogger, namespace, len(r.checkRegistry.Checks())); err != nil {
						nsLogger.Error("Error waiting for check types to be registered", "error", err)
						return err
					}
					err = r.createChecks(ctx, nsLogger, namespace)
					if err != nil {
						nsLogger.Error("Error creating new check reports", "error", err)
						return err
					}

					// Clean up old checks to avoid going over the limit
					err = r.cleanupChecks(ctx, nsLogger, namespace)
					if err != nil {
						nsLogger.Error("Error cleaning up old check reports", "error", err)
						return err
					}

					// Update the last created time with the new created checks
					lastCreatedMap[namespace] = time.Now()
				}
			}

			// Reset the ticker to the next send interval
			nextEvalTime = r.getNextEvalTime(r.defaultEvalInterval, lastCreatedMap)
			ticker.Reset(nextEvalTime)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (r *Runner) listChecks(ctx context.Context, logger logging.Logger, namespace string) ([]resource.Object, error) {
	list, err := r.checksClient.List(ctx, namespace, resource.ListOptions{
		Limit: 1000, // Avoid pagination for normal uses cases, which is a costly operation
	})
	if err != nil {
		return nil, err
	}

	checks := list.GetItems()
	for list.GetContinue() != "" {
		logger.Debug("List has continue token, listing next page", "continue", list.GetContinue())
		list, err = r.checksClient.List(ctx, namespace, resource.ListOptions{Continue: list.GetContinue(), Limit: 1000})
		if err != nil {
			return nil, err
		}
		checks = append(checks, list.GetItems()...)
	}
	return checks, nil
}

// forEachCheckMetadata lists Check object metadata (PartialObjectMetadata) for a
// namespace, paginating as needed, and calls fn for every item. Passing
// metav1.NamespaceAll lists across all namespaces (used by the MT scheduler for
// cluster-wide discovery). Only object metadata is fetched (no spec/status), which
// keeps these list calls cheap when callers just need fields like the creation
// timestamp.
//
// Items are handed to fn one page at a time and never accumulated: a cluster-wide
// list can span every Check of every tenant, so holding them all would make memory
// grow with the total number of Checks rather than with what the caller keeps.
func (r *Runner) forEachCheckMetadata(ctx context.Context, logger logging.Logger, namespace string, fn func(item *metav1.PartialObjectMetadata)) error {
	client := r.checksMetadata.Namespace(namespace)
	opts := metav1.ListOptions{
		Limit: 1000, // Avoid pagination for normal use cases, which is a costly operation
	}
	for {
		list, err := client.List(ctx, opts)
		if err != nil {
			return err
		}
		for i := range list.Items {
			fn(&list.Items[i])
		}
		if list.GetContinue() == "" {
			return nil
		}
		logger.Debug("List has continue token, listing next page", "continue", list.GetContinue())
		opts.Continue = list.GetContinue()
	}
}

// checkLastCreated returns the creation time of the last check created for a specific namespace.
// This assumes that the checks are created in batches so a batch will have a similar creation time.
func (r *Runner) checkLastCreated(ctx context.Context, log logging.Logger, namespaces []string) (map[string]time.Time, error) {
	lastCreated := map[string]time.Time{}
	for _, namespace := range namespaces {
		err := r.forEachCheckMetadata(ctx, log, namespace, func(item *metav1.PartialObjectMetadata) {
			itemCreated := item.GetCreationTimestamp().Time
			if itemCreated.After(lastCreated[namespace]) {
				lastCreated[namespace] = itemCreated
			}
		})
		if err != nil {
			return nil, err
		}
	}
	return lastCreated, nil
}

func (r *Runner) markUnprocessedChecks(ctx context.Context, log logging.Logger, namespace string) error {
	checkList, err := r.listChecks(ctx, log, namespace)
	if err != nil {
		return err
	}
	for _, item := range checkList {
		if checks.GetStatusAnnotation(item) == "" {
			log.Info("Check is unprocessed, marking as error", "check", item.GetStaticMetadata().Identifier())
			err := checks.SetStatusAnnotation(ctx, r.checksClient, item, checks.StatusAnnotationError)
			if err != nil {
				log.Error("Error setting check status to error", "error", err)
				return err
			}
		}
	}
	return nil
}

// createChecks creates a new check for each check type known to this
// process's in-process registry. The registry is the source of truth for
// what this process can run; CheckType resources in the apiserver can lag
// behind, especially in MT where per-tenant CheckType registration is
// asynchronous relative to the global registry.
func (r *Runner) createChecks(ctx context.Context, logger logging.Logger, namespace string) error {
	for _, check := range r.checkRegistry.Checks() {
		obj := &advisorv0alpha1.Check{
			ObjectMeta: metav1.ObjectMeta{
				GenerateName: "check-",
				Namespace:    namespace,
				Labels: map[string]string{
					checks.TypeLabel: check.ID(),
				},
			},
			Spec: advisorv0alpha1.CheckSpec{},
		}
		id := obj.GetStaticMetadata().Identifier()
		if _, err := r.checksClient.Create(ctx, id, obj, resource.CreateOptions{}); err != nil {
			return fmt.Errorf("error creating check: %w", err)
		}
	}
	return nil
}

// waitForCheckTypesRegistered polls the CheckType list in the given namespace
// until it contains at least `expected` items or waitMaxRetries is exhausted.
// At process startup the registerer can still be in-flight, so this gives
// downstream consumers a chance to see consistent CheckType + Check
// resources. Running out of retries is tolerated: a slow startup must not
// permanently block check creation.
func (r *Runner) waitForCheckTypesRegistered(ctx context.Context, logger logging.Logger, namespace string, expected int) error {
	list, err := r.typesClient.List(ctx, namespace, resource.ListOptions{})
	if err != nil {
		return fmt.Errorf("error listing check types: %w", err)
	}
	for retry := 0; len(list.GetItems()) < expected && retry < waitMaxRetries; retry++ {
		logger.Info("Waiting for all check types to be registered", "retryCount", retry, "waitInterval", waitInterval)
		time.Sleep(waitInterval)
		list, err = r.typesClient.List(ctx, namespace, resource.ListOptions{})
		if err != nil {
			return fmt.Errorf("error listing check types: %w", err)
		}
	}
	return nil
}

// cleanupChecks deletes the olders checks if the number of checks exceeds the limit.
func (r *Runner) cleanupChecks(ctx context.Context, logger logging.Logger, namespace string) error {
	checkList, err := r.listChecks(ctx, logger, namespace)
	if err != nil {
		return err
	}

	logger.Debug("Cleaning up checks", "namespace", namespace, "numChecks", len(checkList))

	// organize checks by type
	checksByType := map[string][]resource.Object{}
	for _, check := range checkList {
		labels := check.GetLabels()
		checkType, ok := labels[checks.TypeLabel]
		if !ok {
			logger.Error("Check type not found in labels", "check", check)
			continue
		}
		checksByType[checkType] = append(checksByType[checkType], check)
	}

	for checkType, checks := range checksByType {
		logger.Debug("Checking checks", "checkType", checkType, "numChecks", len(checks))
		if len(checks) > r.maxHistory {
			logger.Debug("Deleting old checks", "checkType", checkType, "maxHistory", r.maxHistory, "numChecks", len(checks))
			// Sort checks by creation time
			sort.Slice(checks, func(i, j int) bool {
				ti := checks[i].GetCreationTimestamp().Time
				tj := checks[j].GetCreationTimestamp().Time
				return ti.Before(tj)
			})
			// Delete the oldest checks
			for i := 0; i < len(checks)-r.maxHistory; i++ {
				check := checks[i]
				id := check.GetStaticMetadata().Identifier()
				err := r.checksClient.Delete(ctx, id, resource.DeleteOptions{})
				if err != nil {
					return fmt.Errorf("error deleting check: %w", err)
				}
				logger.Debug("Deleted check", "check", check.GetStaticMetadata().Identifier())
			}
		}
	}

	return nil
}

func getEvaluationInterval(pluginConfig map[string]string) (time.Duration, error) {
	evaluationInterval := defaultEvaluationInterval
	configEvaluationInterval, ok := pluginConfig["evaluation_interval"]
	if ok {
		var err error
		evaluationInterval, err = gtime.ParseDuration(configEvaluationInterval)
		if err != nil {
			return 0, fmt.Errorf("invalid evaluation interval: %w", err)
		}
	}
	return evaluationInterval, nil
}

func (r *Runner) getNextEvalTime(defaultEvaluationInterval time.Duration, lastCreated map[string]time.Time) time.Duration {
	nextEvalTime := defaultEvaluationInterval

	// Get the oldest last created time
	baseTime := time.Now()
	for _, lastNamespacedCreated := range lastCreated {
		if !lastNamespacedCreated.IsZero() && lastNamespacedCreated.Before(baseTime) {
			baseTime = lastNamespacedCreated
		}
	}

	// Calculate the next evaluation time and add random variation
	nextEvalTime = time.Until(baseTime.Add(nextEvalTime))
	nextEvalTime += randomJitter(evalIntervalRandomVariation)

	// Ensure we always return a positive duration to avoid ticker panics
	if nextEvalTime <= 0 {
		nextEvalTime = 1 * time.Millisecond
	}

	return nextEvalTime
}

// randomJitter returns a uniformly distributed duration in [0, max) drawn from
// crypto/rand. The value only spreads scheduler ticks so a CSPRNG isn't strictly
// required, but using one keeps us off math/rand. On the effectively impossible
// error path (or a non-positive max) it returns 0, i.e. no jitter.
func randomJitter(max time.Duration) time.Duration {
	if max <= 0 {
		return 0
	}
	n, err := rand.Int(rand.Reader, big.NewInt(max.Nanoseconds()))
	if err != nil {
		return 0
	}
	return time.Duration(n.Int64())
}

func getMaxHistory(pluginConfig map[string]string) (int, error) {
	maxHistory := defaultMaxHistory
	configMaxHistory, ok := pluginConfig["max_history"]
	if ok {
		var err error
		maxHistory, err = strconv.Atoi(configMaxHistory)
		if err != nil {
			return 0, fmt.Errorf("invalid max history: %w", err)
		}
	}
	return maxHistory, nil
}
