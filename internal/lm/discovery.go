// SPDX-License-Identifier: Apache-2.0

package lm

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/api/validate/content"

	spec "github.com/maxagateff/k8s-device-plugin/api/config/v1"
	"github.com/maxagateff/k8s-device-plugin/internal/gpuname"
	"github.com/maxagateff/k8s-device-plugin/internal/resource"
)

const (
	gpuPoolLabelPrefix = "gpu-pool."
	gpuPoolCountSuffix = ".count"
	maxLabelNameLength = 63
	gpuPoolHashBytes   = 16
)

// physicalGPUIdentifier describes a device exposing a physical GPU UUID.
// Platforms without this capability retain the upstream generic behavior.
type physicalGPUIdentifier interface {
	PhysicalGPUUUID() (string, error)
}

// newAutomaticGPUResourceLabeler generates inventory labels for automatically
// registered physical GPU resources.
func newAutomaticGPUResourceLabeler(
	devices []resource.Device,
	config *spec.Config,
	discovery spec.ResourceDiscovery,
) (Labeler, error) {
	labels := make(Labels)

	if len(devices) == 0 {
		return labels, nil
	}

	counts := make(map[spec.ResourceName]int)
	seen := make(map[string]struct{})

	var commonLabels Labels

	for i, gpu := range devices {
		migEnabled, err := gpu.IsMigEnabled()
		if err != nil {
			return nil, fmt.Errorf("failed to get MIG state for GPU %d: %w", i, err)
		}

		if migEnabled {
			return nil, fmt.Errorf(
				"automatic resource registration is not supported for MIG-enabled GPU at index %d",
				i,
			)
		}

		identifier, ok := gpu.(physicalGPUIdentifier)
		if !ok {
			return nil, fmt.Errorf(
				"GPU at index %d does not expose a physical GPU UUID",
				i,
			)
		}

		deviceID, err := identifier.PhysicalGPUUUID()
		if err != nil {
			return nil, fmt.Errorf("failed to get UUID for GPU %d: %w", i, err)
		}

		identity, err := gpuname.NormalizeGPUUUID(deviceID)
		if err != nil {
			return nil, fmt.Errorf("invalid GPU identity at index %d: %w", i, err)
		}

		if _, exists := seen[identity]; exists {
			return nil, fmt.Errorf("duplicate physical GPU UUID %q", deviceID)
		}

		seen[identity] = struct{}{}

		productName, err := gpu.GetName()
		if err != nil {
			return nil, fmt.Errorf("failed to get name for GPU %q: %w", deviceID, err)
		}

		resourceName, err := gpuname.Resolve(
			discovery.Strategy,
			discovery.ResourcePrefix,
			productName,
			deviceID,
		)
		if err != nil {
			return nil, fmt.Errorf(
				"failed to resolve resource name for GPU %q: %w",
				deviceID,
				err,
			)
		}

		counts[resourceName]++

		labeler, err := NewGPUResourceLabeler(config, gpu, 1)
		if err != nil {
			return nil, fmt.Errorf(
				"failed to construct legacy labels for GPU %q: %w",
				deviceID,
				err,
			)
		}

		deviceLabels, err := labeler.Labels()
		if err != nil {
			return nil, fmt.Errorf(
				"failed to generate legacy labels for GPU %q: %w",
				deviceID,
				err,
			)
		}

		if commonLabels == nil {
			commonLabels = make(Labels)

			for key, value := range deviceLabels {
				if len(content.IsLabelKey(key)) == 0 &&
					len(content.IsLabelValue(value)) == 0 {
					commonLabels[key] = value
				}
			}

			continue
		}

		// Retain only characteristics shared by every physical GPU.
		for key, value := range commonLabels {
			if actual, exists := deviceLabels[key]; !exists || actual != value {
				delete(commonLabels, key)
			}
		}
	}

	maps.Copy(labels, commonLabels)

	// This is physical inventory, not scheduler-visible free capacity.
	labels["nvidia.com/gpu.count"] = strconv.Itoa(len(devices))

	for resourceName, count := range counts {
		key, err := gpuPoolCountLabelKey(resourceName)
		if err != nil {
			return nil, err
		}

		if _, exists := labels[key]; exists {
			return nil, fmt.Errorf("GPU resource label collision for %q", key)
		}

		labels[key] = strconv.Itoa(count)
	}

	return labels, nil
}

// gpuPoolCountLabelKey returns a deterministic Kubernetes label key for
// reporting the physical device count of an automatically registered resource.
func gpuPoolCountLabelKey(resourceName spec.ResourceName) (string, error) {
	prefix, name := resourceName.Split()

	if prefix == "" || name == "" {
		return "", fmt.Errorf("invalid GPU resource name %q", resourceName)
	}

	labelName := gpuPoolLabelPrefix + name + gpuPoolCountSuffix

	if len(labelName) > maxLabelNameLength {
		digest := sha256.Sum256([]byte(resourceName))

		labelName = fmt.Sprintf(
			"%shash.%x%s",
			gpuPoolLabelPrefix,
			digest[:gpuPoolHashBytes],
			gpuPoolCountSuffix,
		)
	}

	key := prefix + "/" + labelName

	if errs := content.IsLabelKey(key); len(errs) != 0 {
		return "", fmt.Errorf(
			"invalid GPU resource label key %q: %s",
			key,
			strings.Join(errs, "; "),
		)
	}

	return key, nil
}
