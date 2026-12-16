// Package migrations creates the activity_log table.
package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// All are the package's migrations with big integer subject_id and causer_id
// columns, as activitylog registers them when ACTIVITYLOG_KEY_TYPE is unset.
var All = For("int")

// For returns the package's migrations, with the subject_id and causer_id
// columns created as keyType ("int", "uuid", or "string").
func For(keyType string) []db.Migration {
	return []db.Migration{
		{Name: "2026_12_03_000001_create_activity_log_table", Run: createActivityLogTable(keyType)},
	}
}

func createActivityLogTable(keyType string) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		return schema.Create(ctx, "activity_log", func(table *schema.Blueprint) {
			table.ID()
			table.String("log_name").Index()
			table.Text("description")
			table.String("subject_type").Nullable()
			key(table, keyType, "subject_id")
			table.String("causer_type").Nullable()
			key(table, keyType, "causer_id")
			table.String("event").Nullable()
			table.JSON("properties")
			table.UUID("batch_uuid").Nullable().Index()
			table.Timestamps()

			table.Index("subject_type", "subject_id")
			table.Index("causer_type", "causer_id")
			table.Index("created_at")
		})
	}
}

// key adds a nullable column of keyType for a model's primary key.
func key(table *schema.Blueprint, keyType, column string) {
	switch keyType {
	case "uuid":
		table.UUID(column).Nullable()
	case "string":
		table.String(column).Nullable()
	default:
		table.BigInteger(column).Nullable()
	}
}
