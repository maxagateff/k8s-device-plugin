// SPDX-License-Identifier: Apache-2.0

package gpuname

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNormalizeGPUUUID(t *testing.T) {
	testCases := []struct {
		description string
		input       string
		expected    string
		expectError bool
	}{
		{
			description: "valid physical GPU UUID",
			input:       "GPU-c0a1bd7d-9471-1ea3-0e5d-fbaead894758",
			expected:    "gpu-c0a1bd7d-9471-1ea3-0e5d-fbaead894758",
		},
		{
			description: "uppercase UUID",
			input:       "GPU-C0A1BD7D-9471-1EA3-0E5D-FBAEAD894758",
			expected:    "gpu-c0a1bd7d-9471-1ea3-0e5d-fbaead894758",
		},
		{
			description: "mixed case UUID",
			input:       "GPU-C0a1BD7d-9471-1eA3-0E5d-fBAeaD894758",
			expected:    "gpu-c0a1bd7d-9471-1ea3-0e5d-fbaead894758",
		},
		{
			description: "another physical GPU",
			input:       "GPU-35ffa44f-1a60-5c7f-2a23-3d83825f230e",
			expected:    "gpu-35ffa44f-1a60-5c7f-2a23-3d83825f230e",
		},
		{
			description: "empty identifier",
			expectError: true,
		},
		{
			description: "missing UUID",
			input:       "GPU-",
			expectError: true,
		},
		{
			description: "missing GPU prefix",
			input:       "c0a1bd7d-9471-1ea3-0e5d-fbaead894758",
			expectError: true,
		},
		{
			description: "lowercase GPU prefix",
			input:       "gpu-c0a1bd7d-9471-1ea3-0e5d-fbaead894758",
			expectError: true,
		},
		{
			description: "invalid hexadecimal character",
			input:       "GPU-z0a1bd7d-9471-1ea3-0e5d-fbaead894758",
			expectError: true,
		},
		{
			description: "invalid UUID length",
			input:       "GPU-c0a1bd7d-9471-1ea3",
			expectError: true,
		},
		{
			description: "UUID without separators",
			input:       "GPU-c0a1bd7d94711ea30e5dfbaead894758",
			expectError: true,
		},
		{
			description: "UUID with braces",
			input:       "GPU-{c0a1bd7d-9471-1ea3-0e5d-fbaead894758}",
			expectError: true,
		},
		{
			description: "MIG identifier",
			input:       "MIG-c0a1bd7d-9471-1ea3-0e5d-fbaead894758",
			expectError: true,
		},
		{
			description: "legacy MIG identifier",
			input:       "MIG-GPU-c0a1bd7d-9471-1ea3-0e5d-fbaead894758/1/0",
			expectError: true,
		},
		{
			description: "replicated GPU identifier",
			input:       "GPU-c0a1bd7d-9471-1ea3-0e5d-fbaead894758::0",
			expectError: true,
		},
		{
			description: "PCI address",
			input:       "00000000:01:00.0",
			expectError: true,
		},
		{
			description: "GPU index",
			input:       "0",
			expectError: true,
		},
		{
			description: "leading whitespace",
			input:       " GPU-c0a1bd7d-9471-1ea3-0e5d-fbaead894758",
			expectError: true,
		},
		{
			description: "trailing whitespace",
			input:       "GPU-c0a1bd7d-9471-1ea3-0e5d-fbaead894758 ",
			expectError: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.description, func(t *testing.T) {
			actual, err := NormalizeGPUUUID(tc.input)

			if tc.expectError {
				require.Error(t, err)
				require.Empty(t, actual)
				return
			}

			require.NoError(t, err)
			require.Equal(t, tc.expected, actual)
			require.Len(t, actual, 40)
			require.Equal(t, strings.ToLower(actual), actual)
		})
	}
}

func TestNormalizeGPUUUIDDeterministic(t *testing.T) {
	const input = "GPU-c0a1bd7d-9471-1ea3-0e5d-fbaead894758"

	first, err := NormalizeGPUUUID(input)
	require.NoError(t, err)

	second, err := NormalizeGPUUUID(input)
	require.NoError(t, err)

	require.Equal(t, first, second)
}

func TestNormalizeGPUUUIDDistinctDevices(t *testing.T) {
	first, err := NormalizeGPUUUID(
		"GPU-c0a1bd7d-9471-1ea3-0e5d-fbaead894758",
	)
	require.NoError(t, err)

	second, err := NormalizeGPUUUID(
		"GPU-35ffa44f-1a60-5c7f-2a23-3d83825f230e",
	)
	require.NoError(t, err)

	require.NotEqual(t, first, second)
}
