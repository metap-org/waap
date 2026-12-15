// Layer: APP · runner. The passes the system makes on its own, on a timer: correlate events into
// incidents, evaluate alert policies, start scans whose schedule is due.

// Package sweep runs the management service's periodic tasks. Each pass runs every task once, as the
// system, under one database lock, so with several replicas only one runs a pass at a time and the
// others find its work done (each task is idempotent over a window: an incident already open, a zone
// already alerted, a scan already started are skipped).
package sweep

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/metap/pkg/permission"

	"github.com/metap-org/waap/model"
)

// lockKey names the lock a pass holds.
const lockKey = "waap.sweep"

// Task is one periodic job. It runs with the system's own caller and the pass's context.
type Task struct {
	Name string
	Run  func(ctx context.Context, rc *permission.RequestContext) error
}

// Locker runs fn while holding a lock named key, across replicas (metap's *tenancy.Router).
type Locker interface {
	WithKeyLock(
		ctx context.Context,
		tenantID uuid.UUID,
		key string,
		fn func(ctx context.Context) error,
	) error
}

// System is the caller a periodic task acts as: the operator, so it reads and writes every
// account's records. It carries no member id, so the audit trail shows the change as the system's.
func System() *permission.RequestContext {
	return &permission.RequestContext{
		TenantID: model.SingleTenantID,
		Roles:    []string{permission.RoleAdmin},
		HasRoles: true,
	}
}

// Run makes a pass at once and then every interval until ctx ends.
func Run(ctx context.Context, every time.Duration, locks Locker, tasks ...Task) {
	slog.Info("periodic tasks running", "interval_secs", int(every.Seconds()), "tasks", len(tasks))
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		Pass(ctx, locks, tasks...)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Pass runs every task once under the lock. A failing task is logged and does not stop the others.
// The tasks work in their own transactions (ctx, not the lock's): the lock only keeps two replicas
// from making a pass at the same time.
func Pass(ctx context.Context, locks Locker, tasks ...Task) {
	tenant := uuid.MustParse(model.SingleTenantID)
	err := locks.WithKeyLock(ctx, tenant, lockKey, func(context.Context) error {
		for _, task := range tasks {
			if err := task.Run(ctx, System()); err != nil && ctx.Err() == nil {
				slog.Error("periodic task failed", "task", task.Name, standard.LogError, err)
			}
		}
		return nil
	})
	if err != nil && ctx.Err() == nil {
		slog.Error("periodic tasks: taking the lock failed", standard.LogError, err)
	}
}
