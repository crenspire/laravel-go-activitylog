package activitylog_test

import (
	"context"
	"testing"

	"go.laravel.com/model"

	"github.com/crenspire/laravel-go-activitylog"
)

func TestBatchGivesItsActivitiesOneUUID(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()

	var batch string
	err := activitylog.Batch(ctx, func(ctx context.Context) error {
		batch, _ = activitylog.BatchUUID(ctx)
		order := Order{Number: "A-1", Status: "new"}
		if err := model.Create(ctx, &order); err != nil {
			return err
		}
		if _, err := activitylog.Log(ctx).PerformedOn(activitylog.Of(&order)).Write("Order placed"); err != nil {
			return err
		}

		return activitylog.Batch(ctx, func(ctx context.Context) error {
			inner, _ := activitylog.BatchUUID(ctx)
			equal(t, "nested batch", inner, batch)
			_, err := activitylog.Log(ctx).Write("Receipt sent")

			return err
		})
	})
	must(t, err)
	if batch == "" {
		t.Fatal("Batch gave its function no batch UUID")
	}

	equal(t, "activities in the batch", len(activities(t, ctx, activitylog.ForBatch(batch))), 3)

	outside, err := activitylog.Log(ctx).Write("After the batch")
	must(t, err)
	equal(t, "batch outside", deref(outside.BatchUUID), "<nil>")
	if _, ok := activitylog.BatchUUID(ctx); ok {
		t.Error("the context outside Batch is in a batch")
	}
}
