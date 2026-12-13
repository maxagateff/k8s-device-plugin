// SPDX-License-Identifier: Apache-2.0

package rm

import (
	"strings"
	"testing"

	"github.com/NVIDIA/go-nvlib/pkg/nvlib/device"
	"github.com/NVIDIA/go-nvlib/pkg/nvlib/info"
	"github.com/NVIDIA/go-nvml/pkg/nvml"
	"github.com/stretchr/testify/require"
	pluginapi "k8s.io/kubelet/pkg/apis/deviceplugin/v1beta1"

	spec "github.com/maxagateff/k8s-device-plugin/api/config/v1"
)

const (
	registrationTestUUID0 = "GPU-c0a1bd7d-9471-1ea3-0e5d-fbaead894758"
	registrationTestUUID1 = "GPU-35ffa44f-1a60-5c7f-2a23-3d83825f230e"
	registrationTestUUID2 = "GPU-aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
)

type registrationTestDevice struct {
	device.Device

	name       string
	uuid       string
	minor      int
	memory     uint64
	migEnabled bool
}

var _ device.Device = (*registrationTestDevice)(nil)

func (d *registrationTestDevice) GetName() (string, nvml.Return) {
	return d.name, nvml.SUCCESS
}

func (d *registrationTestDevice) GetUUID() (string, nvml.Return) {
	return d.uuid, nvml.SUCCESS
}

func (d *registrationTestDevice) GetMinorNumber() (int, nvml.Return) {
	return d.minor, nvml.SUCCESS
}

func (d *registrationTestDevice) GetPciInfo() (nvml.PciInfo, nvml.Return) {
	return nvml.PciInfo{}, nvml.SUCCESS
}

func (d *registrationTestDevice) GetMemoryInfo() (nvml.Memory, nvml.Return) {
	return nvml.Memory{Total: d.memory}, nvml.SUCCESS
}

func (d *registrationTestDevice) GetCudaComputeCapability() (int, int, nvml.Return) {
	return 8, 6, nvml.SUCCESS
}

func (d *registrationTestDevice) IsMigEnabled() (bool, error) {
	return d.migEnabled, nil
}

type registrationTestDeviceLibrary struct {
	device.Interface

	devices []device.Device
}

var _ device.Interface = (*registrationTestDeviceLibrary)(nil)

func (l *registrationTestDeviceLibrary) VisitDevices(
	visit func(int, device.Device) error,
) error {
	for i, gpu := range l.devices {
		if err := visit(i, gpu); err != nil {
			return err
		}
	}

	return nil
}

func newRegistrationTestConfig(t *testing.T) *spec.Config {
	t.Helper()

	migStrategy := spec.MigStrategyNone

	config := &spec.Config{
		Version: spec.Version,
	}

	config.Flags.MigStrategy = &migStrategy

	require.NoError(t, config.Resources.AddGPUResource("*", "gpu"))

	return config
}

func newRegistrationTestDeviceLibrary() *registrationTestDeviceLibrary {
	return &registrationTestDeviceLibrary{
		devices: []device.Device{
			&registrationTestDevice{
				name:   "NVIDIA GeForce RTX 3060 Ti",
				uuid:   registrationTestUUID0,
				minor:  0,
				memory: 8 * 1024 * 1024 * 1024,
			},
			&registrationTestDevice{
				name:   "NVIDIA B200",
				uuid:   registrationTestUUID1,
				minor:  1,
				memory: 180 * 1024 * 1024 * 1024,
			},
			&registrationTestDevice{
				name:   "NVIDIA B200",
				uuid:   registrationTestUUID2,
				minor:  2,
				memory: 180 * 1024 * 1024 * 1024,
			},
		},
	}
}

func TestDeviceMapResourceRegistration(t *testing.T) {
	testCases := []struct {
		description  string
		registration gpuResourceRegistration
		expected     map[spec.ResourceName][]string
	}{
		{
			description: "default upstream registration",
			expected: map[spec.ResourceName][]string{
				"nvidia.com/gpu": {
					registrationTestUUID0,
					registrationTestUUID1,
					registrationTestUUID2,
				},
			},
		},
		{
			description: "explicit generic registration",
			registration: gpuResourceRegistration{
				strategy: spec.ResourceRegistrationStrategyGeneric,
			},
			expected: map[spec.ResourceName][]string{
				"nvidia.com/gpu": {
					registrationTestUUID0,
					registrationTestUUID1,
					registrationTestUUID2,
				},
			},
		},
		{
			description: "model registration",
			registration: gpuResourceRegistration{
				strategy: spec.ResourceRegistrationStrategyModel,
				prefix:   "gpu.local",
			},
			expected: map[spec.ResourceName][]string{
				"gpu.local/rtx-3060-ti": {
					registrationTestUUID0,
				},
				"gpu.local/b200": {
					registrationTestUUID1,
					registrationTestUUID2,
				},
			},
		},
		{
			description: "UUID registration",
			registration: gpuResourceRegistration{
				strategy: spec.ResourceRegistrationStrategyUUID,
				prefix:   "gpu.local",
			},
			expected: map[spec.ResourceName][]string{
				spec.ResourceName("gpu.local/" + strings.ToLower(registrationTestUUID0)): {
					registrationTestUUID0,
				},
				spec.ResourceName("gpu.local/" + strings.ToLower(registrationTestUUID1)): {
					registrationTestUUID1,
				},
				spec.ResourceName("gpu.local/" + strings.ToLower(registrationTestUUID2)): {
					registrationTestUUID2,
				},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.description, func(t *testing.T) {
			devices, err := newDeviceMap(
				newRegistrationTestDeviceLibrary(),
				newRegistrationTestConfig(t),
				info.PlatformNVML,
				tc.registration,
			)

			require.NoError(t, err)
			require.Len(t, devices, len(tc.expected))

			seen := make(map[string]struct{})

			for resourceName, expectedIDs := range tc.expected {
				resourceDevices, exists := devices[resourceName]

				require.True(t, exists)
				require.ElementsMatch(t, expectedIDs, resourceDevices.GetIDs())

				for id, gpu := range resourceDevices {
					require.Equal(t, id, gpu.ID)
					require.Equal(t, pluginapi.Healthy, gpu.Health)
					require.NotEmpty(t, gpu.Paths)
					require.NotZero(t, gpu.TotalMemory)
					require.Zero(t, gpu.Replicas)

					_, duplicate := seen[id]
					require.False(t, duplicate, "duplicate GPU %q", id)

					seen[id] = struct{}{}
				}
			}

			require.Len(t, seen, 3)
		})
	}
}

func TestDeviceMapRegistrationRejectsDuplicateUUID(t *testing.T) {
	for _, strategy := range []spec.ResourceRegistrationStrategy{
		spec.ResourceRegistrationStrategyModel,
		spec.ResourceRegistrationStrategyUUID,
	} {
		t.Run(string(strategy), func(t *testing.T) {
			library := newRegistrationTestDeviceLibrary()

			library.devices = append(
				library.devices,
				&registrationTestDevice{
					name:   "NVIDIA H100 PCIe",
					uuid:   strings.ToUpper(registrationTestUUID0),
					minor:  3,
					memory: 80 * 1024 * 1024 * 1024,
				},
			)

			devices, err := newDeviceMap(
				library,
				newRegistrationTestConfig(t),
				info.PlatformNVML,
				gpuResourceRegistration{
					strategy: strategy,
					prefix:   "gpu.local",
				},
			)

			require.ErrorContains(t, err, "duplicate physical GPU UUID")
			require.Nil(t, devices)
		})
	}
}

func TestDeviceMapRegistrationRejectsMIGEnabledGPU(t *testing.T) {
	library := newRegistrationTestDeviceLibrary()

	library.devices = append(
		library.devices,
		&registrationTestDevice{
			name:       "NVIDIA B200",
			uuid:       "GPU-bbbbbbbb-cccc-dddd-eeee-ffffffffffff",
			migEnabled: true,
		},
	)

	devices, err := newDeviceMap(
		library,
		newRegistrationTestConfig(t),
		info.PlatformNVML,
		gpuResourceRegistration{
			strategy: spec.ResourceRegistrationStrategyModel,
			prefix:   "gpu.local",
		},
	)

	require.ErrorContains(t, err, "MIG-enabled GPU")
	require.Nil(t, devices)
}

func TestDeviceMapRegistrationValidation(t *testing.T) {
	testCases := []struct {
		description   string
		platform      info.Platform
		prefix        string
		migStrategy   string
		timeSlicing   bool
		mps           bool
		expectedError string
	}{
		{
			description:   "WSL",
			platform:      info.PlatformWSL,
			prefix:        "gpu.local",
			migStrategy:   spec.MigStrategyNone,
			expectedError: "not supported on platform",
		},
		{
			description:   "Tegra",
			platform:      info.PlatformTegra,
			prefix:        "gpu.local",
			migStrategy:   spec.MigStrategyNone,
			expectedError: "not supported on platform",
		},
		{
			description:   "MIG single",
			platform:      info.PlatformNVML,
			prefix:        "gpu.local",
			migStrategy:   spec.MigStrategySingle,
			expectedError: "requires migStrategy=none",
		},
		{
			description:   "MIG mixed",
			platform:      info.PlatformNVML,
			prefix:        "gpu.local",
			migStrategy:   spec.MigStrategyMixed,
			expectedError: "requires migStrategy=none",
		},
		{
			description:   "time slicing",
			platform:      info.PlatformNVML,
			prefix:        "gpu.local",
			migStrategy:   spec.MigStrategyNone,
			timeSlicing:   true,
			expectedError: "does not support shared resources",
		},
		{
			description:   "MPS",
			platform:      info.PlatformNVML,
			prefix:        "gpu.local",
			migStrategy:   spec.MigStrategyNone,
			mps:           true,
			expectedError: "does not support shared resources",
		},
		{
			description:   "invalid resource prefix",
			platform:      info.PlatformNVML,
			prefix:        "GPU.LOCAL",
			migStrategy:   spec.MigStrategyNone,
			expectedError: "invalid GPU registration prefix",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.description, func(t *testing.T) {
			config := newRegistrationTestConfig(t)
			config.Flags.MigStrategy = &tc.migStrategy

			replicatedResources := spec.ReplicatedResources{
				Resources: []spec.ReplicatedResource{
					{
						Name:     "nvidia.com/gpu",
						Replicas: 2,
						Devices: spec.ReplicatedDevices{
							All: true,
						},
					},
				},
			}

			if tc.timeSlicing {
				config.Sharing.TimeSlicing = replicatedResources
			}

			if tc.mps {
				config.Sharing.MPS = &replicatedResources
			}

			devices, err := newDeviceMap(
				newRegistrationTestDeviceLibrary(),
				config,
				tc.platform,
				gpuResourceRegistration{
					strategy: spec.ResourceRegistrationStrategyModel,
					prefix:   tc.prefix,
				},
			)

			require.ErrorContains(t, err, tc.expectedError)
			require.Nil(t, devices)
		})
	}
}

func TestNewDeviceMapWithDiscoveryConfig(t *testing.T) {
	testCases := []struct {
		description string
		discovery   *spec.ResourceDiscovery
		expected    map[spec.ResourceName][]string
	}{
		{
			description: "default upstream configuration",
			expected: map[spec.ResourceName][]string{
				"nvidia.com/gpu": {
					registrationTestUUID0,
					registrationTestUUID1,
					registrationTestUUID2,
				},
			},
		},
		{
			description: "automatic model registration",
			discovery: &spec.ResourceDiscovery{
				Strategy:       spec.ResourceRegistrationStrategyModel,
				ResourcePrefix: "gpu.example.com",
			},
			expected: map[spec.ResourceName][]string{
				"gpu.example.com/rtx-3060-ti": {
					registrationTestUUID0,
				},
				"gpu.example.com/b200": {
					registrationTestUUID1,
					registrationTestUUID2,
				},
			},
		},
		{
			description: "automatic UUID registration",
			discovery: &spec.ResourceDiscovery{
				Strategy:       spec.ResourceRegistrationStrategyUUID,
				ResourcePrefix: "gpu.example.com",
			},
			expected: map[spec.ResourceName][]string{
				spec.ResourceName("gpu.example.com/" + strings.ToLower(registrationTestUUID0)): {
					registrationTestUUID0,
				},
				spec.ResourceName("gpu.example.com/" + strings.ToLower(registrationTestUUID1)): {
					registrationTestUUID1,
				},
				spec.ResourceName("gpu.example.com/" + strings.ToLower(registrationTestUUID2)): {
					registrationTestUUID2,
				},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.description, func(t *testing.T) {
			config := newRegistrationTestConfig(t)

			config.Resources.GPUs = nil
			config.Resources.Discovery = tc.discovery

			library := newRegistrationTestDeviceLibrary()

			err := AddDefaultResourcesToConfig(
				nil,
				nil,
				library,
				config,
			)

			require.NoError(t, err)

			devices, err := NewDeviceMap(
				library,
				config,
				info.PlatformNVML,
			)

			require.NoError(t, err)
			require.Len(t, devices, len(tc.expected))

			for name, expectedIDs := range tc.expected {
				resourceDevices, exists := devices[name]

				require.True(t, exists)
				require.ElementsMatch(
					t,
					expectedIDs,
					resourceDevices.GetIDs(),
				)
			}

			if tc.discovery != nil {
				require.Empty(t, config.Resources.GPUs)
				require.NotContains(t, devices, spec.ResourceName("nvidia.com/gpu"))
			}
		})
	}
}

func TestNewDeviceMapRejectsInvalidDiscoveryConfig(t *testing.T) {
	config := newRegistrationTestConfig(t)

	config.Resources.GPUs = nil
	config.Resources.Discovery = &spec.ResourceDiscovery{
		Strategy: spec.ResourceRegistrationStrategyModel,
	}

	devices, err := NewDeviceMap(
		newRegistrationTestDeviceLibrary(),
		config,
		info.PlatformNVML,
	)

	require.ErrorContains(t, err, "resourcePrefix is required")
	require.Nil(t, devices)
}

func TestNewTegraResourceManagersRejectsAutomaticRegistration(t *testing.T) {
	for _, strategy := range []spec.ResourceRegistrationStrategy{
		spec.ResourceRegistrationStrategyModel,
		spec.ResourceRegistrationStrategyUUID,
	} {
		t.Run(string(strategy), func(t *testing.T) {
			config := newRegistrationTestConfig(t)

			config.Resources.GPUs = nil
			config.Resources.Discovery = &spec.ResourceDiscovery{
				Strategy:       strategy,
				ResourcePrefix: "gpu.example.com",
			}

			managers, err := NewTegraResourceManagers(config)

			require.ErrorContains(t, err, "not supported on Tegra")
			require.Nil(t, managers)
		})
	}
}

func TestDeviceMapRegistrationModelCollision(t *testing.T) {
	for _, strategy := range []spec.ResourceRegistrationStrategy{
		spec.ResourceRegistrationStrategyModel,
		spec.ResourceRegistrationStrategyUUID,
	} {
		t.Run(string(strategy), func(t *testing.T) {
			library := newRegistrationTestDeviceLibrary()
			library.devices = library.devices[:2]

			library.devices[0].(*registrationTestDevice).name = "NVIDIA A-B"
			library.devices[1].(*registrationTestDevice).name = "NVIDIA A B"

			devices, err := newDeviceMap(
				library,
				newRegistrationTestConfig(t),
				info.PlatformNVML,
				gpuResourceRegistration{
					strategy: strategy,
					prefix:   "gpu.example.com",
				},
			)

			if strategy == spec.ResourceRegistrationStrategyModel {
				require.ErrorContains(t, err, "GPU model name collision")
				require.Nil(t, devices)
				return
			}

			require.NoError(t, err)
			require.Len(t, devices, 2)
		})
	}
}
