package dockersync

import (
	"context"
	"testing"

	"github.com/Altinity/docker-sync/structs"
	"github.com/stretchr/testify/require"
)

// A single failed image is below sync.maxErrors: RunOnce must still report it,
// but the service loop must keep running.
func TestRunOnceReturnsErrorsBelowMaxErrors(t *testing.T) {
	images := []*structs.Image{{
		Source:  "127.0.0.1:1/source",
		Targets: []string{"127.0.0.1:1/target"},
		Tags:    []string{"latest"},
	}}

	require.Error(t, RunOnce(context.Background(), images))

	stop, err := runOnce(context.Background(), images)
	require.Error(t, err)
	require.False(t, stop)
}
