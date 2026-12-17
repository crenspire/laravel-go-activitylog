# Activity Log

<!-- crenspire:header -->
[![Go Reference](https://pkg.go.dev/badge/github.com/crenspire/laravel-go-activitylog.svg)](https://pkg.go.dev/github.com/crenspire/laravel-go-activitylog) ![Laravel Go 0.4](https://img.shields.io/badge/Laravel%20Go-0.4-ff2d20) ![Go 1.27+](https://img.shields.io/badge/go-1.27%2B-00add8) [![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Also available for Laravel Rust: [crenspire/laravel-rust-activitylog](https://github.com/crenspire/laravel-rust-activitylog).

<!-- crenspire:docs -->
**Documentation:** [crenspire.github.io/laravel-go-activitylog](https://crenspire.github.io/laravel-go-activitylog/)

Log what the users of your [Laravel Go](https://laravel.com/go) application do, in the spirit of `spatie/laravel-activitylog`.

> [!NOTE]
> Laravel Go is in beta (0.x). This package targets `go.laravel.com` v0.4 and may need changes when the framework releases breaking changes.

- [Installation](#installation)
- [Configuration](#configuration)
- [Logging activities](#logging-activities)
    - [Who caused it](#who-caused-it)
    - [Turning logging off](#turning-logging-off)
- [Logging model events](#logging-model-events)
- [Batches](#batches)
- [Retrieving activities](#retrieving-activities)
- [Cleaning up the log](#cleaning-up-the-log)
- [Testing](#testing)
- [Roadmap](#roadmap)

## Installation

```shell
go get github.com/crenspire/laravel-go-activitylog
```

List the package in `bootstrap/app.go`:

```go
import "github.com/crenspire/laravel-go-activitylog"

func Options() laravel.Options {
	return laravel.Options{
		Packages: []laravel.Package{
			activitylog.New(func(cfg *activitylog.Config) {
				cfg.Causer = activitylog.AuthUser[models.User]
				cfg.Models = []activitylog.Tracking{
					activitylog.Track[models.Order]().Except("updated_at"),
				}
			}),
		},
		// ...
	}
}
```

The package adds a migration for the `activity_log` table, so run your migrations:

```shell
laravel migrate
```

Run `go mod tidy` after adding the package to resolve its dependencies.

## Configuration

The package reads these variables from your environment:

| Variable | Default | Purpose |
| --- | --- | --- |
| `ACTIVITYLOG_ENABLED` | `true` | Turns logging on or off |
| `ACTIVITYLOG_DEFAULT_LOG` | `default` | The `log_name` of activities that don't choose a log |
| `ACTIVITYLOG_RETENTION_DAYS` | `365` | How many days of activities `activitylog:clean` keeps |
| `ACTIVITYLOG_SCHEDULE_CLEAN` | `false` | Runs `activitylog:clean` daily on the scheduler |
| `ACTIVITYLOG_KEY_TYPE` | `int` | The column type of `subject_id` and `causer_id`: `int`, `uuid`, or `string` |

Pick `ACTIVITYLOG_KEY_TYPE` to match the IDs of the models you log, before you run the migration: `int` for `int64` IDs, `uuid` for `uuid.UUID` IDs, and `string` for ULIDs, other string IDs, or a mix of key types. Changing it later needs a migration of your own.

`Config.Causer` and `Config.Models` are set in code, as shown above. An invalid setting, such as an unknown key type or a tracked column that the model doesn't have, stops your application from starting with an error that names it.

## Logging activities

Start an activity with `activitylog.Log`, describe it, and save it with `Write`. `activitylog.Of` turns any model into a reference the log can store:

```go
activity, err := activitylog.Log(r).
	In("orders").
	PerformedOn(activitylog.Of(&order)).
	CausedBy(activitylog.Of(&user)).
	WithProperties(map[string]any{"carrier": "UPS"}).
	Event("shipped").
	Write("Order shipped with :properties.carrier")
```

Every method is optional. Without `In`, the activity goes to the default log. `:properties.key` placeholders in the description are replaced with the property's value, so the description above is stored as `Order shipped with UPS`. Properties are stored as JSON, so `Write` returns an error for a value that doesn't encode as JSON. To record an activity that happened earlier, such as during an import, call `CreatedAt(t)`.

<a name="who-caused-it"></a>
### Who caused it

An activity's causer is usually the logged-in user. Because the package doesn't know your user type, tell it with `Config.Causer`:

```go
cfg.Causer = activitylog.AuthUser[models.User]
```

`AuthUser` returns the user that `auth.User` returns, and nothing for guests or in commands and jobs without a user. You may assign any function of your own with the signature `func(ctx context.Context) (activitylog.Ref, bool)`. `CausedBy` overrides the default for one activity, and `CausedByAnonymous` logs an activity without a causer.

<a name="turning-logging-off"></a>
### Turning logging off

Set `ACTIVITYLOG_ENABLED=false` to stop logging everywhere. To stop it for some work only, such as a seeder or an import, pass `activitylog.WithoutLogging(ctx)`:

```go
err := model.CreateMany(activitylog.WithoutLogging(ctx), orders)
```

## Logging model events

`activitylog.Track` logs every create, update, and delete of a model, with the model as the activity's subject, `created`, `updated`, or `deleted` as its event and description, and the logged-in user as its causer:

```go
cfg.Models = []activitylog.Tracking{
	activitylog.Track[models.Order](),
	activitylog.Track[models.Invoice]().
		In("billing").
		Except("updated_at").
		OnlyDirty().
		SkipEmpty().
		Describe(func(event string, invoice models.Invoice) string {
			return "Invoice " + invoice.Number + " was " + event
		}),
}
```

A created or deleted activity keeps the model's columns in its `attributes` property. An updated activity keeps the columns after the update in `attributes` and their previous values in `old`:

```json
{"attributes": {"status": "paid", "number": "A-1"}, "old": {"status": "new", "number": "A-1"}}
```

| Method | Effect |
| --- | --- |
| `In(name)` | Logs in the named log |
| `Only(columns...)` | Logs just these columns |
| `Except(columns...)` | Never logs these columns |
| `OnlyDirty()` | Logs just the columns an update changed |
| `SkipEmpty()` | Skips updates that changed none of the logged columns |
| `Events(events...)` | Logs only some of `activitylog.EventCreated`, `EventUpdated`, and `EventDeleted` |
| `Describe(fn)` | Sets each activity's description |
| `Tap(fn)` | Changes each activity before it's written, such as to add a property |

Columns whose field is tagged `json:"-"`, like a password hash, are never logged.

The package listens for the [model events](https://laravel.com/go/docs/models#events) that `model.Create`, `model.Update`, `model.Save`, `model.Delete`, and the other single-model writes dispatch. Query updates and deletes, `model.Upsert`, `model.InsertMany`, and writes with `event.Muted` dispatch no events, so they log nothing. The listeners run at dispatch (`laravel.ListenAtDispatch`), so inside a transaction the activity is written in the same transaction and disappears if it rolls back, and an error writing the activity fails the model's write.

## Batches

To group everything that one action logs, run it in `activitylog.Batch`. Each activity logged with its `ctx`, by hand or by a tracked model, gets the same `batch_uuid`:

```go
err := activitylog.Batch(r, func(ctx context.Context) error {
	if err := model.Create(ctx, &order); err != nil {
		return err
	}
	_, err := activitylog.Log(ctx).PerformedOn(activitylog.Of(&order)).Write("Order placed")

	return err
})
```

A batch inside another batch joins it. `activitylog.BatchUUID(ctx)` returns the current batch's UUID. `Batch` doesn't start a database transaction, so wrap the work in `db.Transaction` too when it should succeed or fail together.

## Retrieving activities

Activities are `activitylog.Activity` models in the `activity_log` table. Query them with `model.Query` and the package's scopes:

```go
activities, err := model.Query[activitylog.Activity]().
	Scope(activitylog.InLog("orders")).
	Scope(activitylog.CausedBy(activitylog.Of(&user))).
	Latest("created_at").
	Paginate(r, r.Page(25))
```

| Scope | Narrows to activities |
| --- | --- |
| `ForSubject(ref)` | Performed on a model |
| `CausedBy(ref)` | Caused by a model |
| `InLog(names...)` | In any of the logs |
| `ForEvent(events...)` | Of any of the events |
| `ForBatch(uuid)` | Logged in a batch |

For the common cases, `activitylog.ActivitiesOn(ctx, &order)` and `activitylog.ActivitiesBy(ctx, &user)` return a model's activities, newest first. On an activity, `Changes()` returns its `attributes` and `old` properties, `Property(key)` returns one property, and `LoadSubject[M]` and `LoadCauser[M]` load its models:

```go
order, err := activitylog.LoadSubject[models.Order](r, activity)
```

`subject_id` and `causer_id` read back as text, whatever their column type. With `ACTIVITYLOG_KEY_TYPE=string` and integer IDs, give `ForSubject` and `CausedBy` a `Ref` whose ID is text, or use `ActivitiesOn` and `ActivitiesBy`, which convert it.

## Cleaning up the log

`activitylog:clean` deletes activities older than `ACTIVITYLOG_RETENTION_DAYS`. Pass `--days` to choose another period, and log names to clean only those logs:

```shell
laravel activitylog:clean
laravel activitylog:clean --days=30 orders auth
```

Set `ACTIVITYLOG_SCHEDULE_CLEAN=true` to run it every day at midnight on your [scheduler](https://laravel.com/go/docs/scheduling), or schedule it yourself with other options. In code, `activitylog.Clean(ctx, days, logs...)` does the same.

## Testing

The package's tests use SQLite in memory:

```shell
go mod tidy
go test ./...
```

In your application's tests, the package logs as it does in production. Assert on the `activity_log` table, or query `activitylog.Activity`:

```go
client.ActingAs(&user).PostJSON("/api/orders/1/ship", nil).AssertOK()

client.AssertDatabaseHas("activity_log", db.Values{"event": "shipped", "causer_id": user.ID})
```

## Roadmap

- `:subject.column` and `:causer.column` placeholders in descriptions
- Logging changes to related models and JSON column keys
- Logging soft deletes and restores once the framework has them
- A causer middleware for applications with several user types

## More packages

This package is one of crenspire's community packages for Laravel Go. See them all at [github.com/crenspire](https://github.com/crenspire).

## License

MIT. See [LICENSE](LICENSE).
