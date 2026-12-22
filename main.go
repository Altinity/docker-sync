package dockersync

import (
	"context"
	"errors"
	"time"

	"github.com/Altinity/docker-sync/config"
	"github.com/Altinity/docker-sync/internal/sync"
	"github.com/Altinity/docker-sync/internal/telemetry"
	"github.com/Altinity/docker-sync/structs"
	"github.com/rs/zerolog/log"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.uber.org/multierr"
)

func Run(ctx context.Context) error {
	if config.TelemetryEnabled.Bool() {
		go func() {
			if err := telemetry.Start(ctx); err != nil {
				log.Error().
					Err(err).
					Msg("Failed to start telemetry")
			}
		}()
	}

	images := config.SyncImages.Images()

	for {
		if stop, err := runOnce(ctx, images); stop {
			return err
		}

		dur := config.SyncInterval.Duration()
		log.Info().Dur("interval", dur).Msg("Waiting for next sync")
		time.Sleep(dur)
	}
}

// RunOnce syncs all images once and returns every image and tag error.
func RunOnce(ctx context.Context, images []*structs.Image) error {
	_, err := runOnce(ctx, images)

	return err
}

// runOnce syncs all images once. stop reports whether sync.maxErrors was
// reached. Tag errors are returned but do not count towards that limit, so a
// few broken tags cannot terminate the long-running service.
func runOnce(ctx context.Context, images []*structs.Image) (stop bool, merr error) {
	imageErrors := 0

	for k := range images {
		telemetry.MonitoredImages.Record(ctx, int64(len(images)))

		select {
		case <-ctx.Done():
			return false, nil
		default:
			image := images[k]

			// Initialize telemetry for the image
			telemetry.ImageSyncErrors.Add(ctx, 0,
				metric.WithAttributes(
					attribute.KeyValue{
						Key:   "image",
						Value: attribute.StringValue(image.Source),
					},
				),
			)

			if err := sync.SyncImage(ctx, image); err != nil {
				merr = multierr.Append(merr, err)

				// Already logged and counted per tag
				var tagErr *sync.TagSyncError
				if errors.As(err, &tagErr) {
					continue
				}

				imageErrors++

				log.Error().
					Err(err).
					Str("source", image.Source).
					Msg("Failed to sync image")

				telemetry.ImageSyncErrors.Add(ctx, 1,
					metric.WithAttributes(
						attribute.KeyValue{
							Key:   "image",
							Value: attribute.StringValue(image.Source),
						},
						attribute.KeyValue{
							Key:   "error",
							Value: attribute.StringValue(err.Error()),
						},
					),
				)

				if config.SyncMaxErrors.Int() > 0 && imageErrors >= config.SyncMaxErrors.Int() {
					return true, merr
				}
			}
		}
	}

	return false, merr
}
