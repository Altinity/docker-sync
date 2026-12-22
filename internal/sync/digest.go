package sync

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Altinity/docker-sync/config"
	"github.com/Altinity/docker-sync/structs"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"go.podman.io/image/v5/docker"
	"go.podman.io/image/v5/types"
)

// srcDigestMetadataKey is the S3/R2 object metadata key that remembers which
// source manifest digest a tag manifest object was synced from, so bucket
// targets can be compared by digest as well.
const srcDigestMetadataKey = "x-src-digest"

// tagIsMutable reports whether the tag is covered by the image mutableTags:
// exact name match, glob pattern match or the catch-all "*".
func tagIsMutable(image *structs.Image, tag string) bool {
	return slices.ContainsFunc(image.MutableTags, func(t string) bool {
		if t == "*" {
			return true
		}

		match, _ := filepath.Match(t, tag)

		return match
	})
}

// digestCheckEnabled reports whether manifest digests must be compared before
// skipping a tag that already exists in a target by name. The per-image
// digestCheck option overrides the global sync.digestCheck setting.
func digestCheckEnabled(image *structs.Image) bool {
	if image.DigestCheck != nil {
		return *image.DigestCheck
	}

	return config.SyncDigestCheck.Bool()
}

// tagSyncCheck is the outcome of the existence/digest evaluation of a single
// tag on a single destination.
type tagSyncCheck struct {
	// Exists reports whether a tag with this name is present in the destination.
	Exists bool
	// Mutable reports whether the tag is covered by the image mutableTags.
	Mutable bool
	// DigestKnown is false when digests were not compared: the digest check is
	// disabled, or fetching a digest of a mutable tag failed. The name-only
	// behaviour applies then.
	DigestKnown bool
	// DigestMatch is only meaningful when DigestKnown is true.
	DigestMatch bool
}

// shouldPushTag decides whether a tag must be (re)pushed to a destination.
func shouldPushTag(c tagSyncCheck) bool {
	if !c.Exists {
		return true
	}

	if c.DigestKnown {
		return !c.DigestMatch
	}

	// Legacy behaviour: mutable tags are always re-pushed, tags that exist by
	// name are skipped without further checks.
	return c.Mutable
}

// getSourceTagDigest returns the digest the source registry currently serves
// for the tag.
func getSourceTagDigest(ctx context.Context, image *structs.Image, tag string, srcCtx *types.SystemContext) (string, error) {
	srcRef, err := docker.ParseReference(fmt.Sprintf("//%s:%s", image.Source, tag))
	if err != nil {
		return "", err
	}

	digest, err := docker.GetDigest(ctx, srcCtx, srcRef)
	if err != nil {
		return "", err
	}

	return digest.String(), nil
}

// getDestinationTagDigest returns the digest currently stored in the target for
// the tag. For OCI registries this is the digest served for the tag; for S3/R2
// bucket targets it is the source digest recorded in the tag manifest object
// metadata at push time. An empty string means the object predates digest
// tracking, which callers treat as a mismatch so the tag is re-pushed once.
func getDestinationTagDigest(ctx context.Context, image *structs.Image, dst string, tag string) (string, error) {
	switch getRepositoryType(dst) {
	case S3CompatibleRepository:
		fields := strings.Split(dst, ":")

		var s3Session *s3.Client
		var bucket *string
		var err error

		switch fields[0] {
		case "r2":
			s3Session, bucket, err = getR2Session(dst)
		case "s3":
			s3Session, bucket, err = getS3Session(dst)
		default:
			return "", fmt.Errorf("unsupported bucket destination: %s", dst)
		}

		if err != nil {
			return "", err
		}

		head, err := s3Session.HeadObject(ctx, &s3.HeadObjectInput{
			Bucket: bucket,
			Key:    aws.String(filepath.Join("v2", fields[3], "manifests", tag)),
		})
		if err != nil {
			return "", err
		}

		if head.Metadata != nil {
			return head.Metadata[srcDigestMetadataKey], nil
		}

		return "", nil
	case OCIRepository:
		dstRef, err := docker.ParseReference(fmt.Sprintf("//%s:%s", dst, tag))
		if err != nil {
			return "", err
		}

		dstAuth, _ := getSkopeoAuth(ctx, image.GetRegistry(dst), image.GetRepository(dst))
		dstCtx := &types.SystemContext{DockerAuthConfig: dstAuth}

		digest, err := docker.GetDigest(ctx, dstCtx, dstRef)
		if err != nil {
			return "", err
		}

		return digest.String(), nil
	default:
		return "", fmt.Errorf("unsupported repository type")
	}
}
