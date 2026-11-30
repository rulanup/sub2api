//go:build unit

package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func timeNowPlusHour() time.Time { return time.Now().Add(time.Hour) }

// A sticky binding can outlive the account's usability: the operator disables
// it, or it hits a quota or rate limit. Selecting must not hand a tenant's turn
// to an account that must not serve it, so the adapter re-checks schedulability
// and drops the binding before retrying.
func TestCursorStickyAccountGuard(t *testing.T) {
	future := timeNowPlusHour()

	disabled := &Account{ID: 1, Platform: PlatformAnthropic, Status: StatusDisabled, Schedulable: true}
	require.False(t, disabled.IsSchedulable(), "a disabled account must not serve traffic")
	require.True(t, shouldClearStickySession(disabled, "claude-haiku-5-5"))

	// Model-level rate limiting also marks the binding stale even while the
	// account itself is still schedulable.
	modelLimited := &Account{
		ID: 2, Platform: PlatformAnthropic, Status: StatusActive, Schedulable: true,
		Extra: map[string]any{
			"model_rate_limits": map[string]any{
				"claude-haiku-5-5": map[string]any{
					"rate_limit_reset_at": future.Format(time.RFC3339),
				},
			},
		},
	}
	require.True(t, shouldClearStickySession(modelLimited, "claude-haiku-5-5"))

	rateLimited := &Account{
		ID: 3, Platform: PlatformAnthropic, Status: StatusActive, Schedulable: true,
		RateLimitResetAt: &future,
	}
	require.False(t, rateLimited.IsSchedulable())
	require.True(t, shouldClearStickySession(rateLimited, "claude-haiku-5-5"))

	healthy := &Account{ID: 4, Platform: PlatformAnthropic, Status: StatusActive, Schedulable: true}
	require.True(t, healthy.IsSchedulable())
	require.False(t, shouldClearStickySession(healthy, "claude-haiku-5-5"))
}
