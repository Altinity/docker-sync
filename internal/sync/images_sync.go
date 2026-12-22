package sync

import (
	"context"
	"fmt"
	"slices"

	"github.com/Altinity/docker-sync/internal/telemetry"
	"github.com/Altinity/docker-sync/structs"
	"github.com/rs/zerolog/log"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.podman.io/image/v5/types"
	"go.uber.org/multierr"
)

// Telemetry attribute keys.
const (
	attrImage = "image"
	attrTag   = "tag"
	attrError = "error"
)

// tagFailed logs and counts a tag that could not be synced to dst and returns
// the error annotated with the tag and the target.
func tagFailed(ctx context.Context, image *structs.Image, tag string, dst string, err error) error {
	log.Error().
		Err(err).
		Str("image", image.Source).
		Str("tag", tag).
		Str("target", dst).
		Msg("Failed to sync tag")

	telemetry.TagSyncErrors.Add(ctx, 1,
		metric.WithAttributes(
			attribute.KeyValue{
				Key:   attrImage,
				Value: attribute.StringValue(image.Source),
			},
			attribute.KeyValue{
				Key:   attrTag,
				Value: attribute.StringValue(tag),
			},
			attribute.KeyValue{
				Key:   attrError,
				Value: attribute.StringValue(err.Error()),
			},
		),
	)

	return fmt.Errorf("%s:%s -> %s: %w", image.Source, tag, dst, err)
}

func syncTag(ctx context.Context, image *structs.Image, tag string, dstTags []string, srcCtx *types.SystemContext) error {
	// Initialize telemetry for the tag
	telemetry.TagSyncErrors.Add(ctx, 0,
		metric.WithAttributes(
			attribute.KeyValue{
				Key:   attrImage,
				Value: attribute.StringValue(image.Source),
			},
			attribute.KeyValue{
				Key:   attrTag,
				Value: attribute.StringValue(tag),
			},
		),
	)

	var merr error
	var actualDsts []string

	digestCheck := digestCheckEnabled(image)
	mutable := tagIsMutable(image, tag)

	var srcDigest string
	var srcDigestErr error
	srcDigestFetched := false

	// Determine the actual destinations for the tag
	for _, dst := range image.Targets {
		exists := slices.Contains(dstTags, fmt.Sprintf("%s:%s", dst, tag))

		check := tagSyncCheck{
			Exists:  exists,
			Mutable: mutable,
		}

		// Tags are mutable: a tag that exists by name in the target may still
		// point to a different manifest, so compare digests before skipping it.
		if digestCheck && exists {
			if !srcDigestFetched {
				srcDigest, srcDigestErr = getSourceTagDigest(ctx, image, tag, srcCtx)
				srcDigestFetched = true
			}

			err := srcDigestErr

			var dstDigest string
			if err == nil {
				dstDigest, err = getDestinationTagDigest(ctx, image, dst, tag)
			}

			switch {
			case err == nil:
				check.DigestKnown = true
				check.DigestMatch = dstDigest != "" && srcDigest == dstDigest

				if !check.DigestMatch {
					log.Debug().
						Str("image", image.Source).
						Str("tag", tag).
						Str("target", dst).
						Str("sourceDigest", srcDigest).
						Str("destinationDigest", dstDigest).
						Msg("Tag digest differs in target, re-syncing")
				}
			case mutable:
				log.Warn().
					Err(err).
					Str("image", image.Source).
					Str("tag", tag).
					Str("target", dst).
					Msg("Failed to compare tag digests, re-syncing mutable tag")
			default:
				// The target may be stale, so do not report it as up to date
				merr = multierr.Append(merr, tagFailed(ctx, image, tag, dst, fmt.Errorf("failed to compare tag digests: %w", err)))

				continue
			}
		}

		if shouldPushTag(check) {
			actualDsts = append(actualDsts, dst)
		} else {
			log.Debug().
				Str("image", image.Source).
				Str("tag", tag).
				Str("target", dst).
				Msg("Tag already exists in target, skipping")
		}
	}

	if len(actualDsts) == 0 {
		if merr == nil {
			log.Debug().
				Str("image", image.Source).
				Str("tag", tag).
				Msg("Tag already exists in all targets, skipping")
		}

		return merr
	}

	log.Info().
		Str("image", image.Source).
		Str("tag", tag).
		Strs("targets", image.Targets).
		Msg("Syncing tag")

	for _, dst := range actualDsts {
		if err := push(ctx, image, dst, tag); err != nil {
			merr = multierr.Append(merr, tagFailed(ctx, image, tag, dst, err))
		} else {
			telemetry.Pushes.Add(ctx, 1,
				metric.WithAttributes(
					attribute.KeyValue{
						Key:   attrImage,
						Value: attribute.StringValue(image.Source),
					},
					attribute.KeyValue{
						Key:   attrTag,
						Value: attribute.StringValue(tag),
					},
					attribute.KeyValue{
						Key:   "target",
						Value: attribute.StringValue(dst),
					},
				),
			)
		}
	}

	return merr
}
