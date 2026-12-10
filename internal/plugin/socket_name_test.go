// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	pluginapi "k8s.io/kubelet/pkg/apis/deviceplugin/v1beta1"

	spec "github.com/maxagateff/k8s-device-plugin/api/config/v1"
	"github.com/maxagateff/k8s-device-plugin/internal/rm"
)

func TestGetPluginNameExtendedResources(t *testing.T) {
	testCases := []struct {
		description string
		resource    spec.ResourceName
		expected    string
	}{
		{
			description: "legacy GPU",
			resource:    "nvidia.com/gpu",
			expected:    "nvidia-gpu",
		},
		{
			description: "legacy MIG",
			resource:    "nvidia.com/mig-1g.10gb",
			expected:    "nvidia-mig-1g.10gb",
		},
		{
			description: "legacy shared GPU",
			resource:    "nvidia.com/gpu.shared",
			expected:    "nvidia-gpu.shared",
		},
		{
			description: "custom resource domain",
			resource:    "gpu.local/gpu",
			expected:    "nvidia.ext-078369038753bd667adbd4b5ab17e1cf",
		},
		{
			description: "different resource domain",
			resource:    "gpu.example.com/gpu",
			expected:    "nvidia.ext-b5481f3ab2b14faee86a48f60d116da9",
		},
		{
			description: "physical GPU UUID",
			resource:    "gpu.local/gpu-c0a1bd7d-9471-1ea3-0e5d-fbaead894758",
			expected:    "nvidia.ext-69a8053644173a05d8f7bedbe119a7e7",
		},
		{
			description: "oversized legacy socket name",
			resource:    spec.ResourceName("nvidia.com/" + strings.Repeat("a", 55)),
			expected:    "nvidia.ext-2d5d86f26ac5ef699f30cf506227733b",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.description, func(t *testing.T) {
			require.Equal(t, tc.expected, getPluginName(tc.resource))
			require.Equal(t, tc.expected, getPluginName(tc.resource))
		})
	}
}

func TestGetPluginSocketPathLength(t *testing.T) {
	testCases := []struct {
		description string
		resource    spec.ResourceName
		expectedLen int
	}{
		{
			description: "legacy socket at pathname limit",
			resource:    spec.ResourceName("nvidia.com/" + strings.Repeat("a", 54)),
			expectedLen: 107,
		},
		{
			description: "legacy socket exceeding pathname limit",
			resource:    spec.ResourceName("nvidia.com/" + strings.Repeat("a", 55)),
			expectedLen: 89,
		},
		{
			description: "maximum resource name length",
			resource:    spec.ResourceName("gpu.local/" + strings.Repeat("a", 63)),
			expectedLen: 89,
		},
		{
			description: "long resource domain",
			resource: spec.ResourceName(
				strings.Repeat("a", 60) + "." +
					strings.Repeat("b", 60) + "." +
					strings.Repeat("c", 60) + "." +
					strings.Repeat("d", 61) + "/" +
					strings.Repeat("e", 63),
			),
			expectedLen: 89,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.description, func(t *testing.T) {
			socket := getPluginSocketPath(tc.resource, "3f9a1c07")

			require.Len(t, socket, tc.expectedLen)
			require.LessOrEqual(t, len(socket), maxUnixSocketPathBytes)
			require.Equal(t, filepath.Clean(pluginapi.DevicePluginPath), filepath.Dir(socket))
			require.True(t, strings.HasSuffix(socket, "-3f9a1c07.sock"))
		})
	}
}

func TestGetPluginSocketPathResourceIsolation(t *testing.T) {
	resources := []spec.ResourceName{
		"nvidia.com/gpu",
		"gpu.local/gpu",
		"gpu.example.com/gpu",
		"gpu.local/b200",
		"gpu.local/h100-pcie",
		"gpu.local/gpu-c0a1bd7d-9471-1ea3-0e5d-fbaead894758",
		"gpu.local/gpu-35ffa44f-1a60-5c7f-2a23-3d83825f230e",
	}

	sockets := make(map[string]spec.ResourceName)

	for _, resource := range resources {
		socket := getPluginSocketPath(resource, "3f9a1c07")

		previous, exists := sockets[socket]
		require.False(t, exists, "socket collision between %q and %q", previous, resource)

		sockets[socket] = resource
	}
}

func TestGetPluginSocketPathSessionIsolation(t *testing.T) {
	resource := spec.ResourceName("gpu.local/b200")

	first := getPluginSocketPath(resource, "3f9a1c07")
	second := getPluginSocketPath(resource, "e81b4f3a")
	repeated := getPluginSocketPath(resource, "3f9a1c07")

	require.NotEqual(t, first, second)
	require.Equal(t, first, repeated)
}

func TestRemoveStaleSocketsExtendedResources(t *testing.T) {
	dir, err := os.MkdirTemp("", "dp")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	resource := spec.ResourceName("gpu.local/gpu")
	otherResource := spec.ResourceName("gpu.example.com/gpu")
	legacyResource := spec.ResourceName("nvidia.com/gpu")

	stale := filepath.Base(
		getPluginSocketPath(resource, "a1b2c3d4"),
	)
	live := filepath.Base(
		getPluginSocketPath(resource, "e81b4f3a"),
	)
	other := filepath.Base(
		getPluginSocketPath(otherResource, "a1b2c3d4"),
	)
	legacy := filepath.Base(
		getPluginSocketPath(legacyResource, "a1b2c3d4"),
	)

	createSocket(t, filepath.Join(dir, stale), false)
	createSocket(t, filepath.Join(dir, live), true)
	createSocket(t, filepath.Join(dir, other), false)
	createSocket(t, filepath.Join(dir, legacy), false)

	plugin := nvidiaDevicePlugin{
		socket: filepath.Join(
			dir,
			filepath.Base(getPluginSocketPath(resource, "3f9a1c07")),
		),
		rm: &rm.ResourceManagerMock{
			ResourceFunc: func() spec.ResourceName {
				return resource
			},
		},
	}

	plugin.removeStaleSockets()

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)

	var remaining []string
	for _, entry := range entries {
		remaining = append(remaining, entry.Name())
	}

	require.ElementsMatch(t, []string{live, other, legacy}, remaining)
}
