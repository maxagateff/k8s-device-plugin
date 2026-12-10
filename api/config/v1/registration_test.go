// SPDX-License-Identifier: Apache-2.0
package v1

import "testing"

func TestResourceRegistrationStrategyResolve(t *testing.T) {
	testCases := []struct {
		description string
		strategy    ResourceRegistrationStrategy
		expected    ResourceRegistrationStrategy
		expectError bool
	}{
		{description: "default", expected: ResourceRegistrationStrategyGeneric},
		{description: "generic", strategy: ResourceRegistrationStrategyGeneric, expected: ResourceRegistrationStrategyGeneric},
		{description: "model", strategy: ResourceRegistrationStrategyModel, expected: ResourceRegistrationStrategyModel},
		{description: "uuid", strategy: ResourceRegistrationStrategyUUID, expected: ResourceRegistrationStrategyUUID},
		{description: "unknown", strategy: "unknown", expectError: true},
		{description: "combined strategies", strategy: "model+uuid", expectError: true},
		{description: "uppercase", strategy: "MODEL", expectError: true},
		{description: "whitespace", strategy: " model ", expectError: true},
	}
	for _, tc := range testCases {
		t.Run(tc.description, func(t *testing.T) {
			strategy, err := tc.strategy.Resolve()
			if (err != nil) != tc.expectError {
				t.Fatalf("Resolve() error = %v, expectError = %t", err, tc.expectError)
			}
			if strategy != tc.expected {
				t.Errorf("Resolve() strategy = %q, want %q", strategy, tc.expected)
			}
		})
	}
}
