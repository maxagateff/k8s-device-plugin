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

// automaticGPUResource describes a validated physical GPU registration.
type automaticGPUResource struct {
	deviceID     string
	productName  string
	resourceName spec.ResourceName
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
	models := make(gpuname.ModelRegistry)

	var commonLabels Labels

	for i, gpu := range devices {
		registration, err := resolveAutomaticGPUResource(
			gpu, i, discovery, seen,
		)
		if err != nil {
			return nil, err
		}

		if discovery.Strategy == spec.ResourceRegistrationStrategyModel {
			if err := models.Register(
				registration.resourceName,
				registration.productName,
			); err != nil {
				return nil, err
			}
		}

		counts[registration.resourceName]++

		deviceLabels, err := automaticGPULegacyLabels(
			config, gpu, registration.deviceID,
		)
		if err != nil {
			return nil, err
		}

		commonLabels = mergeAutomaticGPUCommonLabels(
			commonLabels, deviceLabels,
		)
	}

	maps.Copy(labels, commonLabels)

	// This is physical inventory, not scheduler-visible free capacity.
	labels["nvidia.com/gpu.count"] = strconv.Itoa(len(devices))

	if err := appendAutomaticGPUPoolLabels(labels, counts); err != nil {
		return nil, err
	}

	return labels, nil
}

// resolveAutomaticGPUResource validates a physical GPU and resolves
// its Kubernetes extended resource name.
func resolveAutomaticGPUResource(
	gpu resource.Device,
	index int,
	discovery spec.ResourceDiscovery,
	seen map[string]struct{},
) (automaticGPUResource, error) {
	migEnabled, err := gpu.IsMigEnabled()
	if err != nil {
		return automaticGPUResource{}, fmt.Errorf(
			"failed to get MIG state for GPU %d: %w",
			index, err,
		)
	}

	if migEnabled {
		return automaticGPUResource{}, fmt.Errorf(
			"automatic resource registration is not supported for MIG-enabled GPU at index %d",
			index,
		)
	}

	identifier, ok := gpu.(physicalGPUIdentifier)
	if !ok {
		return automaticGPUResource{}, fmt.Errorf(
			"GPU at index %d does not expose a physical GPU UUID",
			index,
		)
	}

	deviceID, err := identifier.PhysicalGPUUUID()
	if err != nil {
		return automaticGPUResource{}, fmt.Errorf(
			"failed to get UUID for GPU %d: %w",
			index, err,
		)
	}

	identity, err := gpuname.NormalizeGPUUUID(deviceID)
	if err != nil {
		return automaticGPUResource{}, fmt.Errorf(
			"invalid GPU identity at index %d: %w",
			index, err,
		)
	}

	if _, exists := seen[identity]; exists {
		return automaticGPUResource{}, fmt.Errorf(
			"duplicate physical GPU UUID %q",
			deviceID,
		)
	}

	seen[identity] = struct{}{}

	productName, err := gpu.GetName()
	if err != nil {
		return automaticGPUResource{}, fmt.Errorf(
			"failed to get name for GPU %q: %w",
			deviceID, err,
		)
	}

	resourceName, err := gpuname.Resolve(
		discovery.Strategy,
		discovery.ResourcePrefix,
		productName,
		deviceID,
	)
	if err != nil {
		return automaticGPUResource{}, fmt.Errorf(
			"failed to resolve resource name for GPU %q: %w",
			deviceID, err,
		)
	}

	return automaticGPUResource{
		deviceID:     deviceID,
		productName:  productName,
		resourceName: resourceName,
	}, nil
}

// automaticGPULegacyLabels generates the existing NVIDIA inventory labels
// for a single physical GPU.
func automaticGPULegacyLabels(
	config *spec.Config,
	gpu resource.Device,
	deviceID string,
) (Labels, error) {
	labeler, err := NewGPUResourceLabeler(config, gpu, 1)
	if err != nil {
		return nil, fmt.Errorf(
			"failed to construct legacy labels for GPU %q: %w",
			deviceID, err,
		)
	}

	labels, err := labeler.Labels()
	if err != nil {
		return nil, fmt.Errorf(
			"failed to generate legacy labels for GPU %q: %w",
			deviceID, err,
		)
	}

	return labels, nil
}

// mergeAutomaticGPUCommonLabels retains only valid inventory labels
// shared by every physical GPU.
func mergeAutomaticGPUCommonLabels(
	common Labels,
	current Labels,
) Labels {
	if common == nil {
		common = make(Labels)

		for key, value := range current {
			if len(content.IsLabelKey(key)) == 0 &&
				len(content.IsLabelValue(value)) == 0 {
				common[key] = value
			}
		}

		return common
	}

	for key, value := range common {
		if actual, exists := current[key]; !exists || actual != value {
			delete(common, key)
		}
	}

	return common
}

// appendAutomaticGPUPoolLabels adds the physical GPU count for each
// automatically registered resource.
func appendAutomaticGPUPoolLabels(
	labels Labels,
	counts map[spec.ResourceName]int,
) error {
	for resourceName, count := range counts {
		key, err := gpuPoolCountLabelKey(resourceName)
		if err != nil {
			return err
		}

		if _, exists := labels[key]; exists {
			return fmt.Errorf(
				"GPU resource label collision for %q",
				key,
			)
		}

		labels[key] = strconv.Itoa(count)
	}

	return nil
}

// gpuPoolCountLabelKey returns a deterministic Kubernetes label key for
// reporting the physical device count of an automatically registered resource.
func gpuPoolCountLabelKey(resourceName spec.ResourceName) (string, error) {
	prefix, name := resourceName.Split()

	if prefix == "" || name == "" {
		return "", fmt.Errorf(
			"invalid GPU resource name %q",
			resourceName,
		)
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
