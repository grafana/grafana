package provisioning

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/grafana/alerting/definition"
	alertingModels "github.com/grafana/alerting/models"
	alertingNotify "github.com/grafana/alerting/notify"
	"github.com/grafana/alerting/receivers/schema"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/components/simplejson"
	"github.com/grafana/grafana/pkg/infra/log"
	ac "github.com/grafana/grafana/pkg/services/accesscontrol"
	ngalertac "github.com/grafana/grafana/pkg/services/ngalert/accesscontrol"
	apimodels "github.com/grafana/grafana/pkg/services/ngalert/api/tooling/definitions"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage"
	v1 "github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage/v1"
	"github.com/grafana/grafana/pkg/services/ngalert/provisioning/validation"
	"github.com/grafana/grafana/pkg/services/ngalert/store"
	rulestore "github.com/grafana/grafana/pkg/services/ngalert/store/rules"
	"github.com/grafana/grafana/pkg/services/secrets"
	"github.com/grafana/grafana/pkg/util"
)

// ErrUserRequired is returned when a nil user is passed to protected field authorization checks.
var ErrUserRequired = errors.New("user is required to check protected field authorization")

type receiverAuthz interface {
	HasUpdateProtected(ctx context.Context, user identity.Requester, receiver *models.Receiver) (bool, error)
	AuthorizeUpdateProtected(ctx context.Context, user identity.Requester, receiver *models.Receiver) error
	AuthorizeCreate(context.Context, identity.Requester) error
	AuthorizeUpdateByUID(context.Context, identity.Requester, string) error
	AuthorizeDeleteByUID(context.Context, identity.Requester, string) error
}

type emailIntegrationValidator interface {
	ValidateIntegrationConfig(ctx context.Context, orgID int64, integration alertingModels.IntegrationConfig, logger log.Logger) error
}

type ContactPointService struct {
	authz                     receiverAuthz
	configStore               alertmanagerConfigStore
	encryptionService         secrets.Service //nolint:staticcheck // SA1019: Legacy envelope encryption for single-tenant feature
	provenanceStore           ProvisioningStore
	notificationSettingsStore rulestore.ContactPointRoutingReader
	xact                      TransactionManager
	receiverService           receiverService
	log                       log.Logger
	resourcePermissions       ac.ReceiverPermissionsService
	allowedIntegrations       map[schema.IntegrationType]struct{}
	emailValidator            emailIntegrationValidator
}

type receiverService interface {
	GetReceivers(ctx context.Context, query models.GetReceiversQuery, user identity.Requester) ([]*models.Receiver, error)
	RenameReceiverInDependentResources(ctx context.Context, orgID int64, route *legacy_storage.ConfigRevision, oldName, newName string, receiverProvenance models.Provenance) error
	ReceiverNameUsedByRoutes(ctx context.Context, rev *legacy_storage.ConfigRevision, name string) bool
}

func NewContactPointService(
	authz receiverAuthz,
	store alertmanagerConfigStore,
	encryptionService secrets.Service, //nolint:staticcheck // SA1019: Legacy envelope encryption for single-tenant feature
	provenanceStore ProvisioningStore,
	xact TransactionManager,
	receiverService receiverService,
	log log.Logger,
	nsStore rulestore.ContactPointRoutingReader,
	resourcePermissions ac.ReceiverPermissionsService,
	allowedIntegrations map[schema.IntegrationType]struct{},
	emailValidator emailIntegrationValidator,
) *ContactPointService {
	return &ContactPointService{
		authz:                     authz,
		configStore:               store,
		receiverService:           receiverService,
		encryptionService:         encryptionService,
		provenanceStore:           provenanceStore,
		xact:                      xact,
		log:                       log,
		notificationSettingsStore: nsStore,
		resourcePermissions:       resourcePermissions,
		allowedIntegrations:       allowedIntegrations,
		emailValidator:            emailValidator,
	}
}

type ContactPointQuery struct {
	// Optionally filter by name.
	Name  string
	OrgID int64
	// Optionally decrypt secure settings, requires OrgAdmin.
	Decrypt bool
}

// GetContactPoints returns contact points. If q.Decrypt is true and the user is an OrgAdmin, decrypted secure settings are included instead of redacted ones.
func (ecp *ContactPointService) GetContactPoints(ctx context.Context, q ContactPointQuery, u identity.Requester) ([]apimodels.EmbeddedContactPoint, error) {
	receiverQuery := models.GetReceiversQuery{
		OrgID:   q.OrgID,
		Decrypt: q.Decrypt,
	}
	if q.Name != "" {
		receiverQuery.Names = []string{q.Name}
	}

	res, err := ecp.receiverService.GetReceivers(ctx, receiverQuery, u)
	if err != nil {
		// New orgs have no Alertmanager config yet. Listing contact points is a
		// valid empty state (GET-before-POST reconcilers depend on this).
		if errors.Is(err, store.ErrNoAlertmanagerConfiguration) || legacy_storage.ErrNoAlertmanagerConfiguration.Is(err) {
			return []apimodels.EmbeddedContactPoint{}, nil
		}
		return nil, convertRecSvcErr(err)
	}
	if q.Name != "" && len(res) > 0 {
		res = []*models.Receiver{res[0]} // we only expect one receiver group
	}

	contactPoints := make([]apimodels.EmbeddedContactPoint, 0, len(res))
	for _, recv := range res {
		for _, gr := range recv.Integrations {
			if !isV1IntegrationVersion(string(gr.Config.Version)) {
				continue
			}
			if !q.Decrypt {
				// Provisioning API redacts by default.
				gr.Redact(func(value string) string {
					return apimodels.RedactedValue
				})
			}
			contactPoints = append(contactPoints, GrafanaIntegrationConfigToEmbeddedContactPoint(gr, recv.Provenance()))
		}
	}

	sort.SliceStable(contactPoints, func(i, j int) bool {
		switch strings.Compare(contactPoints[i].Name, contactPoints[j].Name) {
		case -1:
			return true
		case 1:
			return false
		}
		return contactPoints[i].UID < contactPoints[j].UID
	})

	return contactPoints, nil
}

// getContactPointDecrypted is an internal-only function that gets full contact point info, included encrypted fields,
// along with the UID of the receiver that holds it. An error is returned if no matching contact point exists.
func (ecp *ContactPointService) getContactPointDecrypted(ctx context.Context, orgID int64, uid string) (apimodels.EmbeddedContactPoint, string, error) {
	revision, err := ecp.configStore.Get(ctx, orgID)
	if err != nil {
		return apimodels.EmbeddedContactPoint{}, "", err
	}
	for receiverUID, receiver := range revision.Config.Receivers {
		for _, integration := range receiver.GrafanaManagedReceivers {
			if integration.UID != uid || !isV1IntegrationVersion(integration.Version) {
				continue
			}
			embeddedContactPoint, err := PostableGrafanaReceiverToEmbeddedContactPoint(
				new(definition.PostableGrafanaReceiver(*integration)),
				models.ProvenanceNone, // TODO should be correct provenance?
				ecp.decryptValueOrRedacted(ctx, true, integration.UID),
			)
			if err != nil {
				return apimodels.EmbeddedContactPoint{}, "", err
			}
			return embeddedContactPoint, string(receiverUID), nil
		}
	}
	return apimodels.EmbeddedContactPoint{}, "", fmt.Errorf("%w: contact point with uid '%s' not found", ErrNotFound, uid)
}

func (ecp *ContactPointService) CreateContactPoint(
	ctx context.Context,
	orgID int64,
	user identity.Requester,
	contactPoint apimodels.EmbeddedContactPoint,
	provenance models.Provenance,
) (apimodels.EmbeddedContactPoint, error) {
	if err := ecp.validateContactPoint(ctx, orgID, &contactPoint); err != nil {
		return apimodels.EmbeddedContactPoint{}, fmt.Errorf("%w: %s", ErrValidation, err.Error())
	}

	revision, err := ecp.configStore.Get(ctx, orgID)
	if err != nil {
		return apimodels.EmbeddedContactPoint{}, err
	}

	extractedSecrets, err := RemoveSecretsForContactPoint(&contactPoint)
	if err != nil {
		return apimodels.EmbeddedContactPoint{}, err
	}

	for k, v := range extractedSecrets {
		encryptedValue, err := ecp.encryptValue(ctx, v)
		if err != nil {
			return apimodels.EmbeddedContactPoint{}, err
		}
		extractedSecrets[k] = encryptedValue
	}

	if contactPoint.UID == "" {
		contactPoint.UID = util.GenerateShortUID()
	} else if err := util.ValidateUID(contactPoint.UID); err != nil {
		return apimodels.EmbeddedContactPoint{}, errors.Join(ErrValidation, fmt.Errorf("cannot create contact point with UID '%s': %w", contactPoint.UID, err))
	}

	jsonData, err := contactPoint.Settings.MarshalJSON()
	if err != nil {
		return apimodels.EmbeddedContactPoint{}, err
	}

	grafanaReceiver := &v1.PostableGrafanaReceiver{
		UID:                   contactPoint.UID,
		Name:                  contactPoint.Name,
		Type:                  contactPoint.Type,
		Version:               string(schema.V1),
		DisableResolveMessage: contactPoint.DisableResolveMessage,
		Settings:              jsonData,
		SecureSettings:        extractedSecrets,
	}

	receiverFound := false
	receiverUID := ""
	for uid, receiver := range revision.Config.Receivers {
		// check if uid is already used in receiver
		for _, rec := range receiver.GrafanaManagedReceivers {
			if grafanaReceiver.UID == rec.UID {
				return apimodels.EmbeddedContactPoint{}, MakeErrContactPointUidExists(rec.UID, rec.Name)
			}
		}
		if receiver.Name == contactPoint.Name {
			receiver.AddIntegrations(grafanaReceiver)
			revision.Config.Receivers[uid] = receiver
			receiverFound = true
			receiverUID = string(uid)
			if err := ecp.authz.AuthorizeUpdateByUID(ctx, user, receiverUID); err != nil {
				return apimodels.EmbeddedContactPoint{}, err
			}
		}
	}

	if !receiverFound {
		if err := ecp.authz.AuthorizeCreate(ctx, user); err != nil {
			return apimodels.EmbeddedContactPoint{}, err
		}
		newReceiver := v1.NewReceiver(v1.ResourceUID(util.GenerateShortUID()), grafanaReceiver.Name, []*v1.PostableGrafanaReceiver{grafanaReceiver}, models.ProvenanceNone)
		if revision.Config.Receivers == nil {
			revision.Config.Receivers = make(map[v1.ResourceUID]v1.PostableApiReceiver, 1)
		}
		revision.Config.Receivers[newReceiver.UID] = newReceiver
		receiverUID = string(newReceiver.UID)
	}

	err = ecp.xact.InTransaction(ctx, func(ctx context.Context) error {
		if err := ecp.configStore.Save(ctx, revision, orgID); err != nil {
			return err
		}
		if !receiverFound {
			// Compatibility with new receiver resource permissions.
			// Since this is a new receiver, we need to set default resource permissions so that viewers and editors can see and edit it.
			ecp.resourcePermissions.SetDefaultPermissions(ctx, orgID, user, receiverUID)
		}
		return ecp.provenanceStore.SetProvenance(ctx, &contactPoint, orgID, provenance)
	})
	if err != nil {
		return apimodels.EmbeddedContactPoint{}, err
	}
	for k := range extractedSecrets {
		contactPoint.Settings.Set(k, apimodels.RedactedValue)
	}
	return contactPoint, nil
}

//nolint:gocyclo
func (ecp *ContactPointService) UpdateContactPoint(ctx context.Context, orgID int64, user identity.Requester, contactPoint apimodels.EmbeddedContactPoint, provenance models.Provenance) error {
	// set all redacted values with the latest known value from the store
	if contactPoint.Settings == nil {
		return fmt.Errorf("%w: %s", ErrValidation, "settings should not be empty")
	}
	iType, err := alertingNotify.IntegrationTypeFromString(contactPoint.Type)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrValidation, err.Error())
	}
	typeSchema, ok := alertingNotify.GetSchemaVersionForIntegration(iType, schema.V1)
	if !ok {
		return fmt.Errorf("%w: failed to get secret keys for contact point type %s", ErrValidation, contactPoint.Type)
	}

	// patch integration with the secrets from the existing version
	rawContactPoint, existingReceiverUID, err := ecp.getContactPointDecrypted(ctx, orgID, contactPoint.UID)
	if err != nil {
		return err
	}
	for _, secretPath := range typeSchema.GetSecretFieldsPaths() {
		secretKey := secretPath.String()
		secretValue := contactPoint.Settings.Get(secretKey).MustString()
		if secretValue == apimodels.RedactedValue {
			contactPoint.Settings.Set(secretKey, rawContactPoint.Settings.Get(secretKey).MustString())
		}
	}

	// validate merged values
	if err := ecp.validateContactPoint(ctx, orgID, &contactPoint); err != nil {
		return fmt.Errorf("%w: %s", ErrValidation, err.Error())
	}

	// check that provenance is not changed in an invalid way
	storedProvenance, err := ecp.provenanceStore.GetProvenance(ctx, &contactPoint, orgID)
	if err != nil {
		return err
	}
	if storedProvenance != provenance && storedProvenance != models.ProvenanceNone {
		return validation.MakeErrProvenanceChangeNotAllowed(storedProvenance, provenance)
	}

	// Check protected fields authorization
	if err := ecp.checkProtectedFields(ctx, user, existingReceiverUID, typeSchema, rawContactPoint, contactPoint); err != nil {
		return err
	}
	revision, err := ecp.configStore.Get(ctx, orgID)
	if err != nil {
		return err
	}
	var storedSecrets map[string]string
	if stored, ok := revision.Config.GetGrafanaReceiverMap()[contactPoint.UID]; ok {
		storedSecrets = stored.SecureSettings
	}
	decryptStored := ecp.decryptValueOrRedacted(ctx, true, contactPoint.UID)

	// transform to internal model
	extractedSecrets, err := RemoveSecretsForContactPoint(&contactPoint)
	if err != nil {
		return err
	}
	for k, v := range extractedSecrets {
		// Encryption is not deterministic, so re-encrypting an unchanged secret would change the
		// stored configuration and reload the Alertmanager. The comparison uses the revision that
		// is saved below, so a ciphertext is reused only if it holds exactly the submitted value.
		if encrypted, ok := storedSecrets[k]; ok && decryptStored(encrypted) == v {
			extractedSecrets[k] = encrypted
			continue
		}
		encryptedValue, err := ecp.encryptValue(ctx, v)
		if err != nil {
			return err
		}
		extractedSecrets[k] = encryptedValue
	}

	jsonData, err := contactPoint.Settings.MarshalJSON()
	if err != nil {
		return err
	}
	mergedReceiver := &v1.PostableGrafanaReceiver{
		UID:                   contactPoint.UID,
		Name:                  contactPoint.Name,
		Type:                  contactPoint.Type,
		Version:               string(schema.V1),
		DisableResolveMessage: contactPoint.DisableResolveMessage,
		Settings:              jsonData,
		SecureSettings:        extractedSecrets,
	}

	oldReceiver, newReceiver, fullRemoval, newReceiverCreated := stitchReceiver(revision.Config, mergedReceiver)
	if oldReceiver == nil {
		return fmt.Errorf("%w: contact point with uid '%s' not found", ErrNotFound, mergedReceiver.UID)
	}

	if err := ecp.authorizeUpdate(ctx, user, oldReceiver, newReceiver, fullRemoval, newReceiverCreated); err != nil {
		return err
	}

	err = ecp.xact.InTransaction(ctx, func(ctx context.Context) error {
		if newReceiver != nil {
			if newReceiverCreated {
				// Copy receiver permissions
				permissionsUpdated, err := ecp.resourcePermissions.CopyPermissions(ctx, orgID, user, string(oldReceiver.UID), string(newReceiver.UID))
				if err != nil {
					return err
				}
				if permissionsUpdated > 0 {
					ecp.log.FromContext(ctx).Debug("Moved custom receiver permissions", "oldName", oldReceiver.Name, "newName", newReceiver.Name, "count", permissionsUpdated)
				}
			}

			// Routes and rules refer to receivers by name, so they need to follow the receiver when it is either
			// replaced by the one the integration moved to or renamed. Not when the integration merely left a
			// receiver that has others, as they still use the old name.
			if oldReceiver.Name != newReceiver.Name && (fullRemoval || oldReceiver.UID == newReceiver.UID) {
				if err := ecp.receiverService.RenameReceiverInDependentResources(ctx, orgID, revision, oldReceiver.Name, newReceiver.Name, provenance); err != nil {
					return err
				}
			}
			if fullRemoval {
				if err := ecp.resourcePermissions.DeleteResourcePermissions(ctx, orgID, string(oldReceiver.UID)); err != nil {
					return err
				}
			}
		}
		if err := ecp.configStore.Save(ctx, revision, orgID); err != nil {
			return err
		}
		return ecp.provenanceStore.SetProvenance(ctx, &contactPoint, orgID, provenance)
	})
	if err != nil {
		return err
	}
	return nil
}

// authorizeUpdate checks authorization for a contact point update, handling the
// different cases: simple update (including renaming a group of a single integration, which keeps its UID), rename into
// existing receiver, and rename creating a new receiver.
func (ecp *ContactPointService) authorizeUpdate(ctx context.Context, user identity.Requester, oldReceiver, newReceiver *v1.PostableApiReceiver, fullRemoval, newReceiverCreated bool) error {
	renamed := newReceiver != nil && oldReceiver.UID != newReceiver.UID
	if !renamed {
		return ecp.authz.AuthorizeUpdateByUID(ctx, user, string(oldReceiver.UID))
	}

	// Authorize the target: create if it's a new receiver group, update otherwise.
	if newReceiverCreated {
		if err := ecp.authz.AuthorizeCreate(ctx, user); err != nil {
			return err
		}
	} else if err := ecp.authz.AuthorizeUpdateByUID(ctx, user, string(newReceiver.UID)); err != nil {
		return err
	}

	// Authorize the source: delete if fully removed, update otherwise.
	if fullRemoval {
		return ecp.authz.AuthorizeDeleteByUID(ctx, user, string(oldReceiver.UID))
	}
	return ecp.authz.AuthorizeUpdateByUID(ctx, user, string(oldReceiver.UID))
}

func (ecp *ContactPointService) DeleteContactPoint(ctx context.Context, orgID int64, user identity.Requester, uid string) error {
	revision, err := ecp.configStore.Get(ctx, orgID)
	if err != nil {
		return err
	}
	// Indicates if the full contact point is removed or just one of the
	// configurations, as a contactpoint can consist of any number of
	// configurations.
	fullRemoval := false
	// Name of the contact point that will be removed, might be used if a
	// full removal is done to check if it's referenced in any route.
	receiverNameToBeRemoved := ""
	receiverUIDModified := ""
	for receiverUID, receiver := range revision.Config.Receivers {
		if removed := receiver.RemoveIntegration(uid); removed != nil {
			if !isV1IntegrationVersion(removed.Version) {
				// V0 integrations are not exposed through contact point provisioning.
				return fmt.Errorf("%w: contact point with uid '%s' not found", ErrNotFound, uid)
			}
			receiverUIDModified = string(receiverUID)
			// If this was the last integration, we remove the whole receiver.
			if len(receiver.GrafanaManagedReceivers) == 0 {
				receiverNameToBeRemoved = receiver.Name
				fullRemoval = true
				delete(revision.Config.Receivers, receiverUID)
			} else {
				revision.Config.Receivers[receiverUID] = receiver
			}
			break
		}
	}

	if receiverUIDModified == "" {
		// Early exit if the integration to be deleted is not found.
		return nil
	}

	if fullRemoval && receiverNameToBeRemoved != "" && ecp.receiverService.ReceiverNameUsedByRoutes(ctx, revision, receiverNameToBeRemoved) {
		return ErrContactPointReferenced.Errorf("")
	}

	if fullRemoval {
		if err := ecp.authz.AuthorizeDeleteByUID(ctx, user, receiverUIDModified); err != nil {
			return err
		}
	} else {
		if err := ecp.authz.AuthorizeUpdateByUID(ctx, user, receiverUIDModified); err != nil {
			return err
		}
	}

	return ecp.xact.InTransaction(ctx, func(ctx context.Context) error {
		if fullRemoval && receiverNameToBeRemoved != "" {
			used, err := ecp.notificationSettingsStore.ListContactPointRoutings(ctx, models.ListContactPointRoutingsQuery{OrgID: orgID, ReceiverName: receiverNameToBeRemoved})
			if err != nil {
				return fmt.Errorf("failed to query alert rules for reference to the contact point '%s': %w", receiverNameToBeRemoved, err)
			}
			if len(used) > 0 {
				uids := make([]string, 0, len(used))
				for key := range used {
					uids = append(uids, key.UID)
				}
				ecp.log.Error("Cannot delete contact point because it is used in rule's notification settings", "receiverName", receiverNameToBeRemoved, "rulesUid", strings.Join(uids, ","))
				return ErrContactPointUsedInRule.Errorf("")
			}

			// Compatibility with new receiver resource permissions.
			// We need to cleanup resource permissions.
			if err := ecp.resourcePermissions.DeleteResourcePermissions(ctx, orgID, receiverUIDModified); err != nil {
				ecp.log.Error("Could not delete receiver permissions", "receiverName", receiverNameToBeRemoved, "error", err)
			}
		}

		if err := ecp.configStore.Save(ctx, revision, orgID); err != nil {
			return err
		}
		target := &apimodels.EmbeddedContactPoint{
			UID: uid,
		}
		return ecp.provenanceStore.DeleteProvenance(ctx, target, orgID)
	})
}

// decryptValueOrRedacted returns a function that decodes a string from Base64 and then decrypts using secrets.Service.
// If argument 'decrypt' is false, then returns definitions.RedactedValue regardless of the decrypted value.
// Otherwise, it returns the decoded and decrypted value. The function returns empty string in the case of errors, which are logged
func (ecp *ContactPointService) decryptValueOrRedacted(ctx context.Context, decrypt bool, integrationUID string) func(v string) string {
	return func(value string) string {
		decodeValue, err := base64.StdEncoding.DecodeString(value)
		if err != nil {
			ecp.log.Warn("Failed to decode secret value from Base64", "error", err.Error(), "integrationUid", integrationUID)
			return ""
		}
		decryptedValue, err := ecp.encryptionService.Decrypt(ctx, decodeValue)
		if err != nil {
			ecp.log.Warn("Failed to decrypt secret value", "error", err.Error(), "integrationUid", integrationUID)
			return ""
		}
		if decrypt {
			return string(decryptedValue)
		} else {
			return apimodels.RedactedValue
		}
	}
}

func (ecp *ContactPointService) encryptValue(ctx context.Context, value string) (string, error) {
	encryptedData, err := ecp.encryptionService.Encrypt(ctx, []byte(value), secrets.WithoutScope())
	if err != nil {
		return "", fmt.Errorf("failed to encrypt secure settings: %w", err)
	}
	return base64.StdEncoding.EncodeToString(encryptedData), nil
}

// checkProtectedFields checks if user has permission to modify protected fields in the contact point.
// It compares the existing contact point with the incoming one and returns an error if protected fields
// are modified without proper authorization.
func (ecp *ContactPointService) checkProtectedFields(
	ctx context.Context,
	user identity.Requester,
	receiverUID string,
	typeSchema schema.IntegrationSchemaVersion,
	existing apimodels.EmbeddedContactPoint,
	incoming apimodels.EmbeddedContactPoint,
) error {
	if user == nil {
		return ErrUserRequired
	}

	// Create a receiver wrapper for authorization check. It is the existing receiver, not the potentially renamed one,
	// that authorization is checked against.
	receiver := &models.Receiver{
		UID:  receiverUID,
		Name: existing.Name,
	}

	// Check if user has permission to update protected fields first, before doing
	// expensive conversion and diff calculations.
	canUpdateProtected, err := ecp.authz.HasUpdateProtected(ctx, user, receiver)
	if err != nil && !errors.Is(err, ngalertac.ErrAuthorizationBase) {
		return fmt.Errorf("failed to check protected fields permission: %w", err)
	}
	if canUpdateProtected {
		return nil
	}

	// User doesn't have blanket permission, so we need to check if they're actually
	// modifying any protected fields.
	existingIntegration, err := EmbeddedContactPointToIntegration(existing, typeSchema)
	if err != nil {
		return fmt.Errorf("failed to convert existing contact point: %w", err)
	}
	incomingIntegration, err := EmbeddedContactPointToIntegration(incoming, typeSchema)
	if err != nil {
		return fmt.Errorf("failed to convert incoming contact point: %w", err)
	}

	protectedFieldChanges := models.HasIntegrationsDifferentProtectedFields(existingIntegration, incomingIntegration)
	if len(protectedFieldChanges) == 0 {
		return nil
	}

	// User is modifying protected fields without permission - return authorization error
	err = ecp.authz.AuthorizeUpdateProtected(ctx, user, receiver)
	if err != nil {
		return notifier.MakeProtectedFieldsAuthzError(err, map[string][]schema.IntegrationFieldPath{
			incoming.UID: protectedFieldChanges,
		})
	}
	return nil
}

// stitchReceiver modifies a receiver, target, in an alertmanager configStore. It modifies the given configStore in-place.
// Returns true if the configStore was altered in any way, and false otherwise.
// If the integration was moved to another group and it was the last in the previous group, fullRemoval is true as the old group is gone.
// If it was the only one in its group and the new name is unused, the group is renamed in place instead and keeps its UID.
func stitchReceiver(cfg *v1.AMConfigV1, target *v1.PostableGrafanaReceiver) (oldReceiver, newReceiver *v1.PostableApiReceiver, fullRemoval, newReceiverCreated bool) {
	// Algorithm to fix up receivers. Receivers are very complex and depend heavily on internal consistency.
	// All receivers in a given receiver group have the same name. We must maintain this across renames.
groupLoop:
	for groupUID, receiverGroup := range cfg.Receivers {
		// Does the current group contain the grafana receiver we're interested in?
		for i, grafanaReceiver := range receiverGroup.GrafanaManagedReceivers {
			if grafanaReceiver.UID == target.UID {
				oldReceiver = &receiverGroup
				// If it's a basic field change, simply replace it. Done!
				//
				// NOTE:
				// In a "normal" database, receiverGroup.Name should always == grafanaReceiver.Name.
				// Check it regardless.
				// If these values are out of sync due to some bug elsewhere in the code, let's fix it up.
				// Our receiver group fixing logic below will handle it.
				if receiverGroup.Name == target.Name {
					receiverGroup.GrafanaManagedReceivers[i] = target
					receiverGroup.RefreshVersion()
					cfg.Receivers[groupUID] = receiverGroup
					break groupLoop
				}
				// Everything below is related to renaming since the target name didn't match the group name.

				// Otherwise, we only want to rename the receiver we are touching... NOT all of them.
				// Check to see whether a different group with the name we want already exists.
				movedToExistingGroup := false
				for candidateUID, candidateExistingGroup := range cfg.Receivers {
					// If so, put our modified receiver into that group. Done!
					if candidateExistingGroup.Name == target.Name {
						// Add the modified receiver to the new group...
						candidateExistingGroup.AddIntegrations(target)
						cfg.Receivers[candidateUID] = candidateExistingGroup

						movedToExistingGroup = true
						newReceiver = &candidateExistingGroup
						break
					}
				}

				// A group that only holds this integration is renamed along with it, keeping its UID so that what
				// is keyed by it, such as permissions, is unaffected.
				if !movedToExistingGroup && len(receiverGroup.GrafanaManagedReceivers) == 1 {
					renamedGroup := receiverGroup
					oldReceiver = &renamedGroup // Keep the old name for the caller, as the group is modified below.
					receiverGroup.Name = target.Name
					receiverGroup.GrafanaManagedReceivers = []*v1.PostableGrafanaReceiver{target}
					receiverGroup.RefreshVersion()
					cfg.Receivers[groupUID] = receiverGroup
					newReceiver = &receiverGroup
					break groupLoop
				}

				// If this was the last one in the old group, we can remove the group entirely.
				if len(receiverGroup.GrafanaManagedReceivers) == 1 {
					fullRemoval = true
					delete(cfg.Receivers, groupUID)
				} else {
					// Drop it from the old group...
					receiverGroup.GrafanaManagedReceivers = append(receiverGroup.GrafanaManagedReceivers[:i], receiverGroup.GrafanaManagedReceivers[i+1:]...)
					receiverGroup.RefreshVersion()
					cfg.Receivers[groupUID] = receiverGroup
				}

				// If we moved the target to an existing group, we're done.
				if movedToExistingGroup {
					break groupLoop
				}

				// Target didn't match an existing group, so we create a new one.
				newReceiverCreated = true
				newGroup := v1.NewReceiver(v1.ResourceUID(util.GenerateShortUID()), target.Name, []*v1.PostableGrafanaReceiver{target}, models.ProvenanceNone)
				cfg.Receivers[newGroup.UID] = newGroup
				newReceiver = &newGroup
				break groupLoop
			}
		}
	}

	return oldReceiver, newReceiver, fullRemoval, newReceiverCreated
}

func isV1IntegrationVersion(version string) bool {
	return version == "" || version == string(schema.V1)
}

func (ecp *ContactPointService) validateContactPoint(ctx context.Context, orgID int64, e *apimodels.EmbeddedContactPoint) error {
	if err := ValidateContactPoint(ctx, e, ecp.encryptionService.GetDecryptedValue, ecp.allowedIntegrations); err != nil {
		return err
	}
	if e.Type != string(schema.EmailType) {
		return nil
	}
	integration, err := EmbeddedContactPointToGrafanaIntegrationConfig(e)
	if err != nil {
		return err
	}
	return ecp.emailValidator.ValidateIntegrationConfig(ctx, orgID, integration, ecp.log.FromContext(ctx))
}

func ValidateContactPoint(ctx context.Context, e *apimodels.EmbeddedContactPoint, decryptFunc alertingNotify.GetDecryptedValueFn, allowedIntegrations map[schema.IntegrationType]struct{}) error {
	if e.Name == "" {
		return errors.New("name is required")
	}
	iType, err := alertingNotify.IntegrationTypeFromString(e.Type)
	if err != nil {
		return err
	}
	if allowedIntegrations != nil {
		if _, allowed := allowedIntegrations[iType]; !allowed {
			return fmt.Errorf("integration type %s is not allowed", iType)
		}
	}
	e.Type = string(iType)
	if err := validateSecretFields(e); err != nil {
		return err
	}
	integration, err := EmbeddedContactPointToGrafanaIntegrationConfig(e)
	if err != nil {
		return err
	}
	return models.ValidateIntegration(ctx, integration, decryptFunc)
}

// validateSecretFields rejects duplicate keys that differ only by case in secret fields to avoid ambiguity in secret redaction
func validateSecretFields(e *apimodels.EmbeddedContactPoint) error {
	typeSchema, ok := alertingNotify.GetSchemaVersionForIntegration(schema.IntegrationType(e.Type), schema.V1)
	if !ok {
		return fmt.Errorf("failed to get schema for contact point type %s", e.Type)
	}
	for _, secretPath := range typeSchema.GetSecretFieldsPaths() {
		node := e.Settings
		for _, segment := range secretPath {
			if node == nil {
				break
			}
			m, err := node.Map()
			if err != nil {
				break
			}
			var matches []string
			for k := range m {
				if strings.EqualFold(k, segment) {
					matches = append(matches, k)
				}
			}
			if len(matches) == 0 {
				break
			}
			if len(matches) > 1 {
				return fmt.Errorf("duplicate keys found for secret field %s", secretPath.String())
			}
			node = node.Get(matches[0])
		}
	}
	return nil
}

// RemoveSecretsForContactPoint removes all secrets from the contact point's settings and returns them as a map. Returns error if contact point type is not known.
func RemoveSecretsForContactPoint(e *apimodels.EmbeddedContactPoint) (map[string]string, error) {
	s := map[string]string{}
	typeSchema, ok := alertingNotify.GetSchemaVersionForIntegration(schema.IntegrationType(e.Type), schema.V1)
	if !ok {
		return nil, fmt.Errorf("failed to get secret keys for contact point type %s", e.Type)
	}
	for _, secretPath := range typeSchema.GetSecretFieldsPaths() {
		secretKey := secretPath.String()
		secretValue, err := extractCaseInsensitive(e.Settings, secretKey)
		if err != nil {
			return nil, err
		}
		if secretValue == "" {
			continue
		}
		s[secretKey] = secretValue
	}
	return s, nil
}

// extractCaseInsensitive returns the value of the specified key, preferring an exact match but accepting a case-insensitive match.
// If no key matches, the second return value is an empty string.
func extractCaseInsensitive(jsonObj *simplejson.Json, key string) (string, error) {
	if key == "" {
		return "", nil
	}
	path := strings.Split(key, ".")
	getNodeCaseInsensitive := func(n *simplejson.Json, field string) (string, *simplejson.Json, error) {
		// Check for an exact key match first.
		if value, ok := n.CheckGet(field); ok {
			return field, value, nil
		}

		// If no exact match is found, look for a case-insensitive match.
		settingsMap, err := n.Map()
		if err != nil {
			return "", nil, err
		}

		for k := range settingsMap {
			if strings.EqualFold(k, field) {
				return k, n.GetPath(k), nil
			}
		}
		return "", nil, nil
	}

	node := jsonObj
	for idx, segment := range path {
		k, value, err := getNodeCaseInsensitive(node, segment)
		if err != nil {
			return "", err
		}
		if value == nil {
			return "", nil
		}
		if idx == len(path)-1 {
			resultValue := value.MustString()
			node.Del(k)
			return resultValue, nil
		}
		node = value
	}
	return "", nil
}

// convertRecSvcErr converts errors from notifier.ReceiverService to errors expected from ContactPointService.
func convertRecSvcErr(err error) error {
	if errors.Is(err, store.ErrNoAlertmanagerConfiguration) {
		return legacy_storage.ErrNoAlertmanagerConfiguration.Errorf("")
	}
	return err
}
