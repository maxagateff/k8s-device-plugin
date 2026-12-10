// SPDX-License-Identifier: Apache-2.0

package gpudiscovery

import (
	"fmt"

	"github.com/NVIDIA/go-nvlib/pkg/nvlib/info"

	spec "github.com/maxagateff/k8s-device-plugin/api/config/v1"
)

// ValidatePlatform verifies that the configured GPU registration strategy
// is supported by the detected hardware platform and discovery backend.
// Generic registration retains the upstream platform selection behavior.
func ValidatePlatform(config *spec.Config, resolver info.PlatformResolver) error {
	discovery, err := config.GPUResourceDiscovery()
	if err != nil {
		return fmt.Errorf("invalid GPU resource discovery: %w", err)
	}

	if discovery.Strategy == spec.ResourceRegistrationStrategyGeneric {
		return nil
	}

	platform := resolver.ResolvePlatform()

	if platform != info.PlatformNVML {
		return fmt.Errorf(
			"GPU registration strategy %q is not supported on platform %q",
			discovery.Strategy,
			platform,
		)
	}

	var strategy string

	if config.Flags.DeviceDiscoveryStrategy != nil {
		strategy = *config.Flags.DeviceDiscoveryStrategy
	}

	switch strategy {
	case "", "auto", "nvml":
		return nil
	default:
		return fmt.Errorf(
			"GPU registration strategy %q requires NVML device discovery, got %q",
			discovery.Strategy,
			strategy,
		)
	}
}
