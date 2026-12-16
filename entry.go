package activitylog

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"maps"
	"regexp"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// Ref refers to a model in a polymorphic pair of columns: its morph name and
// its primary key. Make one with [Of].
type Ref struct {
	// Type is the model's morph name, as model.MorphName returns it.
	Type string
	// ID is the model's primary key.
	ID any
}

// IsZero reports whether r refers to no model.
func (r Ref) IsZero() bool {
	return r.Type == "" || r.ID == nil
}

// Of returns the reference to m, a model with an ID field:
//
//	activitylog.Log(r).PerformedOn(activitylog.Of(&order)).Write("Order viewed")
func Of[M any](m *M) Ref {
	return Ref{Type: model.MorphName[M](), ID: model.Keys([]M{*m})[0]}
}

// AuthUser returns the reference to ctx's logged-in user of type U, and
// false for a guest or a context without authentication, such as a command.
// Assign it to Config.Causer so activities default to the logged-in user:
//
//	cfg.Causer = activitylog.AuthUser[models.User]
//
// Like auth.User, it panics when ctx's authentication logs in another type
// of user than U.
func AuthUser[U any](ctx context.Context) (Ref, bool) {
	if auth.ID(ctx) == "" {
		return Ref{}, false
	}
	user := auth.User[U](ctx)
	if user == nil {
		return Ref{}, false
	}

	return Of(user), true
}

// Entry is an activity being described. Start one with [Log], describe it
// with its methods, and save it with [Entry.Write]. Each method changes e and
// returns it, so calls chain.
type Entry struct {
	ctx        context.Context
	logName    string
	subject    Ref
	causer     Ref
	causerSet  bool
	event      string
	properties map[string]any
	createdAt  time.Time
}

// Log starts an activity that [Entry.Write] logs with ctx: in the default log,
// caused by Config.Causer, and with no subject, event, or properties:
//
//	_, err := activitylog.Log(r).
//		In("orders").
//		PerformedOn(activitylog.Of(&order)).
//		CausedBy(activitylog.Of(&user)).
//		WithProperties(map[string]any{"carrier": "UPS"}).
//		Event("shipped").
//		Write("Order shipped")
func Log(ctx context.Context) *Entry {
	return &Entry{ctx: ctx, properties: map[string]any{}}
}

// In puts the activity in the log named name instead of the default log.
func (e *Entry) In(name string) *Entry {
	e.logName = name

	return e
}

// PerformedOn sets the model the activity was performed on.
func (e *Entry) PerformedOn(subject Ref) *Entry {
	e.subject = subject

	return e
}

// CausedBy sets the model that caused the activity, in place of the one
// Config.Causer returns.
func (e *Entry) CausedBy(causer Ref) *Entry {
	e.causer, e.causerSet = causer, true

	return e
}

// CausedByAnonymous logs the activity without a causer, even when
// Config.Causer would return one.
func (e *Entry) CausedByAnonymous() *Entry {
	return e.CausedBy(Ref{})
}

// Event names what happened in a word, such as shipped.
func (e *Entry) Event(name string) *Entry {
	e.event = name

	return e
}

// WithProperties adds properties to the activity, replacing any with the
// same keys. Their values must encode as JSON.
func (e *Entry) WithProperties(properties map[string]any) *Entry {
	maps.Copy(e.properties, properties)

	return e
}

// WithProperty adds the property key to the activity, replacing any with the
// same key. Its value must encode as JSON.
func (e *Entry) WithProperty(key string, value any) *Entry {
	e.properties[key] = value

	return e
}

// CreatedAt sets when the activity happened, such as for activities you
// import. Activities happened now unless set.
func (e *Entry) CreatedAt(at time.Time) *Entry {
	e.createdAt = at

	return e
}

// placeholder matches :properties.key in a description.
var placeholder = regexp.MustCompile(`:properties\.([A-Za-z0-9_\-.]+)`)

// Write logs the activity with description and returns it. Placeholders like
// :properties.carrier in description are replaced by the property's value.
// When logging is off (see [Enabled]), Write logs nothing and returns a zero
// Activity and nil. Inside a [Batch], the activity gets the batch's UUID.
func (e *Entry) Write(description string) (Activity, error) {
	ctx := e.ctx
	if !Enabled(ctx) {
		return Activity{}, nil
	}
	log := From(ctx)
	cfg := log.cfg

	description = placeholder.ReplaceAllStringFunc(description, func(match string) string {
		value, ok := lookup(e.properties, strings.Split(match[len(":properties."):], "."))
		if !ok {
			return match
		}

		return fmt.Sprint(value)
	})
	if e.logName == "" {
		e.logName = cfg.DefaultLog
	}
	if !e.causerSet && cfg.Causer != nil {
		if causer, ok := cfg.Causer(ctx); ok {
			e.causer = causer
		}
	}
	if e.createdAt.IsZero() {
		e.createdAt = date.Now(ctx)
	}
	e.createdAt = e.createdAt.UTC()

	properties := db.NewJSON(e.properties)
	if _, err := json.Marshal(e.properties); err != nil {
		return Activity{}, fmt.Errorf("activitylog: the properties of %q don't encode as JSON: %w", description, err)
	}

	activity := Activity{
		LogName:     e.logName,
		Description: description,
		Properties:  properties,
		CreatedAt:   e.createdAt,
		UpdatedAt:   e.createdAt,
	}
	values := db.Values{
		"log_name":     activity.LogName,
		"description":  activity.Description,
		"subject_type": nil,
		"subject_id":   nil,
		"causer_type":  nil,
		"causer_id":    nil,
		"event":        nil,
		"properties":   properties,
		"batch_uuid":   nil,
		"created_at":   activity.CreatedAt,
		"updated_at":   activity.UpdatedAt,
	}
	if !e.subject.IsZero() {
		activity.SubjectType, activity.SubjectID = pointers(e.subject)
		values["subject_type"], values["subject_id"] = e.subject.Type, cfg.key(e.subject.ID)
	}
	if !e.causer.IsZero() {
		activity.CauserType, activity.CauserID = pointers(e.causer)
		values["causer_type"], values["causer_id"] = e.causer.Type, cfg.key(e.causer.ID)
	}
	if e.event != "" {
		activity.Event = &e.event
		values["event"] = e.event
	}
	if batch, ok := BatchUUID(ctx); ok {
		activity.BatchUUID = &batch
		values["batch_uuid"] = batch
	}

	id, err := db.Table("activity_log").InsertGetID(ctx, values)
	if err != nil {
		return Activity{}, fmt.Errorf("activitylog: logging %q: %w", activity.Description, err)
	}
	activity.ID = id

	return activity, nil
}

// pointers returns r's type and key as text, as an Activity holds them.
func pointers(r Ref) (typ, id *string) {
	t, k := r.Type, fmt.Sprint(r.ID)
	if s, ok := r.ID.(fmt.Stringer); ok {
		k = s.String()
	}

	return &t, &k
}

// lookup returns the value at path in properties, following nested maps.
func lookup(properties map[string]any, path []string) (any, bool) {
	var value any = properties
	for _, key := range path {
		m, ok := value.(map[string]any)
		if !ok {
			return nil, false
		}
		if value, ok = m[key]; !ok {
			return nil, false
		}
	}

	return value, true
}
