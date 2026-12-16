package activitylog_test

import (
	"testing"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"github.com/crenspire/laravel-go-activitylog"
)

func TestCleanDeletesActivitiesPastTheRetention(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	now := date.Now(ctx)
	write := func(log, description string, daysAgo int) {
		t.Helper()
		_, err := activitylog.Log(ctx).In(log).CreatedAt(now.AddDate(0, 0, -daysAgo)).Write(description)
		must(t, err)
	}
	write("default", "Ancient", 400)
	write("orders", "Last month", 40)
	write("default", "Also last month", 40)
	write("default", "Today", 0)

	client.Command("activitylog:clean").AssertSuccessful().AssertErrorOutputContains("Deleted 1 activities")
	client.AssertDatabaseCount("activity_log", 3)

	client.Command("activitylog:clean --days=30 orders").AssertSuccessful()
	client.AssertDatabaseCount("activity_log", 2)
	client.AssertDatabaseMissing("activity_log", db.Values{"description": "Last month"})

	client.Command("activitylog:clean --days=0").AssertExitCode(2)
}

func TestTheRetentionComesFromTheEnvironment(t *testing.T) {
	client := newApp(t, laraveltest.Env(map[string]string{"ACTIVITYLOG_RETENTION_DAYS": "30"}))
	ctx := client.Context()

	_, err := activitylog.Log(ctx).CreatedAt(date.Now(ctx).AddDate(0, 0, -40)).Write("Last month")
	must(t, err)

	client.Command("activitylog:clean").AssertSuccessful()
	client.AssertDatabaseCount("activity_log", 0)
}
