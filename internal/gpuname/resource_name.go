// SPDX-License-Identifier: Apache-2.0

package gpuname

import (
	"fmt"

	spec "github.com/maxagateff/k8s-device-plugin/api/config/v1"
)

// Resolve returns an extended resource name for a physical GPU using
// the configured automatic registration strategy.
func Resolve(
	strategy spec.ResourceRegistrationStrategy,
	prefix string,
	productName string,
	deviceID string,
) (spec.ResourceName, error) {
	var name string
	var err error

	switch strategy {
	case spec.ResourceRegistrationStrategyModel:
		name, err = NormalizeGPUModelName(productName)
	case spec.ResourceRegistrationStrategyUUID:
		name, err = NormalizeGPUUUID(deviceID)
	default:
		return "", fmt.Errorf(
			"unsupported automatic GPU registration strategy %q",
			strategy,
		)
	}

	if err != nil {
		return "", err
	}

	return spec.NewResourceNameWithPrefix(prefix, name)
}
