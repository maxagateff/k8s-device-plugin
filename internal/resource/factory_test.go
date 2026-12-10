// SPDX-License-Identifier: Apache-2.0

package resource

import (
	"testing"

	"github.com/NVIDIA/go-nvlib/pkg/nvlib/info"
	"github.com/stretchr/testify/require"

	spec "github.com/maxagateff/k8s-device-plugin/api/config/v1"
)

type discoveryPlatformMock struct {
	info.Interface

	platform info.Platform
}

func (m discoveryPlatformMock) ResolvePlatform() info.Platform {
	return m.platform
}

func TestNewManagerRejectsUnsupportedAutomaticDiscovery(t *testing.T) {
	testCases := []struct {
		description   string
		platform      info.Platform
		strategy      string
		expectedError string
	}{
		{
			description:   "WSL platform",
			platform:      info.PlatformWSL,
			strategy:      "auto",
			expectedError: "not supported on platform",
		},
		{
			description:   "Tegra platform",
			platform:      info.PlatformTegra,
			strategy:      "auto",
			expectedError: "not supported on platform",
		},
		{
			description:   "unknown platform",
			platform:      info.PlatformUnknown,
			strategy:      "auto",
			expectedError: "not supported on platform",
		},
		{
			description:   "VFIO discovery",
			platform:      info.PlatformNVML,
			strategy:      "vfio",
			expectedError: "requires NVML device discovery",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.description, func(t *testing.T) {
			migStrategy := spec.MigStrategyNone
			failOnInitError := false

			config := &spec.Config{
				Version: spec.Version,
			}

			config.Flags.MigStrategy = &migStrategy
			config.Flags.DeviceDiscoveryStrategy = &tc.strategy
			config.Flags.FailOnInitError = &failOnInitError

			config.Resources.Discovery = &spec.ResourceDiscovery{
				Strategy:       spec.ResourceRegistrationStrategyModel,
				ResourcePrefix: "gpu.example.com",
			}

			manager, err := NewManager(
				discoveryPlatformMock{platform: tc.platform},
				nil,
				nil,
				config,
			)

			require.ErrorContains(t, err, tc.expectedError)
			require.Nil(t, manager)
		})
	}
}
