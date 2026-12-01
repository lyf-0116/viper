package viper

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeReloadConfig(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
}

func TestMergeInConfigTracksDeletedGenerationKeys(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.yaml")

	writeReloadConfig(t, configPath, `
upstreams:
  removed:
    address: removed.example:8080
  kept:
    address: kept.example:8080
hello:
  world: [us, uk, fr, de]
`)

	v := New()
	v.SetConfigFile(configPath)
	v.SetDefault("upstreams.removed.address", "default.example:9999")
	v.SetDefault("hello.world", []string{"default-world"})

	require.NoError(t, v.ReadInConfig())
	assert.Equal(t, "removed.example:8080", v.GetString("upstreams.removed.address"))
	assert.Len(t, v.GetStringSlice("hello.world"), 4)

	writeReloadConfig(t, configPath, `
upstreams:
  kept:
    address: updated.example:8080
hello:
  pop: 45000
`)

	require.NoError(t, v.MergeInConfig())

	assert.Equal(t, "updated.example:8080", v.GetString("upstreams.kept.address"))
	assert.False(t, v.InConfig("upstreams.removed"))
	assert.False(t, v.InConfig("upstreams.removed.address"))
	assert.False(t, v.InConfig("hello.world"))
	assert.Empty(t, v.GetString("upstreams.removed.address"))
	assert.Empty(t, v.GetStringSlice("hello.world"))

	keys := v.AllKeys()
	assert.NotContains(t, keys, "upstreams.removed")
	assert.NotContains(t, keys, "upstreams.removed.address")
	assert.NotContains(t, keys, "hello.world")
	assert.Contains(t, keys, "upstreams.kept.address")
	assert.Contains(t, keys, "hello.pop")

	settings := v.AllSettings()
	upstreams, ok := settings["upstreams"].(map[string]any)
	require.True(t, ok)
	assert.NotContains(t, upstreams, "removed")

	hello, ok := settings["hello"].(map[string]any)
	require.True(t, ok)
	assert.NotContains(t, hello, "world")
	assert.Equal(t, 45000, hello["pop"])

	// A repeated reload of the same generation keeps the tombstones.
	require.NoError(t, v.MergeInConfig())
	assert.False(t, v.InConfig("upstreams.removed.address"))
	assert.Empty(t, v.GetString("upstreams.removed.address"))
	assert.Empty(t, v.GetStringSlice("hello.world"))

	// Reintroducing a key in a later generation clears its tombstone.
	writeReloadConfig(t, configPath, `
upstreams:
  removed:
    address: restored.example:8080
  kept:
    address: updated.example:8080
hello:
  pop: 45000
  world: [jp]
`)

	require.NoError(t, v.MergeInConfig())
	assert.True(t, v.InConfig("upstreams.removed.address"))
	assert.Equal(t, "restored.example:8080", v.GetString("upstreams.removed.address"))
	assert.True(t, v.InConfig("hello.world"))
	assert.Equal(t, []string{"jp"}, v.GetStringSlice("hello.world"))
	assert.Contains(t, v.AllKeys(), "upstreams.removed.address")
	assert.Contains(t, v.AllKeys(), "hello.world")
}

func TestMergeConfigWithoutGenerationTrackingKeepsMergedKeys(t *testing.T) {
	v := New()
	v.SetConfigType("yml")

	require.NoError(t, v.ReadConfig(bytes.NewBuffer(yamlMergeExampleTgt)))
	require.NoError(t, v.MergeConfig(bytes.NewBuffer(yamlMergeExampleSrc)))

	assert.Len(t, v.GetStringSlice("hello.world"), 4)
	assert.Empty(t, v.deletedConfigKeys)
}

func TestMergeInConfigWithExistingHelloWorldFixture(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	writeReloadConfig(t, configPath, string(yamlMergeExampleTgt))

	v := New()
	v.SetConfigFile(configPath)
	require.NoError(t, v.ReadInConfig())
	assert.Len(t, v.GetStringSlice("hello.world"), 4)

	writeReloadConfig(t, configPath, string(yamlMergeExampleSrc))
	require.NoError(t, v.MergeInConfig())

	assert.Equal(t, 45000, v.GetInt("hello.pop"))
	assert.Len(t, v.GetStringSlice("hello.universe"), 2)
	assert.Len(t, v.GetIntSlice("hello.ints"), 2)
	assert.Equal(t, "bar", v.GetString("fu"))
	assert.False(t, v.InConfig("hello.world"))
	assert.Empty(t, v.GetStringSlice("hello.world"))
	assert.NotContains(t, v.AllKeys(), "hello.world")
}

func TestMergeInConfigReplacesUpstreamListAfterRemovingOne(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	writeReloadConfig(t, configPath, `
upstreams:
  - address: old-one.example:8080
  - address: old-two.example:8080
`)

	v := New()
	v.SetConfigFile(configPath)
	require.NoError(t, v.ReadInConfig())

	initialUpstreams, ok := v.Get("upstreams").([]any)
	require.True(t, ok)
	require.Len(t, initialUpstreams, 2)

	writeReloadConfig(t, configPath, `
upstreams:
  - address: old-two.example:8080
`)
	require.NoError(t, v.MergeInConfig())

	upstreams, ok := v.Get("upstreams").([]any)
	require.True(t, ok)
	require.Len(t, upstreams, 1)
	upstream, ok := upstreams[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "old-two.example:8080", upstream["address"])
}

func TestDeletedConfigKeyPredicateSupportsCustomDelimiterAndPrefixes(t *testing.T) {
	v := New()
	v.keyDelim = "::"
	v.deletedConfigKeys["upstream::dead"] = struct{}{}

	assert.True(t, v.isDeletedConfigKey("upstream::dead"))
	assert.True(t, v.isDeletedConfigKey("upstream::dead::address"))
	assert.False(t, v.isDeletedConfigKey("upstream::live::address"))
}

func TestDeleteDeepKeyPrunesEmptyMapShells(t *testing.T) {
	root := map[string]any{
		"a": map[string]any{
			"b":    map[string]any{"c": 1},
			"keep": true,
		},
		"other": "value",
	}

	deleteDeepKey(root, []string{"a", "b", "c"})

	assert.Equal(t, map[string]any{
		"a":     map[string]any{"keep": true},
		"other": "value",
	}, root)
}

func TestExplicitSetNilDoesNotBecomeDeletionMarker(t *testing.T) {
	v := New()
	v.Set("explicit.nil", nil)

	assert.False(t, v.isDeletedConfigKey("explicit.nil"))
	assert.Contains(t, v.AllKeys(), "explicit.nil")
	assert.False(t, v.IsSet("explicit.nil"))
}
