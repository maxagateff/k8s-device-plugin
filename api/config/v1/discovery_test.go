// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestResourceDiscoveryResolve(t *testing.T) {
	testCases := []struct {
		description   string
		discovery     *ResourceDiscovery
		expected      ResourceDiscovery
		expectedError string
	}{
		{
			description: "default configuration",
			expected: ResourceDiscovery{
				Strategy: ResourceRegistrationStrategyGeneric,
			},
		},
		{
			description: "empty configuration",
			discovery:   &ResourceDiscovery{},
			expected: ResourceDiscovery{
				Strategy: ResourceRegistrationStrategyGeneric,
			},
		},
		{
			description: "explicit generic strategy",
			discovery: &ResourceDiscovery{
				Strategy: ResourceRegistrationStrategyGeneric,
			},
			expected: ResourceDiscovery{
				Strategy: ResourceRegistrationStrategyGeneric,
			},
		},
		{
			description: "model strategy",
			discovery: &ResourceDiscovery{
				Strategy:       ResourceRegistrationStrategyModel,
				ResourcePrefix: "gpu.example.com",
			},
			expected: ResourceDiscovery{
				Strategy:       ResourceRegistrationStrategyModel,
				ResourcePrefix: "gpu.example.com",
			},
		},
		{
			description: "UUID strategy",
			discovery: &ResourceDiscovery{
				Strategy:       ResourceRegistrationStrategyUUID,
				ResourcePrefix: "gpu.example.com",
			},
			expected: ResourceDiscovery{
				Strategy:       ResourceRegistrationStrategyUUID,
				ResourcePrefix: "gpu.example.com",
			},
		},
		{
			description: "unknown strategy",
			discovery: &ResourceDiscovery{
				Strategy: "unknown",
			},
			expectedError: "unsupported resource registration strategy",
		},
		{
			description: "combined strategies",
			discovery: &ResourceDiscovery{
				Strategy:       "model+uuid",
				ResourcePrefix: "gpu.example.com",
			},
			expectedError: "unsupported resource registration strategy",
		},
		{
			description: "generic strategy with custom prefix",
			discovery: &ResourceDiscovery{
				Strategy:       ResourceRegistrationStrategyGeneric,
				ResourcePrefix: "gpu.example.com",
			},
			expectedError: "resourcePrefix is not supported",
		},
		{
			description: "model strategy without prefix",
			discovery: &ResourceDiscovery{
				Strategy: ResourceRegistrationStrategyModel,
			},
			expectedError: "resourcePrefix is required",
		},
		{
			description: "UUID strategy without prefix",
			discovery: &ResourceDiscovery{
				Strategy: ResourceRegistrationStrategyUUID,
			},
			expectedError: "resourcePrefix is required",
		},
		{
			description: "invalid prefix",
			discovery: &ResourceDiscovery{
				Strategy:       ResourceRegistrationStrategyModel,
				ResourcePrefix: "GPU.EXAMPLE.COM",
			},
			expectedError: "invalid GPU registration prefix",
		},
		{
			description: "reserved prefix",
			discovery: &ResourceDiscovery{
				Strategy:       ResourceRegistrationStrategyUUID,
				ResourcePrefix: "kubernetes.io",
			},
			expectedError: "invalid GPU registration prefix",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.description, func(t *testing.T) {
			actual, err := tc.discovery.Resolve()

			if tc.expectedError != "" {
				require.ErrorContains(t, err, tc.expectedError)
				require.Empty(t, actual)
				return
			}

			require.NoError(t, err)
			require.Equal(t, tc.expected, actual)
		})
	}
}

func TestResourceDiscoveryResolveDoesNotMutateConfig(t *testing.T) {
	discovery := &ResourceDiscovery{}

	resolved, err := discovery.Resolve()

	require.NoError(t, err)
	require.Equal(t, ResourceRegistrationStrategyGeneric, resolved.Strategy)
	require.Empty(t, discovery.Strategy)
	require.Empty(t, discovery.ResourcePrefix)
}

func TestNewConfigGPUResourceDiscovery(t *testing.T) {
	testCases := []struct {
		description   string
		config        string
		strategy      ResourceRegistrationStrategy
		prefix        string
		expectedError string
	}{
		{
			description: "legacy configuration",
			config: `
version: v1
`,
			strategy: ResourceRegistrationStrategyGeneric,
		},
		{
			description: "model registration",
			config: `
version: v1
flags:
  migStrategy: none
resources:
  discovery:
    strategy: model
    resourcePrefix: gpu.example.com
`,
			strategy: ResourceRegistrationStrategyModel,
			prefix:   "gpu.example.com",
		},
		{
			description: "UUID registration",
			config: `
version: v1
flags:
  migStrategy: none
resources:
  discovery:
    strategy: uuid
    resourcePrefix: gpu.example.com
`,
			strategy: ResourceRegistrationStrategyUUID,
			prefix:   "gpu.example.com",
		},
		{
			description: "unknown discovery field",
			config: `
version: v1
flags:
  migStrategy: none
resources:
  discovery:
    strategy: model
    resourcePrefix: gpu.example.com
    unknownField: true
`,
			expectedError: "unknown field",
		},
		{
			description: "invalid strategy",
			config: `
version: v1
resources:
  discovery:
    strategy: unknown
    resourcePrefix: gpu.example.com
`,
			expectedError: "unsupported resource registration strategy",
		},
		{
			description: "missing resource prefix",
			config: `
version: v1
flags:
  migStrategy: none
resources:
  discovery:
    strategy: model
`,
			expectedError: "resourcePrefix is required",
		},
		{
			description: "MIG single",
			config: `
version: v1
flags:
  migStrategy: single
resources:
  discovery:
    strategy: model
    resourcePrefix: gpu.example.com
`,
			expectedError: "requires migStrategy=none",
		},
		{
			description: "MIG mixed",
			config: `
version: v1
flags:
  migStrategy: mixed
resources:
  discovery:
    strategy: uuid
    resourcePrefix: gpu.example.com
`,
			expectedError: "requires migStrategy=none",
		},
		{
			description: "time slicing",
			config: `
version: v1
flags:
  migStrategy: none
resources:
  discovery:
    strategy: model
    resourcePrefix: gpu.example.com
sharing:
  timeSlicing:
    resources:
      - name: nvidia.com/gpu
        replicas: 2
`,
			expectedError: "does not support shared resources",
		},
		{
			description: "MPS",
			config: `
version: v1
flags:
  migStrategy: none
resources:
  discovery:
    strategy: uuid
    resourcePrefix: gpu.example.com
sharing:
  mps:
    resources:
      - name: nvidia.com/gpu
        replicas: 2
`,
			expectedError: "does not support shared resources",
		},
		{
			description: "explicit GPU patterns",
			config: `
version: v1
flags:
  migStrategy: none
resources:
  gpus:
    - pattern: "*"
      name: gpu
  discovery:
    strategy: model
    resourcePrefix: gpu.example.com
`,
			expectedError: "cannot be combined with explicit resource patterns",
		},
		{
			description: "explicit MIG patterns",
			config: `
version: v1
flags:
  migStrategy: none
resources:
  mig:
    - pattern: "*"
      name: gpu
  discovery:
    strategy: uuid
    resourcePrefix: gpu.example.com
`,
			expectedError: "cannot be combined with explicit resource patterns",
		},
		{
			description: "legacy time slicing remains supported",
			config: `
version: v1
sharing:
  timeSlicing:
    resources:
      - name: nvidia.com/gpu
        replicas: 2
`,
			strategy: ResourceRegistrationStrategyGeneric,
		},
		{
			description: "legacy MPS remains supported",
			config: `
version: v1
sharing:
  mps:
    resources:
      - name: nvidia.com/gpu
        replicas: 2
`,
			strategy: ResourceRegistrationStrategyGeneric,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.description, func(t *testing.T) {
			config, err := newConfigForTest(t, tc.config)

			if tc.expectedError != "" {
				require.ErrorContains(t, err, tc.expectedError)
				require.Nil(t, config)
				return
			}

			require.NoError(t, err)

			discovery, err := config.GPUResourceDiscovery()

			require.NoError(t, err)
			require.Equal(t, tc.strategy, discovery.Strategy)
			require.Equal(t, tc.prefix, discovery.ResourcePrefix)
		})
	}
}

func TestDisableResourceNamingPreservesDiscovery(t *testing.T) {
	config := &Config{
		Resources: Resources{
			Discovery: &ResourceDiscovery{
				Strategy:       ResourceRegistrationStrategyModel,
				ResourcePrefix: "gpu.example.com",
			},
		},
	}

	expected := *config.Resources.Discovery

	DisableResourceNamingInConfig(config)

	require.NotNil(t, config.Resources.Discovery)
	require.Equal(t, expected, *config.Resources.Discovery)
}
