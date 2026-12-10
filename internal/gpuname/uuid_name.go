// SPDX-License-Identifier: Apache-2.0

package gpuname

import (
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// NormalizeGPUUUID converts a physical GPU UUID into a canonical Kubernetes
// resource name suffix. The original device identifier remains unchanged.
func NormalizeGPUUUID(deviceID string) (string, error) {
	value, ok := strings.CutPrefix(deviceID, "GPU-")
	if !ok {
		return "", fmt.Errorf("invalid physical GPU UUID %q: expected GPU- prefix", deviceID)
	}

	id, err := uuid.Parse(value)
	if err != nil {
		return "", fmt.Errorf("invalid physical GPU UUID %q: %w", deviceID, err)
	}

	canonical := id.String()
	if !strings.EqualFold(value, canonical) {
		return "", fmt.Errorf("invalid physical GPU UUID %q: expected canonical UUID format", deviceID)
	}

	return "gpu-" + canonical, nil
}
