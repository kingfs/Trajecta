package store

import (
	"context"

	"github.com/kingfs/Trajecta/pkg/observe"
)

// SaveObservationAndDerived writes the observation and the two derived indexes
// the detail and list pages read (resources and the project declaration) in one
// transaction. Before this method the parser wrote them as three independent
// transactions: a crash or a detector bug left a trace that looked parsed but
// had no resources and no project, with nothing to retry.
//
// findings are deliberately not part of this transaction. A detector bug must
// not roll back an observation that is already usable; the parser writes
// findings separately and records the failure (see the parse worker).
//
// sessionID is the grouping key the project row records; it may be empty when
// the cassette carried no session signal.
func (s *Store) SaveObservationAndDerived(ctx context.Context, obs observe.TraceObservation, accesses []ResourceAccess, sessionID string, project *ProjectRecord) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.notifyChange(ChangeTraffic)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if err := s.saveObservationTx(tx, obs); err != nil {
		return err
	}
	if err := s.saveTraceResourcesTx(tx, obs.TraceID, accesses); err != nil {
		return err
	}
	marked, err := s.saveTraceProjectTx(tx, obs.TraceID, sessionID, project)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.afterDerivedPendingCommitted(marked)
	return nil
}
