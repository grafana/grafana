package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/grafana/grafana-app-sdk/logging"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/utils"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// recentHealthyDuration defines how recent a health check must be to be considered "recent" when healthy
	recentHealthyDuration = 5 * time.Minute
	// recentHealthyDuration defines how recent a health check must be to be considered "recent" when unhealthy
	recentUnhealthyDuration = 1 * time.Minute
	// healthCheckTimeout bounds a single repository test, including client retries, so a hung
	// connection to the remote cannot block a controller worker indefinitely.
	healthCheckTimeout = 30 * time.Second
)

var errRepositoryHealthTimeout = errors.New("repository health check timeout")

// StatusPatcher defines the interface for updating repository status
//
//go:generate mockery --name=StatusPatcher
type StatusPatcher interface {
	Patch(ctx context.Context, repo *provisioning.Repository, patchOperations ...map[string]interface{}) error
}

// RepositoryHealthCheckerInterface defines the interface for repository health checking operations
//
//go:generate mockery --name=RepositoryHealthCheckerInterface --structname=MockRepositoryHealthChecker
type RepositoryHealthCheckerInterface interface {
	ShouldCheckHealth(repo *provisioning.Repository) bool
	RefreshHealth(ctx context.Context, repo repository.Repository) (*provisioning.TestResults, provisioning.RepositoryHealthStatus, error)
	RefreshHealthWithPatchOps(ctx context.Context, repo repository.Repository) (HealthResultWithPatchOps, error)
	RefreshTimestamp(ctx context.Context, repo *provisioning.Repository) error
	RecordFailure(ctx context.Context, failureType provisioning.RepositoryHealthFailureType, err error, repo *provisioning.Repository) error
	HasRecentFailure(healthStatus provisioning.RepositoryHealthStatus, failureType provisioning.RepositoryHealthFailureType) bool
}

// HealthResultWithPatchOps contains health-check results and patch operations
// to be applied in a single status patch request.
type HealthResultWithPatchOps struct {
	TestResults    *provisioning.TestResults
	HealthStatus   provisioning.RepositoryHealthStatus
	ReadyCondition metav1.Condition
	PatchOps       []map[string]interface{}
}

// RepositoryHealthChecker provides unified health checking for repositories
type RepositoryHealthChecker struct {
	statusPatcher         StatusPatcher
	tester                repository.Tester
	healthMetricsRecorder HealthMetricsRecorder
	timeout               time.Duration
}

// NewRepositoryHealthChecker creates a new repository health checker
func NewRepositoryHealthChecker(
	statusPatcher StatusPatcher,
	tester repository.Tester,
	healthMetricsRecorder HealthMetricsRecorder,
) *RepositoryHealthChecker {
	return &RepositoryHealthChecker{
		statusPatcher:         statusPatcher,
		tester:                tester,
		healthMetricsRecorder: healthMetricsRecorder,
		timeout:               healthCheckTimeout,
	}
}

// ShouldCheckHealth determines if a repository health check should be performed
func (hc *RepositoryHealthChecker) ShouldCheckHealth(repo *provisioning.Repository) bool {
	// If the repository has been updated, run the health check
	if repo.Generation != repo.Status.ObservedGeneration {
		return true
	}

	// While the hook-failure cooldown is still active, skip the health check so health status is not overwritten.
	if hc.inHookFailureCooldown(repo) {
		return false
	}

	// Check general timing for health checks
	return !hc.hasRecentHealthCheck(repo.Status.Health)
}

// inHookFailureCooldown reports whether hook-failure cooldown suppression
// should currently apply to this repository.
// No workflows implies no webhook is expected, thus no cooldown
// (e.g. when deleting an existing webhook).
func (hc *RepositoryHealthChecker) inHookFailureCooldown(repo *provisioning.Repository) bool {
	if repo == nil || len(repo.Spec.Workflows) == 0 {
		return false
	}
	return hc.HasRecentFailure(repo.Status.Health, provisioning.HealthFailureHook)
}

// hasRecentHealthCheck checks if a health check was performed recently (for timing purposes)
func (hc *RepositoryHealthChecker) hasRecentHealthCheck(healthStatus provisioning.RepositoryHealthStatus) bool {
	if healthStatus.Checked == 0 {
		return false // Never checked
	}

	age := time.Since(time.UnixMilli(healthStatus.Checked))
	if healthStatus.Healthy {
		return age <= recentHealthyDuration
	}
	return age <= recentUnhealthyDuration // Recent if checked within 1 minute when unhealthy
}

// HasRecentFailure checks if there's a recent failure of a specific type
func (hc *RepositoryHealthChecker) HasRecentFailure(healthStatus provisioning.RepositoryHealthStatus, failureType provisioning.RepositoryHealthFailureType) bool {
	if healthStatus.Checked == 0 || healthStatus.Healthy || healthStatus.Error != failureType {
		return false // No failure of this type
	}

	age := time.Since(time.UnixMilli(healthStatus.Checked))
	return age <= recentUnhealthyDuration
}

// RecordFailureAndUpdate records a failure and updates the repository status
func (hc *RepositoryHealthChecker) RecordFailure(ctx context.Context, failureType provisioning.RepositoryHealthFailureType, err error, repo *provisioning.Repository) error {
	// Create the health status with the failure
	healthStatus := hc.recordFailure(failureType, err)

	// Create patch operation
	patchOp := map[string]interface{}{
		"op":    "replace",
		"path":  "/status/health",
		"value": healthStatus,
	}

	// Apply the patch
	return hc.statusPatcher.Patch(ctx, repo, patchOp)
}

// recordFailure creates a health status with a specific failure
func (hc *RepositoryHealthChecker) recordFailure(failureType provisioning.RepositoryHealthFailureType, err error) provisioning.RepositoryHealthStatus {
	return provisioning.RepositoryHealthStatus{
		Healthy: false,
		Error:   failureType,
		Checked: time.Now().UnixMilli(),
		Message: []string{err.Error()},
	}
}

// hasHealthStatusChanged checks if the health status has meaningfully changed
func (hc *RepositoryHealthChecker) hasHealthStatusChanged(old, new provisioning.RepositoryHealthStatus) bool {
	if old.Healthy != new.Healthy {
		return true
	}

	if old.Error != new.Error {
		return true
	}

	if !slices.Equal(old.Message, new.Message) {
		return true
	}

	recent := recentUnhealthyDuration
	if new.Healthy {
		recent = recentHealthyDuration
	}
	if time.UnixMilli(new.Checked).Sub(time.UnixMilli(old.Checked)) > recent {
		return true
	}

	return false
}

// RefreshHealth performs a health check on an existing repository,
// updates its status if needed, and returns the test results
func (hc *RepositoryHealthChecker) RefreshHealth(ctx context.Context, repo repository.Repository) (*provisioning.TestResults, provisioning.RepositoryHealthStatus, error) {
	cfg := repo.Config()

	// Use health checker to perform comprehensive health check with existing status
	testResults, newHealthStatus, err := hc.refreshHealth(ctx, repo, cfg.Status.Health)
	if err != nil {
		return nil, provisioning.RepositoryHealthStatus{}, fmt.Errorf("health check failed: %w", err)
	}

	// Only update if health status actually changed
	if hc.hasHealthStatusChanged(cfg.Status.Health, newHealthStatus) {
		patchOp := map[string]interface{}{
			"op":    "replace",
			"path":  "/status/health",
			"value": newHealthStatus,
		}

		if err := hc.statusPatcher.Patch(ctx, cfg, patchOp); err != nil {
			return testResults, newHealthStatus, fmt.Errorf("update health status: %w", err)
		}
	}

	return testResults, newHealthStatus, nil
}

// RefreshHealthWithPatchOps performs a health check on an existing repository
// and returns the health result and patch operations to apply.
// This method does NOT apply the patch itself, allowing the caller to batch
// multiple status updates together to avoid race conditions.
//
// When the hook-failure cooldown is active, the refresh is skipped to avoid
// overwriting the recorded hook failure.
func (hc *RepositoryHealthChecker) RefreshHealthWithPatchOps(ctx context.Context, repo repository.Repository) (HealthResultWithPatchOps, error) {
	cfg := repo.Config()

	if hc.inHookFailureCooldown(cfg) {
		logging.FromContext(ctx).Info("skipping health refresh while hook failure cooldown is active")
		// No fresh test result to classify here, so keep whatever reason the
		// Ready condition already carries rather than overwriting it.
		reason := provisioning.ReasonInvalidSpec
		if existing := meta.FindStatusCondition(cfg.Status.Conditions, provisioning.ConditionTypeReady); existing != nil {
			reason = existing.Reason
		}
		return HealthResultWithPatchOps{
			HealthStatus:   cfg.Status.Health,
			ReadyCondition: buildReadyConditionWithReason(cfg.Status.Health, reason),
		}, nil
	}

	// Use health checker to perform comprehensive health check with existing status
	testResults, newHealthStatus, err := hc.refreshHealth(ctx, repo, cfg.Status.Health)
	if err != nil {
		return HealthResultWithPatchOps{}, fmt.Errorf("health check failed: %w", err)
	}

	var patchOps []map[string]interface{}
	if hc.hasHealthStatusChanged(cfg.Status.Health, newHealthStatus) {
		patchOps = []map[string]interface{}{{
			"op":    "replace",
			"path":  "/status/health",
			"value": newHealthStatus,
		}}
	}

	return HealthResultWithPatchOps{
		TestResults:    testResults,
		HealthStatus:   newHealthStatus,
		ReadyCondition: buildReadyConditionWithReason(newHealthStatus, classifyTestResultReason(testResults)),
		PatchOps:       patchOps,
	}, nil
}

// RefreshTimestamp updates the health status timestamp without changing other fields
func (hc *RepositoryHealthChecker) RefreshTimestamp(ctx context.Context, repo *provisioning.Repository) error {
	// Update the timestamp on the existing health status
	healthStatus := repo.Status.Health
	healthStatus.Checked = time.Now().UnixMilli()

	// Create patch operation
	patchOp := map[string]interface{}{
		"op":    "replace",
		"path":  "/status/health",
		"value": healthStatus,
	}

	// Apply the patch
	return hc.statusPatcher.Patch(ctx, repo, patchOp)
}

// refreshHealth performs a comprehensive health check
// Returns test results, health status, and any error
func (hc *RepositoryHealthChecker) refreshHealth(ctx context.Context, repo repository.Repository, existingStatus provisioning.RepositoryHealthStatus) (*provisioning.TestResults, provisioning.RepositoryHealthStatus, error) {
	logger := logging.FromContext(ctx)
	start := time.Now()
	outcome := utils.SuccessOutcome
	cause := ""
	defer func() {
		hc.healthMetricsRecorder.RecordHealthCheck("repository", outcome, cause, time.Since(start).Seconds())
	}()

	testCtx, cancel := context.WithTimeoutCause(ctx, hc.timeout, errRepositoryHealthTimeout)
	defer cancel()

	res, err := hc.tester.Test(testCtx, repo)
	if errors.Is(context.Cause(testCtx), errRepositoryHealthTimeout) {
		err = fmt.Errorf("repository health check timed out after %s: %w: %w", hc.timeout, repository.ErrServerUnavailable, context.DeadlineExceeded)
	} else if testCtx.Err() != nil && !errors.Is(err, testCtx.Err()) {
		err = errors.Join(err, testCtx.Err())
	}
	if err != nil {
		outcome = utils.ErrorOutcome
		cause = classifyHealthCheckErrorCause(err)
		logger.Error("failed to test repository", "error", err)
		return nil, existingStatus, fmt.Errorf("failed to test repository: %w", err)
	}

	if !res.Success {
		// Build error messages
		var errorMsgs []string
		for _, testErr := range res.Errors {
			if testErr.Detail != "" {
				errorMsgs = append(errorMsgs, testErr.Detail)
			}
		}

		healthStatus := provisioning.RepositoryHealthStatus{
			Healthy: false,
			Error:   provisioning.HealthFailureHealth,
			Checked: time.Now().UnixMilli(),
			Message: errorMsgs,
		}

		// Log why the repository is now considered unhealthy so the reason is
		// captured at detection time, not only when a later sync is skipped.
		logger.Warn("repository health check failed, marking repository unhealthy", "messages", errorMsgs)

		return res, healthStatus, nil
	}

	// Health check succeeded
	now := time.Now()
	healthStatus := provisioning.RepositoryHealthStatus{
		Healthy: true,
		Checked: now.UnixMilli(),
	}

	// If the existing status is already healthy with no error messages and
	// the last check was recent (within 30 seconds), preserve the existing timestamp
	// to avoid unnecessary updates
	if existingStatus.Healthy && existingStatus.Error == "" && len(existingStatus.Message) == 0 {
		lastCheckedTime := time.UnixMilli(existingStatus.Checked)
		if now.Sub(lastCheckedTime) < 30*time.Second {
			healthStatus.Checked = existingStatus.Checked
		}
	}

	return res, healthStatus, nil
}
