package config

import (
	"context"
	"errors"
	"time"

	"github.com/grafana/grafana-app-sdk/simple"

	"github.com/grafana/grafana/apps/alerting/rules/pkg/apis/alerting/v1beta1"
)

type RuleRef struct {
	UID         string
	FolderUID   string
	IsRecording bool
}

type RuleSequenceMembership struct {
	SequenceUID string
	Found       bool
}

var (
	ErrInvalidRuntimeConfig = errors.New("invalid runtime config provided to alerting/rules app")
)

// RuntimeConfig holds configuration values needed at runtime by the alerting/rules app from the running Grafana instance.
type RuntimeConfig struct {
	// function to check folder existence given its uid
	FolderValidator func(ctx context.Context, folderUID string) (bool, error)
	// base evaluation interval
	BaseEvaluationInterval time.Duration
	// set of strings which are illegal for label keys on rules
	ReservedLabelKeys             map[string]struct{}
	NotificationSettingsValidator func(ctx context.Context, notificationSettings v1beta1.AlertRuleNotificationSettings) error
	ResolveRuleRef                func(ctx context.Context, uid string) (RuleRef, bool, error)
	// ResolveSequenceMemberships reports which RuleSequence (if any) in namespace
	// owns each of the given recording and alert rule UIDs. Each kind gets its own
	// map because a recording rule and an alert rule can share a name.
	ResolveSequenceMemberships func(ctx context.Context, namespace string, recordingRuleUIDs, alertRuleUIDs []string) (recording, alerting map[string]RuleSequenceMembership, err error)
	// AllowDeletingSequenceMembers permits org cleanup to remove rules even when
	// membership resolution has not observed sequence deletion yet.
	AllowDeletingSequenceMembers func(context.Context) (bool, error)
	// WatchNamespace scopes the RuleSequence finalizer cleanup informer to one
	// namespace. Empty watches all namespaces. An instance that serves a single
	// namespace must set it, since its storage identity rejects a watch across
	// all namespaces.
	WatchNamespace string
	// The search handlers back the per-kind compatibility routes. They are built
	// by the registry with access to the alerting services.
	SearchAlertRulesHandler     simple.AppCustomRouteHandler
	SearchRecordingRulesHandler simple.AppCustomRouteHandler
	// CheckExternalRulerSyncDatasource validates that uid is usable as an
	// external ruler sync source, returning a non-nil error if not. Nil
	// disables the check (returns no error).
	CheckExternalRulerSyncDatasource func(ctx context.Context, uid string) error
}
