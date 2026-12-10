// SPDX-License-Identifier: Apache-2.0

package main

import (
	"testing"

	"github.com/NVIDIA/go-nvlib/pkg/nvlib/info"
	"github.com/stretchr/testify/require"

	spec "github.com/maxagateff/k8s-device-plugin/api/config/v1"
)

type registrationPlatformMock struct {
	info.Interface

	platform info.Platform
}

func (m registrationPlatformMock) ResolvePlatform() info.Platform {
	return m.platform
}

func TestGetPluginsRejectsUnsupportedAutomaticRegistration(t *testing.T) {
	testCases := []struct {
		description   string
		platform      info.Platform
		backend       string
		expectedError string
	}{
		{
			description:   "WSL platform",
			platform:      info.PlatformWSL,
			backend:       "auto",
			expectedError: "not supported on platform",
		},
		{
			description:   "Tegra platform",
			platform:      info.PlatformTegra,
			backend:       "auto",
			expectedError: "not supported on platform",
		},
		{
			description:   "unknown platform",
			platform:      info.PlatformUnknown,
			backend:       "auto",
			expectedError: "not supported on platform",
		},
		{
			description:   "unsupported discovery backend",
			platform:      info.PlatformNVML,
			backend:       "tegra",
			expectedError: "requires NVML device discovery",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.description, func(t *testing.T) {
			migStrategy := spec.MigStrategyNone
			failOnInitError := false

			config := &spec.Config{
				Version: spec.Version,
				Resources: spec.Resources{
					Discovery: &spec.ResourceDiscovery{
						Strategy:       spec.ResourceRegistrationStrategyModel,
						ResourcePrefix: "gpu.example.com",
					},
				},
			}

			config.Flags.MigStrategy = &migStrategy
			config.Flags.DeviceDiscoveryStrategy = &tc.backend
			config.Flags.FailOnInitError = &failOnInitError

			plugins, err := GetPlugins(
				t.Context(),
				registrationPlatformMock{platform: tc.platform},
				nil,
				nil,
				config,
				nil,
			)

			require.ErrorContains(t, err, tc.expectedError)
			require.Nil(t, plugins)
		})
	}
}
