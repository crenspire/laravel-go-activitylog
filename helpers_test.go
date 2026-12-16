package activitylog_test

import (
	"context"
	"strconv"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/schema"

	"github.com/crenspire/laravel-go-activitylog"
)

// User is the test application's user model.
type User struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Password  string    `json:"-"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// AuthIdentifier implements auth.Authenticatable, which ActingAs requires.
func (u User) AuthIdentifier() string { return strconv.FormatInt(u.ID, 10) }

// AuthPassword implements auth.Authenticatable.
func (u User) AuthPassword() string { return u.Password }

// AuthRememberToken implements auth.Authenticatable. Test users have none.
func (u User) AuthRememberToken() string { return "" }

// Order is tracked with the default options.
type Order struct {
	ID        int64     `json:"id"`
	Number    string    `json:"number"`
	Status    string    `json:"status"`
	Notes     *string   `json:"notes"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Invoice is tracked in the billing log, logging only changed columns
// except updated_at, and skipping updates that change nothing else.
type Invoice struct {
	ID        int64     `json:"id"`
	Number    string    `json:"number"`
	Amount    int64     `json:"amount"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Note isn't tracked.
type Note struct {
	ID        int64     `json:"id"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func createTables(ctx context.Context) error {
	err := schema.Create(ctx, "users", func(table *schema.Blueprint) {
		table.ID()
		table.String("name")
		table.String("password")
		table.Timestamps()
	})
	if err != nil {
		return err
	}
	err = schema.Create(ctx, "orders", func(table *schema.Blueprint) {
		table.ID()
		table.String("number")
		table.String("status")
		table.Text("notes").Nullable()
		table.Timestamps()
	})
	if err != nil {
		return err
	}
	err = schema.Create(ctx, "invoices", func(table *schema.Blueprint) {
		table.ID()
		table.String("number")
		table.BigInteger("amount")
		table.Timestamps()
	})
	if err != nil {
		return err
	}

	return schema.Create(ctx, "notes", func(table *schema.Blueprint) {
		table.ID()
		table.Text("body")
		table.Timestamps()
	})
}

// testConfig is the package's configuration in the test application.
func testConfig(cfg *activitylog.Config) {
	cfg.Causer = activitylog.AuthUser[User]
	cfg.Models = []activitylog.Tracking{
		activitylog.Track[User]().Events(activitylog.EventCreated),
		activitylog.Track[Order](),
		activitylog.Track[Invoice]().In("billing").Except("updated_at").OnlyDirty().SkipEmpty().
			Describe(func(event string, invoice Invoice) string {
				return "Invoice " + invoice.Number + " " + event
			}),
	}
}

func newApp(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
	t.Helper()

	return newAppWith(t, testConfig, with...)
}

// newAppWith builds the test application with the package configured by
// configure.
func newAppWith(t testing.TB, configure func(cfg *activitylog.Config), with ...laraveltest.Option) *laraveltest.Client {
	t.Helper()

	with = append([]laraveltest.Option{
		laraveltest.Env(map[string]string{"DATABASE_URL": "sqlite::memory:"}),
		laraveltest.RefreshDatabase,
	}, with...)

	return laraveltest.New(t, laravel.Options{
		Drivers:  []db.Driver{sqlite.Driver},
		Packages: []laravel.Package{activitylog.New(configure)},
		Migrations: []db.Migration{
			{Name: "0001_01_01_000000_create_test_tables", Run: createTables},
		},
	}, with...)
}

func createUser(t testing.TB, ctx context.Context, name string) User {
	t.Helper()

	user := User{Name: name, Password: "secret-hash"}
	must(t, model.Create(activitylog.WithoutLogging(ctx), &user))

	return user
}

func activities(t testing.TB, ctx context.Context, scopes ...func(q *model.Builder[activitylog.Activity]) *model.Builder[activitylog.Activity]) []activitylog.Activity {
	t.Helper()

	q := model.Query[activitylog.Activity]().OrderBy("id")
	for _, scope := range scopes {
		q = q.Scope(scope)
	}
	found, err := q.Get(ctx)
	must(t, err)

	return found
}

func must(t testing.TB, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

func equal[T comparable](t testing.TB, what string, got, want T) {
	t.Helper()

	if got != want {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}

	return *s
}
