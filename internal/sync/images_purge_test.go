package sync

import (
	"bytes"
	"context"
	"testing"

	"github.com/Altinity/docker-sync/config"
	"github.com/Altinity/docker-sync/structs"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
)

func TestPurgeIgnoresOtherTargetTags(t *testing.T) {
	var buf bytes.Buffer
	logger := log.Logger
	log.Logger = log.Output(&buf)
	maxErrors := config.SyncMaxErrors.Value
	concurrency := config.SyncS3MaxPurgeConcurrency.Value
	config.SyncMaxErrors.Value = 0
	config.SyncS3MaxPurgeConcurrency.Value = 1
	t.Cleanup(func() {
		log.Logger = logger
		config.SyncMaxErrors.Value = maxErrors
		config.SyncS3MaxPurgeConcurrency.Value = concurrency
	})

	image := &structs.Image{
		Source:      "docker.io/acme/app",
		Targets:     []string{"localhost:5000/acme/app", "ghcr.io/acme/app"},
		MutableTags: []string{"latest"},
		Purge:       true,
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // Prevent registry requests if a tag is selected by mistake.
	purge(ctx, image, []string{"current"}, []string{"localhost:5000/acme/app:current", "ghcr.io/acme/app:latest"})
	assert.NotContains(t, buf.String(), "Purging tags")
}
