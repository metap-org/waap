package sweep_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/stretchr/testify/assert"

	"github.com/metap-org/waap/m-management/sweep"
)

// locks records which keys were locked and runs fn.
type locks struct{ keys []string }

var _ sweep.Locker = (*locks)(nil)

func (l *locks) WithKeyLock(
	ctx context.Context,
	_ uuid.UUID,
	key string,
	fn func(context.Context) error,
) error {
	l.keys = append(l.keys, key)
	return fn(ctx)
}

func TestAPassRunsEveryTaskUnderOneLockEvenWhenOneFails(t *testing.T) {
	var l locks
	var ran []string
	task := func(name string, err error) sweep.Task {
		return sweep.Task{
			Name: name,
			Run: func(_ context.Context, rc *permission.RequestContext) error {
				assert.Contains(t, rc.Roles, permission.RoleAdmin, "a task runs as the operator")
				ran = append(ran, name)
				return err
			},
		}
	}
	sweep.Pass(t.Context(), &l, task("a", nil), task("b", errors.New("down")), task("c", nil))
	assert.Equal(t, []string{"a", "b", "c"}, ran)
	assert.Len(t, l.keys, 1)
}
