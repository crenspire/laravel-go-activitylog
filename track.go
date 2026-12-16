package activitylog

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// Tracking is a model whose writes the package logs. Make one with [Track]
// and list it in Config.Models.
type Tracking interface {
	listeners() []laravel.Listener
	modelName() string
	check() error
}

// Tracker logs the creates, updates, and deletes of models of type M. Make
// one with [Track]. Each method returns a changed copy.
type Tracker[M any] struct {
	logName   string
	only      []string
	except    []string
	events    []string
	onlyDirty bool
	skipEmpty bool
	describe  func(event string, m M) string
	tap       func(ctx context.Context, e *Entry, event string, m M)
}

// Track returns a [Tracker] that logs an activity each time a model of type M
// is created, updated, or deleted, with the model as the activity's subject:
//
//	cfg.Models = []activitylog.Tracking{
//		activitylog.Track[models.Order]().In("orders").Except("updated_at").OnlyDirty(),
//	}
//
// A created or deleted activity keeps the model's columns in its
// "attributes" property. An updated activity keeps the columns after the
// update in "attributes" and before it in "old". Columns whose field is tagged
// json:"-", like a password hash, are never logged.
//
// The package logs from the model events that model.Create, model.Update,
// model.Save, model.Delete and the other single-model writes dispatch, so
// query updates and deletes, model.Upsert, model.InsertMany, and writes with
// event.Muted log nothing. It listens with laravel.ListenAtDispatch, so inside
// a transaction the activity is written in the transaction and rolls back
// with it, and an error writing the activity fails the model's write.
func Track[M any]() Tracker[M] {
	return Tracker[M]{}
}

// In logs the model's activities in the log named name instead of the
// default log.
func (t Tracker[M]) In(name string) Tracker[M] {
	t.logName = name

	return t
}

// Only logs just the named columns.
func (t Tracker[M]) Only(columns ...string) Tracker[M] {
	t.only = slices.Concat(t.only, columns)

	return t
}

// Except never logs the named columns, such as updated_at.
func (t Tracker[M]) Except(columns ...string) Tracker[M] {
	t.except = slices.Concat(t.except, columns)

	return t
}

// OnlyDirty logs just the columns an update changed, rather than every
// logged column, in an updated activity.
func (t Tracker[M]) OnlyDirty() Tracker[M] {
	t.onlyDirty = true

	return t
}

// SkipEmpty logs no activity for an update that changed none of the logged
// columns, such as one that changed only an excluded updated_at.
func (t Tracker[M]) SkipEmpty() Tracker[M] {
	t.skipEmpty = true

	return t
}

// Events logs only the named events: EventCreated, EventUpdated, or
// EventDeleted. All three are logged unless set.
func (t Tracker[M]) Events(events ...string) Tracker[M] {
	t.events = slices.Concat(t.events, events)

	return t
}

// Describe sets the description of each activity. The description is the
// event, such as updated, unless set:
//
//	activitylog.Track[models.Order]().Describe(func(event string, order models.Order) string {
//		return fmt.Sprintf("Order %s was %s", order.Number, event)
//	})
func (t Tracker[M]) Describe(describe func(event string, m M) string) Tracker[M] {
	t.describe = describe

	return t
}

// Tap calls tap with each activity before it is written, so it may add
// properties or set the causer:
//
//	activitylog.Track[models.Order]().Tap(func(ctx context.Context, e *activitylog.Entry, event string, order models.Order) {
//		e.WithProperty("total", order.Total)
//	})
func (t Tracker[M]) Tap(tap func(ctx context.Context, e *Entry, event string, m M)) Tracker[M] {
	t.tap = tap

	return t
}

func (t Tracker[M]) modelName() string {
	return reflect.TypeFor[M]().String()
}

// check returns an error when M isn't a model, or when the tracker names a
// column M doesn't have or an event the package doesn't log.
func (t Tracker[M]) check() error {
	typ := reflect.TypeFor[M]()
	if _, err := model.KeyField(typ); err != nil {
		return fmt.Errorf("activitylog: Track[%s] needs a model: %w", typ, err)
	}
	var errs []error
	all := map[string]bool{}
	for _, f := range db.Fields(typ) {
		all[f.Column] = true
	}
	for _, column := range slices.Concat(t.only, t.except) {
		if !all[column] {
			errs = append(errs, fmt.Errorf("activitylog: Track[%s] names the column %q, which %[1]s doesn't have", typ, column))
		}
	}
	for _, event := range t.events {
		if !slices.Contains([]string{EventCreated, EventUpdated, EventDeleted}, event) {
			errs = append(errs, fmt.Errorf("activitylog: Track[%s] names the event %q: use created, updated, or deleted", typ, event))
		}
	}

	return errors.Join(errs...)
}

// logs reports whether the tracker logs event.
func (t Tracker[M]) logs(event string) bool {
	return len(t.events) == 0 || slices.Contains(t.events, event)
}

func (t Tracker[M]) listeners() []laravel.Listener {
	var listeners []laravel.Listener
	if t.logs(EventCreated) {
		listeners = append(listeners, laravel.ListenAtDispatch(func(ctx context.Context, e model.Created[M]) error {
			return t.write(ctx, EventCreated, e.Model, map[string]any{"attributes": t.attributes(e.Model)})
		}))
	}
	if t.logs(EventUpdated) {
		listeners = append(listeners, laravel.ListenAtDispatch(func(ctx context.Context, e model.Updated[M]) error {
			return t.updated(ctx, e)
		}))
	}
	if t.logs(EventDeleted) {
		listeners = append(listeners, laravel.ListenAtDispatch(func(ctx context.Context, e model.Deleted[M]) error {
			return t.write(ctx, EventDeleted, e.Model, map[string]any{"attributes": t.attributes(e.Model)})
		}))
	}

	return listeners
}

// updated logs the changes of an update.
func (t Tracker[M]) updated(ctx context.Context, e model.Updated[M]) error {
	logged := map[string]bool{}
	for _, f := range t.columns() {
		logged[f.Column] = true
	}
	var changes []model.Change
	for _, change := range e.Changes {
		if logged[change.Column] && encodes(change.Old) && encodes(change.New) {
			changes = append(changes, change)
		}
	}
	if len(changes) == 0 && t.skipEmpty {
		return nil
	}

	attributes, old := map[string]any{}, map[string]any{}
	if !t.onlyDirty {
		attributes = t.attributes(e.Model)
		old = maps.Clone(attributes)
	}
	for _, change := range changes {
		attributes[change.Column] = change.New
		old[change.Column] = change.Old
	}

	return t.write(ctx, EventUpdated, e.Model, map[string]any{"attributes": attributes, "old": old})
}

// write logs event on m with properties.
func (t Tracker[M]) write(ctx context.Context, event string, m M, properties map[string]any) error {
	if !Enabled(ctx) {
		return nil
	}
	entry := Log(ctx).In(t.logName).PerformedOn(Of(&m)).Event(event).WithProperties(properties)
	if t.tap != nil {
		t.tap(ctx, entry, event, m)
	}
	description := event
	if t.describe != nil {
		description = t.describe(event, m)
	}
	_, err := entry.Write(description)

	return err
}

// attributes returns the logged columns of m and their values.
func (t Tracker[M]) attributes(m M) map[string]any {
	v := reflect.ValueOf(&m).Elem()
	attributes := map[string]any{}
	for _, f := range t.columns() {
		if value := f.Value(v).Interface(); encodes(value) {
			attributes[f.Column] = value
		}
	}

	return attributes
}

// columns returns the columns of M that the tracker logs: those Only names
// (or all), less those Except names and those of hidden fields.
func (t Tracker[M]) columns() []db.Field {
	typ := reflect.TypeFor[M]()
	var columns []db.Field
	for _, f := range db.Fields(typ) {
		switch {
		case len(t.only) > 0 && !slices.Contains(t.only, f.Column):
		case slices.Contains(t.except, f.Column):
		case hidden(typ, f.Index):
		default:
			columns = append(columns, f)
		}
	}

	return columns
}

// hidden reports whether the field at index in typ, or a struct holding it,
// is tagged json:"-", which keeps it out of JSON and so out of the log.
func hidden(typ reflect.Type, index []int) bool {
	for _, i := range index {
		for typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
		}
		f := typ.Field(i)
		if f.Tag.Get("json") == "-" {
			return true
		}
		typ = f.Type
	}

	return false
}

// encodes reports whether value encodes as JSON, which a crypt.Encrypted,
// for one, refuses to do.
func encodes(value any) bool {
	_, err := json.Marshal(value)

	return err == nil
}
