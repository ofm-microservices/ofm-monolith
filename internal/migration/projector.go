package migration

import (
	"fmt"

	"github.com/jmoiron/sqlx"
	"github.com/ofm-microservices/ofm-common/pkg/migration/events"
)

// Projector owns the database-side application of one canonical migration
// event. It is deliberately separate from Kafka transport so the projection
// behavior can be reused and tested without a broker.
type Projector interface {
	Project(*sqlx.Tx, events.Envelope) error
}

type postgresProjector struct{}

// NewProjector constructs the PostgreSQL projection repository used by the
// inbound migration consumer.
func NewProjector() Projector {
	return postgresProjector{}
}

func (postgresProjector) Project(tx *sqlx.Tx, event events.Envelope) error {
	if tx == nil {
		return fmt.Errorf("projection transaction is nil")
	}
	return project(tx, event)
}
