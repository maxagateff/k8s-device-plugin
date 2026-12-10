// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewResourceNameWithPrefix(t *testing.T) {
	maxPrefix := strings.Repeat("a", 60) + "." + strings.Repeat("b", 60) + "." + strings.Repeat("c", 60) + "." + strings.Repeat("d", 61)
	const uuid = "gpu-c0a1bd7d-9471-1ea3-0e5d-fbaead894758"

	testCases := []struct {
		description string
		prefix      string
		name        string
		expectError bool
	}{
		{description: "upstream domain", prefix: "nvidia.com", name: "gpu"},
		{description: "custom domain", prefix: "gpu.local", name: "rtx-3060-ti"},
		{description: "datacenter GPU", prefix: "accelerators.example.com", name: "b200"},
		{description: "UUID", prefix: "accelerators.example.com", name: uuid},
		{description: "MIG-style name", prefix: "gpu.example.com", name: "mig-1g.10gb"},
		{description: "maximum name length", prefix: "gpu.example.com", name: strings.Repeat("a", 63)},
		{description: "name too long", prefix: "gpu.example.com", name: strings.Repeat("a", 64), expectError: true},
		{description: "maximum quota-compatible prefix", prefix: maxPrefix, name: "gpu"},
		{description: "prefix too long for quota", prefix: maxPrefix + "a", name: "gpu", expectError: true},
		{description: "empty prefix", name: "gpu", expectError: true},
		{description: "empty name", prefix: "gpu.local", expectError: true},
		{description: "uppercase domain", prefix: "GPU.local", name: "gpu", expectError: true},
		{description: "uppercase name", prefix: "gpu.local", name: "H100", expectError: true},
		{description: "whitespace", prefix: "gpu.local", name: "h100 pcie", expectError: true},
		{description: "invalid punctuation", prefix: "gpu.local", name: "h100_pcie", expectError: true},
		{description: "qualified name as suffix", prefix: "gpu.local", name: "nvidia.com/gpu", expectError: true},
		{description: "slash in prefix", prefix: "gpu.local/other", name: "gpu", expectError: true},
		{description: "reserved Kubernetes domain", prefix: "kubernetes.io", name: "gpu", expectError: true},
		{description: "reserved Kubernetes subdomain", prefix: "example.kubernetes.io", name: "gpu", expectError: true},
		{description: "reserved quota prefix", prefix: "requests.gpu.local", name: "gpu", expectError: true},
	}

	for _, tc := range testCases {
		t.Run(tc.description, func(t *testing.T) {
			name, err := NewResourceNameWithPrefix(tc.prefix, tc.name)

			if tc.expectError {
				require.Error(t, err)
				require.Empty(t, name)
				return
			}

			require.NoError(t, err)
			require.Equal(t, ResourceName(tc.prefix+"/"+tc.name), name)
		})
	}
}

func TestNewResourceNameLegacyCompatibility(t *testing.T) {
	for _, input := range []string{"gpu", "nvidia.com/gpu"} {
		name, err := NewResourceName(input)
		require.NoError(t, err)
		require.Equal(t, ResourceName("nvidia.com/gpu"), name)
	}
}
