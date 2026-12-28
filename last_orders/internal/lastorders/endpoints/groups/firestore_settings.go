package groups

import (
	"context"
	"encoding/json"
	"fmt"

	"cloud.google.com/go/firestore"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const meetCompleteTemplateField = "meet_complete_template"
const defaultLocationField = "default_location_id"
const automaticMeetCompletionScheduleField = "automatic_meet_completion_schedule"

type FirestoreSettingsStore struct {
	client *firestore.Client
}

func NewFirestoreSettingsStore(client *firestore.Client) (*FirestoreSettingsStore, error) {
	if client == nil {
		return nil, fmt.Errorf("firestore client is required")
	}
	return &FirestoreSettingsStore{client: client}, nil
}

func (store *FirestoreSettingsStore) CanManage(ctx context.Context, uid, groupID string) (bool, error) {
	if uid == "" || groupID == "" {
		return false, nil
	}
	globalSnapshot, err := store.client.Collection("roles").Doc("admin").Get(ctx)
	if err != nil && status.Code(err) != codes.NotFound {
		return false, err
	}
	if err == nil && globalSnapshot.Data()[uid] == true {
		return true, nil
	}

	groupSnapshot, err := store.client.Collection("groups").Doc(groupID).Get(ctx)
	if status.Code(err) == codes.NotFound {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	permissions, _ := groupSnapshot.Data()["permissions"].(map[string]any)
	admins, _ := permissions["admin"].(map[string]any)
	return admins[uid] == true, nil
}

func (store *FirestoreSettingsStore) GetDefaultLocation(ctx context.Context, groupID string) (*string, error) {
	groupSnapshot, err := store.client.Collection("groups").Doc(groupID).Get(ctx)
	if status.Code(err) == codes.NotFound {
		return nil, ErrSettingsNotFound
	}
	if err != nil {
		return nil, err
	}
	locationID, ok := groupSnapshot.Data()[defaultLocationField].(string)
	if !ok || locationID == "" {
		return nil, nil
	}
	locationSnapshot, err := store.client.Collection("locations").Doc(locationID).Get(ctx)
	if status.Code(err) == codes.NotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if _, tombstoned := locationSnapshot.Data()["deleted_on"]; tombstoned {
		return nil, nil
	}
	return &locationID, nil
}

func (store *FirestoreSettingsStore) Get(ctx context.Context, groupID string) (Settings, error) {
	snapshot, err := store.client.Collection("groups").Doc(groupID).Get(ctx)
	if status.Code(err) == codes.NotFound {
		return Settings{}, ErrSettingsNotFound
	}
	if err != nil {
		return Settings{}, err
	}
	return settingsFromData(snapshot.Data()), nil
}

func (store *FirestoreSettingsStore) Patch(ctx context.Context, groupID string, patch SettingsPatch) (Settings, error) {
	reference := store.client.Collection("groups").Doc(groupID)
	var result Settings
	err := store.client.RunTransaction(ctx, func(ctx context.Context, transaction *firestore.Transaction) error {
		snapshot, err := transaction.Get(reference)
		if status.Code(err) == codes.NotFound {
			return ErrSettingsNotFound
		}
		if err != nil {
			return err
		}
		updates := []firestore.Update{}
		if patch.ClearMeetCompleteTemplate {
			updates = append(updates, firestore.Update{Path: meetCompleteTemplateField, Value: firestore.Delete})
		} else if patch.MeetCompleteTemplate != nil {
			updates = append(updates, firestore.Update{Path: meetCompleteTemplateField, Value: *patch.MeetCompleteTemplate})
		}
		if patch.ClearAutomaticMeetCompletionSchedule {
			updates = append(updates, firestore.Update{Path: automaticMeetCompletionScheduleField, Value: firestore.Delete})
		} else if patch.AutomaticMeetCompletionSchedule != nil {
			updates = append(updates, firestore.Update{Path: automaticMeetCompletionScheduleField, Value: scheduleToData(*patch.AutomaticMeetCompletionSchedule)})
		}
		if patch.ClearDefaultLocation {
			updates = append(updates, firestore.Update{Path: defaultLocationField, Value: firestore.Delete})
		} else if patch.DefaultLocationID != nil {
			location, err := transaction.Get(store.client.Collection("locations").Doc(*patch.DefaultLocationID))
			if status.Code(err) == codes.NotFound {
				return ErrInvalidLocationReference
			}
			if err != nil {
				return err
			}
			if _, tombstoned := location.Data()["deleted_on"]; tombstoned {
				return ErrInvalidLocationReference
			}
			updates = append(updates, firestore.Update{Path: defaultLocationField, Value: *patch.DefaultLocationID})
		}
		if len(updates) == 0 {
			return ErrInvalidSettingsPatch
		}
		if err := transaction.Update(reference, updates); err != nil {
			return err
		}
		data := snapshot.Data()
		if patch.ClearMeetCompleteTemplate {
			delete(data, meetCompleteTemplateField)
		} else if patch.MeetCompleteTemplate != nil {
			data[meetCompleteTemplateField] = *patch.MeetCompleteTemplate
		}
		if patch.ClearAutomaticMeetCompletionSchedule {
			delete(data, automaticMeetCompletionScheduleField)
		} else if patch.AutomaticMeetCompletionSchedule != nil {
			data[automaticMeetCompletionScheduleField] = scheduleToData(*patch.AutomaticMeetCompletionSchedule)
		}
		if patch.ClearDefaultLocation {
			delete(data, defaultLocationField)
		} else if patch.DefaultLocationID != nil {
			data[defaultLocationField] = *patch.DefaultLocationID
		}
		result = settingsFromData(data)
		return nil
	})
	if err != nil {
		return Settings{}, err
	}
	return result, nil
}

func settingsFromData(data map[string]any) Settings {
	settings := Settings{}
	if value, ok := data[meetCompleteTemplateField].(string); ok {
		settings.MeetCompleteTemplate = &value
	}
	if value, ok := data[defaultLocationField].(string); ok {
		settings.DefaultLocationID = &value
	}
	if value, ok := data[automaticMeetCompletionScheduleField].(map[string]any); ok {
		settings.AutomaticMeetCompletionSchedule = scheduleFromData(value)
	}
	return settings
}

func scheduleToData(schedule AutomaticMeetCompletionSchedule) map[string]any {
	data := map[string]any{
		"frequency": schedule.Frequency,
		"interval":  schedule.Interval,
		"time":      schedule.Time,
		"timezone":  schedule.Timezone,
	}
	if len(schedule.Weekdays) != 0 {
		data["weekdays"] = schedule.Weekdays
	}
	if schedule.MonthDay != nil {
		data["month_day"] = *schedule.MonthDay
	}
	if schedule.Weekday != nil {
		data["weekday"] = *schedule.Weekday
	}
	if schedule.Nth != nil {
		data["nth"] = *schedule.Nth
	}
	if schedule.Month != nil {
		data["month"] = *schedule.Month
	}
	return data
}

func scheduleFromData(data map[string]any) *AutomaticMeetCompletionSchedule {
	raw, err := json.Marshal(data)
	if err != nil {
		return nil
	}
	schedule, err := decodeAutomaticMeetCompletionSchedule(raw)
	if err != nil {
		return nil
	}
	return &schedule
}
