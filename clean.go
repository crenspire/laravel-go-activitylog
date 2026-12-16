package activitylog

import (
	"context"
	"flag"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"go.laravel.com/date"
	"go.laravel.com/model"
)

// CleanCommand deletes old activities. It is activitylog:clean:
//
//	laravel activitylog:clean
//	laravel activitylog:clean --days=30 orders
type CleanCommand struct {
	log  *ActivityLog
	days int
}

// Name returns activitylog:clean.
func (*CleanCommand) Name() string { return "activitylog:clean" }

// Description returns the command's summary.
func (*CleanCommand) Description() string { return "Delete activities older than the retention period" }

// Flags declares --days.
func (c *CleanCommand) Flags(flags *flag.FlagSet) {
	flags.IntVar(&c.days, "days", c.log.cfg.RetentionDays, "Delete activities older than this many `days` (ACTIVITYLOG_RETENTION_DAYS)")
}

// Arguments describes the optional log names.
func (*CleanCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{
		{Name: "LOG", Description: "Only clean these logs (all logs unless given)", Many: true},
	}
}

// Run deletes the activities.
func (c *CleanCommand) Run(ctx context.Context, cmd *console.Console) error {
	if c.days < 1 {
		return console.Usagef("`--days` must be 1 or more, not %d", c.days)
	}
	deleted, err := Clean(ctx, c.days, cmd.Args...)
	if err != nil {
		return err
	}
	cmd.Successf("Deleted %d activities older than %d days.", deleted, c.days)

	return nil
}

// Clean deletes the activities logged more than days days ago, in the named
// logs or, when no logs are named, in every log, and returns how many it
// deleted.
func Clean(ctx context.Context, days int, logs ...string) (int64, error) {
	cutoff := date.Now(ctx).UTC().AddDate(0, 0, -days)
	q := model.Query[Activity]().Where("created_at", "<", cutoff)
	if len(logs) > 0 {
		q = q.Scope(InLog(logs...))
	}

	return q.Delete(ctx)
}
