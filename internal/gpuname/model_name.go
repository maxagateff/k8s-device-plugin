// SPDX-License-Identifier: Apache-2.0

package gpuname

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxGPUModelResourceNameLength = 63

// NormalizeGPUModelName converts a driver-reported product name into a
// deterministic resource name suffix. It does not identify a physical GPU.
func NormalizeGPUModelName(productName string) (string, error) {
	if !utf8.ValidString(productName) {
		return "", fmt.Errorf("GPU product name is not valid UTF-8")
	}

	for _, r := range productName {
		if unicode.IsControl(r) || (r > unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsNumber(r))) {
			return "", fmt.Errorf("unsupported character %q in GPU product name", r)
		}
	}

	parts := strings.FieldsFunc(strings.ToLower(productName), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	})

	if len(parts) > 0 && parts[0] == "nvidia" {
		parts = parts[1:]
	}

	if len(parts) > 0 && parts[0] == "geforce" {
		parts = parts[1:]
	}

	if len(parts) == 0 {
		return "", fmt.Errorf("empty normalized GPU product name %q", productName)
	}

	name := strings.Join(parts, "-")

	if len(name) <= maxGPUModelResourceNameLength {
		return name, nil
	}

	digest := sha256.Sum256([]byte(name))
	suffix := fmt.Sprintf("-%x", digest[:8])
	prefix := strings.TrimRight(name[:maxGPUModelResourceNameLength-len(suffix)], "-")

	return prefix + suffix, nil
}
