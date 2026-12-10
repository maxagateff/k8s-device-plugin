// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// ResourceDiscovery controls automatic registration of physical GPU
// resources with Kubernetes.
type ResourceDiscovery struct {
	Strategy       ResourceRegistrationStrategy `json:"strategy,omitempty"       yaml:"strategy,omitempty"`
	ResourcePrefix string                       `json:"resourcePrefix,omitempty" yaml:"resourcePrefix,omitempty"`
}

// UnmarshalJSON rejects unknown fields in the resource discovery
// configuration without changing the upstream configuration parser.
func (d *ResourceDiscovery) UnmarshalJSON(data []byte) error {
	type discovery ResourceDiscovery

	var decoded discovery

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&decoded); err != nil {
		return fmt.Errorf("invalid resource discovery configuration: %w", err)
	}

	*d = ResourceDiscovery(decoded)

	return nil
}

// Resolve returns the effective resource discovery configuration without
// modifying the original configuration.
func (d *ResourceDiscovery) Resolve() (ResourceDiscovery, error) {
	var resolved ResourceDiscovery

	if d != nil {
		resolved = *d
	}

	strategy, err := resolved.Strategy.Resolve()
	if err != nil {
		return ResourceDiscovery{}, err
	}

	resolved.Strategy = strategy

	if strategy == ResourceRegistrationStrategyGeneric {
		if resolved.ResourcePrefix != "" {
			return ResourceDiscovery{}, fmt.Errorf(
				"resourcePrefix is not supported with generic registration",
			)
		}

		return resolved, nil
	}

	if resolved.ResourcePrefix == "" {
		return ResourceDiscovery{}, fmt.Errorf(
			"resourcePrefix is required for GPU registration strategy %q",
			strategy,
		)
	}

	if _, err := NewResourceNameWithPrefix(resolved.ResourcePrefix, "gpu"); err != nil {
		return ResourceDiscovery{}, fmt.Errorf(
			"invalid GPU registration prefix: %w", err,
		)
	}

	return resolved, nil
}

// GPUResourceDiscovery resolves and validates the GPU resource registration
// policy against the effective plugin configuration.
func (c *Config) GPUResourceDiscovery() (ResourceDiscovery, error) {
	discovery, err := c.Resources.Discovery.Resolve()
	if err != nil {
		return ResourceDiscovery{}, err
	}

	if discovery.Strategy == ResourceRegistrationStrategyGeneric {
		return discovery, nil
	}

	if len(c.Resources.GPUs) != 0 || len(c.Resources.MIGs) != 0 {
		return ResourceDiscovery{}, fmt.Errorf(
			"automatic GPU registration cannot be combined with explicit resource patterns",
		)
	}

	if c.Flags.MigStrategy == nil || *c.Flags.MigStrategy != MigStrategyNone {
		return ResourceDiscovery{}, fmt.Errorf(
			"GPU registration strategy %q requires migStrategy=none",
			discovery.Strategy,
		)
	}

	if len(c.Sharing.TimeSlicing.Resources) != 0 ||
		(c.Sharing.MPS != nil && len(c.Sharing.MPS.Resources) != 0) {
		return ResourceDiscovery{}, fmt.Errorf(
			"GPU registration strategy %q does not support shared resources",
			discovery.Strategy,
		)
	}

	return discovery, nil
}
