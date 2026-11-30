//go:build unit

package service

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSessionGateSerializesOneConversation(t *testing.T) {
	gate := &sessionGate{entries: make(map[string]*gateEntry)}
	release, err := gate.acquire(context.Background(), "conv")
	require.NoError(t, err)

	var wg sync.WaitGroup
	acquired := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		secondRelease, secondErr := gate.acquire(context.Background(), "conv")
		require.NoError(t, secondErr)
		close(acquired)
		secondRelease()
	}()

	select {
	case <-acquired:
		t.Fatal("a second turn acquired the same conversation while the first held it")
	case <-time.After(50 * time.Millisecond):
	}

	release()
	select {
	case <-acquired:
	case <-time.After(2 * time.Second):
		t.Fatal("the waiting turn never acquired the conversation")
	}
	wg.Wait()
	require.Zero(t, gate.active(), "idle conversations must leave no entry behind")
}

func TestSessionGateAllowsDifferentConversations(t *testing.T) {
	gate := &sessionGate{entries: make(map[string]*gateEntry)}
	releaseA, err := gate.acquire(context.Background(), "conv-a")
	require.NoError(t, err)
	defer releaseA()

	done := make(chan struct{})
	go func() {
		releaseB, errB := gate.acquire(context.Background(), "conv-b")
		if errB == nil {
			releaseB()
		}
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("different conversations must not block each other")
	}
}

func TestSessionGateTimesOutAndCleansUp(t *testing.T) {
	previous := cursorSessionWait
	cursorSessionWait = 20 * time.Millisecond
	defer func() { cursorSessionWait = previous }()

	gate := &sessionGate{entries: make(map[string]*gateEntry)}
	release, err := gate.acquire(context.Background(), "conv")
	require.NoError(t, err)

	_, err = gate.acquire(context.Background(), "conv")
	require.ErrorIs(t, err, context.DeadlineExceeded)

	release()
	require.Zero(t, gate.active())
}

func TestSessionGateEmptyKeyNeverBlocks(t *testing.T) {
	gate := &sessionGate{entries: make(map[string]*gateEntry)}
	first, err := gate.acquire(context.Background(), "")
	require.NoError(t, err)
	defer first()

	second, err := gate.acquire(context.Background(), "")
	require.NoError(t, err)
	second()
	require.Zero(t, gate.active())
}
