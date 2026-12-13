// SPDX-License-Identifier: Apache-2.0

package lm

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/api/validate/content"

	spec "github.com/maxagateff/k8s-device-plugin/api/config/v1"
	"github.com/maxagateff/k8s-device-plugin/internal/resource"
	rt "github.com/maxagateff/k8s-device-plugin/internal/resource/testing"
)

const (
	discoveryTestUUID0 = "GPU-c0a1bd7d-9471-1ea3-0e5d-fbaead894758"
	discoveryTestUUID1 = "GPU-35ffa44f-1a60-5c7f-2a23-3d83825f230e"
	discoveryTestUUID2 = "GPU-aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
)

type discoveryTestDevice struct {
	resource.Device

	uuid string
}

func (d discoveryTestDevice) PhysicalGPUUUID() (string, error) {
	return d.uuid, nil
}

func newDiscoveryTestDevice(
	name string,
	uuid string,
	memory uint64,
	architecture string,
	major int,
	minor int,
	migEnabled bool,
) resource.Device {
	device := rt.NewDeviceMock(migEnabled)

	device.GetNameFunc = func() (string, error) {
		return name, nil
	}

	device.GetTotalMemoryMiBFunc = func() (uint64, error) {
		return memory, nil
	}

	device.GetArchitectureFunc = func() (string, error) {
		return architecture, nil
	}

	device.GetCudaComputeCapabilityFunc = func() (int, int, error) {
		return major, minor, nil
	}

	return discoveryTestDevice{
		Device: device,
		uuid:   uuid,
	}
}

func newDiscoveryTestConfig(strategy spec.ResourceRegistrationStrategy) *spec.Config {
	migStrategy := spec.MigStrategyNone

	config := &spec.Config{
		Version: spec.Version,
	}

	config.Flags.MigStrategy = &migStrategy

	if strategy != spec.ResourceRegistrationStrategyGeneric {
		config.Resources.Discovery = &spec.ResourceDiscovery{
			Strategy:       strategy,
			ResourcePrefix: "gpu.example.com",
		}
	}

	return config
}

func TestAutomaticGPUResourceLabelsByModel(t *testing.T) {
	first := newDiscoveryTestDevice(
		"NVIDIA B200", discoveryTestUUID0,
		180*1024, "Blackwell", 10, 0, false,
	)

	second := newDiscoveryTestDevice(
		"NVIDIA B200", discoveryTestUUID1,
		180*1024, "Blackwell", 10, 0, false,
	)

	manager := rt.NewManagerMockWithDevices(first, second)

	labeler, err := NewResourceLabeler(
		manager,
		newDiscoveryTestConfig(spec.ResourceRegistrationStrategyModel),
	)

	require.NoError(t, err)

	labels, err := labeler.Labels()
	require.NoError(t, err)

	require.Equal(t, Labels{
		"nvidia.com/gpu.count":                "2",
		"nvidia.com/gpu.product":              "NVIDIA-B200",
		"nvidia.com/gpu.memory":               "184320",
		"nvidia.com/gpu.family":               "blackwell",
		"nvidia.com/gpu.compute.major":        "10",
		"nvidia.com/gpu.compute.minor":        "0",
		"nvidia.com/gpu.replicas":             "1",
		"nvidia.com/gpu.sharing-strategy":     "none",
		"gpu.example.com/gpu-pool.b200.count": "2",
	}, labels)
}

func TestAutomaticGPUResourceLabelsHeterogeneousNode(t *testing.T) {
	b200 := newDiscoveryTestDevice(
		"NVIDIA B200", discoveryTestUUID0,
		180*1024, "Blackwell", 10, 0, false,
	)

	rtx := newDiscoveryTestDevice(
		"NVIDIA GeForce RTX 3060 Ti", discoveryTestUUID1,
		8192, "Ampere", 8, 6, false,
	)

	config := newDiscoveryTestConfig(spec.ResourceRegistrationStrategyModel)

	manager := rt.NewManagerMockWithDevices(b200, rtx)

	labeler, err := NewResourceLabeler(manager, config)
	require.NoError(t, err)

	labels, err := labeler.Labels()
	require.NoError(t, err)

	require.Equal(t, "2", labels["nvidia.com/gpu.count"])
	require.Equal(t, "1", labels["gpu.example.com/gpu-pool.b200.count"])
	require.Equal(t, "1", labels["gpu.example.com/gpu-pool.rtx-3060-ti.count"])

	require.NotContains(t, labels, "nvidia.com/gpu.product")
	require.NotContains(t, labels, "nvidia.com/gpu.memory")
	require.NotContains(t, labels, "nvidia.com/gpu.family")
	require.NotContains(t, labels, "nvidia.com/gpu.compute.major")
	require.NotContains(t, labels, "nvidia.com/gpu.compute.minor")

	require.Equal(t, "1", labels["nvidia.com/gpu.replicas"])
	require.Equal(t, "none", labels["nvidia.com/gpu.sharing-strategy"])

	reversed := rt.NewManagerMockWithDevices(rtx, b200)

	reversedLabeler, err := NewResourceLabeler(reversed, config)
	require.NoError(t, err)

	reversedLabels, err := reversedLabeler.Labels()
	require.NoError(t, err)

	require.Equal(t, labels, reversedLabels)
}

func TestAutomaticGPUResourceLabelsByUUID(t *testing.T) {
	first := newDiscoveryTestDevice(
		"NVIDIA B200", discoveryTestUUID0,
		180*1024, "Blackwell", 10, 0, false,
	)

	second := newDiscoveryTestDevice(
		"NVIDIA B200", discoveryTestUUID1,
		180*1024, "Blackwell", 10, 0, false,
	)

	manager := rt.NewManagerMockWithDevices(first, second)

	labeler, err := NewResourceLabeler(
		manager,
		newDiscoveryTestConfig(spec.ResourceRegistrationStrategyUUID),
	)

	require.NoError(t, err)

	labels, err := labeler.Labels()
	require.NoError(t, err)

	for _, id := range []string{discoveryTestUUID0, discoveryTestUUID1} {
		key := "gpu.example.com/gpu-pool." + strings.ToLower(id) + ".count"

		require.Equal(t, "1", labels[key])
	}

	require.Equal(t, "2", labels["nvidia.com/gpu.count"])
	require.NotContains(t, labels, "gpu.example.com/gpu-pool.b200.count")
}

func TestAutomaticGPUResourceLabelsRejectInvalidDevices(t *testing.T) {
	valid := newDiscoveryTestDevice(
		"NVIDIA B200", discoveryTestUUID0,
		180*1024, "Blackwell", 10, 0, false,
	)

	testCases := []struct {
		description   string
		device        resource.Device
		expectedError string
	}{
		{
			description: "duplicate physical GPU",
			device: newDiscoveryTestDevice(
				"NVIDIA B200", strings.ToUpper(discoveryTestUUID0),
				180*1024, "Blackwell", 10, 0, false,
			),
			expectedError: "duplicate physical GPU UUID",
		},
		{
			description: "MIG-enabled GPU",
			device: newDiscoveryTestDevice(
				"NVIDIA B200", discoveryTestUUID2,
				180*1024, "Blackwell", 10, 0, true,
			),
			expectedError: "MIG-enabled GPU",
		},
		{
			description: "invalid GPU UUID",
			device: newDiscoveryTestDevice(
				"NVIDIA B200", "0",
				180*1024, "Blackwell", 10, 0, false,
			),
			expectedError: "invalid GPU identity",
		},
		{
			description:   "unsupported physical GPU identity",
			device:        rt.NewFullGPU(),
			expectedError: "does not expose a physical GPU UUID",
		},
		{
			description: "ambiguous GPU model name",
			device: newDiscoveryTestDevice(
				"NVIDIA-B200", discoveryTestUUID2,
				180*1024, "Blackwell", 10, 0, false,
			),
			expectedError: "GPU model name collision",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.description, func(t *testing.T) {
			manager := rt.NewManagerMockWithDevices(valid, tc.device)

			labeler, err := NewResourceLabeler(
				manager,
				newDiscoveryTestConfig(spec.ResourceRegistrationStrategyModel),
			)

			require.ErrorContains(t, err, tc.expectedError)
			require.Nil(t, labeler)
		})
	}
}

func TestAutomaticGPUResourceLabelsEmptyNode(t *testing.T) {
	manager := rt.NewManagerMockWithDevices()

	labeler, err := NewResourceLabeler(
		manager,
		newDiscoveryTestConfig(spec.ResourceRegistrationStrategyModel),
	)

	require.NoError(t, err)

	labels, err := labeler.Labels()
	require.NoError(t, err)
	require.Empty(t, labels)
}

func TestGPUResourceLabelsGenericCompatibility(t *testing.T) {
	manager := rt.NewManagerMockWithDevices(rt.NewFullGPU())

	labeler, err := NewResourceLabeler(
		manager,
		newDiscoveryTestConfig(spec.ResourceRegistrationStrategyGeneric),
	)

	require.NoError(t, err)

	labels, err := labeler.Labels()
	require.NoError(t, err)

	require.Equal(t, Labels{
		"nvidia.com/gpu.count":            "1",
		"nvidia.com/gpu.product":          "MOCKMODEL",
		"nvidia.com/gpu.memory":           "300",
		"nvidia.com/gpu.family":           "ampere",
		"nvidia.com/gpu.compute.major":    "8",
		"nvidia.com/gpu.compute.minor":    "0",
		"nvidia.com/gpu.replicas":         "1",
		"nvidia.com/gpu.sharing-strategy": "none",
	}, labels)
}

func TestGPUPoolCountLabelKey(t *testing.T) {
	testCases := []struct {
		resource spec.ResourceName
		expected string
	}{
		{
			resource: "gpu.example.com/b200",
			expected: "gpu.example.com/gpu-pool.b200.count",
		},
		{
			resource: "gpu.example.com/rtx-3060-ti",
			expected: "gpu.example.com/gpu-pool.rtx-3060-ti.count",
		},
		{
			resource: "gpu.example.com/gpu-c0a1bd7d-9471-1ea3-0e5d-fbaead894758",
			expected: "gpu.example.com/gpu-pool.gpu-c0a1bd7d-9471-1ea3-0e5d-fbaead894758.count",
		},
	}

	for _, tc := range testCases {
		t.Run(string(tc.resource), func(t *testing.T) {
			key, err := gpuPoolCountLabelKey(tc.resource)

			require.NoError(t, err)
			require.Equal(t, tc.expected, key)
			require.Empty(t, content.IsLabelKey(key))
		})
	}
}

func TestGPUPoolCountLabelKeyLongNames(t *testing.T) {
	first := spec.ResourceName(
		"gpu.example.com/" + strings.Repeat("a", 63),
	)

	second := spec.ResourceName(
		"gpu.example.com/" + strings.Repeat("a", 62) + "b",
	)

	firstKey, err := gpuPoolCountLabelKey(first)
	require.NoError(t, err)

	repeatedKey, err := gpuPoolCountLabelKey(first)
	require.NoError(t, err)

	secondKey, err := gpuPoolCountLabelKey(second)
	require.NoError(t, err)

	require.Equal(t, firstKey, repeatedKey)
	require.NotEqual(t, firstKey, secondKey)

	for _, key := range []string{firstKey, secondKey} {
		require.Empty(t, content.IsLabelKey(key))
		require.True(t, strings.HasPrefix(key, "gpu.example.com/gpu-pool.hash."))
		require.True(t, strings.HasSuffix(key, ".count"))
	}
}
func TestMergeAutomaticGPUCommonLabels(t *testing.T) {
	first := Labels{
		"nvidia.com/gpu.product": "NVIDIA-B200",
		"nvidia.com/gpu.memory":  "184320",
		"nvidia.com/gpu.count":   "1",
		"invalid/key/name":       "invalid",
		"nvidia.com/invalid":     "invalid value",
	}

	second := Labels{
		"nvidia.com/gpu.product": "NVIDIA-H100",
		"nvidia.com/gpu.memory":  "81920",
		"nvidia.com/gpu.count":   "1",
	}

	common := mergeAutomaticGPUCommonLabels(nil, first)

	require.NotContains(t, common, "invalid/key/name")
	require.NotContains(t, common, "nvidia.com/invalid")

	common = mergeAutomaticGPUCommonLabels(common, second)

	require.Equal(t, Labels{
		"nvidia.com/gpu.count": "1",
	}, common)

	require.Equal(t, "NVIDIA-B200", first["nvidia.com/gpu.product"])
}

func TestMergeAutomaticGPUCommonLabelsEmptyIntersection(t *testing.T) {
	common := mergeAutomaticGPUCommonLabels(nil, Labels{
		"nvidia.com/gpu.product": "NVIDIA-B200",
	})

	common = mergeAutomaticGPUCommonLabels(common, Labels{
		"nvidia.com/gpu.product": "NVIDIA-H100",
	})

	require.NotNil(t, common)
	require.Empty(t, common)

	common = mergeAutomaticGPUCommonLabels(common, Labels{
		"nvidia.com/gpu.product": "NVIDIA-B200",
	})

	require.Empty(t, common)
}

func TestAppendAutomaticGPUPoolLabels(t *testing.T) {
	labels := make(Labels)

	counts := map[spec.ResourceName]int{
		"gpu.example.com/b200":        2,
		"gpu.example.com/rtx-3060-ti": 1,
	}

	require.NoError(t, appendAutomaticGPUPoolLabels(labels, counts))

	require.Equal(t, Labels{
		"gpu.example.com/gpu-pool.b200.count":        "2",
		"gpu.example.com/gpu-pool.rtx-3060-ti.count": "1",
	}, labels)
}

func TestAppendAutomaticGPUPoolLabelsRejectsCollision(t *testing.T) {
	labels := Labels{
		"gpu.example.com/gpu-pool.b200.count": "1",
	}

	counts := map[spec.ResourceName]int{
		"gpu.example.com/b200": 2,
	}

	err := appendAutomaticGPUPoolLabels(labels, counts)

	require.ErrorContains(t, err, "GPU resource label collision")
	require.Equal(t, "1", labels["gpu.example.com/gpu-pool.b200.count"])
}
