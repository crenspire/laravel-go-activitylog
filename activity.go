package activitylog

import (
	"context"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
)

// Events that tracked models log, and that [Tracker.Events] accepts.
const (
	// EventCreated is the event of an activity logged after a model's row
	// is inserted.
	EventCreated = "created"
	// EventUpdated is the event of an activity logged after a model's row
	// is updated.
	EventUpdated = "updated"
	// EventDeleted is the event of an activity logged after a model's row
	// is deleted.
	EventDeleted = "deleted"
)

// Activity is an entry of the activity log, stored in the activity_log table.
// Query activities with model.Query and the package's scopes:
//
//	activities, err := model.Query[activitylog.Activity]().
//		Scope(activitylog.InLog("orders")).
//		Latest("id").
//		Get(r)
type Activity struct {
	ID int64 `json:"id"`
	// LogName groups activities, such as orders or auth.
	LogName string `json:"log_name"`
	// Description says what happened, such as "Order shipped".
	Description string `json:"description"`
	// SubjectType is the morph name of the model the activity was
	// performed on, or nil.
	SubjectType *string `json:"subject_type"`
	// SubjectID is the key of the model the activity was performed on, as
	// text, or nil.
	SubjectID *string `json:"subject_id"`
	// CauserType is the morph name of the model that caused the activity,
	// usually a user, or nil.
	CauserType *string `json:"causer_type"`
	// CauserID is the key of the model that caused the activity, as text,
	// or nil.
	CauserID *string `json:"causer_id"`
	// Event names what happened in a word, such as created, updated,
	// deleted, or shipped, or is nil.
	Event *string `json:"event"`
	// Properties holds the activity's extra data. Tracked models keep the
	// changed columns under "attributes" and their previous values under
	// "old".
	Properties db.JSON[map[string]any] `json:"properties"`
	// BatchUUID groups the activities logged inside one [Batch], or is nil.
	BatchUUID *string   `json:"batch_uuid" db:"batch_uuid"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TableName returns activity_log.
func (Activity) TableName() string { return "activity_log" }

// Subject returns the reference to the model the activity was performed on,
// with its key as text, and reports whether it has one.
func (a Activity) Subject() (Ref, bool) {
	if a.SubjectType == nil || a.SubjectID == nil {
		return Ref{}, false
	}

	return Ref{Type: *a.SubjectType, ID: *a.SubjectID}, true
}

// Causer returns the reference to the model that caused the activity, with
// its key as text, and reports whether it has one.
func (a Activity) Causer() (Ref, bool) {
	if a.CauserType == nil || a.CauserID == nil {
		return Ref{}, false
	}

	return Ref{Type: *a.CauserType, ID: *a.CauserID}, true
}

// Property returns the property named key and reports whether the activity
// has it. Properties come back from JSON, so numbers are float64 and objects
// are map[string]any.
func (a Activity) Property(key string) (any, bool) {
	value, ok := a.Properties.V[key]

	return value, ok
}

// Changes returns the "attributes" and "old" properties that a tracked model
// logs: the columns a write set, and their values before it. Either is nil
// when the activity doesn't have it.
func (a Activity) Changes() (attributes, old map[string]any) {
	attributes, _ = a.Properties.V["attributes"].(map[string]any)
	old, _ = a.Properties.V["old"].(map[string]any)

	return attributes, old
}

// LoadSubject returns the model of type M that activity a was performed on.
// It returns a [*db.NotFoundError] when a has no subject, its subject isn't
// an M, or the row is gone:
//
//	order, err := activitylog.LoadSubject[models.Order](ctx, activity)
func LoadSubject[M any](ctx context.Context, a Activity) (M, error) {
	return load[M](ctx, a.SubjectType, a.SubjectID)
}

// LoadCauser returns the model of type M that caused activity a, as
// [LoadSubject] does for its subject.
func LoadCauser[M any](ctx context.Context, a Activity) (M, error) {
	return load[M](ctx, a.CauserType, a.CauserID)
}

func load[M any](ctx context.Context, typ, id *string) (M, error) {
	if typ == nil || id == nil || *typ != model.MorphName[M]() {
		var zero M
		return zero, &db.NotFoundError{}
	}

	return model.Find[M](ctx, *id)
}

// ForSubject is a scope that narrows activities to those performed on the
// model that ref refers to:
//
//	model.Query[activitylog.Activity]().Scope(activitylog.ForSubject(activitylog.Of(&order)))
//
// The key is compared as ref holds it, so with KeyString give a Ref whose ID
// is text, or use [ActivitiesOn], which converts it.
func ForSubject(ref Ref) func(q *model.Builder[Activity]) *model.Builder[Activity] {
	return func(q *model.Builder[Activity]) *model.Builder[Activity] {
		return q.WhereEq("subject_type", ref.Type).WhereEq("subject_id", ref.ID)
	}
}

// CausedBy is a scope that narrows activities to those caused by the model
// that ref refers to, comparing its key as [ForSubject] does.
func CausedBy(ref Ref) func(q *model.Builder[Activity]) *model.Builder[Activity] {
	return func(q *model.Builder[Activity]) *model.Builder[Activity] {
		return q.WhereEq("causer_type", ref.Type).WhereEq("causer_id", ref.ID)
	}
}

// InLog is a scope that narrows activities to those in any of the named
// logs.
func InLog(names ...string) func(q *model.Builder[Activity]) *model.Builder[Activity] {
	return func(q *model.Builder[Activity]) *model.Builder[Activity] {
		return q.WhereIn("log_name", names)
	}
}

// ForEvent is a scope that narrows activities to those of the named events,
// such as EventUpdated.
func ForEvent(events ...string) func(q *model.Builder[Activity]) *model.Builder[Activity] {
	return func(q *model.Builder[Activity]) *model.Builder[Activity] {
		return q.WhereIn("event", events)
	}
}

// ForBatch is a scope that narrows activities to those logged in the batch
// with the given UUID.
func ForBatch(uuid string) func(q *model.Builder[Activity]) *model.Builder[Activity] {
	return func(q *model.Builder[Activity]) *model.Builder[Activity] {
		return q.WhereEq("batch_uuid", uuid)
	}
}

// ActivitiesOn returns the activities performed on m, newest first:
//
//	history, err := activitylog.ActivitiesOn(r, &order)
func ActivitiesOn[M any](ctx context.Context, m *M) ([]Activity, error) {
	return model.Query[Activity]().
		Scope(ForSubject(From(ctx).ref(Of(m)))).
		OrderByDesc("id").
		Get(ctx)
}

// ActivitiesBy returns the activities that m caused, newest first:
//
//	done, err := activitylog.ActivitiesBy(r, &user)
func ActivitiesBy[M any](ctx context.Context, m *M) ([]Activity, error) {
	return model.Query[Activity]().
		Scope(CausedBy(From(ctx).ref(Of(m)))).
		OrderByDesc("id").
		Get(ctx)
}

// ref returns r with its key as the activity_log table stores it.
func (a *ActivityLog) ref(r Ref) Ref {
	r.ID = a.cfg.key(r.ID)

	return r
}
