// Package activitylog records what happens in a Laravel Go application: who
// did what to which model, in the spirit of spatie/laravel-activitylog.
//
// Log an activity by hand with [Log]:
//
//	_, err := activitylog.Log(r).
//		In("orders").
//		PerformedOn(activitylog.Of(&order)).
//		WithProperties(map[string]any{"carrier": "UPS"}).
//		Event("shipped").
//		Write("Order shipped")
//
// Or let the package log every create, update, and delete of a model with
// [Track]. Install it by listing it in laravel.Options.Packages:
//
//	Packages: []laravel.Package{
//		activitylog.New(func(cfg *activitylog.Config) {
//			cfg.Causer = activitylog.AuthUser[models.User]
//			cfg.Models = []activitylog.Tracking{
//				activitylog.Track[models.Order]().Except("updated_at"),
//			}
//		}),
//	},
package activitylog

import (
	"context"
	"errors"
	"fmt"
	"slices"

	laravel "go.laravel.com"
	"go.laravel.com/schedule"

	"github.com/crenspire/laravel-go-activitylog/migrations"
)

// Key types for the subject_id and causer_id columns of the activity_log
// table. Pick the one that matches the primary keys of the models you log.
const (
	// KeyInt stores model keys in a big integer column, for int64 IDs.
	KeyInt = "int"
	// KeyUUID stores model keys in a UUID column, for uuid.UUID IDs.
	KeyUUID = "uuid"
	// KeyString stores model keys in a string column, for ULIDs, other
	// string IDs, or a mix of key types.
	KeyString = "string"
)

// Config is the package's settings.
type Config struct {
	// Enabled turns logging on. When it is off, [Entry.Write] and tracked
	// models write nothing. ACTIVITYLOG_ENABLED sets it, and it is on unless
	// set.
	Enabled bool
	// DefaultLog is the log_name of activities that don't choose one with
	// [Entry.In] or [Tracker.In]. ACTIVITYLOG_DEFAULT_LOG sets it, and it is
	// "default" unless set.
	DefaultLog string
	// RetentionDays is how many days of activities the activitylog:clean
	// command keeps when it runs without --days. ACTIVITYLOG_RETENTION_DAYS
	// sets it, and it is 365 unless set.
	RetentionDays int
	// ScheduleClean runs activitylog:clean every day at midnight on the
	// application's scheduler. ACTIVITYLOG_SCHEDULE_CLEAN sets it, and it is
	// off unless set.
	ScheduleClean bool
	// KeyType is the column type of subject_id and causer_id: KeyInt,
	// KeyUUID, or KeyString. ACTIVITYLOG_KEY_TYPE sets it, and it is KeyInt
	// unless set. Changing it after the migration has run needs a migration
	// of your own.
	KeyType string
	// Causer returns who caused an activity that doesn't name its causer
	// with [Entry.CausedBy], usually the logged-in user. Set it in code,
	// such as to AuthUser[models.User]. Activities have no causer unless set.
	Causer func(ctx context.Context) (Ref, bool)
	// Models are the models whose creates, updates, and deletes the package
	// logs, each made with [Track]. Set them in code.
	Models []Tracking
}

// ActivityLog is the package. Install it with laravel.Options.Packages.
type ActivityLog struct {
	configure []func(cfg *Config)
	cfg       Config
}

// New returns the package. Each configure function changes the settings that
// the package read from the environment:
//
//	activitylog.New(func(cfg *activitylog.Config) {
//		cfg.Causer = activitylog.AuthUser[models.User]
//	})
func New(configure ...func(cfg *Config)) *ActivityLog {
	return &ActivityLog{configure: configure}
}

// Register installs the package in an application.
func (a *ActivityLog) Register(app *laravel.Registrar) error {
	env := app.Env()
	cfg := Config{
		Enabled:       env.Bool("ACTIVITYLOG_ENABLED", true),
		DefaultLog:    env.String("ACTIVITYLOG_DEFAULT_LOG", "default"),
		RetentionDays: env.Int("ACTIVITYLOG_RETENTION_DAYS", 365),
		ScheduleClean: env.Bool("ACTIVITYLOG_SCHEDULE_CLEAN", false),
		KeyType:       env.String("ACTIVITYLOG_KEY_TYPE", KeyInt),
	}
	for _, change := range a.configure {
		change(&cfg)
	}
	if err := cfg.check(); err != nil {
		return err
	}
	a.cfg = cfg

	app.Services(a)
	app.Migrations(migrations.For(cfg.KeyType)...)
	app.Commands(&CleanCommand{log: a})
	for _, tracked := range cfg.Models {
		app.Listeners(tracked.listeners()...)
	}
	if cfg.ScheduleClean {
		app.Schedule(func(ctx context.Context, s *schedule.Schedule) {
			s.Command("activitylog:clean").Daily()
		})
	}

	return nil
}

// check returns a descriptive error for each setting that can't work.
func (cfg Config) check() error {
	var errs []error
	if !slices.Contains([]string{KeyInt, KeyUUID, KeyString}, cfg.KeyType) {
		errs = append(errs, fmt.Errorf("activitylog: the key type %q isn't one of int, uuid, or string: set ACTIVITYLOG_KEY_TYPE to the type of your models' IDs", cfg.KeyType))
	}
	if cfg.DefaultLog == "" {
		errs = append(errs, errors.New("activitylog: the default log has no name: set ACTIVITYLOG_DEFAULT_LOG, or leave it unset for \"default\""))
	}
	if cfg.RetentionDays < 1 {
		errs = append(errs, fmt.Errorf("activitylog: activities can't be kept for %d days: set ACTIVITYLOG_RETENTION_DAYS to 1 or more", cfg.RetentionDays))
	}
	seen := map[string]bool{}
	for _, tracked := range cfg.Models {
		if tracked == nil {
			errs = append(errs, errors.New("activitylog: Config.Models holds nil: make each entry with activitylog.Track"))
			continue
		}
		name := tracked.modelName()
		if seen[name] {
			errs = append(errs, fmt.Errorf("activitylog: Config.Models tracks %s twice, which would log each change twice: track each model once", name))
		}
		seen[name] = true
		if err := tracked.check(); err != nil {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

// Config returns the settings the package registered with.
func (a *ActivityLog) Config() Config {
	return a.cfg
}

// From returns the ActivityLog that ctx's application installed. It panics if
// the application didn't list the package in laravel.Options.Packages.
func From(ctx context.Context) *ActivityLog {
	return laravel.ServicesOf[*ActivityLog](ctx)
}

// key returns id as the subject_id and causer_id columns store it: as text
// for KeyString, and unchanged otherwise.
func (cfg Config) key(id any) any {
	if cfg.KeyType != KeyString || id == nil {
		return id
	}
	switch id := id.(type) {
	case string:
		return id
	case fmt.Stringer:
		return id.String()
	}

	return fmt.Sprint(id)
}

// disabledKey is the context key of [WithoutLogging].
type disabledKey struct{}

// WithoutLogging returns a copy of ctx for which nothing is logged, neither
// by [Entry.Write] nor by tracked models. Use it for imports or seeders:
//
//	err := model.Create(activitylog.WithoutLogging(ctx), &order)
func WithoutLogging(ctx context.Context) context.Context {
	return context.WithValue(ctx, disabledKey{}, true)
}

// Enabled reports whether activities written with ctx are logged: the
// package is enabled and ctx doesn't come from [WithoutLogging].
func Enabled(ctx context.Context) bool {
	return ctx.Value(disabledKey{}) == nil && From(ctx).cfg.Enabled
}
