// SPDX-License-Identifier: Apache-2.0

package rm

import (
	spec "github.com/maxagateff/k8s-device-plugin/api/config/v1"
	"github.com/maxagateff/k8s-device-plugin/internal/gpuname"
)

// gpuResourceRegistration defines the internal registration policy for
// physical GPU devices.
type gpuResourceRegistration struct {
	strategy spec.ResourceRegistrationStrategy
	prefix   string
}

// resolveGPUResourceName resolves a Kubernetes resource name without
// modifying the physical device identity.
func resolveGPUResourceName(
	registration gpuResourceRegistration,
	productName string,
	deviceID string,
) (spec.ResourceName, error) {
	return gpuname.Resolve(
		registration.strategy,
		registration.prefix,
		productName,
		deviceID,
	)
}
