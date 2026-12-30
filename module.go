// Package newsletter is an Arandu module: lists of people who asked for an
// application's news, and the campaigns the team writes to them in the
// application's own e-mail template.
//
// Every contact carries the record of how it came to the list. A person who
// signs up on a form types back a code before anything is sent; a contact the
// team adds names its origin; and somebody who left stays left until they ask
// again. There is no origin for a bought or collected list.
//
// The package has no screens and no routes: the application calls the Service
// from its own handlers. The files are laid out by role:
//
//	module.go     -> the contract with the framework
//	config.go     -> what the application passes in
//	contracts.go  -> the template, the mail and the delivery service
//	model.go      -> the entities and their own rules
//	policy.go     -> who may do what
//	service.go    -> the team's use cases on lists and contacts
//	campaigns.go  -> the team's use cases on campaigns
//	signup.go     -> a visitor's sign-up and its code
//	run.go        -> the scheduled work: levelling the lists and sending
//	migrations.go -> the schema
//	meeng/        -> the delivery service Meeng.dev
package newsletter

import (
	"errors"

	"github.com/arandu-io/framework/data"
	"github.com/arandu-io/framework/foundation"
	fhttp "github.com/arandu-io/framework/http"
)

// Module is what the application registers.
type Module struct{ service *Service }

var (
	_ foundation.Module     = (*Module)(nil)
	_ foundation.Migratable = (*Module)(nil)
)

// New builds the module over the application's database handle, and refuses a
// configuration that cannot work.
func New(cfg Config, db *data.DB) (*Module, error) {
	cfg, err := cfg.withDefaults()
	if err != nil {
		return nil, err
	}
	if db == nil {
		return nil, errors.New("newsletter: a database handle is required")
	}
	return &Module{service: &Service{db: db, cfg: cfg, policy: Policy{Tenant: cfg.Tenant, Allow: cfg.Allow}}}, nil
}

// Name is the module's name.
func (*Module) Name() string { return "newsletter" }

// Routes registers nothing: the application calls the Service from its own
// handlers.
func (*Module) Routes(*fhttp.Router) {}

// Service is the use cases.
func (m *Module) Service() *Service { return m.service }
