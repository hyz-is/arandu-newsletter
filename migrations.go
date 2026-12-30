package newsletter

import (
	"context"

	"github.com/arandu-io/framework/foundation"
	"github.com/arandu-io/hesape/database/migrations"
	"github.com/arandu-io/hesape/database/schema"
)

// Migrations declares the schema this module owns.
func (m *Module) Migrations() []foundation.Migration {
	return []foundation.Migration{createNewsletter{}}
}

var _ migrations.ReversibleMigration = createNewsletter{}

// createNewsletter is the three tables this module owns and the indexes its
// statements read by.
type createNewsletter struct{ migrations.BaseMigration }

// GetName is the migration's identity, and it carries the order. It is fixed
// once the package is published.
func (createNewsletter) GetName() string { return "20261230_0001_create_newsletter" }

// Up creates the tables.
func (createNewsletter) Up(ctx context.Context, conn migrations.Connection) error {
	if err := conn.Schema().Create(ctx, listsTable, func(table *schema.Blueprint) {
		table.String("id", maxIdentifierLen).Primary()
		table.String("tenant_id")
		table.String("name", maxListNameLen)
		table.String("description", maxDescriptionLen).Default("")
		table.String("remote_id", maxIdentifierLen).Default("")
		table.Timestamp("synced_at").Nullable()
		table.Timestamp("created_at")
		table.Timestamp("updated_at")

		table.Unique([]string{"tenant_id", "name"}, "newsletter_lists_tenant_name_unique")
	}); err != nil {
		return err
	}

	if err := conn.Schema().Create(ctx, subscribersTable, func(table *schema.Blueprint) {
		table.String("id", maxIdentifierLen).Primary()
		table.String("tenant_id")
		table.String("list_id", maxIdentifierLen)
		table.String("email", maxEmailLen)
		table.String("name", maxNameLen).Default("")
		table.String("status", 16)
		table.String("origin", 16)
		table.String("origin_note", maxNoteLen).Default("")
		table.Text("consent_text")
		table.Timestamp("confirmed_at").Nullable()
		table.Timestamp("left_at").Nullable()
		table.String("left_reason", 16).Default("")
		table.String("code_hash", 64).Default("")
		table.Timestamp("code_sent_at").Nullable()
		table.Timestamp("code_expires_at").Nullable()
		table.Integer("code_attempts").Default(0)
		table.Timestamp("created_at")
		table.Timestamp("updated_at")

		// One row for each address on a list: a second sign-up finds the first.
		table.Unique([]string{"tenant_id", "list_id", "email"}, "newsletter_subscribers_email_unique")
		table.Index([]string{"tenant_id", "email"}, "newsletter_subscribers_email_idx")
		table.Index([]string{"tenant_id", "list_id", "status", "created_at"}, "newsletter_subscribers_status_idx")
	}); err != nil {
		return err
	}

	return conn.Schema().Create(ctx, campaignsTable, func(table *schema.Blueprint) {
		table.String("id", maxIdentifierLen).Primary()
		table.String("tenant_id")
		table.String("list_id", maxIdentifierLen)
		table.String("subject", maxSubjectLen)
		table.String("preheader", maxPreheaderLen).Default("")
		table.String("heading", maxHeadingLen)
		table.Text("body")
		table.String("image_url", maxURLLen).Default("")
		table.String("image_alt", maxAltLen).Default("")
		table.String("button_label", maxLabelLen).Default("")
		table.String("button_url", maxURLLen).Default("")
		table.String("status", 16)
		table.String("remote_id", maxIdentifierLen).Default("")
		table.Timestamp("scheduled_at").Nullable()
		table.Timestamp("sent_at").Nullable()
		table.Timestamp("numbers_at").Nullable()
		for _, number := range []string{"total", "delivered", "opened", "clicked", "bounced", "complained", "unsubscribed"} {
			table.Integer(number).Default(0)
		}
		table.String("last_error", maxErrorLen).Default("")
		table.String("created_by", maxIdentifierLen)
		table.Timestamp("created_at")
		table.Timestamp("updated_at")

		table.Index([]string{"tenant_id", "created_at"}, "newsletter_campaigns_created_idx")
		table.Index([]string{"tenant_id", "status"}, "newsletter_campaigns_status_idx")
	})
}

// Down drops the tables, which takes their indexes with them.
func (createNewsletter) Down(ctx context.Context, conn migrations.Connection) error {
	for _, table := range []string{campaignsTable, subscribersTable, listsTable} {
		if err := conn.Schema().DropIfExists(ctx, table); err != nil {
			return err
		}
	}
	return nil
}
