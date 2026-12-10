// SPDX-License-Identifier: Apache-2.0

package gpudiscovery

import (
	"testing"

	"github.com/NVIDIA/go-nvlib/pkg/nvlib/info"
	"github.com/stretchr/testify/require"

	spec "github.com/maxagateff/k8s-device-plugin/api/config/v1"
)

type platformMock struct {
	platform info.Platform
}

var _ info.PlatformResolver = platformMock{}

func (m platformMock) ResolvePlatform() info.Platform {
	return m.platform
}

func TestValidatePlatformGenericCompatibility(t *testing.T) {
	config := &spec.Config{
		Version: spec.Version,
	}

	// Generic registration must not perform additional platform detection.
	require.NoError(t, ValidatePlatform(config, nil))
}

func TestValidatePlatformAutomaticRegistration(t *testing.T) {
	testCases := []struct {
		description   string
		platform      info.Platform
		backend       string
		expectedError string
	}{
		{
			description: "NVML platform with default backend",
			platform:    info.PlatformNVML,
		},
		{
			description: "NVML platform with automatic backend",
			platform:    info.PlatformNVML,
			backend:     "auto",
		},
		{
			description: "NVML platform with explicit backend",
			platform:    info.PlatformNVML,
			backend:     "nvml",
		},
		{
			description:   "WSL platform",
			platform:      info.PlatformWSL,
			backend:       "auto",
			expectedError: "not supported on platform",
		},
		{
			description:   "WSL with explicit NVML",
			platform:      info.PlatformWSL,
			backend:       "nvml",
			expectedError: "not supported on platform",
		},
		{
			description:   "Tegra platform",
			platform:      info.PlatformTegra,
			backend:       "tegra",
			expectedError: "not supported on platform",
		},
		{
			description:   "unknown platform",
			platform:      info.PlatformUnknown,
			backend:       "auto",
			expectedError: "not supported on platform",
		},
		{
			description:   "VFIO backend",
			platform:      info.PlatformNVML,
			backend:       "vfio",
			expectedError: "requires NVML device discovery",
		},
		{
			description:   "Tegra backend on NVML platform",
			platform:      info.PlatformNVML,
			backend:       "tegra",
			expectedError: "requires NVML device discovery",
		},
		{
			description:   "unsupported backend",
			platform:      info.PlatformNVML,
			backend:       "unknown",
			expectedError: "requires NVML device discovery",
		},
	}

	strategies := []spec.ResourceRegistrationStrategy{
		spec.ResourceRegistrationStrategyModel,
		spec.ResourceRegistrationStrategyUUID,
	}

	for _, strategy := range strategies {
		t.Run(string(strategy), func(t *testing.T) {
			for _, tc := range testCases {
				t.Run(tc.description, func(t *testing.T) {
					migStrategy := spec.MigStrategyNone

					config := &spec.Config{
						Version: spec.Version,
					}

					config.Flags.MigStrategy = &migStrategy
					config.Flags.DeviceDiscoveryStrategy = &tc.backend

					config.Resources.Discovery = &spec.ResourceDiscovery{
						Strategy:       strategy,
						ResourcePrefix: "gpu.example.com",
					}

					err := ValidatePlatform(
						config,
						platformMock{platform: tc.platform},
					)

					if tc.expectedError != "" {
						require.ErrorContains(t, err, tc.expectedError)
						return
					}

					require.NoError(t, err)
				})
			}
		})
	}
}

func TestValidatePlatformRejectsInvalidConfiguration(t *testing.T) {
	config := &spec.Config{
		Version: spec.Version,
		Resources: spec.Resources{
			Discovery: &spec.ResourceDiscovery{
				Strategy: "unsupported",
			},
		},
	}

	err := ValidatePlatform(config, nil)

	require.ErrorContains(
		t,
		err,
		"unsupported resource registration strategy",
	)
}
