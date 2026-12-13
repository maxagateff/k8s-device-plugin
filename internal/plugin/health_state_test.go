// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	pluginapi "k8s.io/kubelet/pkg/apis/deviceplugin/v1beta1"

	spec "github.com/maxagateff/k8s-device-plugin/api/config/v1"
	"github.com/maxagateff/k8s-device-plugin/internal/rm"
)

func TestDeviceHealthStateSnapshot(t *testing.T) {
	state := newDeviceHealthState()

	devices := []*pluginapi.Device{
		{
			ID:     "gpu0",
			Health: pluginapi.Healthy,
		},
		{
			ID:     "gpu1",
			Health: pluginapi.Healthy,
		},
	}

	first, changed := state.snapshot(devices)

	state.markUnhealthy("gpu0")

	select {
	case <-changed:
	default:
		t.Fatal("health notification was not delivered")
	}

	second, _ := state.snapshot(devices)

	require.Equal(t, pluginapi.Healthy, first[0].Health)
	require.Equal(t, pluginapi.Healthy, devices[0].Health)
	require.Equal(t, pluginapi.Unhealthy, second[0].Health)
	require.Equal(t, pluginapi.Healthy, second[1].Health)
}

func TestDeviceHealthStateBroadcast(t *testing.T) {
	state := newDeviceHealthState()

	_, first := state.snapshot(nil)
	_, second := state.snapshot(nil)

	state.markUnhealthy("gpu0")

	for _, changed := range []<-chan struct{}{first, second} {
		select {
		case <-changed:
		default:
			t.Fatal("watcher did not receive notification")
		}
	}
}

func TestDeviceHealthStateDuplicateUpdate(t *testing.T) {
	state := newDeviceHealthState()

	state.markUnhealthy("gpu0")

	_, changed := state.snapshot(nil)

	state.markUnhealthy("gpu0")

	select {
	case <-changed:
		t.Fatal("duplicate health update triggered notification")
	default:
	}
}

func TestHealthMonitoringFailurePolicy(t *testing.T) {
	testCases := []struct {
		name       string
		failClosed bool
	}{
		{
			name:       "generic",
			failClosed: false,
		},
		{
			name:       "automatic",
			failClosed: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			plugin := &nvidiaDevicePlugin{
				rm: &rm.ResourceManagerMock{
					ResourceFunc: func() spec.ResourceName {
						return "gpu.example.com/test"
					},
					DevicesFunc: func() rm.Devices {
						return rm.Devices{
							"gpu0": {
								Device: pluginapi.Device{
									ID:     "gpu0",
									Health: pluginapi.Healthy,
								},
							},
						}
					},
					CheckHealthFunc: func(
						_ <-chan any,
						_ chan<- *rm.Device,
					) error {
						return errors.New("NVML monitoring failed")
					},
				},
			}

			plugin.initialize()
			t.Cleanup(plugin.cleanup)

			plugin.startHealthMonitoring(tc.failClosed)

			select {
			case <-plugin.healthDone:
			case <-time.After(5 * time.Second):
				t.Fatal("health monitoring did not terminate")
			}

			_, unhealthy := plugin.healthState.unhealthyDevice(
				[]string{"gpu0"},
			)

			require.Equal(t, tc.failClosed, unhealthy)
		})
	}
}

func TestAllocateRejectsUnhealthyDevice(t *testing.T) {
	state := newDeviceHealthState()
	state.markUnhealthy("gpu0")

	plugin := &nvidiaDevicePlugin{
		healthState: state,
		rm: &rm.ResourceManagerMock{
			ValidateRequestFunc: func(_ rm.AnnotatedIDs) error {
				return nil
			},
		},
	}

	response, err := plugin.Allocate(
		context.Background(),
		&pluginapi.AllocateRequest{
			ContainerRequests: []*pluginapi.ContainerAllocateRequest{
				{
					DevicesIds: []string{"gpu0"},
				},
			},
		},
	)

	require.ErrorContains(t, err, "cannot allocate unhealthy device")
	require.Nil(t, response)
}

func TestStopCleansUpAfterSocketRemovalFailure(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "socket")

	require.NoError(
		t,
		os.MkdirAll(filepath.Join(socket, "child"), 0o700),
	)

	plugin := &nvidiaDevicePlugin{
		socket: socket,
		rm: &rm.ResourceManagerMock{
			ResourceFunc: func() spec.ResourceName {
				return "gpu.example.com/test"
			},
		},
	}

	plugin.initialize()

	stop := plugin.stop

	require.ErrorContains(
		t,
		plugin.Stop(),
		"failed to remove device plugin socket",
	)

	require.Nil(t, plugin.server)
	require.Nil(t, plugin.health)
	require.Nil(t, plugin.stop)
	require.Nil(t, plugin.healthState)
	require.Nil(t, plugin.healthDone)
	require.Nil(t, plugin.serveDone)

	select {
	case <-stop:
	default:
		t.Fatal("stop channel was not closed")
	}

	require.NoError(t, plugin.Stop())
}

func TestStartBindFailureCleansUp(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "occupied.sock")

	require.NoError(t, os.WriteFile(socket, []byte("occupied"), 0o600))

	plugin := &nvidiaDevicePlugin{
		ctx:    context.Background(),
		config: &spec.Config{},
		socket: socket,
		rm: &rm.ResourceManagerMock{
			ResourceFunc: func() spec.ResourceName {
				return "gpu.example.com/test"
			},
		},
	}

	require.Error(t, plugin.Start(""))

	require.Nil(t, plugin.server)
	require.Nil(t, plugin.stop)
	require.Nil(t, plugin.healthState)

	require.FileExists(t, socket)
	require.NoError(t, plugin.Stop())
}

func TestIsStaleSocketRejectsRegularFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "regular.sock")

	require.NoError(t, os.WriteFile(file, []byte("data"), 0o600))
	require.False(t, isStaleSocket(file))
}
