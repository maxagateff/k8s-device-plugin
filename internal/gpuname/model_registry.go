// SPDX-License-Identifier: Apache-2.0

package gpuname

import (
	"fmt"

	spec "github.com/maxagateff/k8s-device-plugin/api/config/v1"
)

// ModelRegistry tracks resource names during GPU discovery.
type ModelRegistry map[spec.ResourceName]string

// Register rejects ambiguous model resource names.
func (r ModelRegistry) Register(resourceName spec.ResourceName, productName string) error {
	if existing, exists := r[resourceName]; exists && existing != productName {
		return fmt.Errorf(
			"GPU model name collision for resource %q: %q and %q",
			resourceName, existing, productName,
		)
	}

	r[resourceName] = productName
	return nil
}
