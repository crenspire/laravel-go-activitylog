package activitylog_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"github.com/crenspire/laravel-go-activitylog"
)

func TestTrackedModelsLogTheirCreatesUpdatesAndDeletes(t *testing.T) {
	client := newApp(t)
	user := createUser(t, client.Context(), "Taylor")
	ctx := client.ActingAs(&user).Context()

	order := Order{Number: "A-1", Status: "new"}
	must(t, model.Create(ctx, &order))
	must(t, model.Update(ctx, &order, db.Values{"status": "paid"}))
	ref := activitylog.Of(&order)
	must(t, model.Delete(ctx, &order))

	logged := activities(t, ctx, activitylog.ForSubject(ref))
	if len(logged) != 3 {
		t.Fatalf("logged %d activities, want 3", len(logged))
	}
	for i, event := range []string{"created", "updated", "deleted"} {
		equal(t, "event", deref(logged[i].Event), event)
		equal(t, "description", logged[i].Description, event)
		equal(t, "log name", logged[i].LogName, "default")
		equal(t, "causer type", deref(logged[i].CauserType), "user")
	}

	created, _ := logged[0].Changes()
	equal(t, "created status", created["status"], any("new"))
	equal(t, "created number", created["number"], any("A-1"))

	updated, old := logged[1].Changes()
	equal(t, "updated status", updated["status"], any("paid"))
	equal(t, "old status", old["status"], any("new"))
	equal(t, "unchanged number", updated["number"], any("A-1"))
	equal(t, "old number", old["number"], any("A-1"))

	deleted, _ := logged[2].Changes()
	equal(t, "deleted status", deleted["status"], any("paid"))
}

func TestTrackersLogOnlyChangedColumnsWhenAsked(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()

	invoice := Invoice{Number: "INV-1", Amount: 100}
	must(t, model.Create(ctx, &invoice))
	must(t, model.Update(ctx, &invoice, db.Values{"amount": 250}))

	logged := activities(t, ctx, activitylog.ForSubject(activitylog.Of(&invoice)))
	if len(logged) != 2 {
		t.Fatalf("logged %d activities, want 2", len(logged))
	}
	equal(t, "log name", logged[1].LogName, "billing")
	equal(t, "description", logged[1].Description, "Invoice INV-1 updated")

	attributes, old := logged[1].Changes()
	equal(t, "logged columns", len(attributes), 1)
	equal(t, "new amount", attributes["amount"], any(float64(250)))
	equal(t, "old amount", old["amount"], any(float64(100)))

	created, _ := logged[0].Changes()
	if _, ok := created["updated_at"]; ok {
		t.Error("the created activity logged updated_at, which the tracker excepts")
	}
}

func TestSkipEmptyLogsNoUpdateOfExceptedColumnsOnly(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()

	invoice := Invoice{Number: "INV-1", Amount: 100}
	must(t, model.Create(ctx, &invoice))
	must(t, model.Update(ctx, &invoice, db.Values{"updated_at": date.Now(ctx).Add(time.Hour)}))

	logged := activities(t, ctx, activitylog.ForSubject(activitylog.Of(&invoice)), activitylog.ForEvent(activitylog.EventUpdated))
	equal(t, "updated activities", len(logged), 0)
}

func TestHiddenColumnsAreNeverLogged(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()

	user := User{Name: "Abigail", Password: "secret-hash"}
	must(t, model.Create(ctx, &user))

	logged := activities(t, ctx, activitylog.ForSubject(activitylog.Of(&user)))
	if len(logged) != 1 {
		t.Fatalf("logged %d activities, want 1", len(logged))
	}
	attributes, _ := logged[0].Changes()
	equal(t, "name", attributes["name"], any("Abigail"))
	if _, ok := attributes["password"]; ok {
		t.Error("the activity logged the password, whose field is tagged json:\"-\"")
	}

	must(t, model.Update(ctx, &user, db.Values{"name": "Abby"}))
	equal(t, "activities after an update the tracker skips", len(activities(t, ctx, activitylog.ForSubject(activitylog.Of(&user)))), 1)
}

func TestUntrackedModelsLogNothing(t *testing.T) {
	client := newApp(t)

	must(t, model.Create(client.Context(), &Note{Body: "Hello"}))

	client.AssertDatabaseCount("activity_log", 0)
}

func TestARolledBackWriteLogsNothing(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	declined := errors.New("payment declined")

	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := model.Create(ctx, &Order{Number: "A-1", Status: "new"}); err != nil {
			return err
		}

		return declined
	})
	if !errors.Is(err, declined) {
		t.Fatalf("got %v, want the transaction's error", err)
	}

	client.AssertDatabaseCount("activity_log", 0)
}

func TestTapAddsToTrackedActivities(t *testing.T) {
	client := newAppWith(t, func(cfg *activitylog.Config) {
		cfg.Models = []activitylog.Tracking{
			activitylog.Track[Order]().Only("status").Tap(func(ctx context.Context, e *activitylog.Entry, event string, order Order) {
				e.WithProperty("number", order.Number)
			}),
		}
	})
	ctx := client.Context()

	order := Order{Number: "A-1", Status: "new"}
	must(t, model.Create(ctx, &order))

	logged := activities(t, ctx)
	if len(logged) != 1 {
		t.Fatalf("logged %d activities, want 1", len(logged))
	}
	number, _ := logged[0].Property("number")
	equal(t, "tapped property", number, any("A-1"))
	attributes, _ := logged[0].Changes()
	equal(t, "logged columns", len(attributes), 1)
}
