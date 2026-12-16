package activitylog_test

import (
	"strconv"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"github.com/crenspire/laravel-go-activitylog"
)

func TestLogWritesAnActivity(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	user := createUser(t, ctx, "Taylor")
	order := Order{Number: "A-1", Status: "new"}
	must(t, model.Create(activitylog.WithoutLogging(ctx), &order))

	written, err := activitylog.Log(ctx).
		In("orders").
		PerformedOn(activitylog.Of(&order)).
		CausedBy(activitylog.Of(&user)).
		WithProperties(map[string]any{"carrier": "UPS"}).
		WithProperty("parcels", 2).
		Event("shipped").
		Write("Order shipped with :properties.carrier")
	must(t, err)

	activity, err := model.Find[activitylog.Activity](ctx, written.ID)
	must(t, err)
	equal(t, "log name", activity.LogName, "orders")
	equal(t, "description", activity.Description, "Order shipped with UPS")
	equal(t, "subject type", deref(activity.SubjectType), "order")
	equal(t, "subject id", deref(activity.SubjectID), strconv.FormatInt(order.ID, 10))
	equal(t, "causer type", deref(activity.CauserType), "user")
	equal(t, "causer id", deref(activity.CauserID), strconv.FormatInt(user.ID, 10))
	equal(t, "event", deref(activity.Event), "shipped")
	equal(t, "batch", deref(activity.BatchUUID), "<nil>")
	carrier, _ := activity.Property("carrier")
	equal(t, "carrier", carrier, any("UPS"))
	parcels, _ := activity.Property("parcels")
	equal(t, "parcels", parcels, any(float64(2)))

	subject, err := activitylog.LoadSubject[Order](ctx, activity)
	must(t, err)
	equal(t, "loaded subject", subject.Number, "A-1")
	causer, err := activitylog.LoadCauser[User](ctx, activity)
	must(t, err)
	equal(t, "loaded causer", causer.Name, "Taylor")
	if _, err := activitylog.LoadSubject[User](ctx, activity); err == nil {
		t.Error("LoadSubject[User] found the order's activity's subject, want an error")
	}
}

func TestActivitiesDefaultToTheDefaultLogAndTheLoggedInUser(t *testing.T) {
	client := newApp(t)
	user := createUser(t, client.Context(), "Taylor")
	ctx := client.ActingAs(&user).Context()

	activity, err := activitylog.Log(ctx).Write("Looked around")
	must(t, err)

	equal(t, "log name", activity.LogName, "default")
	equal(t, "causer type", deref(activity.CauserType), "user")
	equal(t, "causer id", deref(activity.CauserID), strconv.FormatInt(user.ID, 10))
	equal(t, "subject", deref(activity.SubjectType), "<nil>")
	equal(t, "event", deref(activity.Event), "<nil>")

	anonymous, err := activitylog.Log(ctx).CausedByAnonymous().Write("Nobody did this")
	must(t, err)
	equal(t, "anonymous causer", deref(anonymous.CauserType), "<nil>")
}

func TestGuestsCauseNothing(t *testing.T) {
	client := newApp(t)

	activity, err := activitylog.Log(client.Context()).Write("A guest looked around")
	must(t, err)
	equal(t, "causer", deref(activity.CauserType), "<nil>")
}

func TestTheDefaultLogComesFromTheEnvironment(t *testing.T) {
	client := newApp(t, laraveltest.Env(map[string]string{"ACTIVITYLOG_DEFAULT_LOG": "audit"}))

	activity, err := activitylog.Log(client.Context()).Write("Audited")
	must(t, err)
	equal(t, "log name", activity.LogName, "audit")
}

func TestTurningLoggingOffWritesNothing(t *testing.T) {
	client := newApp(t, laraveltest.Env(map[string]string{"ACTIVITYLOG_ENABLED": "false"}))
	ctx := client.Context()

	activity, err := activitylog.Log(ctx).Write("Not logged")
	must(t, err)
	equal(t, "id", activity.ID, 0)
	must(t, model.Create(ctx, &Order{Number: "A-1", Status: "new"}))

	client.AssertDatabaseCount("activity_log", 0)
}

func TestWithoutLoggingWritesNothing(t *testing.T) {
	client := newApp(t)
	ctx := activitylog.WithoutLogging(client.Context())

	_, err := activitylog.Log(ctx).Write("Not logged")
	must(t, err)
	must(t, model.Create(ctx, &Order{Number: "A-1", Status: "new"}))

	client.AssertDatabaseCount("activity_log", 0)
}

func TestPropertiesMustEncodeAsJSON(t *testing.T) {
	client := newApp(t)

	_, err := activitylog.Log(client.Context()).WithProperty("channel", make(chan int)).Write("Broken")
	if err == nil {
		t.Fatal("Write logged a property that doesn't encode as JSON, want an error")
	}
	client.AssertDatabaseCount("activity_log", 0)
}

func TestCreatedAtSetsWhenTheActivityHappened(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	then := date.Now(ctx).AddDate(0, -2, 0)

	written, err := activitylog.Log(ctx).CreatedAt(then).Write("Imported")
	must(t, err)

	activity, err := model.Find[activitylog.Activity](ctx, written.ID)
	must(t, err)
	if !activity.CreatedAt.Truncate(time.Second).Equal(then.Truncate(time.Second)) {
		t.Errorf("created at %v, want %v", activity.CreatedAt, then)
	}
}

func TestAnInvalidSettingStopsTheApplication(t *testing.T) {
	tests := map[string]struct {
		env       map[string]string
		configure func(cfg *activitylog.Config)
		want      string
	}{
		"key type": {
			env:  map[string]string{"ACTIVITYLOG_KEY_TYPE": "bigint"},
			want: "ACTIVITYLOG_KEY_TYPE",
		},
		"retention": {
			env:  map[string]string{"ACTIVITYLOG_RETENTION_DAYS": "0"},
			want: "ACTIVITYLOG_RETENTION_DAYS",
		},
		"unknown column": {
			configure: func(cfg *activitylog.Config) {
				cfg.Models = []activitylog.Tracking{activitylog.Track[Order]().Only("colour")}
			},
			want: `"colour"`,
		},
		"unknown event": {
			configure: func(cfg *activitylog.Config) {
				cfg.Models = []activitylog.Tracking{activitylog.Track[Order]().Events("restored")}
			},
			want: `"restored"`,
		},
		"model tracked twice": {
			configure: func(cfg *activitylog.Config) {
				cfg.Models = []activitylog.Tracking{activitylog.Track[Order](), activitylog.Track[Order]().In("orders")}
			},
			want: "twice",
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			var configure []func(cfg *activitylog.Config)
			if test.configure != nil {
				configure = append(configure, test.configure)
			}
			_, err := laravel.New(laravel.Options{
				Config:   laraveltest.Config(),
				Env:      config.NewEnv(test.env),
				Packages: []laravel.Package{activitylog.New(configure...)},
			})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("got %v, want an error mentioning %s", err, test.want)
			}
		})
	}
}
