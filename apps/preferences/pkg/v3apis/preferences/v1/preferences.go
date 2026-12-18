package v1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// GlobalHomeDashboardUID is the reserved spec.homeDashboardUID value for "use the
// instance default home". An empty string means unset and falls through to
// lower-precedence preferences (legacy SQL stores it as NULL), so an explicit
// choice needs a distinct value that survives that round-trip.
const GlobalHomeDashboardUID = "global-home"

// PreferencesTypeMeta is the type of a v1 Preferences object.
var PreferencesTypeMeta = metav1.TypeMeta{APIVersion: APIGroup + "/" + APIVersion, Kind: "Preferences"}
