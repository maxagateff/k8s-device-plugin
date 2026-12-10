// SPDX-License-Identifier: Apache-2.0

package rm

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	spec "github.com/maxagateff/k8s-device-plugin/api/config/v1"
)

func TestResolveGPUResourceName(t *testing.T) {
	const deviceID = "GPU-c0a1bd7d-9471-1ea3-0e5d-fbaead894758"

	testCases := []struct {
		description string
		strategy    spec.ResourceRegistrationStrategy
		prefix      string
		productName string
		deviceID    string
		expected    spec.ResourceName
		expectError bool
	}{
		{
			description: "GeForce model",
			strategy:    spec.ResourceRegistrationStrategyModel,
			prefix:      "gpu.local",
			productName: "NVIDIA GeForce RTX 3060 Ti",
			deviceID:    deviceID,
			expected:    "gpu.local/rtx-3060-ti",
		},
		{
			description: "Hopper model",
			strategy:    spec.ResourceRegistrationStrategyModel,
			prefix:      "gpu.local",
			productName: "NVIDIA H100 PCIe",
			deviceID:    deviceID,
			expected:    "gpu.local/h100-pcie",
		},
		{
			description: "Blackwell model",
			strategy:    spec.ResourceRegistrationStrategyModel,
			prefix:      "gpu.example.com",
			productName: "NVIDIA B200",
			deviceID:    deviceID,
			expected:    "gpu.example.com/b200",
		},
		{
			description: "physical GPU UUID",
			strategy:    spec.ResourceRegistrationStrategyUUID,
			prefix:      "gpu.local",
			deviceID:    deviceID,
			expected:    spec.ResourceName("gpu.local/" + strings.ToLower(deviceID)),
		},
		{
			description: "invalid product name",
			strategy:    spec.ResourceRegistrationStrategyModel,
			prefix:      "gpu.local",
			expectError: true,
		},
		{
			description: "invalid UUID",
			strategy:    spec.ResourceRegistrationStrategyUUID,
			prefix:      "gpu.local",
			deviceID:    "0",
			expectError: true,
		},
		{
			description: "invalid resource prefix",
			strategy:    spec.ResourceRegistrationStrategyModel,
			prefix:      "GPU.LOCAL",
			productName: "NVIDIA B200",
			expectError: true,
		},
		{
			description: "generic strategy uses upstream patterns",
			strategy:    spec.ResourceRegistrationStrategyGeneric,
			expectError: true,
		},
		{
			description: "unknown strategy",
			strategy:    "unknown",
			expectError: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.description, func(t *testing.T) {
			name, err := resolveGPUResourceName(
				gpuResourceRegistration{
					strategy: tc.strategy,
					prefix:   tc.prefix,
				},
				tc.productName,
				tc.deviceID,
			)

			if tc.expectError {
				require.Error(t, err)
				require.Empty(t, name)
				return
			}

			require.NoError(t, err)
			require.Equal(t, tc.expected, name)
		})
	}
}
