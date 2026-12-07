package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
)

type NotificationSetting struct {
	ent.Schema
}

func (NotificationSetting) Fields() []ent.Field {
	return []ent.Field{
		field.Int("id"),
		field.String("gotify_url").Optional(),
		field.String("gotify_token").Optional(),
		field.Int("notify_winner").Default(1),
		field.Int("notify_race_start").Default(0),
		field.Int("notify_podium").Default(0),
		field.Int("fcm_enabled").Default(0),
		field.String("firebase_project_id").Optional(),
		field.String("firebase_api_key").Optional(),
		field.String("firebase_app_id").Optional(),
		field.String("firebase_messaging_sender_id").Optional(),
		// Service-account JSON used to mint FCM access tokens. Secret.
		field.String("fcm_service_account").Optional(),
	}
}
