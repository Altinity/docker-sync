package sync

import (
	"testing"

	"github.com/Altinity/docker-sync/config"
	"github.com/Altinity/docker-sync/structs"
	"github.com/stretchr/testify/assert"
)

func TestTagIsMutable(t *testing.T) {
	tests := []struct {
		name        string
		mutableTags []string
		tag         string
		expected    bool
	}{
		{"empty", nil, "latest", false},
		{"exact match", []string{"latest"}, "latest", true},
		{"no match", []string{"latest"}, "1.0.0", false},
		{"glob match", []string{"25.*"}, "25.3.3", true},
		{"glob no match", []string{"25.*"}, "24.1.2", false},
		{"catch all", []string{"*"}, "anything", true},
		{"mixed", []string{"latest", "v*"}, "v1.2.3", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			image := &structs.Image{MutableTags: tt.mutableTags}
			assert.Equal(t, tt.expected, tagIsMutable(image, tt.tag))
		})
	}
}

func TestDigestCheckEnabled(t *testing.T) {
	origValue := config.SyncDigestCheck.Value
	origDefault := config.SyncDigestCheck.Default

	defer func() {
		config.SyncDigestCheck.Value = origValue
		config.SyncDigestCheck.Default = origDefault
	}()

	trueVal := true
	falseVal := false

	t.Run("per-image override disables global default", func(t *testing.T) {
		config.SyncDigestCheck.Value = true
		assert.False(t, digestCheckEnabled(&structs.Image{DigestCheck: &falseVal}))
	})

	t.Run("per-image override enables", func(t *testing.T) {
		config.SyncDigestCheck.Value = false
		assert.True(t, digestCheckEnabled(&structs.Image{DigestCheck: &trueVal}))
	})

	t.Run("inherits global when unset", func(t *testing.T) {
		config.SyncDigestCheck.Value = true
		assert.True(t, digestCheckEnabled(&structs.Image{}))

		config.SyncDigestCheck.Value = false
		assert.False(t, digestCheckEnabled(&structs.Image{}))
	})
}

func TestShouldPushTag(t *testing.T) {
	tests := []struct {
		name     string
		check    tagSyncCheck
		expected bool
	}{
		{"missing tag is pushed", tagSyncCheck{Exists: false}, true},
		{"missing mutable tag is pushed", tagSyncCheck{Exists: false, Mutable: true}, true},
		{
			"existing tag with matching digest is skipped even when mutable",
			tagSyncCheck{Exists: true, Mutable: true, DigestKnown: true, DigestMatch: true},
			false,
		},
		{
			"existing tag with differing digest is re-pushed",
			tagSyncCheck{Exists: true, DigestKnown: true, DigestMatch: false},
			true,
		},
		{
			"existing immutable tag with unknown digest falls back to skip",
			tagSyncCheck{Exists: true},
			false,
		},
		{
			"existing mutable tag with unknown digest falls back to legacy re-push",
			tagSyncCheck{Exists: true, Mutable: true},
			true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, shouldPushTag(tt.check))
		})
	}
}
