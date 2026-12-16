package activitylog_test

import (
	"testing"

	"go.laravel.com/model"

	"github.com/crenspire/laravel-go-activitylog"
)

func TestScopesAndHelpersFindActivities(t *testing.T) {
	client := newApp(t)
	ctx := activitylog.WithoutLogging(client.Context())
	taylor := createUser(t, ctx, "Taylor")
	abigail := createUser(t, ctx, "Abigail")
	order := Order{Number: "A-1", Status: "new"}
	must(t, model.Create(ctx, &order))

	ctx = client.Context()
	log := func(name string, causer *User, description string) {
		t.Helper()
		_, err := activitylog.Log(ctx).In(name).PerformedOn(activitylog.Of(&order)).CausedBy(activitylog.Of(causer)).Write(description)
		must(t, err)
	}
	log("orders", &taylor, "First")
	log("orders", &abigail, "Second")
	log("billing", &taylor, "Third")
	_, err := activitylog.Log(ctx).In("auth").CausedBy(activitylog.Of(&taylor)).Write("Logged in")
	must(t, err)

	equal(t, "in orders", len(activities(t, ctx, activitylog.InLog("orders"))), 2)
	equal(t, "in orders or billing", len(activities(t, ctx, activitylog.InLog("orders", "billing"))), 3)
	equal(t, "caused by Taylor", len(activities(t, ctx, activitylog.CausedBy(activitylog.Of(&taylor)))), 3)
	equal(t, "Taylor's orders", len(activities(t, ctx, activitylog.InLog("orders"), activitylog.CausedBy(activitylog.Of(&taylor)))), 1)

	on, err := activitylog.ActivitiesOn(ctx, &order)
	must(t, err)
	if len(on) != 3 {
		t.Fatalf("found %d activities on the order, want 3", len(on))
	}
	equal(t, "newest first", on[0].Description, "Third")

	by, err := activitylog.ActivitiesBy(ctx, &abigail)
	must(t, err)
	if len(by) != 1 {
		t.Fatalf("found %d activities by Abigail, want 1", len(by))
	}
	equal(t, "Abigail's activity", by[0].Description, "Second")
}
