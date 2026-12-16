package activitylog

import (
	"context"
	"uuid"
)

// batchKey is the context key of a batch's UUID.
type batchKey struct{}

// Batch calls fn with a copy of ctx that gives every activity logged with it,
// by [Entry.Write] or by tracked models, the same batch UUID, so you can find
// everything one action did with [ForBatch]:
//
//	err := activitylog.Batch(r, func(ctx context.Context) error {
//		if err := model.Create(ctx, &order); err != nil {
//			return err
//		}
//		_, err := activitylog.Log(ctx).PerformedOn(activitylog.Of(&order)).Write("Order placed")
//
//		return err
//	})
//
// A Batch inside another Batch joins the outer batch. Batch doesn't start a
// database transaction: wrap fn's work in db.Transaction when the writes
// should succeed or fail together. Batch returns fn's error.
func Batch(ctx context.Context, fn func(ctx context.Context) error) error {
	if _, ok := BatchUUID(ctx); !ok {
		ctx = context.WithValue(ctx, batchKey{}, uuid.NewV7().String())
	}

	return fn(ctx)
}

// BatchUUID returns the UUID of the [Batch] that ctx is in, and reports
// whether it is in one.
func BatchUUID(ctx context.Context) (string, bool) {
	id, ok := ctx.Value(batchKey{}).(string)

	return id, ok
}
