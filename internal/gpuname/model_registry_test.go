// SPDX-License-Identifier: Apache-2.0

package gpuname

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestModelRegistry(t *testing.T) {
	registry := make(ModelRegistry)
	require.NoError(t, registry.Register("gpu.example.com/b200", "NVIDIA B200"))
	require.NoError(t, registry.Register("gpu.example.com/b200", "NVIDIA B200"))

	require.ErrorContains(t, registry.Register("gpu.example.com/b200", "NVIDIA-B200"), "GPU model name collision")
	require.Equal(t, "NVIDIA B200", registry["gpu.example.com/b200"])
	require.Len(t, registry, 1)
}

func TestModelRegistryDistinctResources(t *testing.T) {
	registry := make(ModelRegistry)

	require.NoError(t, registry.Register("gpu.example.com/b200", "NVIDIA B200"))
	require.NoError(t, registry.Register("gpu.example.com/h100", "NVIDIA H100"))
	require.Len(t, registry, 2)
}
