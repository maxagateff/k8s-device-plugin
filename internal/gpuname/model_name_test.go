// SPDX-License-Identifier: Apache-2.0

package gpuname

import (
	"regexp"
	"strings"
	"testing"
)

func TestNormalizeGPUModelName(t *testing.T) {
	testCases := []struct {
		description string
		productName string
		expected    string
		expectError bool
	}{
		{
			description: "Ampere GeForce",
			productName: "NVIDIA GeForce RTX 3060 Ti",
			expected:    "rtx-3060-ti",
		},
		{
			description: "Turing GeForce",
			productName: "NVIDIA GeForce GTX 1660 SUPER",
			expected:    "gtx-1660-super",
		},
		{
			description: "Hopper PCIe",
			productName: "NVIDIA H100 PCIe",
			expected:    "h100-pcie",
		},
		{
			description: "Hopper SXM",
			productName: "NVIDIA H100 80GB HBM3",
			expected:    "h100-80gb-hbm3",
		},
		{
			description: "Blackwell",
			productName: "NVIDIA B200",
			expected:    "b200",
		},
		{
			description: "A100 40GB",
			productName: "NVIDIA A100-SXM4-40GB",
			expected:    "a100-sxm4-40gb",
		},
		{
			description: "A100 80GB",
			productName: "NVIDIA A100-SXM4-80GB",
			expected:    "a100-sxm4-80gb",
		},
		{
			description: "Tesla",
			productName: "Tesla V100-SXM2-32GB",
			expected:    "tesla-v100-sxm2-32gb",
		},
		{
			description: "unknown model",
			productName: "NVIDIA Future X900",
			expected:    "future-x900",
		},
		{
			description: "separators",
			productName: "  NVIDIA  RTX_6000 (Ada)  ",
			expected:    "rtx-6000-ada",
		},
		{
			description: "prefix boundary",
			productName: "NVIDIAx GPU",
			expected:    "nvidiax-gpu",
		},
		{
			description: "trademark",
			productName: "NVIDIA® GeForce RTX 5090",
			expected:    "rtx-5090",
		},
		{
			description: "max length",
			productName: strings.Repeat("a", 63),
			expected:    strings.Repeat("a", 63),
		},
		{
			description: "empty",
			expectError: true,
		},
		{
			description: "prefix only",
			productName: "NVIDIA GeForce",
			expectError: true,
		},
		{
			description: "punctuation only",
			productName: "---",
			expectError: true,
		},
		{
			description: "control character",
			productName: "RTX\x003060",
			expectError: true,
		},
		{
			description: "non ASCII letter",
			productName: "NVIDIA GPU é",
			expectError: true,
		},
		{
			description: "invalid UTF-8",
			productName: "GPU\xff",
			expectError: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.description, func(t *testing.T) {
			name, err := NormalizeGPUModelName(tc.productName)

			if (err != nil) != tc.expectError {
				t.Fatalf(
					"NormalizeGPUModelName() error = %v, expectError = %t",
					err,
					tc.expectError,
				)
			}

			if name != tc.expected {
				t.Errorf(
					"NormalizeGPUModelName() = %q, want %q",
					name,
					tc.expected,
				)
			}
		})
	}
}

func TestNormalizeGPUModelNameLongNames(t *testing.T) {
	base := strings.Repeat("future-", 12)

	first, err := NormalizeGPUModelName(base + "a")
	if err != nil {
		t.Fatal(err)
	}

	repeated, err := NormalizeGPUModelName(base + "a")
	if err != nil {
		t.Fatal(err)
	}

	second, err := NormalizeGPUModelName(base + "b")
	if err != nil {
		t.Fatal(err)
	}

	if first != repeated || first == second {
		t.Fatalf(
			"unexpected normalization: first=%q repeated=%q second=%q",
			first,
			repeated,
			second,
		)
	}

	validName := regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

	for _, name := range []string{first, second} {
		if len(name) > 63 || !validName.MatchString(name) {
			t.Errorf("invalid normalized resource name %q", name)
		}
	}
}
