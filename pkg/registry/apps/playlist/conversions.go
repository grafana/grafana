package playlist

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/util"
)

func LegacyUpdateCommandToUnstructured(cmd UpdatePlaylistCommand) unstructured.Unstructured {
	items := make([]any, 0, len(cmd.Items))
	for _, item := range cmd.Items {
		converted := map[string]any{
			"type":  item.Type,
			"value": item.Value,
		}
		if item.Interval != nil {
			converted["interval"] = *item.Interval
		}
		if item.DashboardView != nil {
			converted["dashboardView"] = map[string]any{"queryString": item.DashboardView.QueryString}
		}
		items = append(items, converted)
	}
	obj := unstructured.Unstructured{
		Object: map[string]interface{}{
			"spec": map[string]interface{}{
				"title":    cmd.Name,
				"interval": cmd.Interval,
				"items":    items,
			},
		},
	}
	if cmd.UID == "" {
		cmd.UID = util.GenerateShortUID()
	}
	obj.SetName(cmd.UID)
	return obj
}

type playlistItemKey struct {
	itemType string
	value    string
}

func legacyItemKey(item map[string]any) playlistItemKey {
	itemType, _ := item["type"].(string)
	value, _ := item["value"].(string)
	return playlistItemKey{itemType: itemType, value: value}
}

// PreserveLegacyPlaylistItemOptions keeps omitted fields when the legacy payload identifies
// their source. The API has no stable item IDs: old SQL row IDs were recreated on updates
// and the current resource stores only the ordered items.
func PreserveLegacyPlaylistItemOptions(
	obj *unstructured.Unstructured,
	existing *unstructured.Unstructured,
	suppliedItems []PlaylistItem,
) error {
	items, found, err := unstructured.NestedSlice(obj.Object, "spec", "items")
	if err != nil || !found {
		return err
	}
	existingItems, found, err := unstructured.NestedSlice(existing.Object, "spec", "items")
	if err != nil || !found {
		return err
	}

	existingByKey := make(map[playlistItemKey][]map[string]any)
	for _, item := range existingItems {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		key := legacyItemKey(entry)
		existingByKey[key] = append(existingByKey[key], entry)
	}

	suppliedKeys := make(map[playlistItemKey]bool)
	for _, item := range suppliedItems {
		suppliedKeys[playlistItemKey{item.Type, item.Value}] = true
	}

	// Ignore unrelated insertions and deletions when comparing positions. If the occurrences
	// still line up, preserve their options in order, including on a legacy round trip.
	existingPositions := make(map[playlistItemKey][]int)
	position := 0
	for _, item := range existingItems {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		key := legacyItemKey(entry)
		if suppliedKeys[key] {
			existingPositions[key] = append(existingPositions[key], position)
			position++
		}
	}
	suppliedPositions := make(map[playlistItemKey][]int)
	position = 0
	for _, item := range suppliedItems {
		key := playlistItemKey{item.Type, item.Value}
		if len(existingByKey[key]) > 0 {
			suppliedPositions[key] = append(suppliedPositions[key], position)
			position++
		}
	}

	occurrences := make(map[playlistItemKey]int)
	for i, supplied := range suppliedItems {
		key := playlistItemKey{supplied.Type, supplied.Value}
		previous := existingByKey[key]
		if len(previous) == 0 {
			continue
		}
		item := items[i].(map[string]any) // Built from suppliedItems by LegacyUpdateCommandToUnstructured.
		occurrence := occurrences[key]
		occurrences[key]++
		count := len(suppliedPositions[key])
		sameOccurrences := (len(previous) == 1 && count == 1) ||
			slices.Equal(existingPositions[key], suppliedPositions[key])
		for _, field := range []struct {
			name     string
			supplied bool
		}{
			{"interval", supplied.intervalSet || supplied.Interval != nil},
			{"dashboardView", supplied.dashboardViewSet || supplied.DashboardView != nil},
		} {
			if field.supplied {
				continue
			}
			if sameOccurrences {
				if value := previous[occurrence][field.name]; value != nil {
					item[field.name] = value
				}
				continue
			}

			// Every old occurrence is a possible source. An insertion can also be a new
			// occurrence with no options. Keep the field only when all outcomes agree.
			value := previous[0][field.name]
			ambiguous := (count > len(previous) && value != nil) ||
				slices.ContainsFunc(previous[1:], func(entry map[string]any) bool {
					return !reflect.DeepEqual(entry[field.name], value)
				})
			if ambiguous {
				return fmt.Errorf("ambiguous options for repeated playlist item %q with value %q: explicitly set interval and dashboardView (use null to clear an option)", key.itemType, key.value)
			}
			if value != nil {
				item[field.name] = value
			}
		}
	}

	return unstructured.SetNestedSlice(obj.Object, items, "spec", "items")
}

func UnstructuredToLegacyPlaylist(item unstructured.Unstructured) *Playlist {
	spec := item.Object["spec"].(map[string]any)
	return &Playlist{
		UID:      item.GetName(),
		Name:     spec["title"].(string),
		Interval: spec["interval"].(string),
		Id:       getLegacyID(&item),
	}
}

func UnstructuredToLegacyPlaylistDTO(item unstructured.Unstructured) *PlaylistDTO {
	spec := item.Object["spec"].(map[string]any)
	dto := &PlaylistDTO{
		Uid:      item.GetName(),
		Name:     spec["title"].(string),
		Interval: spec["interval"].(string),
		Id:       getLegacyID(&item),
	}
	items := spec["items"]
	if items != nil {
		b, err := json.Marshal(items)
		if err == nil {
			_ = json.Unmarshal(b, &dto.Items)
		}
	}
	return dto
}

// Read legacy ID from metadata annotations
func getLegacyID(item *unstructured.Unstructured) int64 {
	meta, err := utils.MetaAccessor(item)
	if err != nil {
		return 0
	}
	return meta.GetDeprecatedInternalID() // nolint:staticcheck
}
