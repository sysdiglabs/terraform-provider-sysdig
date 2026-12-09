//go:build unit

package sysdig

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	v2 "github.com/draios/terraform-provider-sysdig/sysdig/internal/client/v2"
)

var errStaleTeams = fmt.Errorf("group mapping rejected: %s", staleTeamsMessage)

type fakeGroupMappingClient struct {
	v2.GroupMappingInterface
	calls  int
	create func(ctx context.Context, call int) (*v2.GroupMapping, error)
	update func(ctx context.Context, call int) (*v2.GroupMapping, error)
}

func (f *fakeGroupMappingClient) UpdateGroupMapping(ctx context.Context, _ *v2.GroupMapping, _ int) (*v2.GroupMapping, error) {
	f.calls++
	return f.update(ctx, f.calls)
}

func (f *fakeGroupMappingClient) CreateGroupMapping(ctx context.Context, _ *v2.GroupMapping) (*v2.GroupMapping, error) {
	f.calls++
	return f.create(ctx, f.calls)
}

func groupMappingWithTeams(ids ...int) *v2.GroupMapping {
	return &v2.GroupMapping{TeamMap: &v2.TeamMap{TeamIDs: ids}}
}

func TestCreateGroupMappingRetryingStaleTeams(t *testing.T) {
	t.Parallel()

	t.Run("retries stale teams until it succeeds", func(t *testing.T) {
		t.Parallel()
		want := &v2.GroupMapping{ID: 7}
		client := &fakeGroupMappingClient{create: func(_ context.Context, call int) (*v2.GroupMapping, error) {
			if call < 3 {
				return nil, errStaleTeams
			}
			return want, nil
		}}

		got, err := createGroupMappingRetryingStaleTeams(context.Background(), client, groupMappingWithTeams(1), time.Minute, time.Millisecond)
		if err != nil || got != want {
			t.Fatalf("got (%v, %v), want (%v, nil)", got, err, want)
		}
		if client.calls != 3 {
			t.Fatalf("calls = %d, want 3", client.calls)
		}
	})

	t.Run("does not retry unrelated errors", func(t *testing.T) {
		t.Parallel()
		unrelated := errors.New("boom")
		client := &fakeGroupMappingClient{create: func(context.Context, int) (*v2.GroupMapping, error) { return nil, unrelated }}

		_, err := createGroupMappingRetryingStaleTeams(context.Background(), client, groupMappingWithTeams(1), time.Minute, time.Millisecond)
		if !errors.Is(err, unrelated) || client.calls != 1 {
			t.Fatalf("err = %v, calls = %d; want the unrelated error after 1 call", err, client.calls)
		}
	})

	for name, gm := range map[string]*v2.GroupMapping{
		"nil team map":   {},
		"no team ids":    {TeamMap: &v2.TeamMap{AllTeams: true}},
		"empty team ids": groupMappingWithTeams(),
	} {
		t.Run("does not retry stale teams error with "+name, func(t *testing.T) {
			t.Parallel()
			client := &fakeGroupMappingClient{create: func(context.Context, int) (*v2.GroupMapping, error) { return nil, errStaleTeams }}

			_, err := createGroupMappingRetryingStaleTeams(context.Background(), client, gm, time.Minute, time.Millisecond)
			if !errors.Is(err, errStaleTeams) || client.calls != 1 {
				t.Fatalf("err = %v, calls = %d; want the stale error after 1 call", err, client.calls)
			}
		})
	}

	t.Run("keeps the backend error when the budget expires during a wait", func(t *testing.T) {
		t.Parallel()
		client := &fakeGroupMappingClient{create: func(context.Context, int) (*v2.GroupMapping, error) { return nil, errStaleTeams }}

		_, err := createGroupMappingRetryingStaleTeams(context.Background(), client, groupMappingWithTeams(1), 30*time.Millisecond, time.Hour)
		if !errors.Is(err, errStaleTeams) || client.calls != 1 {
			t.Fatalf("err = %v, calls = %d; want the stale error after 1 call", err, client.calls)
		}
	})

	t.Run("keeps the backend error when the budget expires during a request", func(t *testing.T) {
		t.Parallel()
		client := &fakeGroupMappingClient{create: func(ctx context.Context, call int) (*v2.GroupMapping, error) {
			if call == 1 {
				return nil, errStaleTeams
			}
			<-ctx.Done() // the in-flight retry is cancelled by the retry budget
			return nil, ctx.Err()
		}}

		_, err := createGroupMappingRetryingStaleTeams(context.Background(), client, groupMappingWithTeams(1), 50*time.Millisecond, time.Millisecond)
		if !errors.Is(err, errStaleTeams) || client.calls != 2 {
			t.Fatalf("err = %v, calls = %d; want the stale error after 2 calls", err, client.calls)
		}
	})

	t.Run("keeps the backend error when the caller cancels during a wait", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		client := &fakeGroupMappingClient{create: func(context.Context, int) (*v2.GroupMapping, error) {
			cancel()
			return nil, errStaleTeams
		}}

		_, err := createGroupMappingRetryingStaleTeams(ctx, client, groupMappingWithTeams(1), time.Minute, time.Hour)
		if !errors.Is(err, errStaleTeams) || client.calls != 1 {
			t.Fatalf("err = %v, calls = %d; want the stale error after 1 call", err, client.calls)
		}
	})

	t.Run("returns the context error when the first request is cancelled", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		client := &fakeGroupMappingClient{create: func(ctx context.Context, _ int) (*v2.GroupMapping, error) { return nil, ctx.Err() }}

		_, err := createGroupMappingRetryingStaleTeams(ctx, client, groupMappingWithTeams(1), time.Minute, time.Millisecond)
		if !errors.Is(err, context.Canceled) || client.calls != 1 {
			t.Fatalf("err = %v, calls = %d; want context.Canceled after 1 call", err, client.calls)
		}
	})
}

func TestUpdateGroupMappingRetryingStaleTeams(t *testing.T) {
	t.Parallel()

	t.Run("retries stale teams until it succeeds", func(t *testing.T) {
		t.Parallel()
		want := &v2.GroupMapping{ID: 7}
		client := &fakeGroupMappingClient{update: func(_ context.Context, call int) (*v2.GroupMapping, error) {
			if call < 3 {
				return nil, errStaleTeams
			}
			return want, nil
		}}

		got, err := updateGroupMappingRetryingStaleTeams(context.Background(), client, groupMappingWithTeams(1), 7, time.Minute, time.Millisecond)
		if err != nil || got != want || client.calls != 3 {
			t.Fatalf("got (%v, %v) after %d calls, want (%v, nil) after 3", got, err, client.calls, want)
		}
	})

	t.Run("does not retry unrelated errors", func(t *testing.T) {
		t.Parallel()
		unrelated := errors.New("boom")
		client := &fakeGroupMappingClient{update: func(context.Context, int) (*v2.GroupMapping, error) { return nil, unrelated }}

		_, err := updateGroupMappingRetryingStaleTeams(context.Background(), client, groupMappingWithTeams(1), 7, time.Minute, time.Millisecond)
		if !errors.Is(err, unrelated) || client.calls != 1 {
			t.Fatalf("err = %v, calls = %d; want the unrelated error after 1 call", err, client.calls)
		}
	})
}
