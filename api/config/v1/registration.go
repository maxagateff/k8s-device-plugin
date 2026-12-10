// SPDX-License-Identifier: Apache-2.0
package v1

import "fmt"

// ResourceRegistrationStrategy controls how physical GPUs are grouped into
// Kubernetes extended resources. It does not control runtime device IDs
type ResourceRegistrationStrategy string

const (
	ResourceRegistrationStrategyGeneric ResourceRegistrationStrategy = "generic"
	ResourceRegistrationStrategyModel   ResourceRegistrationStrategy = "model"
	ResourceRegistrationStrategyUUID    ResourceRegistrationStrategy = "uuid"
)

// Resolve returns the effective strategy, preserving the upstream default
// when no strategy is specified. Unsupported strategies are rejected
func (s ResourceRegistrationStrategy) Resolve() (ResourceRegistrationStrategy, error) {
	switch s {
	case "":
		return ResourceRegistrationStrategyGeneric, nil
	case ResourceRegistrationStrategyGeneric, ResourceRegistrationStrategyModel, ResourceRegistrationStrategyUUID:
		return s, nil
	default:
		return "", fmt.Errorf("unsupported resource registration strategy %q", s)
	}
}
