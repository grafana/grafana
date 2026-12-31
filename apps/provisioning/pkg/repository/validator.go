package repository

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/apiserver/pkg/admission"

	provisioningadmission "github.com/grafana/grafana/apps/provisioning/pkg/apis/admission"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/util"
)

// Validator is the interface for repository validation.
// It validates repository configuration without requiring external service calls.
type Validator interface {
	Validate(ctx context.Context, cfg *provisioning.Repository) field.ErrorList
}

// RepositoryValidator implements Validator for basic repository configuration checks.
type RepositoryValidator struct {
	allowImageRendering bool
	repoFactory         Factory
	urlValidator        *URLValidator
	pdcEnabled          func(ctx context.Context, namespace string) bool
}

type ValidatorOption func(*RepositoryValidator)

// FIXME: The separation of concerns here is not ideal. RepositoryValidator should not depend on Factory,
// but we need to call Factory.Validate() for structural validation (URL, branch, path, etc.) before
// doing configuration validation. This coupling was introduced to avoid more extensive refactoring.
func NewValidator(allowImageRendering bool, repoFactory Factory, opts ...ValidatorOption) Validator {
	v := &RepositoryValidator{
		allowImageRendering: allowImageRendering,
		repoFactory:         repoFactory,
	}
	for _, opt := range opts {
		opt(v)
	}
	return v
}

func WithURLValidator(urlValidator *URLValidator) ValidatorOption {
	return func(v *RepositoryValidator) {
		v.urlValidator = urlValidator
	}
}

func WithPDCEnabled(enabled func(ctx context.Context, namespace string) bool) ValidatorOption {
	return func(v *RepositoryValidator) {
		v.pdcEnabled = enabled
	}
}

// Validate does structural validation (via Factory.Validate) and configuration checks on the repository object.
// It does not run a health check or compare against existing repositories.
func (v *RepositoryValidator) Validate(ctx context.Context, cfg *provisioning.Repository) field.ErrorList {
	var list field.ErrorList

	// FIXME: Structural validation (URL, branch, path, etc.) is done here via Factory.Validate().
	// This creates a coupling between RepositoryValidator and Factory that is not ideal from a separation
	// of concerns perspective, but avoids more extensive refactoring.
	list = append(list, v.repoFactory.Validate(ctx, cfg)...)
	if cfg.Spec.Title == "" {
		list = append(list, field.Required(field.NewPath("spec", "title"), "a repository title must be given"))
	}

	if cfg.Spec.Sync.Enabled {
		if cfg.Spec.Sync.Target == "" {
			list = append(list, field.Required(field.NewPath("spec", "sync", "target"),
				"The target type is required when sync is enabled"))
		}
	}

	// Reserved names (for now)
	reserved := []string{"classic", "sql", "SQL", "plugins", "legacy", "new", "job", "github", "s3", "gcs", "file", "new", "create", "update", "delete"}
	if slices.Contains(reserved, cfg.Name) {
		list = append(list, field.Invalid(field.NewPath("metadata", "name"), cfg.Name, "Name is reserved, choose a different identifier"))
	}

	if cfg.Spec.Type != provisioning.LocalRepositoryType && cfg.Spec.Local != nil {
		list = append(list, field.Invalid(field.NewPath("spec", "local"),
			cfg.Spec.GitHub, "Local config only valid when type is local"))
	}

	if cfg.Spec.Type != provisioning.GitHubRepositoryType && cfg.Spec.GitHub != nil {
		list = append(list, field.Invalid(field.NewPath("spec", "github"),
			cfg.Spec.GitHub, "Github config only valid when type is github"))
	}

	if cfg.Spec.Type != provisioning.GitHubEnterpriseRepositoryType && cfg.Spec.GitHubEnterprise != nil {
		list = append(list, field.Invalid(field.NewPath("spec", "githubEnterprise"),
			cfg.Spec.GitHubEnterprise, "GitHub Enterprise config only valid when type is githubEnterprise"))
	}

	if cfg.Spec.Type != provisioning.GitRepositoryType && cfg.Spec.Git != nil {
		list = append(list, field.Invalid(field.NewPath("spec", "git"),
			cfg.Spec.Git, "Git config only valid when type is git"))
	}

	list = append(list, validateWorkflowOptions(cfg)...)
	list = append(list, validateCommitOptions(cfg)...)

	for _, w := range cfg.Spec.Workflows {
		switch w {
		case provisioning.WriteWorkflow: // valid; no fall thru
		case provisioning.BranchWorkflow:
			if !cfg.Spec.Type.IsGit() {
				list = append(list, field.Invalid(field.NewPath("spec", "workflow"), w, "branch is only supported on git repositories"))
			}
		default:
			list = append(list, field.Invalid(field.NewPath("spec", "workflow"), w, "invalid workflow"))
		}
	}

	// Validating the presence of finalizers in resources not marked for deletion.
	// DeletionTimestamp.IsZero() is nil-safe (pointer receiver) and true exactly
	// when the resource is not being deleted.
	if cfg.DeletionTimestamp.IsZero() {
		if len(cfg.Finalizers) == 0 {
			list = append(list,
				field.Invalid(
					field.NewPath("medatada", "finalizers"),
					cfg.Finalizers,
					"cannot have no finalizers set on resources not marked for deletion",
				),
			)
		}
	}

	if slices.Contains(cfg.Finalizers, RemoveOrphanResourcesFinalizer) &&
		slices.Contains(cfg.Finalizers, ReleaseOrphanResourcesFinalizer) {
		list = append(list,
			field.Invalid(
				field.NewPath("medatada", "finalizers"),
				cfg.Finalizers,
				"cannot have both remove and release orphan resources finalizers",
			),
		)
	}

	for _, f := range cfg.Finalizers {
		if !slices.Contains(SupportedFinalizers, f) {
			list = append(list,
				field.Invalid(
					field.NewPath("medatada", "finalizers"),
					cfg.Finalizers,
					fmt.Sprintf("unknown finalizer: %s", f),
				),
			)
		}
	}

	list = append(list, v.validateDashboardPreviews(cfg)...)

	if cfg.Spec.Webhook != nil && cfg.Spec.Webhook.BaseURL != "" {
		list = append(list, validateWebhookBaseURL(cfg.Spec.Webhook.BaseURL)...)
	}
	list = append(list, validatePDCNetwork(cfg)...)
	list = append(list, v.validatePrivateEndpoint(ctx, cfg)...)

	return list
}

func validatePDCNetwork(cfg *provisioning.Repository) field.ErrorList {
	if cfg.Spec.SocksProxyUsername == "" {
		return nil
	}
	pdcTypes := []provisioning.RepositoryType{provisioning.GitRepositoryType, provisioning.GitHubEnterpriseRepositoryType, provisioning.GitLabRepositoryType}
	if !cfg.HasConnection() && slices.Contains(pdcTypes, cfg.Spec.Type) {
		return nil
	}
	return field.ErrorList{
		field.Invalid(field.NewPath("spec", "socksProxyUsername"), cfg.Spec.SocksProxyUsername,
			"a PDC network is only supported on git, GitHub Enterprise and GitLab repositories that sign in with a token"),
	}
}

func (v *RepositoryValidator) validatePrivateEndpoint(ctx context.Context, cfg *provisioning.Repository) field.ErrorList {
	rawURL := cfg.URL()
	if rawURL == "" {
		return nil
	}

	if cfg.Spec.SocksProxyUsername != "" && v.pdcEnabled != nil && v.pdcEnabled(ctx, cfg.Namespace) {
		return nil
	}

	if !hasURLHost(rawURL) {
		return nil
	}

	// No validator is configured, the URL is not validated.
	if util.IsInterfaceNil(v.urlValidator) {
		return nil
	}

	if err := v.urlValidator.ValidateURL(ctx, rawURL); err != nil {
		return field.ErrorList{
			field.Invalid(
				field.NewPath("spec", string(cfg.Spec.Type), "url"),
				rawURL,
				"repository URL host must resolve to a public or allowed address",
			),
		}
	}

	return nil
}

func hasURLHost(rawURL string) bool {
	parsed, err := url.Parse(rawURL)
	return err == nil && parsed.Hostname() != ""
}

// validateWorkflowOptions rejects branch, commit and pull request options on repository
// types that cannot use them. These options are only meaningful for the branch workflow
// (git-only), and pull requests additionally require a hosting provider. Rejecting them
// avoids silently storing configuration that can never take effect.
func validateWorkflowOptions(cfg *provisioning.Repository) field.ErrorList {
	var list field.ErrorList

	switch cfg.Spec.Type {
	case provisioning.LocalRepositoryType:
		// Local repositories support neither the branch workflow nor pull requests.
		if cfg.Spec.Branch != nil {
			list = append(list, field.Invalid(field.NewPath("spec", "branch"),
				cfg.Spec.Branch, "branch options are not supported on local repositories"))
		}
		if cfg.Spec.Commit != nil {
			list = append(list, field.Invalid(field.NewPath("spec", "commit"),
				cfg.Spec.Commit, "commit options are not supported on local repositories"))
		}
		if cfg.Spec.PullRequest != nil {
			list = append(list, field.Invalid(field.NewPath("spec", "pullRequest"),
				cfg.Spec.PullRequest, "pull request options are not supported on local repositories"))
		}
	case provisioning.GitRepositoryType:
		// Plain git supports the branch workflow but cannot open pull requests.
		if cfg.Spec.PullRequest != nil {
			list = append(list, field.Invalid(field.NewPath("spec", "pullRequest"),
				cfg.Spec.PullRequest, "pull request options are not supported on git repositories"))
		}
	default:
		// Hosting providers (github, githubEnterprise, bitbucket, gitlab) support all options.
	}

	return list
}

// validateCommitOptions keeps the two ways of setting a commit identity apart: the
// signer identity only applies to signed commits, and the author override only
// applies when commits are not signed.
func validateCommitOptions(cfg *provisioning.Repository) field.ErrorList {
	commit := cfg.Spec.Commit
	if commit == nil {
		return nil
	}

	path := field.NewPath("spec", "commit")
	var list field.ErrorList

	if commit.SigningMethod == "" {
		const detail = "signer identity requires a signing method; use authorName/authorEmail to set the commit author without signing"
		if commit.SignerName != "" {
			list = append(list, field.Invalid(path.Child("signerName"), commit.SignerName, detail))
		}
		if commit.SignerEmail != "" {
			list = append(list, field.Invalid(path.Child("signerEmail"), commit.SignerEmail, detail))
		}
		if commit.SignerIsAuthor {
			list = append(list, field.Invalid(path.Child("signerIsAuthor"), commit.SignerIsAuthor, detail))
		}

		return list
	}

	const detail = "author override is not allowed when commit signing is enabled; use signerName/signerEmail with signerIsAuthor instead"
	if commit.AuthorName != "" {
		list = append(list, field.Invalid(path.Child("authorName"), commit.AuthorName, detail))
	}
	if commit.AuthorEmail != "" {
		list = append(list, field.Invalid(path.Child("authorEmail"), commit.AuthorEmail, detail))
	}

	return list
}

func (v *RepositoryValidator) validateDashboardPreviews(cfg *provisioning.Repository) field.ErrorList {
	if v.allowImageRendering {
		return nil
	}
	// Mirror the runtime accessor so validation covers every provider (GitHub reads
	// its own config; others read PullRequest) and can never drift from it.
	if cfg.ShouldGenerateDashboardPreviews() {
		return field.ErrorList{field.Invalid(field.NewPath("spec", "generateDashboardPreviews"),
			true, "image rendering is not enabled")}
	}

	return nil
}

func validateWebhookBaseURL(baseURL string) field.ErrorList {
	var list field.ErrorList
	fld := field.NewPath("spec", "webhook", "baseUrl")

	parsed, err := url.Parse(baseURL)
	if err != nil {
		list = append(list, field.Invalid(fld, baseURL, "must be a valid URL"))
		return list
	}

	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		list = append(list, field.Invalid(fld, baseURL, "must use HTTP or HTTPS scheme"))
	}

	if parsed.Host == "" {
		list = append(list, field.Invalid(fld, baseURL, "must include a host"))
	}

	return list
}

func FromFieldError(err *field.Error) *provisioning.TestResults {
	return &provisioning.TestResults{
		Code:    http.StatusBadRequest,
		Success: false,
		Errors: []provisioning.ErrorDetails{{
			Type:   metav1.CauseType(err.Type),
			Field:  err.Field,
			Detail: err.Detail,
		}},
	}
}

// AdmissionValidator handles validation for Repository resources during admission.
//
// Validation during admission is limited to structural checks that do not require
// decrypting secrets or calling external services (e.g., Git hosting APIs). This ensures
// fast, synchronous validation without side effects.
//
// For runtime validation that requires secrets or external service checks, use the
// Test() method on the Repository interface instead.
//
// AdmissionValidator wraps a list of Validators that are called after basic validation passes.
// the order of the validators is important, the first validator that returns an error will stop the validation process.
type AdmissionValidator struct {
	validators     []Validator
	allowedTargets []provisioning.SyncTargetType
}

// NewAdmissionValidator creates a new repository admission validator.
// validators are called after basic validation passes.
// the order of the validators is important, the first validator that returns an error will stop the validation process.
func NewAdmissionValidator(allowedTargets []provisioning.SyncTargetType, validators ...Validator) *AdmissionValidator {
	return &AdmissionValidator{
		validators:     validators,
		allowedTargets: allowedTargets,
	}
}

// Validate validates Repository resources during admission.
// This method is called by the admission webhook and performs additional checks
// that are specific to admission (e.g., comparing old vs new objects).
//
// The returned error is an apierrors.StatusError containing field.ErrorList when
// validation fails. Callers can use apierrors.StatusError to extract the field errors.
func (v *AdmissionValidator) Validate(ctx context.Context, a admission.Attributes, o admission.ObjectInterfaces) error {
	// AdmissionValidator is only for CREATE and UPDATE operations
	if a.GetOperation() == admission.Delete {
		return nil
	}

	if a.GetSubresource() != "" && !provisioningadmission.SpecAndSecureChanged(a) {
		return nil // pure status patch: spec/secure untouched, nothing to (re)validate
	}

	obj := a.GetObject()
	if obj == nil {
		return nil
	}

	// Do not validate objects we are trying to delete
	meta, _ := utils.MetaAccessor(obj)
	if meta.GetDeletionTimestamp() != nil {
		return nil
	}

	// Block creations of pending-deleted resources and mutations on resources whose namespace is pending deletion.
	// Allows for updates that remove the pending-delete label (explicit unlock).
	if err := provisioningadmission.ValidatePendingDeletion(a, meta); err != nil {
		return err
	}

	r, ok := obj.(*provisioning.Repository)
	if !ok {
		return fmt.Errorf("expected repository configuration, got %T", obj)
	}

	// Copy previous values if they exist
	if a.GetOldObject() != nil {
		if oldRepo, ok := a.GetOldObject().(*provisioning.Repository); ok {
			if a.GetOperation() == admission.Update && RequiresNewTokenForURLChange(r, oldRepo) {
				return invalidRepositoryError(a.GetName(), field.ErrorList{
					field.Forbidden(
						field.NewPath("secure", "token"),
						"a new token is required when changing the repository URL",
					),
				})
			}
			CopySecureValues(r, oldRepo)
		}
	}

	isCreate := a.GetOperation() == admission.Create

	// Admission-specific checks that compare old vs new objects
	// These cannot be done in Validate because they need the old object or operation type
	var list field.ErrorList
	if a.GetOperation() == admission.Update {
		oldRepo := a.GetOldObject().(*provisioning.Repository)
		if r.Spec.Type != oldRepo.Spec.Type {
			list = append(list, field.Forbidden(field.NewPath("spec", "type"),
				"Changing repository type is not supported"))
		}

		// Do not allow changing the sync target once anything has synced successfully
		if r.Spec.Sync.Target != oldRepo.Spec.Sync.Target && len(oldRepo.Status.Stats) > 0 {
			list = append(list, field.Forbidden(field.NewPath("spec", "sync", "target"),
				"Changing sync target after running sync is not supported"))
		}
	}

	if isCreate && r.Spec.Sync.Enabled && !slices.Contains(v.allowedTargets, r.Spec.Sync.Target) {
		list = append(list,
			field.Invalid(
				field.NewPath("spec", "target"),
				r.Spec.Sync.Target,
				"sync target is not supported"))
	}

	// Early exit if admission-specific checks failed
	if len(list) > 0 {
		return invalidRepositoryError(a.GetName(), list)
	}

	// Switching the sync off introduces no content to authorize, and a repository whose path
	// or URL has stopped being permitted must still be able to turn its own sync off.
	if !isSyncDisableOnly(a, r) {
		for _, validator := range v.validators {
			list = append(list, validator.Validate(ctx, r)...)
			if len(list) > 0 {
				return invalidRepositoryError(a.GetName(), list)
			}
		}
	}

	return nil
}

// isSyncDisableOnly reports whether this update only turns off a running sync. Finalizers and
// secure values count as changes too: both carry rules the validators enforce.
func isSyncDisableOnly(a admission.Attributes, r *provisioning.Repository) bool {
	if a.GetOperation() != admission.Update {
		return false
	}
	old, ok := a.GetOldObject().(*provisioning.Repository)
	if !ok || !old.Spec.Sync.Enabled || r.Spec.Sync.Enabled {
		return false
	}

	// The interval is excluded because the mutator clamps it to min_sync_interval before this
	// runs, so raising that setting would make every disable look like a second change.
	want := old.DeepCopy()
	want.Spec.Sync.Enabled = false
	want.Spec.Sync.IntervalSeconds = r.Spec.Sync.IntervalSeconds
	return apiequality.Semantic.DeepEqual(&r.Spec, &want.Spec) &&
		apiequality.Semantic.DeepEqual(&r.Secure, &want.Secure) &&
		slices.Equal(r.Finalizers, want.Finalizers)
}

func invalidRepositoryError(name string, list field.ErrorList) error {
	return apierrors.NewInvalid(
		provisioning.RepositoryResourceInfo.GroupVersionKind().GroupKind(),
		name, list)
}
